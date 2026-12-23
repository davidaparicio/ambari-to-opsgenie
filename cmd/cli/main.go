package main

import (
	"context"
	"os"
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

func main() {
	c := new(util.Config)
	if err := util.LoadConfig(c); err != nil {
		c.L.WithError(err).Error("cannot load config")
		os.Exit(EXIT_NOCONF_FILE)
	}

	c.L.Info(internal.CurrentVersion())

	if err := run(context.Background(), c, client.API_URL_EU); err != nil {
		c.L.WithError(err).Error("cannot start, check the config")
		os.Exit(EXIT_INVALID_CONF)
	}
}

// run forwards the alerts until ctx is done. It only returns an error if it can't start.
func run(ctx context.Context, c *util.Config, opsgenieURL client.ApiUrl) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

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
	go internal.SendHearbeat(ctx, c, heartbeatClient, heartbeatInterval, health)

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			c.L.Debug("Stopping the Ambari-to-Opsgenie CLI..")
			return nil
		case <-ticker.C:
			forwarder.Poll(ctx)
		}
	}
}
