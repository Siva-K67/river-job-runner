package config

import (
	"strings"
	"testing"
)

func TestLoadDatabaseURL(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		wantErr string
	}{
		{name: "default has a search_path", url: ""},
		{name: "explicit search_path", url: "postgres://u:p@localhost:5432/db?search_path=testserver"},
		{name: "missing search_path", url: "postgres://u:p@localhost:5432/db", wantErr: "search_path"},
		{name: "empty search_path", url: "postgres://u:p@localhost:5432/db?search_path=", wantErr: "search_path"},
		{name: "wrong scheme", url: "mysql://u:p@localhost/db?search_path=x", wantErr: "postgres://"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			getenv := func(k string) string {
				if k == "DATABASE_URL" {
					return tt.url
				}
				return ""
			}
			_, err := Load(getenv)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}
