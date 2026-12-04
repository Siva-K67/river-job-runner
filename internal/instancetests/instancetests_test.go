package instancetests

import (
	"context"
	"crypto/tls"
	"crypto/x509"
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
		if err != nil || len(tests) != 1 || tests[0].Name() != "TLS configured" {
			t.Errorf("%s: got %d tests, err %v, want the TLS configured test", typ, len(tests), err)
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
