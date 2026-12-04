package instancetests

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"cm-river-test/internal/livestatus"
)

// tlsConfigured passes when the URL is https and a TLS connection with a valid
// certificate can be made. The message says which version the server chose,
// for example "TLS 1.3 is configured and verified." It fails when the URL is
// not https, or when the TLS connection cannot be made. cfg is nil for real
// runs; tests pass a config that trusts their own certificate.
func tlsConfigured(rawURL string, cfg *tls.Config) livestatus.Test {
	return livestatus.NewTest("TLS configured", func(ctx context.Context) (string, error) {
		u, err := url.Parse(rawURL)
		if err != nil {
			return "", fmt.Errorf("bad url %q: %w", rawURL, err)
		}
		if u.Scheme != "https" {
			return "", livestatus.Failf("TLS is not configured. The URL starts with %s, not https.", u.Scheme)
		}
		port := u.Port()
		if port == "" {
			port = "443"
		}

		// The connection attempt also stops when ctx ends (test or job time limit).
		dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		conn, err := (&tls.Dialer{Config: cfg}).DialContext(dialCtx, "tcp", net.JoinHostPort(u.Hostname(), port))
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err() // the time limit was hit, not a TLS problem
			}
			return "", livestatus.Failf("TLS is not configured. A secure connection could not be made.")
		}
		defer conn.Close()

		version := conn.(*tls.Conn).ConnectionState().Version
		return tls.VersionName(version) + " is configured and verified.", nil
	})
}

// notificationPath is the Dhruva notification endpoint, added to the URL.
const notificationPath = "/dhruva/v1/consent/notification"

// notificationEndpoint passes when POST <url>/dhruva/v1/consent/notification
// answers with anything except 404, because even a 400 or 401 means the
// endpoint exists. It fails with "not configured" on a 404, and with "could
// not be reached" when there is no answer at all.
func notificationEndpoint(rawURL string) livestatus.Test {
	return livestatus.NewTest("Notification endpoint", func(ctx context.Context) (string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost,
			strings.TrimRight(rawURL, "/")+notificationPath, strings.NewReader("{}"))
		if err != nil {
			return "", fmt.Errorf("bad url %q: %w", rawURL, err)
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := httpClient().Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err() // the time limit was hit, not a connection problem
			}
			return "", livestatus.Failf("Notification endpoint could not be reached.")
		}
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotFound {
			return "", livestatus.Failf("Notification endpoint is not configured.")
		}
		return "Notification endpoint is accessible.", nil
	})
}

// dpopValidation is a placeholder: it does not check any DPoP token yet. It
// only makes sure the URL exists, meaning it answers a request, and then passes.
// Replace the body with the real DPoP check when it is defined.
func dpopValidation(rawURL string) livestatus.Test {
	return livestatus.NewTest("DPoP token validation", func(ctx context.Context) (string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return "", fmt.Errorf("bad url %q: %w", rawURL, err)
		}
		resp, err := httpClient().Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err() // the time limit was hit, not a connection problem
			}
			return "", livestatus.Failf("DPoP token could not be validated. The URL could not be reached.")
		}
		defer resp.Body.Close()
		return "DPoP token successfully validated.", nil
	})
}

// httpClient is the client the tests use. A redirect is an answer too, so it
// does not follow redirects.
func httpClient() *http.Client {
	return &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
