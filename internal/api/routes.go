package api

import (
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

// addRoutes is the only place routes are registered.
func addRoutes(mux *http.ServeMux, logger *slog.Logger, riverClient *river.Client[pgx.Tx]) {
	mux.HandleFunc("GET /healthz", handleHealthz())
	mux.HandleFunc("POST /test", handleTest(logger, riverClient))
	mux.HandleFunc("GET /test/{id}", handleTestStatus(logger, riverClient))
}
