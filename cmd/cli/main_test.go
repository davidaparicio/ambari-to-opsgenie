package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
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
		_, _ = fmt.Fprint(w, `{"items":[]}`)
	}))
	defer ambari.Close()
	opsgenie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v2/heartbeats/hb/ping" {
			pings.Add(1)
		}
		_, _ = fmt.Fprint(w, `{"result":"PONG","data":[]}`)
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

// stopServers starts an Ambari with two alerts, and an Opsgenie which blocks the
// first creation until release is closed.
func stopServers(t *testing.T) (c *util.Config, url client.ApiUrl, creations, statuses *atomic.Int32, release chan struct{}) {
	t.Helper()
	creations, statuses, release = new(atomic.Int32), new(atomic.Int32), make(chan struct{})
	ambari := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"items":[{"Alert":{"id":1,"label":"a","state":"CRITICAL"}},{"Alert":{"id":2,"label":"b","state":"CRITICAL"}}]}`)
	}))
	t.Cleanup(ambari.Close)
	opsgenie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost:
			creations.Add(1)
			<-release
			_, _ = fmt.Fprint(w, `{"result":"ok","requestId":"1"}`)
		case r.URL.Path == "/v2/alerts":
			_, _ = fmt.Fprint(w, `{"data":[]}`)
		default:
			statuses.Add(1)
			_, _ = fmt.Fprint(w, `{"data":{"isSuccess":true,"alertId":"og-1"}}`)
		}
	}))
	t.Cleanup(opsgenie.Close)
	return testConfig(ambari.URL, "10ms", "1h"), client.ApiUrl(strings.TrimPrefix(opsgenie.URL, "http://")), creations, statuses, release
}

func setShutdownGrace(t *testing.T, d time.Duration) {
	original := shutdownGrace
	shutdownGrace = d
	t.Cleanup(func() { shutdownGrace = original })
}

// On a signal, the current alert is finished and the next one is not started.
func TestStopOnSignal(t *testing.T) {
	for _, sig := range []os.Signal{syscall.SIGTERM, os.Interrupt} {
		t.Run(sig.String(), func(t *testing.T) {
			setShutdownGrace(t, 5*time.Second)
			c, url, creations, _, release := stopServers(t)
			done := make(chan error, 1)
			go func() { done <- runUntilSignal(c, url) }()
			// From here the signal is handled, it can't kill the tests
			waitFor(t, "a creation", func() bool { return creations.Load() == 1 })

			self, err := os.FindProcess(os.Getpid())
			if err != nil {
				t.Fatal(err)
			}
			if err := self.Signal(sig); err != nil {
				t.Fatal(err)
			}

			select {
			case <-done:
				t.Error("stopped without waiting for the current request")
			case <-time.After(100 * time.Millisecond):
			}
			close(release)
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("not stopped")
			}
			if n := creations.Load(); n != 1 {
				t.Errorf("%d creations, want 1", n)
			}
		})
	}
}

// A request blocked in Opsgenie must not prevent the shutdown.
func TestStopWithBlockedRequest(t *testing.T) {
	setShutdownGrace(t, 50*time.Millisecond)
	c, url, creations, statuses, release := stopServers(t)
	// The abandoned poll outlives run: wait for its last request, because the
	// SDK has a global variable, written by the clients of the next tests
	defer waitFor(t, "the end of the abandoned poll", func() bool { return statuses.Load() == 1 })
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, c, url) }()
	waitFor(t, "a creation", func() bool { return creations.Load() == 1 })

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("not stopped after the grace period")
	}
}

// The current ping is finished before stopping, but not if it is blocked.
func TestStopDuringPing(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		t.Run(fmt.Sprintf("blocked=%v", blocked), func(t *testing.T) {
			grace := 5 * time.Second
			if blocked {
				grace = 50 * time.Millisecond
			}
			setShutdownGrace(t, grace)
			var pings atomic.Int32
			release := make(chan struct{})
			opsgenie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				pings.Add(1)
				<-release
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, `{"result":"PONG"}`)
			}))
			defer opsgenie.Close()

			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() {
				done <- run(ctx, testConfig("http://ambari.localhost", "1h", "10ms"), client.ApiUrl(strings.TrimPrefix(opsgenie.URL, "http://")))
			}()
			waitFor(t, "a ping", func() bool { return pings.Load() == 1 })
			cancel()

			if !blocked {
				select {
				case <-done:
					t.Error("stopped without waiting for the ping")
				case <-time.After(100 * time.Millisecond):
				}
				close(release)
			} else {
				defer close(release)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("not stopped")
			}
		})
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
