package api

import (
	"encoding/json"
	"fmt"

	"cm-river-test/internal/livestatus"
)

// emptyReport is saved when the job has not written any test results yet.
var emptyReport = []byte(`{"tests": []}`)

// readReport takes the status JSON the job saved in its River metadata (under
// "output") and returns it as the report, plus the parsed test results.
func readReport(metadata []byte) (report []byte, tests []livestatus.TestStatus, err error) {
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
		Tests []livestatus.TestStatus `json:"tests"`
	}
	if err := json.Unmarshal(meta.Output, &out); err != nil {
		return nil, nil, fmt.Errorf("decode job output: %w", err)
	}
	return meta.Output, out.Tests, nil
}
