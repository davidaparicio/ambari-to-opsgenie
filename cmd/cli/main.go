package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/davidaparicio/ambari-to-opsgenie/internal"
	"github.com/davidaparicio/ambari-to-opsgenie/util"
	"github.com/opsgenie/opsgenie-go-sdk-v2/alert"
	"github.com/opsgenie/opsgenie-go-sdk-v2/client"
	"github.com/opsgenie/opsgenie-go-sdk-v2/heartbeat"
)

const (
	EXIT_NOCONF_FILE = iota + 1
	EXIT_INVALID_CONF
)

// opsgenieTimeout limits each HTTP request to Opsgenie, the SDK has no limit by default.
const opsgenieTimeout = 30 * time.Second

// shutdownGrace is the time left to the current requests when stopping. The Opsgenie
// SDK ignores the context of a request, which may be retried for minutes.
var shutdownGrace = 10 * time.Second

func main() {
	c := new(util.Config)
	if err := util.LoadConfig(c); err != nil {
		c.L.WithError(err).Error("cannot load config")
		os.Exit(EXIT_NOCONF_FILE)
	}

	c.L.Info(internal.CurrentVersion())

	if err := runUntilSignal(c, client.API_URL_EU); err != nil {
		c.L.WithError(err).Error("cannot start, check the config")
		os.Exit(EXIT_INVALID_CONF)
	}
}

// runUntilSignal forwards the alerts until a SIGTERM or a SIGINT (Ctrl+C).
// A second signal kills the process immediately.
func runUntilSignal(c *util.Config, opsgenieURL client.ApiUrl) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	context.AfterFunc(ctx, stop) // restores the default behavior of the signals

	return run(ctx, c, opsgenieURL)
}

// run forwards the alerts until ctx is done. It only returns an error if it can't start.
func run(ctx context.Context, c *util.Config, opsgenieURL client.ApiUrl) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// graceOver is done shutdownGrace after ctx
	graceOver, endGrace := context.WithCancel(context.Background())
	defer endGrace()
	grace := shutdownGrace
	context.AfterFunc(ctx, func() { time.AfterFunc(grace, endGrace) })

	pollInterval, err := c.Interval("ambari.interval_unencrypted")
	if err != nil {
		return err
	}
	heartbeatInterval, err := c.Interval("opsgenie.heartbeat.interval_unencrypted")
	if err != nil {
		return err
	}

	// Each client needs its own config, the SDK modifies it
	opsgenieConfig := func() *client.Config {
		return &client.Config{
			ApiKey:         c.V.GetString("opsgenie.key"),
			OpsGenieAPIURL: opsgenieURL,
			RequestTimeout: opsgenieTimeout,
		}
	}
	c.AlertClient, err = alert.NewClient(opsgenieConfig())
	if err != nil {
		return err
	}
	heartbeatClient, err := heartbeat.NewClient(opsgenieConfig())
	if err != nil {
		return err
	}

	health := new(internal.Health)
	forwarder, err := internal.NewForwarder(c, health)
	if err != nil {
		return err
	}
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		internal.SendHearbeat(ctx, c, heartbeatClient, heartbeatInterval, health)
	}()

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			if !waitUntil(graceOver, heartbeatDone) {
				c.L.Warnf("Heartbeat abandoned, still running %s after the stop request", grace)
			}
			c.L.Info("Ambari-to-Opsgenie stopped")
			return nil
		case <-ticker.C:
			polled := make(chan struct{})
			go func() {
				defer close(polled)
				forwarder.Poll(ctx)
			}()
			if !waitUntil(graceOver, polled) {
				c.L.Warnf("Current poll abandoned, still running %s after the stop request", grace)
				return nil
			}
		}
	}
}

// waitUntil waits for done. It returns false if deadline is done first.
func waitUntil(deadline context.Context, done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	case <-deadline.Done():
		return false
	}
}
