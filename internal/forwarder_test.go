package internal

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestAlertLifecycle(t *testing.T) {
	e := newEnv(t)
	e.poll("1 OK fine")
	e.expect()
	e.poll("1 CRITICAL down")
	e.expect("open P3")
	e.poll("1 OK fine")
	e.expect("closed P3")
	e.expectCalls("notes", 0) // closing must not be followed by a comment
	e.poll("1 OK fine")
	e.expectCalls("close", 1)
	e.poll("1 CRITICAL down again")
	e.expect("closed P3", "open P3")
}

func TestCommentOnlyOnChange(t *testing.T) {
	e := newEnv(t)
	e.poll("1 CRITICAL 1 block")
	e.poll("1 CRITICAL 1 block")
	e.expectCalls("notes", 0)
	e.poll("1 CRITICAL 2 blocks")
	e.poll("1 CRITICAL 2 blocks")
	e.expectCalls("notes", 1)
	if got := e.opsgenie.alerts[0].notes[0]; got != "CRITICAL: 2 blocks" {
		t.Errorf("got note %q", got)
	}
}

func TestPriorityFollowsState(t *testing.T) {
	e := newEnv(t)
	e.poll("1 WARNING x")
	e.expect("open P5")
	e.poll("1 CRITICAL x")
	e.expect("open P3")
	e.poll("1 UNKNOWN x")
	e.expect("open P3") // not less severe, only unreadable
	e.poll("1 WARNING x")
	e.expect("open P5")
}

func TestUnknownStateIsForwarded(t *testing.T) {
	e := newEnv(t)
	e.poll("1 UNKNOWN no data")
	e.expect("open P4")
}

func TestUnsupportedStateChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.poll("1 CRITICAL x")
	e.poll("1 SKIPPED x", "2 SKIPPED x")
	e.expect("open P3")
}

func TestAlertNoLongerReportedIsClosed(t *testing.T) {
	e := newEnv(t)
	e.poll("1 CRITICAL x", "2 WARNING y")
	e.poll("2 WARNING y")
	e.expect("closed P3", "open P5")
}

func TestUnreadableAmbariClosesNothing(t *testing.T) {
	answers := map[string]func(http.ResponseWriter){
		"error 500": func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) },
		"no items":  func(w http.ResponseWriter) { _, _ = fmt.Fprint(w, `{"message":"starting"}`) },
		"not JSON":  func(w http.ResponseWriter) { _, _ = fmt.Fprint(w, `<html>login</html>`) },
	}
	for name, answer := range answers {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.poll("1 CRITICAL x")
			e.ambari = answer
			e.fwd.Poll(context.Background())
			e.expect("open P3")
			if !e.health.OK() {
				t.Error("a single failure must be tolerated")
			}
			e.fwd.Poll(context.Background())
			if e.health.OK() {
				t.Error("the heartbeat must stop")
			}
			e.poll("1 CRITICAL x")
			if !e.health.OK() {
				t.Error("the heartbeat must resume")
			}
		})
	}
}

// The SDK returns a nil status with an error, which used to crash.
func TestStatusErrorIsRetried(t *testing.T) {
	e := newEnv(t)
	e.opsgenie.statusCode = http.StatusForbidden
	e.poll("1 WARNING x")
	e.poll("1 WARNING x")
	e.expect("open P5") // no duplicate
	e.opsgenie.statusCode = 0
	e.poll("1 CRITICAL x")
	e.expect("open P3") // created as P5, then escalated

	e.opsgenie.statusCode = http.StatusForbidden
	e.poll("1 CRITICAL changed")
	e.poll("1 OK x")
	e.opsgenie.statusCode = 0
	e.poll("1 OK x")
	e.expect("closed P3")
	if n := len(e.fwd.alerts); n != 0 {
		t.Errorf("%d alerts still tracked", n)
	}
}

func TestUnconfirmedAlertIsClosed(t *testing.T) {
	e := newEnv(t)
	e.opsgenie.statusCode = http.StatusForbidden
	e.poll("1 WARNING x")
	e.opsgenie.statusCode = 0
	e.poll("1 OK x")
	e.expect("closed P5")
}

