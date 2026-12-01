package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"cm-river-test/internal/db/sqlc"
	"cm-river-test/internal/testdb"
)

func TestMain(m *testing.M) { testdb.Run(m) }

// startServer runs the real server via run() and returns its base URL.
func startServer(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()

	env := map[string]string{"HTTP_ADDR": addr, "DATABASE_URL": testdb.URL}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	var logs bytes.Buffer
	go func() {
		done <- run(ctx, nil, func(k string) string { return env[k] }, &bytes.Buffer{}, &logs)
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run returned error: %v", err)
		}
	})

	base := "http://" + addr
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := http.Get(base + "/healthz"); err == nil {
			resp.Body.Close()
			return base
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("server did not become ready; logs:\n%s", logs.String())
	return ""
}

const testUser = "0192f5a0-7c1e-7a3b-9d2e-4b6f8a1c3e5d"

// postTest sends POST /test as testUser.
func postTest(t *testing.T, base, body string) (*http.Response, []byte) {
	t.Helper()
	return postTestAs(t, base, testUser, body)
}

// postTestAs sends POST /test with the given x-dhruva-user-id header.
func postTestAs(t *testing.T, base, user, body string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/test", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if user != "" {
		req.Header.Set("x-dhruva-user-id", user)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	buf.ReadFrom(resp.Body)
	return resp, buf.Bytes()
}

func TestPostTestValidation(t *testing.T) {
	base := startServer(t)
	resp, body := postTestAs(t, base, "not-a-uuid", `{"type":"cluster","url":"nope","instance_type":"XYZ"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	var problems map[string]string
	if err := json.Unmarshal(body, &problems); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"type", "url", "instance_type", "x-dhruva-user-id"} {
		if problems[field] == "" {
			t.Errorf("want a problem for %s, got %v", field, problems)
		}
	}

	resp, _ = postTestAs(t, base, "", `{"type":"instance","url":"http://example.test","instance_type":"AIU"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("missing header: status = %d, want 400", resp.StatusCode)
	}
}

func TestPostTestSavesRow(t *testing.T) {
	base := startServer(t)
	resp, body := postTest(t, base, `{"type":"instance","url":"http://127.0.0.1:1","instance_type":"AIP"}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", resp.StatusCode, body)
	}
	var out struct {
		ID           uuid.UUID `json:"id"`
		URL          string    `json:"url"`
		InstanceType string    `json:"instance_type"`
		Status       string    `json:"status"`
		JobID        int64     `json:"job_id"`
		CreatedAt    time.Time `json:"created_at"`
		UpdatedAt    time.Time `json:"updated_at"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.ID.Version() != 7 || out.URL != "http://127.0.0.1:1" || out.InstanceType != "AIP" ||
		out.Status != "queued" || out.JobID == 0 || out.CreatedAt.IsZero() || out.UpdatedAt.IsZero() {
		t.Fatalf("unexpected answer: %s", body)
	}

	pool, err := pgxpool.New(context.Background(), testdb.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	row, err := sqlc.New(pool).GetInstanceTestRun(context.Background(), out.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.UserID.String() != testUser || row.JobID != out.JobID || row.Url != out.URL || row.InstanceType != "AIP" || row.Status != "queued" {
		t.Errorf("saved row does not match: %+v", row)
	}
}

func TestPostTestRunsAllInstanceTests(t *testing.T) {
	base := startServer(t)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer target.Close()

	resp, body := postTest(t, base, fmt.Sprintf(`{"type":"instance","url":%q,"instance_type":"AIU"}`, target.URL))
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", resp.StatusCode, body)
	}
	var out struct {
		JobID int64 `json:"job_id"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}

	var state string
	var tests []struct {
		Name   string `json:"test-name"`
		Status string `json:"status"`
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		r, err := http.Get(fmt.Sprintf("%s/test/%d", base, out.JobID))
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			State string `json:"state"`
			Tests []struct {
				Name   string `json:"test-name"`
				Status string `json:"status"`
			} `json:"tests"`
		}
		err = json.NewDecoder(r.Body).Decode(&got)
		r.Body.Close()
		if err != nil || r.StatusCode != http.StatusOK {
			t.Fatalf("GET status = %d, err = %v", r.StatusCode, err)
		}
		state, tests = got.State, got.Tests
		if state == "completed" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if state != "completed" {
		t.Fatalf("job state = %s, want completed", state)
	}
	if len(tests) != 4 {
		t.Fatalf("got %d tests, want 4", len(tests))
	}
	for _, tc := range tests {
		want := "PASS"
		if tc.Name == "panics" {
			want = "ERROR" // this test panics on purpose
		}
		if tc.Status != want {
			t.Errorf("test %s = %s, want %s", tc.Name, tc.Status, want)
		}
	}
}

func TestGetTestNotFound(t *testing.T) {
	base := startServer(t)
	for path, want := range map[string]int{"/test/999999": http.StatusNotFound, "/test/abc": http.StatusBadRequest} {
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("GET %s = %d, want %d", path, resp.StatusCode, want)
		}
	}
}

func TestUnreachableURLFailsEveryTest(t *testing.T) {
	base := startServer(t)
	_, body := postTest(t, base, `{"type":"instance","url":"http://127.0.0.1:1","instance_type":"AIU"}`)
	var out struct {
		JobID int64 `json:"job_id"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	var got struct {
		State string `json:"state"`
		Tests []struct {
			Name      string    `json:"test-name"`
			Status    string    `json:"status"`
			Message   string    `json:"message"`
			CreatedAt time.Time `json:"createdAt"`
			UpdatedAt time.Time `json:"updatedAt"`
		} `json:"tests"`
	}
	deadline := time.Now().Add(20 * time.Second)
	for got.State != "completed" && time.Now().Before(deadline) {
		r, err := http.Get(fmt.Sprintf("%s/test/%d", base, out.JobID))
		if err != nil {
			t.Fatal(err)
		}
		json.NewDecoder(r.Body).Decode(&got)
		r.Body.Close()
		time.Sleep(100 * time.Millisecond)
	}
	if got.State != "completed" || len(got.Tests) != 4 {
		t.Fatalf("state = %s, tests = %d", got.State, len(got.Tests))
	}
	for _, tc := range got.Tests {
		want := "FAIL"
		if tc.Name == "panics" {
			want = "ERROR"
		}
		if tc.Status != want || tc.Message == "" {
			t.Errorf("test %s = %s %q, want %s with a message", tc.Name, tc.Status, tc.Message, want)
		}
		if tc.CreatedAt.IsZero() || tc.UpdatedAt.Before(tc.CreatedAt) {
			t.Errorf("test %s has bad times: %v %v", tc.Name, tc.CreatedAt, tc.UpdatedAt)
		}
	}
}
