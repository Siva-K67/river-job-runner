// Package testdb starts a real Postgres in Docker for a test package.
package testdb

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// schema is the Postgres schema the tests use, same as the real app. The
// connection string sets search_path to it, so the SQL needs no schema names.
const schema = "testserver"

// URL is the connection string of the database started by Run.
var URL string

// Run starts Postgres, applies the goose migrations, runs the tests, then stops Postgres. Call it from TestMain:
//
//	func TestMain(m *testing.M) { testdb.Run(m) }
func Run(m *testing.M) {
	ctx := context.Background()
	ctr, err := postgres.Run(ctx, "postgres:18-alpine",
		postgres.WithDatabase("river"),
		postgres.WithUsername("postgres"),
		postgres.WithPassword("river"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).WithStartupTimeout(60*time.Second)),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot start Postgres with Docker (is Docker running?): %v\n", err)
		os.Exit(1)
	}
	URL, err = ctr.ConnectionString(ctx, "sslmode=disable", "search_path="+schema)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot get database URL: %v\n", err)
		os.Exit(1)
	}
	if err := migrate(URL); err != nil {
		fmt.Fprintf(os.Stderr, "cannot apply migrations: %v\n", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = ctr.Terminate(ctx)
	os.Exit(code)
}

// migrate applies every file in db/migrations to the database at url.
func migrate(url string) error {
	_, file, _, _ := runtime.Caller(0)
	dir := filepath.Join(filepath.Dir(file), "..", "..", "db", "migrations")

	conn, err := sql.Open("pgx", url)
	if err != nil {
		return err
	}
	defer conn.Close()
	// goose creates its version table in the search_path schema before running
	// any migration, so the schema must exist first.
	if _, err := conn.Exec("CREATE SCHEMA IF NOT EXISTS " + schema); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}
	return goose.Up(conn, dir)
}
