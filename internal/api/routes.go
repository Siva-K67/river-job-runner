package api

import (
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
)

// addRoutes is the only place routes are registered.
func addRoutes(mux *http.ServeMux, logger *slog.Logger, pool *pgxpool.Pool, riverClient *river.Client[pgx.Tx]) {
	mux.HandleFunc("GET /healthz", handleHealthz())
	mux.HandleFunc("POST /test", handleTest(logger, pool, riverClient))
	mux.HandleFunc("GET /test/{id}", handleTestStatus(logger, pool, riverClient))
	mux.HandleFunc("POST /test/results/latest", handleMyLatestTestResult(logger, pool, riverClient))
	mux.HandleFunc("POST /admin/test/results/latest", handleLatestTestResult(logger, pool, riverClient))
}
