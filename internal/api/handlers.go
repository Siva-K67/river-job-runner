package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/DHRUVA-DPI/dan-common/response"

	"cm-river-test/internal/db/sqlc"
	"cm-river-test/internal/instancetests"
	"cm-river-test/internal/livestatus"
)

func handleHealthz() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		response.WriteSuccess(w, http.StatusOK, response.TitleSuccess, map[string]string{"status": "ok"})
	}
}

// testRequest is the body of POST /test, plus the caller from the header.
type testRequest struct {
	Type           string `json:"type"`
	URL            string `json:"url"`
	InstanceType   string `json:"instance_type"`
	OrganizationID string `json:"organization_id"`
	AspID          string `json:"-"` // from the x-dhruva-user-id header
}

// Valid returns every problem at once, keyed by field name.
func (t testRequest) Valid() map[string]string {
	problems := map[string]string{}
	if t.Type != "instance" {
		problems["type"] = `must be "instance"`
	}
	u, err := url.Parse(t.URL)
	if t.URL == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		problems["url"] = "must be a full http or https URL"
	}
	if t.InstanceType != "AIU" && t.InstanceType != "AIP" {
		problems["instance_type"] = `must be "AIU" or "AIP"`
	}
	if _, err := uuid.Parse(t.OrganizationID); err != nil {
		problems["organization_id"] = "must be a valid UUID"
	}
	if _, err := uuid.Parse(t.AspID); err != nil {
		problems[userIDHeader] = "header must be a valid UUID"
	}
	return problems
}

const userIDHeader = "x-dhruva-user-id"

