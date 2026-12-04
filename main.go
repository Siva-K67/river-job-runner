package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/DHRUVA-DPI/dan-common/response"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"cm-river-test/internal/api"
	"cm-river-test/internal/config"
	"cm-river-test/internal/db/sqlc"
	"cm-river-test/internal/instancetests"
	"cm-river-test/internal/openapi"
)

// riverSchema is the Postgres schema that holds River's own tables. It is
// created by the goose migration. The app's own tables use the schema from
// search_path in DATABASE_URL instead.
const riverSchema = "river"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args, os.Getenv, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "error: %s\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, _ []string, getenv func(string) string, _, stderr io.Writer) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(stderr, nil))
	response.SetComponent("cm")

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()
	driver := riverpgxv5.New(pool)

	// Create River's own tables in the river schema (safe to run every time).
	migrator, err := rivermigrate.New(driver, &rivermigrate.Config{Schema: riverSchema})
	if err != nil {
		return fmt.Errorf("create river migrator: %w", err)
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return fmt.Errorf("migrate river tables: %w", err)
	}

	workers := river.NewWorkers()
	river.AddWorker(workers, &instancetests.Worker{Logger: logger, Queries: sqlc.New(pool), JobTimeout: cfg.RiverJobTimeout, TestTimeout: cfg.TestTimeout})
	riverClient, err := river.NewClient(driver, &river.Config{
		Schema:  riverSchema,
		Queues:  map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: cfg.RiverMaxWorkers}},
		Workers: workers,

		// Negative = never auto-delete. Keeps full run history in Postgres.
		CompletedJobRetentionPeriod: -1,
		CancelledJobRetentionPeriod: -1,
		DiscardedJobRetentionPeriod: -1,
	})
	if err != nil {
		return fmt.Errorf("create river client: %w", err)
	}
	if err := riverClient.Start(ctx); err != nil {
		return fmt.Errorf("start river client: %w", err)
	}

	spec, err := openapi.Load(logger, cfg.OpenAPIPath, writeSpecError)
	if err != nil {
		return err
	}

	srv := &http.Server{Addr: cfg.Addr, Handler: api.NewServer(logger, pool, riverClient, spec)}
	serverErr := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", cfg.Addr)
		serverErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-serverErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
	case <-ctx.Done():
	}

	// Graceful shutdown: finish in-flight requests, then let running jobs end.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shut down http server: %w", err)
	}
	if err := riverClient.Stop(shutdownCtx); err != nil {
		return fmt.Errorf("stop river client: %w", err)
	}
	return nil
}

// writeSpecError writes the response for a request the OpenAPI check rejected.
func writeSpecError(w http.ResponseWriter, status int, message string) {
	if status == http.StatusNotFound {
		response.WriteProblem(w, response.NotFound, message)
		return
	}
	response.WriteProblem(w, response.BadRequest, message)
}
