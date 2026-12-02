package livestatus

import (
	"context"
	"errors"
	"testing"

	"github.com/riverqueue/river/rivertype"
)

func TestOutcome(t *testing.T) {
	tests := []struct {
		name        string
		run         func(context.Context) error
		wantStatus  string
		wantMessage string
	}{
		{"pass", func(context.Context) error { return nil }, StatusPass, ""},
		{"fail", func(context.Context) error { return Failf("expected %d, got %d", 200, 404) }, StatusFail, "expected 200, got 404"},
		{"other error", func(context.Context) error { return errors.New("boom") }, StatusError, "boom"},
		{"panic", func(context.Context) error {
			var m map[string]int
			m["x"] = 1
			return nil
		}, StatusError, "panic: assignment to entry in nil map"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, message := outcome(context.Background(), NewTest(tc.name, tc.run))
			if status != tc.wantStatus || message != tc.wantMessage {
				t.Errorf("got %s %q, want %s %q", status, message, tc.wantStatus, tc.wantMessage)
			}
		})
	}
}

func TestRunStatus(t *testing.T) {
	results := func(statuses ...string) []TestStatus {
		out := make([]TestStatus, len(statuses))
		for i, s := range statuses {
			out[i] = TestStatus{Status: s}
		}
		return out
	}
	tests := []struct {
		name  string
		state rivertype.JobState
		tests []TestStatus
		want  string
	}{
		{"waiting", rivertype.JobStateAvailable, nil, "queued"},
		{"scheduled", rivertype.JobStateScheduled, nil, "queued"},
		{"began, no test started", rivertype.JobStateRunning, results("PENDING", "PENDING"), "started"},
		{"began, no results saved", rivertype.JobStateRunning, nil, "started"},
		{"first test running", rivertype.JobStateRunning, results("RUNNING", "PENDING"), "running"},
		{"first test done", rivertype.JobStateRunning, results("PASS", "PENDING"), "running"},
		{"all pass", rivertype.JobStateCompleted, results("PASS", "PASS"), "success"},
		{"one fails", rivertype.JobStateCompleted, results("PASS", "FAIL"), "failure"},
		{"one errors", rivertype.JobStateCompleted, results("PASS", "ERROR"), "error"},
		{"fail and error", rivertype.JobStateCompleted, results("FAIL", "ERROR", "PASS"), "error"},
		{"cancelled", rivertype.JobStateCancelled, results("RUNNING", "PENDING"), "error"},
		{"discarded", rivertype.JobStateDiscarded, results("PASS"), "error"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := RunStatus(tc.state, tc.tests); got != tc.want {
				t.Errorf("RunStatus(%s) = %s, want %s", tc.state, got, tc.want)
			}
		})
	}
}
