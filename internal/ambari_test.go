package internal

import (
	"context"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestGetAmbariAlertHTTPSWithPort(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"items":[]}`)
	}))
	defer srv.Close()

	transport := ambariClient.Transport.(*http.Transport)
	original := transport.Clone()
	defer func() { ambariClient.Transport = original }()
	trusting := transport.Clone()
	trusting.TLSClientConfig.RootCAs = x509.NewCertPool()
	trusting.TLSClientConfig.RootCAs.AddCert(srv.Certificate())
	ambariClient.Transport = trusting

	if _, err := GetAmbariAlert(context.Background(), testConfig(srv.URL)); err != nil {
		t.Error(err)
	}
}

func TestGetAmbariAlertTimeout(t *testing.T) {
	if ambariClient.Timeout <= 0 {
		t.Fatal("no timeout")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer srv.Close()
	defer func(d time.Duration) { ambariClient.Timeout = d }(ambariClient.Timeout)
	ambariClient.Timeout = 50 * time.Millisecond

	if _, err := GetAmbariAlert(context.Background(), testConfig(srv.URL)); err == nil {
		t.Error("expected a timeout")
	}
}

func TestGetAmbariAlertReusesConnection(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"items":[]}`)
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	for i := 0; i < 5; i++ {
		if _, err := GetAmbariAlert(context.Background(), testConfig(srv.URL)); err != nil {
			t.Fatal(err)
		}
	}
	if n := conns.Load(); n != 1 {
		t.Errorf("%d connections opened, want 1", n)
	}
}
