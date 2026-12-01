package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"cm-river-test/internal/db/sqlc"
	"cm-river-test/internal/instancetests"
)

func handleHealthz() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_ = writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

// testRequest is the body of POST /test, plus the caller from the header.
type testRequest struct {
	Type         string `json:"type"`
	URL          string `json:"url"`
	InstanceType string `json:"instance_type"`
	UserID       string `json:"-"` // from the x-dhruva-user-id header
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
	if _, err := uuid.Parse(t.UserID); err != nil {
		problems[userIDHeader] = "header must be a valid UUID"
	}
	return problems
}

const userIDHeader = "x-dhruva-user-id"

// testResponse is what POST /test returns.
type testResponse struct {
	ID           uuid.UUID `json:"id"`
	URL          string    `json:"url"`
	InstanceType string    `json:"instance_type"`
	Status       string    `json:"status"`
	JobID        int64     `json:"job_id"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// handleTest queues one River job that runs all instance tests against the URL
// and saves a row for it in instance_test_runs.
func handleTest(logger *slog.Logger, pool *pgxpool.Pool, riverClient *river.Client[pgx.Tx]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req testRequest
		if err := readJSON(r, &req); err != nil {
			_ = writeJSON(w, http.StatusBadRequest, map[string]string{"body": "must be valid JSON with type, url and instance_type"})
			return
		}
		req.UserID = r.Header.Get(userIDHeader)
		if problems := req.Valid(); len(problems) > 0 {
			_ = writeJSON(w, http.StatusBadRequest, problems)
			return
		}
		userID, _ := uuid.Parse(req.UserID) // already checked by Valid

		row, err := createTest(r.Context(), pool, riverClient, userID, req)
		if err != nil {
			logger.Error("create test failed", "err", err, "url", req.URL, "user_id", userID)
			http.Error(w, "could not start tests", http.StatusInternalServerError)
			return
		}
		logger.Info("tests enqueued", "id", row.ID, "job_id", row.JobID, "url", req.URL, "user_id", userID)
		_ = writeJSON(w, http.StatusAccepted, testResponse{
			ID:           row.ID,
			URL:          row.Url,
			InstanceType: row.InstanceType,
			Status:       row.Status,
			JobID:        row.JobID,
			CreatedAt:    row.CreatedAt,
			UpdatedAt:    row.UpdatedAt,
		})
	}
}

// createTest queues the River job and saves the instance_test_runs row in one
// transaction, so a job never exists without its row.
func createTest(ctx context.Context, pool *pgxpool.Pool, riverClient *river.Client[pgx.Tx], userID uuid.UUID, req testRequest) (sqlc.InstanceTestRun, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return sqlc.InstanceTestRun{}, fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after a successful commit

	res, err := riverClient.InsertTx(ctx, tx, instancetests.Args{URL: req.URL}, nil)
	if err != nil {
		return sqlc.InstanceTestRun{}, fmt.Errorf("queue job: %w", err)
	}
	row, err := sqlc.New(tx).CreateInstanceTestRun(ctx, sqlc.CreateInstanceTestRunParams{
		UserID:       userID,
		Url:          req.URL,
		InstanceType: req.InstanceType,
		JobID:        res.Job.ID,
		Status:       "queued",
	})
	if err != nil {
		return sqlc.InstanceTestRun{}, fmt.Errorf("save instance test: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return sqlc.InstanceTestRun{}, fmt.Errorf("commit: %w", err)
	}
	return row, nil
}

// handleTestStatus returns the state of one job and its live per-test status.
func handleTestStatus(logger *slog.Logger, riverClient *river.Client[pgx.Tx]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			_ = writeJSON(w, http.StatusBadRequest, map[string]string{"id": "must be a number"})
			return
		}
		job, err := riverClient.JobGet(r.Context(), id)
		if errors.Is(err, river.ErrNotFound) || (err == nil && job.Kind != (instancetests.Args{}).Kind()) {
			_ = writeJSON(w, http.StatusNotFound, map[string]string{"error": "test run not found"})
			return
		}
		if err != nil {
			logger.Error("get job failed", "err", err, "job_id", id)
			http.Error(w, "could not read test run", http.StatusInternalServerError)
			return
		}

		// River keeps the status JSON in the job's metadata under "output".
		var meta struct {
			Output struct {
				Tests json.RawMessage `json:"tests"`
			} `json:"output"`
		}
		if err := json.Unmarshal(job.Metadata, &meta); err != nil {
			logger.Error("read job metadata failed", "err", err, "job_id", id)
			http.Error(w, "could not read test run", http.StatusInternalServerError)
			return
		}
		tests := meta.Output.Tests
		if tests == nil {
			tests = json.RawMessage("[]") // job has not started yet
		}
		_ = writeJSON(w, http.StatusOK, map[string]any{
			"job_id": job.ID,
			"state":  job.State,
			"tests":  tests,
		})
	}
}
