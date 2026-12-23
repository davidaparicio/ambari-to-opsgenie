package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/davidaparicio/ambari-to-opsgenie/util"
	"github.com/opsgenie/opsgenie-go-sdk-v2/client"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

func testConfig(ambariURL, pollInterval, heartbeatInterval string) *util.Config {
	c := &util.Config{V: viper.New(), L: logrus.New()}
	c.L.SetOutput(io.Discard)
	c.V.Set("ambari.url_unencrypted", ambariURL)
	c.V.Set("ambari.interval_unencrypted", pollInterval)
	c.V.Set("opsgenie.key", "key")
	c.V.Set("opsgenie.heartbeat.name_unencrypted", "hb")
	c.V.Set("opsgenie.heartbeat.interval_unencrypted", heartbeatInterval)
	return c
}

func TestRunInvalidConfig(t *testing.T) {
	const url = "http://ambari.localhost"
	for name, c := range map[string]*util.Config{
		"no poll interval":        testConfig(url, "", "5m"),
		"zero poll interval":      testConfig(url, "0s", "5m"),
		"wrong heartbeat":         testConfig(url, "1m", "five"),
		"negative heartbeat":      testConfig(url, "1m", "-1m"),
		"Ambari URL without host": testConfig("", "1m", "5m"),
	} {
		t.Run(name, func(t *testing.T) {
			if err := run(context.Background(), c, "localhost"); err == nil {
				t.Error("expected an error")
			}
		})
	}
}

// The heartbeat is sent while Ambari answers, and stops when it doesn't.
func TestRunHeartbeat(t *testing.T) {
	var down atomic.Bool
	var polls, pings atomic.Int32
	ambari := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		polls.Add(1)
		if down.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, `{"items":[]}`)
	}))
	defer ambari.Close()
	opsgenie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v2/heartbeats/hb/ping" {
			pings.Add(1)
		}
		fmt.Fprint(w, `{"result":"PONG","data":[]}`)
	}))
	defer opsgenie.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, testConfig(ambari.URL, "10ms", "10ms"), client.ApiUrl(strings.TrimPrefix(opsgenie.URL, "http://")))
	}()

	waitFor(t, "pings", func() bool { return pings.Load() >= 2 })
	down.Store(true)
	seen := polls.Load()
	waitFor(t, "failed polls", func() bool { return polls.Load() >= seen+5 })
	before := pings.Load()
	time.Sleep(100 * time.Millisecond)
	if after := pings.Load(); after != before {
		t.Errorf("%d pings while Ambari is down", after-before)
	}

	down.Store(false)
	waitFor(t, "pings after the recovery", func() bool { return pings.Load() > before })
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
	}
}
