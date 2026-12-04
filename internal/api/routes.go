package api

import (
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
)

// pathPrefix is put in front of every route, e.g. /testserver/test.
const pathPrefix = "/testserver"

// addRoutes is the only place routes are registered.
func addRoutes(mux *http.ServeMux, logger *slog.Logger, pool *pgxpool.Pool, riverClient *river.Client[pgx.Tx]) {
	mux.HandleFunc("GET "+pathPrefix+"/healthz", handleHealthz())
	mux.HandleFunc("POST "+pathPrefix+"/test", handleTest(logger, pool, riverClient))
	mux.HandleFunc("GET "+pathPrefix+"/test/{id}", handleTestStatus(logger, pool, riverClient))
	mux.HandleFunc("POST "+pathPrefix+"/test/results/latest", handleMyLatestTestResult(logger, pool, riverClient))
	mux.HandleFunc("POST "+pathPrefix+"/admin/test/results/latest", handleLatestTestResult(logger, pool, riverClient))
}