// testResponse is what POST /test returns.
type testResponse struct {
	ID             uuid.UUID `json:"id"`
	OrganizationID uuid.UUID `json:"organization_id"`
	URL            string    `json:"url"`
	InstanceType   string    `json:"instance_type"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	// Report is the live test results. Empty until the job starts running.
	Report json.RawMessage `json:"report,omitempty"`
}

func newTestResponse(row sqlc.InstanceTestRun) testResponse {
	return testResponse{
		ID:             row.ID,
		OrganizationID: row.OrganizationID,
		URL:            row.Url,
		InstanceType:   row.InstanceType,
		Status:         row.Status,
		CreatedAt:      row.CreatedAt.UTC(),
		UpdatedAt:      row.UpdatedAt.UTC(),
		Report:         row.Report,
	}
}

// handleTest queues one River job that runs all instance tests against the URL
// and saves a row for it in instance_test_runs.
func handleTest(logger *slog.Logger, pool *pgxpool.Pool, riverClient *river.Client[pgx.Tx]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req testRequest
		if err := readJSON(r, &req); err != nil {
			response.WriteProblem(w, response.BadRequest, "body must be valid JSON with type, url, instance_type and organization_id")
			return
		}
		req.AspID = r.Header.Get(userIDHeader)
		if problems := req.Valid(); len(problems) > 0 {
			response.WriteProblemContext(w, response.BadRequest, "the request is not valid", problems)
			return
		}
		aspID, _ := uuid.Parse(req.AspID) // already checked by Valid
		organizationID, _ := uuid.Parse(req.OrganizationID)

		row, err := createTest(r.Context(), pool, riverClient, aspID, organizationID, req)
		if err != nil {
			logger.Error("create test failed", "err", err, "url", req.URL, "asp_id", aspID, "organization_id", organizationID)
			response.WriteInternalError(w, nil)
			return
		}
		logger.Info("tests enqueued", "id", row.ID, "job_id", row.JobID, "url", req.URL, "asp_id", aspID, "organization_id", organizationID)
		response.WriteSuccess(w, http.StatusAccepted, response.TitleSuccess, newTestResponse(row))
	}
}

// createTest queues the River job and saves the instance_test_runs row in one
// transaction, so a job never exists without its row.
func createTest(ctx context.Context, pool *pgxpool.Pool, riverClient *river.Client[pgx.Tx], aspID, organizationID uuid.UUID, req testRequest) (sqlc.InstanceTestRun, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return sqlc.InstanceTestRun{}, fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after a successful commit

	res, err := riverClient.InsertTx(ctx, tx, instancetests.Args{URL: req.URL, InstanceType: req.InstanceType}, nil)
	if err != nil {
		return sqlc.InstanceTestRun{}, fmt.Errorf("queue job: %w", err)
	}
	row, err := sqlc.New(tx).CreateInstanceTestRun(ctx, sqlc.CreateInstanceTestRunParams{
		AspID:          aspID,
		OrganizationID: organizationID,
		Url:            req.URL,
		InstanceType:   req.InstanceType,
		JobID:          res.Job.ID,
		Status:         livestatus.StatusQueued,
	})
	if err != nil {
		return sqlc.InstanceTestRun{}, fmt.Errorf("save instance test: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return sqlc.InstanceTestRun{}, fmt.Errorf("commit: %w", err)
	}
	return row, nil
}

// handleTestStatus returns one run. It checks the run belongs to the caller,
// reads the latest job state and results from River, saves them on the row,
// and returns the updated row with its report.
func handleTestStatus(logger *slog.Logger, pool *pgxpool.Pool, riverClient *river.Client[pgx.Tx]) http.HandlerFunc {
	q := sqlc.New(pool)
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		aspID, err := uuid.Parse(r.Header.Get(userIDHeader))
		if err != nil {
			response.WriteProblemContext(w, response.BadRequest, "the request is not valid", map[string]string{userIDHeader: "header must be a valid UUID"})
			return
		}
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			writeNotFound(w)
			return
		}

		row, err := q.GetInstanceTestRun(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && row.AspID != aspID) {
			writeNotFound(w) // same answer for an unknown id and another user's run
			return
		}
		if err != nil {
			logger.Error("get test run failed", "err", err, "id", id)
			response.WriteInternalError(w, nil)
			return
		}
		row, err = refreshTestRun(ctx, q, riverClient, row)
		if err != nil {
			logger.Error("refresh test run failed", "err", err, "id", id, "job_id", row.JobID)
			response.WriteInternalError(w, nil)
			return
		}
		response.WriteSuccess(w, http.StatusOK, response.TitleSuccess, newTestResponse(row))
	}
}

// refreshTestRun reads the latest job state and results from River (this also
// picks up an aborted job), saves them on the row and returns the updated row.
func refreshTestRun(ctx context.Context, q *sqlc.Queries, riverClient *river.Client[pgx.Tx], row sqlc.InstanceTestRun) (sqlc.InstanceTestRun, error) {
	job, err := riverClient.JobGet(ctx, row.JobID)
	if err != nil {
		return row, fmt.Errorf("get river job: %w", err)
	}
	report, tests, err := readReport(job.Metadata)
	if err != nil {
		return row, fmt.Errorf("read report: %w", err)
	}
	updated, err := q.UpdateInstanceTestRun(ctx, sqlc.UpdateInstanceTestRunParams{
		ID:     row.ID,
		Status: livestatus.RunStatus(job.State, tests),
		Report: report,
	})
	if err != nil {
		return row, fmt.Errorf("update test run: %w", err)
	}
	return updated, nil
}

// checkTypeAndURL adds a problem for a wrong instance_type or url. The latest
// result requests all check these two fields.
func checkTypeAndURL(problems map[string]string, instanceType, rawURL string) {
	if instanceType != "AIU" && instanceType != "AIP" {
		problems["instance_type"] = `must be "AIU" or "AIP"`
	}
	u, err := url.Parse(rawURL)
	if rawURL == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		problems["url"] = "must be a full http or https URL"
	}
}

// adminLatestRequest is the body of POST /admin/test/results/latest.
type adminLatestRequest struct {
	InstanceType   string `json:"instance_type"`
	OrganizationID string `json:"organization_id"`
	URL            string `json:"url"`
}

// Valid returns every problem at once, keyed by field name.
func (l adminLatestRequest) Valid() map[string]string {
	problems := map[string]string{}
	checkTypeAndURL(problems, l.InstanceType, l.URL)
	if _, err := uuid.Parse(l.OrganizationID); err != nil {
		problems["organization_id"] = "must be a valid UUID"
	}
	return problems
}

// handleLatestTestResult returns the most recently updated run of one
// organization for an instance type and URL, whichever user started it. It only
// reads; it never starts a run.
func handleLatestTestResult(logger *slog.Logger, pool *pgxpool.Pool, riverClient *river.Client[pgx.Tx]) http.HandlerFunc {
	q := sqlc.New(pool)
	return func(w http.ResponseWriter, r *http.Request) {
		var req adminLatestRequest
		if err := readJSON(r, &req); err != nil {
			response.WriteProblem(w, response.BadRequest, "body must be valid JSON with instance_type, organization_id and url")
			return
		}
		if problems := req.Valid(); len(problems) > 0 {
			response.WriteProblemContext(w, response.BadRequest, "the request is not valid", problems)
			return
		}
		organizationID, _ := uuid.Parse(req.OrganizationID) // already checked by Valid

		row, err := q.GetLatestInstanceTestRunByOrganization(r.Context(), sqlc.GetLatestInstanceTestRunByOrganizationParams{
			OrganizationID: organizationID,
			InstanceType:   req.InstanceType,
			Url:            req.URL,
		})
		writeLatest(r.Context(), w, logger, q, riverClient, row, err)
	}
}

// myLatestRequest is the body of POST /test/results/latest, plus the caller
// from the header.
type myLatestRequest struct {
	InstanceType string `json:"instance_type"`
	URL          string `json:"url"`
	AspID        string `json:"-"` // from the x-dhruva-user-id header
}

// Valid returns every problem at once, keyed by field name.
func (m myLatestRequest) Valid() map[string]string {
	problems := map[string]string{}
	checkTypeAndURL(problems, m.InstanceType, m.URL)
	if _, err := uuid.Parse(m.AspID); err != nil {
		problems[userIDHeader] = "header must be a valid UUID"
	}
	return problems
}

// handleMyLatestTestResult returns the caller's most recently updated run for
// one instance type and URL. Runs of other users are never matched.
func handleMyLatestTestResult(logger *slog.Logger, pool *pgxpool.Pool, riverClient *river.Client[pgx.Tx]) http.HandlerFunc {
	q := sqlc.New(pool)
	return func(w http.ResponseWriter, r *http.Request) {
		var req myLatestRequest
		if err := readJSON(r, &req); err != nil {
			response.WriteProblem(w, response.BadRequest, "body must be valid JSON with instance_type and url")
			return
		}
		req.AspID = r.Header.Get(userIDHeader)
		if problems := req.Valid(); len(problems) > 0 {
			response.WriteProblemContext(w, response.BadRequest, "the request is not valid", problems)
			return
		}
		aspID, _ := uuid.Parse(req.AspID) // already checked by Valid

		row, err := q.GetLatestInstanceTestRun(r.Context(), sqlc.GetLatestInstanceTestRunParams{
			AspID:        aspID,
			InstanceType: req.InstanceType,
			Url:          req.URL,
		})
		writeLatest(r.Context(), w, logger, q, riverClient, row, err)
	}
}

// writeLatest answers a latest-run lookup. err is the result of the query: no
// row is a 404, any other error a 500. A found run is refreshed from River and
// written.
func writeLatest(ctx context.Context, w http.ResponseWriter, logger *slog.Logger, q *sqlc.Queries, riverClient *river.Client[pgx.Tx], row sqlc.InstanceTestRun, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		writeNotFound(w)
		return
	}
	if err != nil {
		logger.Error("get latest test run failed", "err", err)
		response.WriteInternalError(w, nil)
		return
	}
	row, err = refreshTestRun(ctx, q, riverClient, row)
	if err != nil {
		logger.Error("refresh test run failed", "err", err, "id", row.ID, "job_id", row.JobID)
		response.WriteInternalError(w, nil)
		return
	}
	response.WriteSuccess(w, http.StatusOK, response.TitleSuccess, newTestResponse(row))
}

func writeNotFound(w http.ResponseWriter) {
	response.WriteProblem(w, response.NotFound, "test run not found")
}
