package api

import "testing"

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
