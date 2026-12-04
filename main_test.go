package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers/gorillamux"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"cm-river-test/internal/db/sqlc"
	"cm-river-test/internal/testdb"
)

func TestMain(m *testing.M) { testdb.Run(m) }

// httpMessage is what the TLS test says for an http URL.
const httpMessage = "TLS is not configured. The URL starts with http, not https."

// startServer runs the real server via run() and returns its base URL.
func startServer(t *testing.T) string {
	t.Helper()
	return startServerWith(t, nil)
}

// startServerWith is startServer plus extra environment values, for example
// RIVER_JOB_TIMEOUT.
func startServerWith(t *testing.T, extra map[string]string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()

	env := map[string]string{"HTTP_ADDR": addr, "DATABASE_URL": testdb.URL}
	for k, v := range extra {
		env[k] = v
	}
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
		if resp, err := http.Get(base + "/testserver/healthz"); err == nil {
			resp.Body.Close()
			return base
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("server did not become ready; logs:\n%s", logs.String())
	return ""
}

const testUser = "0192f5a0-7c1e-7a3b-9d2e-4b6f8a1c3e5d"

// testOrg is the organization_id sent with every POST /test in these tests.
const testOrg = "0192f5a1-2b3c-7d4e-8f50-6a7b8c9d0e1f"

// postTest sends POST /test as testUser.
func postTest(t *testing.T, base, body string) (*http.Response, []byte) {
	t.Helper()
	return postTestAs(t, base, testUser, body)
}

// postTestAs sends POST /test with the given x-dhruva-user-id header.
func postTestAs(t *testing.T, base, user, body string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/testserver/test", strings.NewReader(body))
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
	resp, body := postTestAs(t, base, "not-a-uuid", `{"type":"cluster","url":"nope","instance_type":"XYZ","organization_id":"nope"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	var env struct {
		Context map[string]string `json:"context"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatal(err)
	}
	problems := env.Context
	for _, field := range []string{"type", "url", "instance_type", "organization_id", "x-dhruva-user-id"} {
		if problems[field] == "" {
			t.Errorf("want a problem for %s, got %v", field, problems)
		}
	}

	resp, _ = postTestAs(t, base, "", `{"type":"instance","organization_id":"0192f5a1-2b3c-7d4e-8f50-6a7b8c9d0e1f","url":"http://example.test","instance_type":"AIU"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("missing header: status = %d, want 400", resp.StatusCode)
	}

	// organization_id left out: only that field is reported.
	resp, body = postTest(t, base, `{"type":"instance","url":"http://example.test","instance_type":"AIU"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing organization_id: status = %d, want 400", resp.StatusCode)
	}
	env.Context = nil
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Context) != 1 || env.Context["organization_id"] == "" {
		t.Errorf("want only an organization_id problem, got %v", env.Context)
	}
}

func TestPostTestSavesRow(t *testing.T) {
	base := startServer(t)
	resp, body := postTest(t, base, `{"type":"instance","organization_id":"0192f5a1-2b3c-7d4e-8f50-6a7b8c9d0e1f","url":"http://127.0.0.1:1","instance_type":"AIP"}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", resp.StatusCode, body)
	}
	var out struct {
		ID             uuid.UUID `json:"id"`
		OrganizationID uuid.UUID `json:"organization_id"`
		URL            string    `json:"url"`
		InstanceType   string    `json:"instance_type"`
		Status         string    `json:"status"`
		CreatedAt      time.Time `json:"created_at"`
		UpdatedAt      time.Time `json:"updated_at"`
	}
	if err := json.Unmarshal(results(t, body), &out); err != nil {
		t.Fatal(err)
	}
	if out.ID.Version() != 7 || out.OrganizationID.String() != testOrg || out.URL != "http://127.0.0.1:1" || out.InstanceType != "AIP" ||
		out.Status != "QUEUED" || out.CreatedAt.IsZero() || out.UpdatedAt.IsZero() {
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
	// The worker may already have picked the job up, so the row is QUEUED or RUNNING.
	if row.AspID.String() != testUser || row.OrganizationID.String() != testOrg || row.JobID == 0 || row.Url != out.URL || row.InstanceType != "AIP" ||
		(row.Status != "QUEUED" && row.Status != "RUNNING") {
		t.Errorf("saved row does not match: %+v", row)
	}
}

// runResponse is the answer of POST /test and GET /test/{id}.
type runResponse struct {
	ID        uuid.UUID `json:"id"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Report    struct {
		Tests []struct {
			Name      string    `json:"test_name"`
			Status    string    `json:"status"`
			Message   string    `json:"message"`
			CreatedAt time.Time `json:"created_at"`
			UpdatedAt time.Time `json:"updated_at"`
		} `json:"tests"`
	} `json:"report"`
}

// getTestAs sends GET /test/{id} with the given x-dhruva-user-id header.
func getTestAs(t *testing.T, base, id, user string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, base+"/testserver/test/"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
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

// startRun posts a run for url as testUser and returns its id.
func startRun(t *testing.T, base, url string) uuid.UUID {
	t.Helper()
	resp, body := postTest(t, base, fmt.Sprintf(`{"type":"instance","organization_id":"0192f5a1-2b3c-7d4e-8f50-6a7b8c9d0e1f","url":%q,"instance_type":"AIU"}`, url))
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST status = %d, want 202: %s", resp.StatusCode, body)
	}
	var out runResponse
	if err := json.Unmarshal(results(t, body), &out); err != nil {
		t.Fatal(err)
	}
	return out.ID
}

// waitForRun polls GET /test/{id} until the run has finished.
func waitForRun(t *testing.T, base string, id uuid.UUID) runResponse {
	t.Helper()
	var got runResponse
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		resp, body := getTestAs(t, base, id.String(), testUser)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET status = %d: %s", resp.StatusCode, body)
		}
		got = runResponse{}
		if err := json.Unmarshal(results(t, body), &got); err != nil {
			t.Fatal(err)
		}
		switch got.Status {
		case "PASS", "FAIL", "ERROR", "ABORTED":
			return got
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("run did not finish, last status = %s", got.Status)
	return got
}

func TestGetTestRunsInstanceTests(t *testing.T) {
	base := startServer(t)
	// A plain http server: no TLS, so the TLS test fails. It answers 401 on the
	// notification endpoint, which means the endpoint exists. The URL answers, so
	// the DPoP test passes.
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/dhruva/v1/consent/notification" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer target.Close()

	got := waitForRun(t, base, startRun(t, base, target.URL))

	if got.Status != "FAIL" {
		t.Errorf("run status = %s, want FAIL", got.Status)
	}
	want := []struct{ name, status, message string }{
		{"TLS configured", "FAIL", httpMessage},
		{"Notification endpoint", "PASS", "Notification endpoint is accessible."},
		{"DPoP token validation", "PASS", "DPoP token successfully validated."}, // the URL answers
	}
	if len(got.Report.Tests) != len(want) {
		t.Fatalf("got %d tests, want %d", len(got.Report.Tests), len(want))
	}
	for i, w := range want {
		tc := got.Report.Tests[i]
		if tc.Name != w.name || tc.Status != w.status || tc.Message != w.message {
			t.Errorf("test %d = %s %s %q, want %s %s %q", i, tc.Name, tc.Status, tc.Message, w.name, w.status, w.message)
		}
	}
	if got.CreatedAt.Location() != time.UTC || got.UpdatedAt.Location() != time.UTC {
		t.Errorf("times should be UTC, got %v and %v", got.CreatedAt, got.UpdatedAt)
	}
	if got.UpdatedAt.Before(got.CreatedAt) {
		t.Errorf("updated_at %v is before created_at %v", got.UpdatedAt, got.CreatedAt)
	}

	// The status and report are saved on the row.
	pool, err := pgxpool.New(context.Background(), testdb.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	row, err := sqlc.New(pool).GetInstanceTestRun(context.Background(), got.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != "FAIL" || len(row.Report) == 0 {
		t.Errorf("saved row: status = %s, report = %s", row.Status, row.Report)
	}

	// Asking again changes nothing, so updated_at must not move.
	again := waitForRun(t, base, got.ID)
	if !again.UpdatedAt.Equal(got.UpdatedAt) {
		t.Errorf("updated_at moved from %v to %v with no change", got.UpdatedAt, again.UpdatedAt)
	}
}

// The worker saves status and report on the row itself, so the row is
// up to date even if nobody calls GET /test/{id}.
func TestWorkerUpdatesRowWithoutGet(t *testing.T) {
	base := startServer(t)
	id := startRun(t, base, "http://127.0.0.1:1")

	pool, err := pgxpool.New(context.Background(), testdb.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	q := sqlc.New(pool)

	var row sqlc.InstanceTestRun
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		row, err = q.GetInstanceTestRun(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if row.Status == "PASS" || row.Status == "FAIL" || row.Status == "ERROR" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if row.Status != "FAIL" { // http://127.0.0.1:1 has no TLS
		t.Fatalf("row status = %s, want FAIL", row.Status)
	}
	var report struct {
		Tests []struct {
			Name   string `json:"test_name"`
			Status string `json:"status"`
		} `json:"tests"`
	}
	if err := json.Unmarshal(row.Report, &report); err != nil || len(report.Tests) != 3 {
		t.Fatalf("report = %s, err = %v", row.Report, err)
	}
	if !row.UpdatedAt.After(row.CreatedAt) {
		t.Errorf("updated_at %v should be after created_at %v", row.UpdatedAt, row.CreatedAt)
	}
}

func TestGetTestNotFound(t *testing.T) {
	base := startServer(t)
	id := startRun(t, base, "http://127.0.0.1:1")
	other := "0192f5a0-0000-7000-8000-000000000001"

	cases := []struct {
		name, id, user string
		want           int
	}{
		{"unknown id", uuid.NewString(), testUser, http.StatusNotFound},
		{"id is not a uuid", "abc", testUser, http.StatusNotFound},
		{"another user's run", id.String(), other, http.StatusNotFound},
		{"missing header", id.String(), "", http.StatusBadRequest},
		{"bad header", id.String(), "nope", http.StatusBadRequest},
		{"the owner", id.String(), testUser, http.StatusOK},
	}
	for _, tc := range cases {
		resp, body := getTestAs(t, base, tc.id, tc.user)
		if resp.StatusCode != tc.want {
			t.Errorf("%s: status = %d, want %d: %s", tc.name, resp.StatusCode, tc.want, body)
		}
	}
}

func TestEveryTestResult(t *testing.T) {
	base := startServer(t)
	notFound := httptest.NewServer(http.HandlerFunc(http.NotFound)) // answers 404 on every path
	defer notFound.Close()

	const (
		noConnection  = "TLS is not configured. A secure connection could not be made."
		notifMissing  = "Notification endpoint is not configured."
		notifNoAnswer = "Notification endpoint could not be reached."
		dpopOK        = "DPoP token successfully validated."
		dpopNoAnswer  = "DPoP token could not be validated. The URL could not be reached."
	)
	type result struct{ status, message string }
	// Each case lists the expected result of the three tests, in order. No
	// server listens on port 1.
	cases := []struct {
		name, url, instanceType string
		tls, notif, dpop        result
	}{
		{"http url, nothing listening", "http://127.0.0.1:1", "AIU",
			result{"FAIL", httpMessage}, result{"FAIL", notifNoAnswer}, result{"FAIL", dpopNoAnswer}},
		{"https url, nothing listening", "https://127.0.0.1:1", "AIP",
			result{"FAIL", noConnection}, result{"FAIL", notifNoAnswer}, result{"FAIL", dpopNoAnswer}},
		{"http url that answers 404 (AIU)", notFound.URL, "AIU",
			result{"FAIL", httpMessage}, result{"FAIL", notifMissing}, result{"PASS", dpopOK}},
		{"http url that answers 404 (AIP)", notFound.URL, "AIP",
			result{"FAIL", httpMessage}, result{"FAIL", notifMissing}, result{"PASS", dpopOK}},
	}
	for _, tc := range cases {
		body := fmt.Sprintf(`{"type":"instance","organization_id":%q,"url":%q,"instance_type":%q}`, testOrg, tc.url, tc.instanceType)
		resp, out := postTest(t, base, body)
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("%s: start status = %d: %s", tc.name, resp.StatusCode, out)
		}
		var started runResponse
		if err := json.Unmarshal(results(t, out), &started); err != nil {
			t.Fatal(err)
		}
		got := waitForRun(t, base, started.ID)
		if got.Status != "FAIL" || len(got.Report.Tests) != 3 { // the TLS test always fails here
			t.Fatalf("%s: status = %s, tests = %d, want FAIL and 3", tc.name, got.Status, len(got.Report.Tests))
		}
		want := []struct {
			name string
			result
		}{{"TLS configured", tc.tls}, {"Notification endpoint", tc.notif}, {"DPoP token validation", tc.dpop}}
		for i, w := range want {
			x := got.Report.Tests[i]
			if x.Name != w.name || x.Status != w.status || x.Message != w.message {
				t.Errorf("%s: test %d = %s %s %q, want %s %s %q", tc.name, i, x.Name, x.Status, x.Message, w.name, w.status, w.message)
			}
			if x.CreatedAt.IsZero() || x.UpdatedAt.Before(x.CreatedAt) {
				t.Errorf("%s: test %s has bad times: %v %v", tc.name, x.Name, x.CreatedAt, x.UpdatedAt)
			}
		}
	}
}

// hangingTLSURL returns an https URL whose server accepts the connection and
// then never answers, so the TLS test keeps waiting until its time limit.
func hangingTLSURL(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
		}
	}()
	return "https://" + l.Addr().String()
}

func TestTimedOutJobIsAborted(t *testing.T) {
	base := startServerWith(t, map[string]string{"RIVER_JOB_TIMEOUT": "3s"})

	got := waitForRun(t, base, startRun(t, base, hangingTLSURL(t)))
	if got.Status != "ABORTED" || len(got.Report.Tests) != 3 {
		t.Fatalf("status = %s, tests = %d, want ABORTED and 3", got.Status, len(got.Report.Tests))
	}
	// The TLS test was running and the other tests never started.
	for _, tc := range got.Report.Tests {
		if tc.Status != "ABORTED" || !strings.Contains(tc.Message, "The job timed out after 3s.") {
			t.Errorf("test %s = %s %q, want ABORTED saying the job timed out", tc.Name, tc.Status, tc.Message)
		}
	}
}

// A test that goes over TEST_TIMEOUT is ABORTED, and the next test still runs
// (and is ABORTED too here, because the server never answers any of them).
func TestTestOverTimeLimitIsAborted(t *testing.T) {
	base := startServerWith(t, map[string]string{"TEST_TIMEOUT": "2s"})

	got := waitForRun(t, base, startRun(t, base, hangingTLSURL(t)))
	if got.Status != "ABORTED" || len(got.Report.Tests) != 3 {
		t.Fatalf("status = %s, tests = %d, want ABORTED and 3", got.Status, len(got.Report.Tests))
	}
	// The server never answers, so each test waits for its own 2s limit.
	for _, tc := range got.Report.Tests {
		if tc.Status != "ABORTED" || !strings.Contains(tc.Message, "The test timed out after 2s.") {
			t.Errorf("test %s = %s %q, want ABORTED saying the test timed out", tc.Name, tc.Status, tc.Message)
		}
	}
}

// results returns the "results" part of a success envelope.
func results(t *testing.T, body []byte) []byte {
	t.Helper()
	var env struct {
		Type    string          `json:"type"`
		Results json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatal(err)
	}
	if env.Type != "urn:dhruva:cm:Success" {
		t.Fatalf("type = %q, want urn:dhruva:cm:Success: %s", env.Type, body)
	}
	return env.Results
}

// postLatest sends POST /admin/test/results/latest.
func postLatest(t *testing.T, base, body string) (*http.Response, []byte) {
	t.Helper()
	resp, err := http.Post(base+"/testserver/admin/test/results/latest", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	buf.ReadFrom(resp.Body)
	return resp, buf.Bytes()
}

func latestBody(instanceType, organizationID, url string) string {
	return fmt.Sprintf(`{"instance_type":%q,"organization_id":%q,"url":%q}`, instanceType, organizationID, url)
}

func TestLatestResultValidation(t *testing.T) {
	base := startServer(t)
	resp, body := postLatest(t, base, `{"instance_type":"XYZ","organization_id":"nope","url":"nope"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	var env struct {
		Context map[string]string `json:"context"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"instance_type", "organization_id", "url"} {
		if env.Context[field] == "" {
			t.Errorf("want a problem for %s, got %v", field, env.Context)
		}
	}

	resp, _ = postLatest(t, base, `not json`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad json: status = %d, want 400", resp.StatusCode)
	}
}

func TestLatestResultNotFound(t *testing.T) {
	base := startServer(t)
	// A URL no other test uses, so only this AIU run for testUser matches.
	url := "http://127.0.0.1:1/latest-not-found"
	id := startRun(t, base, url)

	cases := []struct{ name, body string }{
		{"other url", latestBody("AIU", testOrg, url+"-other")},
		{"other instance type", latestBody("AIP", testOrg, url)},
		{"other organization", latestBody("AIU", uuid.NewString(), url)},
	}
	for _, tc := range cases {
		resp, body := postLatest(t, base, tc.body)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404: %s", tc.name, resp.StatusCode, body)
		}
	}

	resp, body := postLatest(t, base, latestBody("AIU", testOrg, url))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("match: status = %d, want 200: %s", resp.StatusCode, body)
	}
	var got runResponse
	if err := json.Unmarshal(results(t, body), &got); err != nil || got.ID != id {
		t.Errorf("got %s, want id %s (err %v)", body, id, err)
	}
}

// With two runs for the same ASP, type and URL, the most recently updated one
// is returned.
func TestLatestResultPicksMostRecentlyUpdated(t *testing.T) {
	base := startServer(t)
	url := "http://127.0.0.1:1/latest-two-runs"
	first := startRun(t, base, url)
	waitForRun(t, base, first)
	second := startRun(t, base, url)
	waitForRun(t, base, second)

	resp, body := postLatest(t, base, latestBody("AIU", testOrg, url))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", resp.StatusCode, body)
	}
	var got runResponse
	if err := json.Unmarshal(results(t, body), &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != second || got.Status != "FAIL" || len(got.Report.Tests) != 3 {
		t.Errorf("got id %s status %s tests %d, want id %s FAIL 3", got.ID, got.Status, len(got.Report.Tests), second)
	}
}

// "Latest" means most recently updated, not most recently created. The older
// run gets a newer updated_at, so it must be the one returned.
func TestLatestResultUsesUpdatedAtNotCreatedAt(t *testing.T) {
	base := startServer(t)
	url := "http://127.0.0.1:1/latest-updated-at"
	older := startRun(t, base, url)
	waitForRun(t, base, older)
	newer := startRun(t, base, url)
	waitForRun(t, base, newer)

	pool, err := pgxpool.New(context.Background(), testdb.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(context.Background(),
		`UPDATE instance_test_runs SET updated_at = now() + interval '1 hour' WHERE id = $1`, older)
	if err != nil {
		t.Fatal(err)
	}

	resp, body := postLatest(t, base, latestBody("AIU", testOrg, url))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", resp.StatusCode, body)
	}
	var got runResponse
	if err := json.Unmarshal(results(t, body), &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != older {
		t.Errorf("got run %s, want the older run %s (it has the newest updated_at; newer run is %s)", got.ID, older, newer)
	}
}

// postMyLatest sends POST /test/results/latest with the given x-dhruva-user-id header.
func postMyLatest(t *testing.T, base, user, body string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/testserver/test/results/latest", strings.NewReader(body))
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

func TestMyLatestResultValidation(t *testing.T) {
	base := startServer(t)
	resp, body := postMyLatest(t, base, "nope", `{"instance_type":"XYZ","url":"nope"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	var env struct {
		Context map[string]string `json:"context"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"instance_type", "url", "x-dhruva-user-id"} {
		if env.Context[field] == "" {
			t.Errorf("want a problem for %s, got %v", field, env.Context)
		}
	}

	resp, _ = postMyLatest(t, base, "", `{"instance_type":"AIU","url":"http://example.test"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("missing header: status = %d, want 400", resp.StatusCode)
	}
	resp, _ = postMyLatest(t, base, testUser, `not json`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad json: status = %d, want 400", resp.StatusCode)
	}
}

// A user only sees their own runs: another user, type or URL gets a 404.
func TestMyLatestResultOnlyOwnRuns(t *testing.T) {
	base := startServer(t)
	url := "http://127.0.0.1:1/my-latest"
	id := startRun(t, base, url) // an AIU run for testUser
	other := "0192f5a0-0000-7000-8000-000000000001"

	cases := []struct {
		name, user, body string
		want             int
	}{
		{"another user", other, fmt.Sprintf(`{"instance_type":"AIU","url":%q}`, url), http.StatusNotFound},
		{"other type", testUser, fmt.Sprintf(`{"instance_type":"AIP","url":%q}`, url), http.StatusNotFound},
		{"other url", testUser, fmt.Sprintf(`{"instance_type":"AIU","url":%q}`, url+"-other"), http.StatusNotFound},
		{"the owner", testUser, fmt.Sprintf(`{"instance_type":"AIU","url":%q}`, url), http.StatusOK},
	}
	for _, tc := range cases {
		resp, body := postMyLatest(t, base, tc.user, tc.body)
		if resp.StatusCode != tc.want {
			t.Errorf("%s: status = %d, want %d: %s", tc.name, resp.StatusCode, tc.want, body)
			continue
		}
		if tc.want == http.StatusOK {
			var got runResponse
			if err := json.Unmarshal(results(t, body), &got); err != nil || got.ID != id {
				t.Errorf("%s: got %s, want id %s (err %v)", tc.name, body, id, err)
			}
		}
	}
}

// Every route must be in openapi.yaml: a route missing from the spec is
// answered with a plain "not found" before it reaches its handler.
func TestEveryRouteIsInTheSpec(t *testing.T) {
	base := startServer(t)
	missing := uuid.NewString()

	do := func(method, path, user, body string) (int, string) {
		req, err := http.NewRequest(method, base+path, strings.NewReader(body))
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
		return resp.StatusCode, buf.String()
	}

	cases := []struct {
		name, method, path, user, body string
		status                         int
		contains                       string
	}{
		{"healthz", "GET", "/testserver/healthz", "", "", 200, `"ok"`},
		{"start test", "POST", "/testserver/test", testUser, `{"type":"instance","organization_id":"0192f5a1-2b3c-7d4e-8f50-6a7b8c9d0e1f","url":"http://127.0.0.1:1","instance_type":"AIP"}`, 202, "QUEUED"},
		{"get test", "GET", "/testserver/test/" + missing, testUser, "", 404, "test run not found"},
		{"my latest", "POST", "/testserver/test/results/latest", testUser, `{"instance_type":"AIP","url":"http://127.0.0.1:1/none"}`, 404, "test run not found"},
		{"admin latest", "POST", "/testserver/admin/test/results/latest", "", fmt.Sprintf(`{"instance_type":"AIP","organization_id":%q,"url":"http://127.0.0.1:1/none"}`, missing), 404, "test run not found"},
		{"not in the spec", "GET", "/nope", "", "", 404, `"not found"`},
		{"old healthz path", "GET", "/healthz", "", "", 404, `"not found"`},
		{"old start test path", "POST", "/test", testUser, "{}", 404, `"not found"`},
		{"old admin path", "POST", "/admin/test/results/latest", "", "{}", 404, `"not found"`},
	}
	for _, tc := range cases {
		status, body := do(tc.method, tc.path, tc.user, tc.body)
		if status != tc.status || !strings.Contains(body, tc.contains) {
			t.Errorf("%s: status = %d, body = %s; want %d containing %s", tc.name, status, body, tc.status, tc.contains)
		}
	}
}

// The spec rejects a request with the wrong shape before the handler runs.
func TestSpecRejectsWrongShape(t *testing.T) {
	base := startServer(t)

	resp, body := postTest(t, base, `{"type":"instance","organization_id":"0192f5a1-2b3c-7d4e-8f50-6a7b8c9d0e1f","url":5,"instance_type":"AIP"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("url as a number: status = %d, want 400: %s", resp.StatusCode, body)
	}
	resp, body = postTestAs(t, base, "", `{"type":"instance","organization_id":"0192f5a1-2b3c-7d4e-8f50-6a7b8c9d0e1f","url":"http://example.test","instance_type":"AIP"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("missing header: status = %d, want 400: %s", resp.StatusCode, body)
	}
	resp, body = postLatest(t, base, `[]`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("body is an array: status = %d, want 400: %s", resp.StatusCode, body)
	}
}

// Every real response must match the response schemas in openapi.yaml, so
// the spec stays correct when a handler changes.
func TestResponsesMatchTheSpec(t *testing.T) {
	base := startServer(t)
	doc, err := openapi3.NewLoader().LoadFromFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc.Servers = nil
	router, err := gorillamux.NewRouter(doc)
	if err != nil {
		t.Fatal(err)
	}

	// call sends one request and checks the answer against the spec.
	call := func(name, method, path, user, body string, wantStatus int) []byte {
		t.Helper()
		req, err := http.NewRequest(method, base+path, strings.NewReader(body))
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
		got, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != wantStatus {
			t.Fatalf("%s: status = %d, want %d: %s", name, resp.StatusCode, wantStatus, got)
		}
		route, pathParams, err := router.FindRoute(req)
		if err != nil {
			t.Fatalf("%s: route not in spec: %v", name, err)
		}
		err = openapi3filter.ValidateResponse(context.Background(), &openapi3filter.ResponseValidationInput{
			RequestValidationInput: &openapi3filter.RequestValidationInput{
				Request:    req,
				PathParams: pathParams,
				Route:      route,
				Options:    &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc},
			},
			Status:  resp.StatusCode,
			Header:  resp.Header,
			Body:    io.NopCloser(bytes.NewReader(got)),
			Options: &openapi3filter.Options{IncludeResponseStatus: true},
		})
		if err != nil {
			t.Errorf("%s: response does not match the spec: %v: %s", name, err, got)
		}
		return got
	}

	url := "http://127.0.0.1:1/spec-check"
	call("healthz", "GET", "/testserver/healthz", "", "", 200)
	call("start test (bad body)", "POST", "/testserver/test", testUser, `{"type":"x","organization_id":"nope","url":"nope","instance_type":"XYZ"}`, 400)
	call("start test (wrong shape)", "POST", "/testserver/test", testUser, `{"type":"instance","organization_id":"0192f5a1-2b3c-7d4e-8f50-6a7b8c9d0e1f","url":5,"instance_type":"AIP"}`, 400)
	call("start test (no header)", "POST", "/testserver/test", "", `{"type":"instance","organization_id":"0192f5a1-2b3c-7d4e-8f50-6a7b8c9d0e1f","url":"http://127.0.0.1:1","instance_type":"AIP"}`, 400)
	call("admin latest (body is an array)", "POST", "/testserver/admin/test/results/latest", "", `[]`, 400)

	started := call("start test", "POST", "/testserver/test", testUser, fmt.Sprintf(`{"type":"instance","organization_id":"0192f5a1-2b3c-7d4e-8f50-6a7b8c9d0e1f","url":%q,"instance_type":"AIU"}`, url), 202)
	var out struct {
		Results runResponse `json:"results"`
	}
	if err := json.Unmarshal(started, &out); err != nil {
		t.Fatal(err)
	}
	id := out.Results.ID
	waitForRun(t, base, id)

	call("get test", "GET", "/testserver/test/"+id.String(), testUser, "", 200)
	call("get test (not found)", "GET", "/testserver/test/"+uuid.NewString(), testUser, "", 404)
	call("get test (bad header)", "GET", "/testserver/test/"+id.String(), "nope", "", 400)
	call("my latest", "POST", "/testserver/test/results/latest", testUser, fmt.Sprintf(`{"instance_type":"AIU","url":%q}`, url), 200)
	call("my latest (not found)", "POST", "/testserver/test/results/latest", testUser, fmt.Sprintf(`{"instance_type":"AIP","url":%q}`, url), 404)
	call("my latest (bad body)", "POST", "/testserver/test/results/latest", testUser, `{"instance_type":"XYZ","url":"nope"}`, 400)
	call("admin latest", "POST", "/testserver/admin/test/results/latest", "", fmt.Sprintf(`{"instance_type":"AIU","organization_id":%q,"url":%q}`, testOrg, url), 200)
	call("admin latest (not found)", "POST", "/testserver/admin/test/results/latest", "", fmt.Sprintf(`{"instance_type":"AIP","organization_id":%q,"url":%q}`, testOrg, url), 404)
	call("admin latest (bad body)", "POST", "/testserver/admin/test/results/latest", "", `{"instance_type":"XYZ","organization_id":"nope","url":"nope"}`, 400)
}

// The admin lookup is by organization: it returns the latest run of the
// organization whichever user started it, and ignores an asp_id in the body.
func TestAdminLatestResultSeesAnyUsersRunInTheOrganization(t *testing.T) {
	base := startServer(t)
	url := "http://127.0.0.1:1/admin-by-organization"
	otherUser := "0192f5a0-0000-7000-8000-000000000002"

	resp, body := postTestAs(t, base, otherUser, fmt.Sprintf(`{"type":"instance","organization_id":%q,"url":%q,"instance_type":"AIU"}`, testOrg, url))
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST status = %d: %s", resp.StatusCode, body)
	}
	var started struct {
		Results runResponse `json:"results"`
	}
	if err := json.Unmarshal(body, &started); err != nil {
		t.Fatal(err)
	}

	// The run belongs to otherUser, but the admin finds it by organization,
	// and an asp_id in the body changes nothing.
	for _, extra := range []string{"", fmt.Sprintf(`,"asp_id":%q`, testUser)} {
		resp, body = postLatest(t, base, fmt.Sprintf(`{"instance_type":"AIU","organization_id":%q,"url":%q%s}`, testOrg, url, extra))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", resp.StatusCode, body)
		}
		var got runResponse
		if err := json.Unmarshal(results(t, body), &got); err != nil || got.ID != started.Results.ID {
			t.Errorf("got %s, want id %s (err %v)", body, started.Results.ID, err)
		}
	}

	// The user lookup still matches only the caller's own runs.
	resp, _ = postMyLatest(t, base, testUser, fmt.Sprintf(`{"instance_type":"AIU","url":%q}`, url))
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("another user's run through the user API: status = %d, want 404", resp.StatusCode)
	}
}
