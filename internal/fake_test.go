package internal

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/davidaparicio/ambari-to-opsgenie/util"
	"github.com/opsgenie/opsgenie-go-sdk-v2/alert"
	"github.com/opsgenie/opsgenie-go-sdk-v2/client"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

type fakeAlert struct {
	ID       string   `json:"id"`
	Alias    string   `json:"alias"`
	Status   string   `json:"status"`
	Priority string   `json:"priority"`
	Tags     []string `json:"tags"`
	notes    []string
}

// fakeOpsgenie mimics the alert API: asynchronous requests, and deduplication
// of the open alerts by alias.
type fakeOpsgenie struct {
	mu         sync.Mutex
	alerts     []*fakeAlert
	results    []map[string]any
	calls      []string
	statusCode int  // HTTP code of the request status endpoint, if not 0
	listCode   int  // HTTP code of the list endpoint, if not 0
	rejectOnce bool // the next request is not processed
}

func (f *fakeOpsgenie) find(r *http.Request, ref string) *fakeAlert {
	for _, a := range f.alerts {
		if r.URL.Query().Get("identifierType") == "alias" {
			if a.Alias == ref && a.Status == "open" {
				return a
			}
		} else if a.ID == ref {
			return a
		}
	}
	return nil
}

func (f *fakeOpsgenie) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	fail := func(code int) {
		w.WriteHeader(code)
		_, _ = fmt.Fprint(w, `{"message":"fake error"}`)
	}

	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v2/alerts"), "/")
	switch {
	case r.Method == http.MethodGet && len(parts) == 1: // list
		f.calls = append(f.calls, "list")
		if f.listCode != 0 {
			fail(f.listCode)
			return
		}
		var open []*fakeAlert
		for _, a := range f.alerts {
			if a.Status == "open" {
				open = append(open, a)
			}
		}
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		open = open[min(offset, len(open)):min(offset+limit, len(open))]
		_ = json.NewEncoder(w).Encode(map[string]any{"data": open})
		return
	case r.Method == http.MethodGet: // request status
		if f.statusCode != 0 {
			fail(f.statusCode)
			return
		}
		i, _ := strconv.Atoi(parts[2])
		_ = json.NewEncoder(w).Encode(map[string]any{"data": f.results[i]})
		return
	}

	var body map[string]any
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &body)
	text := func(k string) string { s, _ := body[k].(string); return s }

	action, target := "create", (*fakeAlert)(nil)
	if len(parts) == 3 {
		action, target = parts[2], f.find(r, parts[1])
	}
	f.calls = append(f.calls, action)

	result := map[string]any{"isSuccess": true, "status": "done"}
	reject := func(why string) { result = map[string]any{"isSuccess": false, "status": why} }
	switch {
	case f.rejectOnce:
		f.rejectOnce = false
		reject("rejected")
	case action == "create":
		for _, a := range f.alerts {
			if a.Alias == text("alias") && a.Alias != "" && a.Status == "open" {
				target = a
			}
		}
		if target == nil {
			target = &fakeAlert{ID: fmt.Sprintf("og-%d", len(f.alerts)+1), Alias: text("alias"),
				Status: "open", Priority: text("priority"), Tags: []string{alertTag}}
			f.alerts = append(f.alerts, target)
		}
	case target == nil:
		reject("Alert does not exist")
	case action == "close" && target.Status == "closed":
		reject(statusAlreadyClosed)
	case action == "close":
		target.Status = "closed"
		target.notes = append(target.notes, text("note"))
	case target.Status == "closed":
		reject("Alert is closed")
	case action == "notes":
		target.notes = append(target.notes, text("note"))
	case action == "priority":
		target.Priority = text("priority")
	}
	if target != nil {
		result["alertId"] = target.ID
	}
	f.results = append(f.results, result)
	w.WriteHeader(http.StatusAccepted)
	_, _ = fmt.Fprintf(w, `{"result":"ok","requestId":"%d"}`, len(f.results)-1)
}

func (f *fakeOpsgenie) count(action string) (n int) {
	for _, c := range f.calls {
		if c == action {
			n++
		}
	}
	return n
}

// env is a fake Ambari and a fake Opsgenie, with a Forwarder between them.
type env struct {
	*testing.T
	ambari   func(w http.ResponseWriter)
	opsgenie *fakeOpsgenie
	c        *util.Config
	health   *Health
	fwd      *Forwarder
}

func newEnv(t *testing.T) *env {
	e := &env{T: t, opsgenie: &fakeOpsgenie{}}

	ambari := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { e.ambari(w) }))
	t.Cleanup(ambari.Close)
	opsgenie := httptest.NewServer(e.opsgenie)
	t.Cleanup(opsgenie.Close)

	e.c = testConfig(ambari.URL + "/api/v1/clusters/dev/alerts?fields=*")
	var err error
	e.c.AlertClient, err = alert.NewClient(&client.Config{
		ApiKey:         "key",
		OpsGenieAPIURL: client.ApiUrl(strings.TrimPrefix(opsgenie.URL, "http://")),
		Logger:         e.c.L,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.restart()
	return e
}

func testConfig(ambariURL string) *util.Config {
	c := &util.Config{V: viper.New(), L: logrus.New()}
	c.L.SetOutput(io.Discard)
	c.V.Set("ambari.url_unencrypted", ambariURL)
	return c
}

// restart loses what the Forwarder knows.
func (e *env) restart() {
	e.Helper()
	e.health = new(Health)
	fwd, err := NewForwarder(e.c, e.health)
	if err != nil {
		e.Fatal(err)
	}
	e.fwd = fwd
}

// poll runs a poll where Ambari returns the given alerts, as "id state text".
func (e *env) poll(alerts ...string) {
	items := []map[string]any{}
	for _, a := range alerts {
		p := strings.SplitN(a, " ", 3)
		id, _ := strconv.Atoi(p[0])
		items = append(items, map[string]any{"Alert": map[string]any{
			"id": id, "state": p[1], "text": p[2], "label": "NameNode"}})
	}
	e.ambari = func(w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	}
	e.fwd.Poll(context.Background())
}

// expect checks all the Opsgenie alerts, as "status priority".
func (e *env) expect(want ...string) {
	e.Helper()
	got := []string{}
	for _, a := range e.opsgenie.alerts {
		got = append(got, a.Status+" "+a.Priority)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		e.Errorf("Opsgenie alerts: got %q, want %q", got, want)
	}
}

func (e *env) expectCalls(action string, want int) {
	e.Helper()
	if got := e.opsgenie.count(action); got != want {
		e.Errorf("%s calls: got %d, want %d (%v)", action, got, want, e.opsgenie.calls)
	}
}
