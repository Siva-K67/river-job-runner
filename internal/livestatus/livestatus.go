// Package livestatus runs several tests inside ONE River job and keeps a live
// status JSON on the job's database row, in this shape:
//
//	{"tests": [
//	  {"test_name": "url_reachable", "status": "PASS",   "message": "url is reachable", "created_at": "...", "updated_at": "..."},
//	  {"test_name": "good_status",   "status": "FAIL",   "message": "expected status 200, got 404", ...},
//	  {"test_name": "panics",        "status": "ERROR",  "message": "panic: ...", ...},
//	  {"test_name": "answers_fast",  "status": "QUEUED", "message": "waiting to run", ...}
//	]}
//
// Every test always has a message. Status is QUEUED, RUNNING, PASS, FAIL, ERROR or ABORTED:
//   - FAIL means the test ran properly and found a problem (the check returns Failf).
//   - ERROR means something unexpected happened: any other error, or a panic.
//   - ABORTED means the test did not finish: it went over its own time limit
//     (the next test still runs), or the whole job was killed (job timeout,
//     cancel or shutdown, and then no more tests run). The message says why.
//
// created_at is set when the job starts. updated_at changes when a test finishes.
// All times are UTC. Every change is saved with Client.JobUpdate, so anyone can
// read the job while it is still running, and it is also saved on the run's own
// row in instance_test_runs.
package livestatus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

const (
	StatusQueued  = "QUEUED"
	StatusRunning = "RUNNING"
	StatusPass    = "PASS"
	StatusFail    = "FAIL"
	StatusError   = "ERROR"
	StatusAborted = "ABORTED"
)

// Test is one named check inside the job. PassMessage is the message shown
// when it passes. Run returns nil for PASS,
// Failf(...) for FAIL, or any other error (or a panic) for ERROR.
type Test interface {
	Name() string
	PassMessage() string
	Run(ctx context.Context) error
}

// TestFunc lets a plain function be used as a Test body, like http.HandlerFunc.
type TestFunc func(ctx context.Context) error

func (f TestFunc) Run(ctx context.Context) error { return f(ctx) }

// namedTest pairs a name with a test function.
type namedTest struct {
	name    string
	passMsg string
	TestFunc
}

func (t namedTest) Name() string { return t.name }

func (t namedTest) PassMessage() string { return t.passMsg }

// NewTest builds a Test from a name, the message shown on PASS, and a function.
func NewTest(name, passMsg string, fn func(ctx context.Context) error) Test {
	return namedTest{name: name, passMsg: passMsg, TestFunc: fn}
}

// failure is the error type behind Failf.
type failure struct{ msg string }

func (f *failure) Error() string { return f.msg }

// Failf says "the test ran and found a problem". The status becomes FAIL.
func Failf(format string, args ...any) error {
	return &failure{msg: fmt.Sprintf(format, args...)}
}

// TestStatus is one entry of the live status.
type TestStatus struct {
	Name      string    `json:"test_name"`
	Status    string    `json:"status"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"` // when the job started
	UpdatedAt time.Time `json:"updated_at"` // changes when the test finishes
}

func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

// RunStatus turns the River job state and the test results into the status
// stored on a run: QUEUED, RUNNING, PASS, FAIL, ERROR or ABORTED.
func RunStatus(state rivertype.JobState, tests []TestStatus) string {
	switch state {
	case rivertype.JobStateAvailable, rivertype.JobStatePending,
		rivertype.JobStateScheduled, rivertype.JobStateRetryable:
		return StatusQueued
	case rivertype.JobStateRunning:
		// Nothing unfinished but something aborted: the job was killed (or its
		// last test timed out) and River has not marked the job yet.
		if hasStatus(tests, StatusAborted) && !hasStatus(tests, StatusQueued) && !hasStatus(tests, StatusRunning) {
			return finalStatus(tests)
		}
		return StatusRunning
	case rivertype.JobStateCompleted:
		return finalStatus(tests)
	case rivertype.JobStateCancelled:
		return StatusAborted
	default: // discarded (timed out jobs end up here too), or a state we do not know
		if hasStatus(tests, StatusAborted) {
			return finalStatus(tests)
		}
		return StatusError
	}
}

func hasStatus(tests []TestStatus, status string) bool {
	for _, t := range tests {
		if t.Status == status {
			return true
		}
	}
	return false
}

// finalStatus is the status of a run whose tests are all done. Order of
// priority: ERROR, then ABORTED, then FAIL, then PASS.
func finalStatus(tests []TestStatus) string {
	switch {
	case hasStatus(tests, StatusError):
		return StatusError
	case hasStatus(tests, StatusAborted):
		return StatusAborted
	case hasStatus(tests, StatusFail):
		return StatusFail
	}
	return StatusPass
}

