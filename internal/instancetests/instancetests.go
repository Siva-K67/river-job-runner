// Package instancetests holds the tests that run against one server URL, and
// the River job that runs all of them together.
package instancetests

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/riverqueue/river"

	"cm-river-test/internal/livestatus"
)

// Args is the River job: run every instance test against URL.
type Args struct {
	URL string `json:"url"`
}

func (Args) Kind() string { return "instance_tests" }

// MaxAttempts 1: a failed test is reported as FAIL, the job is not retried.
func (Args) InsertOpts() river.InsertOpts { return river.InsertOpts{MaxAttempts: 1} }

// Worker runs all instance tests for one job and keeps the live status JSON.
type Worker struct {
	river.WorkerDefaults[Args]
	Logger     *slog.Logger
	JobTimeout time.Duration
}

func (w *Worker) Timeout(*river.Job[Args]) time.Duration { return w.JobTimeout }

func (w *Worker) Work(ctx context.Context, job *river.Job[Args]) error {
	return livestatus.Run(ctx, w.Logger, job.ID, Checks(job.Args.URL))
}

// Checks returns every instance test for url. Add new tests here.
func Checks(url string) []livestatus.Check {
	return []livestatus.Check{
		{Name: "url_reachable", Run: func(ctx context.Context) error {
			_, _, err := get(ctx, url)
			return err
		}},
		{Name: "good_status", Run: func(ctx context.Context) error {
			status, _, err := get(ctx, url)
			if err != nil {
				return err
			}
			if status != http.StatusOK {
				return livestatus.Failf("expected status 200, got %d", status)
			}
			return nil
		}},
		{Name: "answers_fast", Run: func(ctx context.Context) error {
			_, took, err := get(ctx, url)
			if err != nil {
				return err
			}
			if took > 2*time.Second {
				return livestatus.Failf("answer took %s, expected under 2s", took.Round(time.Millisecond))
			}
			return nil
		}},
		// Panics on purpose, to show the ERROR status. Remove it when real tests exist.
		{Name: "panics", Run: func(ctx context.Context) error {
			var m map[string]int
			m["x"] = 1
			return nil
		}},
	}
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
