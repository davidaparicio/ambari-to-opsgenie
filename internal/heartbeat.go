package internal

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/davidaparicio/ambari-to-opsgenie/util"
	"github.com/opsgenie/opsgenie-go-sdk-v2/heartbeat"
	"github.com/sirupsen/logrus"
)

// maxPollFailures is the number of consecutive failed polls that stops the
// heartbeat. A single failure is tolerated, to not page someone for a blip.
const maxPollFailures = 2

// Health tells if the Ambari alerts can be read. It is safe for concurrent use.
type Health struct {
	failures atomic.Int32
}

// Record saves the result of a poll.
func (h *Health) Record(err error) {
	if err != nil {
		h.failures.Add(1)
		return
	}
	h.failures.Store(0)
}

// OK reports whether the heartbeat should be sent.
func (h *Health) OK() bool {
	return h.failures.Load() < maxPollFailures
}

// SendHearbeat sends a heartbeat at each interval, as long as Ambari is readable.
// First you need to create a hearbeat in opsgenie and must be enabled
func SendHearbeat(ctx context.Context, c *util.Config, client *heartbeat.Client, interval time.Duration, health *Health) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return // both were ready, and select picks one at random
			}
			if !health.OK() {
				c.L.Error("Heartbeat not sent: Ambari alerts can't be read")
				continue
			}
			c.L.Debug("sending Ping...")
			pingResult, err := client.Ping(ctx, c.V.GetString("opsgenie.heartbeat.name_unencrypted"))
			if err != nil {
				c.L.WithError(err).Error("Fail to ping")
				continue
			}
			c.L.WithFields(logrus.Fields{
				"Message":      pingResult.Message,
				"ResponseTime": pingResult.ResponseTime,
			}).Debug("Pong received")
		}
	}
}