// SaveRow stores the run status and the report JSON on the run's database row.
type SaveRow func(ctx context.Context, status string, report []byte) error

// Run marks every check QUEUED, then runs them one after another, marking each
// RUNNING and then PASS, FAIL, ERROR or ABORTED (over its time limit). A failed check or a panic does not stop
// the job. Each test has its own time limit, testTimeout. After every change the status is saved on the River job and, through
// saveRow, on the run's row. It must be called from inside a River worker's Work
// function.
func Run(ctx context.Context, logger *slog.Logger, jobID int64, toRun []Test, testTimeout time.Duration, saveRow SaveRow) error {
	client := river.ClientFromContext[pgx.Tx](ctx)
	start := now()
	tests := make([]TestStatus, len(toRun))
	for i, t := range toRun {
		tests[i] = TestStatus{Name: t.Name(), Status: StatusQueued, Message: "waiting to run", CreatedAt: start, UpdatedAt: start}
	}
	// saveRowAs saves the full list on the run's row, for the given job state.
	saveRowAs := func(ctx context.Context, state rivertype.JobState) error {
		report, err := json.Marshal(map[string]any{"tests": tests})
		if err != nil {
			return fmt.Errorf("encode json: %w", err)
		}
		if err := saveRow(ctx, RunStatus(state, tests), report); err != nil {
			return fmt.Errorf("save run row: %w", err)
		}
		return nil
	}
	// JobUpdate replaces the whole saved output, so we always save the full list.
	save := func(i int) error {
		logger.Info("test status", "job_id", jobID, "test", tests[i].Name,
			"status", tests[i].Status, "message", tests[i].Message)
		_, err := client.JobUpdate(ctx, jobID, &river.JobUpdateParams{
			Output: map[string]any{"tests": tests},
		})
		if err != nil {
			return fmt.Errorf("JobUpdate failed: %w", err)
		}
		return saveRowAs(ctx, rivertype.JobStateRunning)
	}
	// abort marks every unfinished test ABORTED with the reason, and saves it on
	// the River job and on the run's row. ctx is already done, so it uses one
	// that is not.
	abort := func(ctx context.Context, startedAt time.Time) {
		reason := "job was cancelled"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			reason = fmt.Sprintf("job timed out after %s", time.Since(startedAt).Round(time.Second))
		}
		for i := range tests {
			if tests[i].Status == StatusQueued || tests[i].Status == StatusRunning {
				tests[i].Status, tests[i].Message, tests[i].UpdatedAt = StatusAborted, reason, now()
			}
		}
		ctx = context.WithoutCancel(ctx)
		if _, err := client.JobUpdate(ctx, jobID, &river.JobUpdateParams{Output: map[string]any{"tests": tests}}); err != nil {
			logger.Error("save aborted job failed", "err", err, "job_id", jobID)
		}
		if err := saveRowAs(ctx, rivertype.JobStateCancelled); err != nil {
			logger.Error("save aborted run failed", "err", err, "job_id", jobID)
		}
		logger.Info("job aborted", "job_id", jobID, "reason", reason)
	}
	for i := range toRun {
		if err := save(i); err != nil {
			return err
		}
	}
	for i, t := range toRun {
		tests[i].Status, tests[i].Message = StatusRunning, "running"
		if err := save(i); err != nil {
			return err
		}
		// Each test gets its own time limit. A test that goes over it is
		// ABORTED and the next test still runs.
		testCtx, cancelTest := context.WithTimeout(ctx, testTimeout)
		status, message := outcome(testCtx, t)
		timedOut := errors.Is(testCtx.Err(), context.DeadlineExceeded)
		cancelTest()
		if ctx.Err() != nil {
			// The job was killed, not a test result. River marks the job
			// cancelled or discarded only after we return, so abort the
			// unfinished tests and save that now.
			abort(ctx, start)
			return ctx.Err()
		}
		if timedOut && status != StatusPass {
			status, message = StatusAborted, fmt.Sprintf("test timed out after %s", testTimeout)
		}
		tests[i].Status, tests[i].Message, tests[i].UpdatedAt = status, message, now()
		if err := save(i); err != nil {
			return err
		}
	}
	// River marks the job completed only after we return, so save that now.
	return saveRowAs(ctx, rivertype.JobStateCompleted)
}

// outcome runs one check and turns its result (or panic) into a status.
func outcome(ctx context.Context, t Test) (status, message string) {
	defer func() {
		if v := recover(); v != nil {
			status, message = StatusError, fmt.Sprintf("panic: %v", v)
		}
	}()
	err := t.Run(ctx)
	var f *failure
	switch {
	case err == nil:
		return StatusPass, t.PassMessage()
	case errors.As(err, &f):
		return StatusFail, err.Error()
	default:
		return StatusError, err.Error()
	}
}
