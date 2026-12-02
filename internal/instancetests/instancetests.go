// Package instancetests holds the tests that run against one server URL, and
// the River job that runs all of them together.
package instancetests

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"cm-river-test/internal/db/sqlc"
	"cm-river-test/internal/livestatus"
)

// Args is the River job: run the tests for InstanceType against URL.
type Args struct {
	URL          string `json:"url"`
	InstanceType string `json:"instance_type"` // AIU or AIP
}

func (Args) Kind() string { return "instance_tests" }

// MaxAttempts 1: a failed test is reported as FAIL, the job is not retried.
func (Args) InsertOpts() river.InsertOpts { return river.InsertOpts{MaxAttempts: 1} }

// Worker runs all instance tests for one job and keeps the live status JSON,
// on the River job and on the run's row in instance_test_runs.
type Worker struct {
	river.WorkerDefaults[Args]
	Logger      *slog.Logger
	Queries     *sqlc.Queries
	JobTimeout  time.Duration // the whole job
	TestTimeout time.Duration // each test
}

func (w *Worker) Timeout(*river.Job[Args]) time.Duration { return w.JobTimeout }

func (w *Worker) Work(ctx context.Context, job *river.Job[Args]) error {
	saveRow := func(ctx context.Context, status string, report []byte) error {
		return w.Queries.UpdateInstanceTestRunByJobID(ctx, sqlc.UpdateInstanceTestRunByJobIDParams{
			JobID:  job.ID,
			Status: status,
			Report: report,
		})
	}
	tests, err := testsFor(job.Args.InstanceType, job.Args.URL)
	if err != nil {
		return err
	}
	return livestatus.Run(ctx, w.Logger, job.ID, tests, w.TestTimeout, saveRow)
}

// testsFor picks the tests for the instance type.
func testsFor(instanceType, url string) ([]livestatus.Test, error) {
	if instanceType == "AIU" {
		return aiuTests(url), nil
	} else if instanceType == "AIP" {
		return aipTests(url), nil
	}
	return nil, fmt.Errorf("unknown instance type %q", instanceType)
}

// aiuTests returns every test for an AIU instance. To add a test, write a
// function that returns a livestatus.Test and add it to this list.
func aiuTests(url string) []livestatus.Test {
	return []livestatus.Test{
		urlReachable(url),
		goodStatus(url),
		answersFast(url),
		slowTest(),
		panics(),
	}
}

// aipTests returns every test for an AIP instance. It is the same as AIU for
// now and is edited separately when the two differ.
func aipTests(url string) []livestatus.Test {
	return []livestatus.Test{
		urlReachable(url),
		goodStatus(url),
		answersFast(url),
		slowTest(),
		panics(),
	}
}
