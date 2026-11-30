// Package instancetests holds the tests that run against one server URL, and
// the River job that runs all of them together.
package instancetests

import (
	"context"
	"log/slog"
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
	return livestatus.Run(ctx, w.Logger, job.ID, Tests(job.Args.URL))
}

// Tests returns every instance test for url. To add a test, write a function
// that returns a livestatus.Test and add it to this list.
func Tests(url string) []livestatus.Test {
	return []livestatus.Test{
		urlReachable(url),
		goodStatus(url),
		answersFast(url),
		panics(),
	}
}
