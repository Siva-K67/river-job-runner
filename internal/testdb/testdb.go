// Package testdb starts a real Postgres in Docker for a test package.
package testdb

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// URL is the connection string of the database started by Run.
var URL string

// Run starts Postgres, runs the tests, then stops Postgres. Call it from TestMain:
//
//	func TestMain(m *testing.M) { testdb.Run(m) }
func Run(m *testing.M) {
	ctx := context.Background()
	ctr, err := postgres.Run(ctx, "postgres:16-alpine",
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
	URL, err = ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot get database URL: %v\n", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = ctr.Terminate(ctx)
	os.Exit(code)
}
