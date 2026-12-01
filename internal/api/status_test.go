package api

import (
	"testing"

	"github.com/riverqueue/river/rivertype"
)

func TestRunStatus(t *testing.T) {
	results := func(statuses ...string) []testResult {
		out := make([]testResult, len(statuses))
		for i, s := range statuses {
			out[i] = testResult{Status: s}
		}
		return out
	}
	tests := []struct {
		name  string
		state rivertype.JobState
		tests []testResult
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
			if got := runStatus(tc.state, tc.tests); got != tc.want {
				t.Errorf("runStatus(%s) = %s, want %s", tc.state, got, tc.want)
			}
		})
	}
}

func TestReadReport(t *testing.T) {
	report, tests, err := readReport([]byte(`{"output": {"tests": [{"test-name": "a", "status": "PASS"}]}}`))
	if err != nil || len(tests) != 1 || tests[0].Status != "PASS" || len(report) == 0 {
		t.Fatalf("got report %s, tests %v, err %v", report, tests, err)
	}

	report, tests, err = readReport([]byte(`{}`))
	if err != nil || len(tests) != 0 || string(report) != string(emptyReport) {
		t.Fatalf("no output: got report %s, tests %v, err %v", report, tests, err)
	}
}
