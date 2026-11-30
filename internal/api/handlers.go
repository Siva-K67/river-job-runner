package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"cm-river-test/internal/instancetests"
)

func handleHealthz() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_ = writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

// testRequest is the body of POST /test.
type testRequest struct {
	Type string `json:"type"`
	URL  string `json:"url"`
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
	return problems
}

// handleTest starts one River job that runs all instance tests against the URL.
func handleTest(logger *slog.Logger, riverClient *river.Client[pgx.Tx]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req testRequest
		if err := readJSON(r, &req); err != nil {
			_ = writeJSON(w, http.StatusBadRequest, map[string]string{"body": "must be valid JSON with type and url"})
			return
		}
		if problems := req.Valid(); len(problems) > 0 {
			_ = writeJSON(w, http.StatusBadRequest, problems)
			return
		}
		res, err := riverClient.Insert(r.Context(), instancetests.Args{URL: req.URL}, nil)
		if err != nil {
			logger.Error("enqueue failed", "err", err, "url", req.URL)
			http.Error(w, "could not start tests", http.StatusInternalServerError)
			return
		}
		logger.Info("tests enqueued", "job_id", res.Job.ID, "url", req.URL)
		_ = writeJSON(w, http.StatusAccepted, map[string]int64{"job_id": res.Job.ID})
	}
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
