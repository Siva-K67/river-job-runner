package api

import (
	"encoding/json"
	"fmt"

	"github.com/riverqueue/river/rivertype"
)

// testResult is the part of one saved test result that decides the run status.
type testResult struct {
	Status string `json:"status"`
}

// emptyReport is saved when the job has not written any test results yet.
var emptyReport = []byte(`{"tests": []}`)

// readReport takes the status JSON the job saved in its River metadata (under
// "output") and returns it as the report, plus the parsed test results.
func readReport(metadata []byte) (report []byte, tests []testResult, err error) {
	var meta struct {
		Output json.RawMessage `json:"output"`
	}
	if err := json.Unmarshal(metadata, &meta); err != nil {
		return nil, nil, fmt.Errorf("decode job metadata: %w", err)
	}
	if len(meta.Output) == 0 {
		return emptyReport, nil, nil
	}
	var out struct {
		Tests []testResult `json:"tests"`
	}
	if err := json.Unmarshal(meta.Output, &out); err != nil {
		return nil, nil, fmt.Errorf("decode job output: %w", err)
	}
	return meta.Output, out.Tests, nil
}

// runStatus turns the River job state and the test results into the status
// stored on the run.
func runStatus(state rivertype.JobState, tests []testResult) string {
	switch state {
	case rivertype.JobStateAvailable, rivertype.JobStatePending,
		rivertype.JobStateScheduled, rivertype.JobStateRetryable:
		return "queued"
	case rivertype.JobStateRunning:
		for _, t := range tests {
			if t.Status != "PENDING" {
				return "running"
			}
		}
		return "started" // the job began but no test has started yet
	case rivertype.JobStateCompleted:
		status := "success"
		for _, t := range tests {
			switch t.Status {
			case "ERROR":
				return "error" // an error wins over a failure
			case "FAIL":
				status = "failure"
			}
		}
		return status
	default: // cancelled, discarded, or a state we do not know
		return "error"
	}
}
