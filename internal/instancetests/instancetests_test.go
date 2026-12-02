package instancetests

import "testing"

func TestTestsForPicksByInstanceType(t *testing.T) {
	for _, typ := range []string{"AIU", "AIP"} {
		tests, err := testsFor(typ, "http://example.test")
		if err != nil || len(tests) != 5 {
			t.Errorf("%s: got %d tests, err %v, want 5 tests", typ, len(tests), err)
		}
	}
	if _, err := testsFor("XYZ", "http://example.test"); err == nil {
		t.Error("an unknown instance type should return an error")
	}
}
