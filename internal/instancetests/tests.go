package instancetests

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"cm-river-test/internal/livestatus"
)

// urlReachable fails if the URL cannot be reached.
func urlReachable(url string) livestatus.Test {
	return livestatus.NewTest("url_reachable", "url is reachable", func(ctx context.Context) error {
		_, _, err := get(ctx, url)
		return err
	})
}

// goodStatus fails unless the URL answers with HTTP 200.
func goodStatus(url string) livestatus.Test {
	return livestatus.NewTest("good_status", "url answered with status 200", func(ctx context.Context) error {
		status, _, err := get(ctx, url)
		if err != nil {
			return err
		}
		if status != http.StatusOK {
			return livestatus.Failf("expected status 200, got %d", status)
		}
		return nil
	})
}

// answersFast fails if the URL takes longer than 2 seconds to answer.
func answersFast(url string) livestatus.Test {
	return livestatus.NewTest("answers_fast", "url answered in under 2s", func(ctx context.Context) error {
		_, took, err := get(ctx, url)
		if err != nil {
			return err
		}
		if took > 2*time.Second {
			return livestatus.Failf("answer took %s, expected under 2s", took.Round(time.Millisecond))
		}
		return nil
	})
}

// slowTest waits 10 seconds, then passes. It makes a run last long enough to
// watch the live status. Remove it when real tests exist.
func slowTest() livestatus.Test {
	return livestatus.NewTest("slow_test", "slow test finished", func(ctx context.Context) error {
		select {
		case <-time.After(10 * time.Second):
			return nil
		case <-ctx.Done():
			return ctx.Err() // the job was killed or timed out
		}
	})
}

// panics panics on purpose, to show the ERROR status. Remove it when real
// tests exist.
func panics() livestatus.Test {
	return livestatus.NewTest("panics", "no panic", func(ctx context.Context) error {
		var m map[string]int
		m["x"] = 1
		return nil
	})
}

// get sends one GET request. The request uses ctx, so killing the job stops it.
func get(ctx context.Context, url string) (status int, took time.Duration, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("bad url %q: %w", url, err)
	}
	start := time.Now()
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return 0, 0, livestatus.Failf("cannot reach %s", url)
	}
	defer resp.Body.Close()
	return resp.StatusCode, time.Since(start), nil
}
