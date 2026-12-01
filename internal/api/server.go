// Package api is the HTTP layer: server wiring, routes, handlers, middleware.
package api

import (
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
)

// NewServer builds the fully wired handler. All dependencies come in as arguments.
func NewServer(logger *slog.Logger, pool *pgxpool.Pool, riverClient *river.Client[pgx.Tx]) http.Handler {
	mux := http.NewServeMux()
	addRoutes(mux, logger, pool, riverClient)

	var h http.Handler = mux
	h = recoverPanics(logger, h)
	h = logRequests(logger, h) // last applied = outermost
	return h
}