func TestRejectedCreation(t *testing.T) {
	e := newEnv(t)
	e.opsgenie.rejectOnce = true
	e.poll("1 CRITICAL x")
	e.expect()
	e.poll("1 CRITICAL x")
	e.expect("open P3")

	// Never created, then fixed: nothing to close, and no endless retry
	e.opsgenie.rejectOnce = true
	e.poll("1 CRITICAL x", "2 CRITICAL y")
	e.poll("1 CRITICAL x", "2 OK y")
	e.poll("1 CRITICAL x", "2 OK y")
	e.expect("open P3")
	e.expectCalls("close", 1)
}

func TestAlertClosedByHuman(t *testing.T) {
	e := newEnv(t)
	e.poll("1 WARNING x")
	e.opsgenie.alerts[0].Status = "closed"
	e.poll("1 WARNING changed")
	e.poll("1 WARNING changed")
	e.expect("closed P5")
	e.expectCalls("notes", 1)

	e.poll("1 CRITICAL x") // rejected
	e.poll("1 CRITICAL x")
	e.expect("closed P5", "open P3")
	e.opsgenie.alerts[1].Status = "closed"
	e.poll("1 WARNING x")
	e.poll("1 OK x")
	e.expect("closed P5", "closed P3")
	if n := len(e.fwd.alerts); n != 0 {
		t.Errorf("%d alerts still tracked", n)
	}
}

func TestRestart(t *testing.T) {
	e := newEnv(t)
	e.opsgenie.alerts = []*fakeAlert{{ID: "other", Alias: "other-cluster_1", Status: "open", Priority: "P1"}}
	e.poll("1 CRITICAL x", "2 WARNING y", "3 WARNING z")
	e.restart()
	e.poll("1 CRITICAL x", "2 CRITICAL y", "3 OK z")
	e.expect("open P1", "open P3", "open P3", "closed P5")
	e.expectCalls("create", 3)
	e.poll("1 CRITICAL x")
	e.expect("open P1", "open P3", "closed P3", "closed P5")
	e.expectCalls("list", 2) // once per start
}

func TestRestartWithManyAlerts(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 2*listPageSize+50; i++ {
		e.opsgenie.alerts = append(e.opsgenie.alerts,
			&fakeAlert{ID: fmt.Sprint("og-", i), Alias: e.fwd.alias(i), Status: "open", Priority: "P3"})
	}
	e.poll()
	for _, a := range e.opsgenie.alerts {
		if a.Status != "closed" {
			t.Fatalf("%s is still open", a.Alias)
		}
	}
}

func TestRestartWithoutListAccess(t *testing.T) {
	e := newEnv(t)
	e.poll("1 CRITICAL x")
	e.restart()
	e.opsgenie.listCode = http.StatusForbidden
	e.poll("1 CRITICAL x", "2 WARNING y")
	e.expect("open P3", "open P5") // still forwarded, without duplicate
}

func TestAliasIsAPathSegment(t *testing.T) {
	f, err := NewForwarder(testConfig("https://ambari.local:8443/api/v1/clusters/dev/alerts?fields=*"), new(Health))
	if err != nil {
		t.Fatal(err)
	}
	alias := f.alias(4001)
	if alias != "ambari.local:8443_api_v1_clusters_dev_alerts_4001" || strings.Contains(alias, "/") {
		t.Errorf("got alias %q", alias)
	}
	if id, ok := f.ambariID(alias); !ok || id != 4001 {
		t.Errorf("got ID %d, %v", id, ok)
	}
}

func TestStoppedPollDoesNothing(t *testing.T) {
	e := newEnv(t)
	e.poll("1 CRITICAL x")
	calls := len(e.opsgenie.calls)
	ctx, cancel := context.WithCancel(context.Background())

	// Stopped while reading Ambari: neither a failure, nor alerts to close
	e.ambari = func(w http.ResponseWriter) {
		cancel()
		_, _ = fmt.Fprint(w, `{"items":[]}`)
	}
	for i := 0; i < maxPollFailures; i++ {
		e.fwd.Poll(ctx)
	}
	e.expect("open P3")
	if len(e.opsgenie.calls) != calls {
		t.Errorf("unexpected calls: %v", e.opsgenie.calls[calls:])
	}
	if !e.health.OK() {
		t.Error("a stop is not an Ambari failure")
	}
}
