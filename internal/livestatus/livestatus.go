// Package livestatus runs several tests inside ONE River job and keeps a live
// status JSON on the job's database row, in this shape:
//
//	{"tests": [
//	  {"test-name": "url_reachable", "status": "PASS",    "createdAt": "...", "updatedAt": "..."},
//	  {"test-name": "good_status",   "status": "FAIL",    "message": "expected status 200, got 404", ...},
//	  {"test-name": "panics",        "status": "ERROR",   "message": "panic: ...", ...},
//	  {"test-name": "answers_fast",  "status": "PENDING", ...}
//	]}
//
// Status is PENDING, RUNNING, PASS, FAIL or ERROR:
//   - FAIL means the test ran properly and found a problem (the check returns Failf).
//   - ERROR means something unexpected happened: any other error, or a panic.
//
// createdAt is set when the job starts. updatedAt changes when a test finishes.
// All times are UTC. Every change is saved with Client.JobUpdate, so anyone can
// read the row while the job is still running.
package livestatus

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

const (
	StatusPending = "PENDING"
	StatusRunning = "RUNNING"
	StatusPass    = "PASS"
	StatusFail    = "FAIL"
	StatusError   = "ERROR"
)

// Test is one named check inside the job. Run returns nil for PASS,
// Failf(...) for FAIL, or any other error (or a panic) for ERROR.
type Test interface {
	Name() string
	Run(ctx context.Context) error
}

// TestFunc lets a plain function be used as a Test body, like http.HandlerFunc.
type TestFunc func(ctx context.Context) error

func (f TestFunc) Run(ctx context.Context) error { return f(ctx) }

// namedTest pairs a name with a test function.
type namedTest struct {
	name string
	TestFunc
}

func (t namedTest) Name() string { return t.name }

// NewTest builds a Test from a name and a function.
func NewTest(name string, fn func(ctx context.Context) error) Test {
	return namedTest{name: name, TestFunc: fn}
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
	Name      string    `json:"test-name"`
	Status    string    `json:"status"`
	Message   string    `json:"message,omitempty"`
	CreatedAt time.Time `json:"createdAt"` // when the job started
	UpdatedAt time.Time `json:"updatedAt"` // changes when the test finishes
}

func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

// Run marks every check PENDING, then runs them one after another, marking each
// RUNNING and then PASS, FAIL or ERROR. A failed check or a panic does not stop
// the job. It must be called from inside a River worker's Work function.
func Run(ctx context.Context, logger *slog.Logger, jobID int64, toRun []Test) error {
	client := river.ClientFromContext[pgx.Tx](ctx)
	start := now()
	tests := make([]TestStatus, len(toRun))
	for i, t := range toRun {
		tests[i] = TestStatus{Name: t.Name(), Status: StatusPending, CreatedAt: start, UpdatedAt: start}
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
		return nil
	}
	for i := range toRun {
		if err := save(i); err != nil {
			return err
		}
	}
	for i, t := range toRun {
		tests[i].Status = StatusRunning
		if err := save(i); err != nil {
			return err
		}
		status, message := outcome(ctx, t)
		if ctx.Err() != nil {
			return ctx.Err() // the job was killed, not a test result
		}
		tests[i].Status, tests[i].Message, tests[i].UpdatedAt = status, message, now()
		if err := save(i); err != nil {
			return err
		}
	}
	return nil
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
		return StatusPass, ""
	case errors.As(err, &f):
		return StatusFail, err.Error()
	default:
		return StatusError, err.Error()
	}
}
