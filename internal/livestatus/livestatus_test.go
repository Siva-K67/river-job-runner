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
		run         func(context.Context) (string, error)
		wantStatus  string
		wantMessage string
	}{
		{"pass", func(context.Context) (string, error) { return "TLS 1.3 is configured and verified.", nil }, StatusPass, "TLS 1.3 is configured and verified."},
		{"fail", func(context.Context) (string, error) { return "", Failf("expected %d, got %d", 200, 404) }, StatusFail, "expected 200, got 404"},
		{"other error", func(context.Context) (string, error) { return "", errors.New("boom") }, StatusError, "boom"},
		{"panic", func(context.Context) (string, error) {
			var m map[string]int
			m["x"] = 1
			return "", nil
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
		{"waiting", rivertype.JobStateAvailable, nil, "QUEUED"},
		{"scheduled", rivertype.JobStateScheduled, nil, "QUEUED"},
		{"began, no test started", rivertype.JobStateRunning, results("QUEUED", "QUEUED"), "RUNNING"},
		{"began, no results saved", rivertype.JobStateRunning, nil, "RUNNING"},
		{"first test running", rivertype.JobStateRunning, results("RUNNING", "QUEUED"), "RUNNING"},
		{"first test done", rivertype.JobStateRunning, results("PASS", "QUEUED"), "RUNNING"},
		{"all pass", rivertype.JobStateCompleted, results("PASS", "PASS"), "PASS"},
		{"one fails", rivertype.JobStateCompleted, results("PASS", "FAIL"), "FAIL"},
		{"one errors", rivertype.JobStateCompleted, results("PASS", "ERROR"), "ERROR"},
		{"fail and error", rivertype.JobStateCompleted, results("FAIL", "ERROR", "PASS"), "ERROR"},
		{"one test timed out", rivertype.JobStateCompleted, results("PASS", "ABORTED", "PASS"), "ABORTED"},
		{"timed out and failed", rivertype.JobStateCompleted, results("FAIL", "ABORTED"), "ABORTED"},
		{"timed out and errored", rivertype.JobStateCompleted, results("ABORTED", "ERROR"), "ERROR"},
		{"cancelled", rivertype.JobStateCancelled, results("RUNNING", "QUEUED"), "ABORTED"},
		{"cancelled before it started", rivertype.JobStateCancelled, nil, "ABORTED"},
		{"killed, River not updated yet", rivertype.JobStateRunning, results("PASS", "ABORTED"), "ABORTED"},
		{"timed out (discarded after abort)", rivertype.JobStateDiscarded, results("PASS", "ABORTED", "ABORTED"), "ABORTED"},
		{"discarded", rivertype.JobStateDiscarded, results("PASS"), "ERROR"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := RunStatus(tc.state, tc.tests); got != tc.want {
				t.Errorf("RunStatus(%s) = %s, want %s", tc.state, got, tc.want)
			}
		})
	}
}
