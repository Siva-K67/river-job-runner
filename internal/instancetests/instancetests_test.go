package instancetests

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTestsForPicksByInstanceType(t *testing.T) {
	for _, typ := range []string{"AIU", "AIP"} {
		tests, err := testsFor(typ, "http://example.test")
		if err != nil || len(tests) != 3 || tests[0].Name() != "TLS configured" || tests[1].Name() != "Notification endpoint" || tests[2].Name() != "DPoP token validation" {
			t.Errorf("%s: got %d tests, err %v, want TLS configured, Notification endpoint and DPoP token validation", typ, len(tests), err)
		}
	}
	if _, err := testsFor("XYZ", "http://example.test"); err == nil {
		t.Error("an unknown instance type should return an error")
	}
}

func TestTLSConfigured(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12}
	srv.StartTLS()
	defer srv.Close()
	trustServer := &tls.Config{RootCAs: x509.NewCertPool()}
	trustServer.RootCAs.AddCert(srv.Certificate())

	srv13 := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv13.Close()
	trustServer13 := &tls.Config{RootCAs: x509.NewCertPool()}
	trustServer13.RootCAs.AddCert(srv13.Certificate())

	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer plain.Close()

	// Nothing answers on this port.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := l.Addr().String()
	l.Close()

	tests := []struct {
		name    string
		url     string
		cfg     *tls.Config
		wantMsg string // the PASS message
		wantErr string // the FAIL message, when the test should fail
	}{
		{"TLS 1.2 server", srv.URL, trustServer, "TLS 1.2 is configured and verified.", ""},
		{"TLS 1.3 server", srv13.URL, trustServer13, "TLS 1.3 is configured and verified.", ""},
		{"http url", plain.URL, nil, "", "TLS is not configured. The URL starts with http, not https."},
		{"https url, certificate not trusted", srv13.URL, nil, "", "TLS is not configured. A secure connection could not be made."},
		{"https url, nothing listening", "https://" + closedAddr, nil, "", "TLS is not configured. A secure connection could not be made."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg, err := tlsConfigured(tc.url, tc.cfg).Run(context.Background())
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Errorf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || msg != tc.wantMsg {
				t.Errorf("got %q, err %v, want %q", msg, err, tc.wantMsg)
			}
		})
	}
}

// A server that accepts the connection but never answers must not hold the
// test past its time limit, and it is not reported as a TLS problem.
func TestTLSConfiguredStopsWhenContextEnds(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = tlsConfigured("https://"+l.Addr().String(), nil).Run(ctx)
	if err == nil || strings.Contains(err.Error(), "TLS is not configured") {
		t.Errorf("err = %v, want the context error", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("took %s, want it to stop near the time limit", time.Since(start))
	}
}

func TestNotificationEndpoint(t *testing.T) {
	// Answers every request with the given status, and records what it got.
	var gotMethod, gotPath, gotBody, gotType string
	serverWith := func(status int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			gotMethod, gotPath, gotBody, gotType = r.Method, r.URL.Path, string(b), r.Header.Get("Content-Type")
			w.WriteHeader(status)
		}))
	}

	// Nothing answers on this port.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := l.Addr().String()
	l.Close()

	const accessible = "Notification endpoint is accessible."
	const notConfigured = "Notification endpoint is not configured."
	const unreachable = "Notification endpoint could not be reached."

	tests := []struct {
		name    string
		status  int
		wantMsg string // the PASS message
		wantErr string // the FAIL message, when the test should fail
	}{
		{"200 ok", 200, accessible, ""},
		{"202 accepted", 202, accessible, ""},
		{"400 bad request", 400, accessible, ""},
		{"401 unauthorized", 401, accessible, ""},
		{"403 forbidden", 403, accessible, ""},
		{"405 method not allowed", 405, accessible, ""},
		{"500 server error", 500, accessible, ""},
		{"301 redirect", 301, accessible, ""},
		{"404 not found", 404, "", notConfigured},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := serverWith(tc.status)
			defer srv.Close()
			msg, err := notificationEndpoint(srv.URL).Run(context.Background())
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Errorf("err = %v, want %q", err, tc.wantErr)
				}
			} else if err != nil || msg != tc.wantMsg {
				t.Errorf("got %q, err %v, want %q", msg, err, tc.wantMsg)
			}
			if gotMethod != http.MethodPost || gotPath != "/dhruva/v1/consent/notification" || gotBody != "{}" || gotType != "application/json" {
				t.Errorf("request = %s %s %q %q, want POST /dhruva/v1/consent/notification {} application/json", gotMethod, gotPath, gotBody, gotType)
			}
		})
	}

	t.Run("url with a trailing slash", func(t *testing.T) {
		srv := serverWith(200)
		defer srv.Close()
		if _, err := notificationEndpoint(srv.URL + "/").Run(context.Background()); err != nil || gotPath != "/dhruva/v1/consent/notification" {
			t.Errorf("err = %v, path = %q", err, gotPath)
		}
	})

	t.Run("nothing listening", func(t *testing.T) {
		_, err := notificationEndpoint("http://" + closedAddr).Run(context.Background())
		if err == nil || err.Error() != unreachable {
			t.Errorf("err = %v, want %q", err, unreachable)
		}
	})
}

// A server that never answers must not hold the test past its time limit, and
// it is not reported as "could not be reached".
func TestNotificationEndpointStopsWhenContextEnds(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := notificationEndpoint(srv.URL).Run(ctx)
	if err == nil || strings.Contains(err.Error(), "could not be reached") {
		t.Errorf("err = %v, want the context error", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("took %s, want it to stop near the time limit", time.Since(start))
	}
}

// The DPoP test is a placeholder: it passes when the URL answers, with any
// status, and fails when the URL does not exist.
func TestDPoPValidation(t *testing.T) {
	const passed = "DPoP token successfully validated."
	const unreachable = "DPoP token could not be validated. The URL could not be reached."

	for _, status := range []int{200, 301, 401, 404, 500} {
		t.Run(fmt.Sprintf("url answers %d", status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
			defer srv.Close()
			msg, err := dpopValidation(srv.URL).Run(context.Background())
			if err != nil || msg != passed {
				t.Errorf("got %q, err %v, want %q", msg, err, passed)
			}
		})
	}

	// Nothing answers on this port.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := l.Addr().String()
	l.Close()

	t.Run("url does not exist", func(t *testing.T) {
		_, err := dpopValidation("http://" + closedAddr).Run(context.Background())
		if err == nil || err.Error() != unreachable {
			t.Errorf("err = %v, want %q", err, unreachable)
		}
	})
	t.Run("https url with an untrusted certificate", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		defer srv.Close()
		_, err := dpopValidation(srv.URL).Run(context.Background())
		if err == nil || err.Error() != unreachable {
			t.Errorf("err = %v, want %q", err, unreachable)
		}
	})
}
