package instancetests

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/url"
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
