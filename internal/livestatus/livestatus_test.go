package livestatus

import (
	"context"
	"errors"
	"testing"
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
			status, message := outcome(context.Background(), Check{Name: tc.name, Test: TestFunc(tc.run)})
			if status != tc.wantStatus || message != tc.wantMessage {
				t.Errorf("got %s %q, want %s %q", status, message, tc.wantStatus, tc.wantMessage)
			}
		})
	}
}
