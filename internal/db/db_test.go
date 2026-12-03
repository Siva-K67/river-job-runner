package db_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"cm-river-test/internal/db/sqlc"
	"cm-river-test/internal/testdb"
)

func TestMain(m *testing.M) { testdb.Run(m) }

func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), testdb.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestCreateAndGetInstanceTestRun(t *testing.T) {
	ctx := context.Background()
	q := sqlc.New(newPool(t))

	user := uuid.New()
	org := uuid.New()
	created, err := q.CreateInstanceTestRun(ctx, sqlc.CreateInstanceTestRunParams{
		AspID: user, OrganizationID: org, Url: "http://example.test", InstanceType: "AIU", JobID: 101, Status: "QUEUED",
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == uuid.Nil || created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatalf("id and times must be filled in: %+v", created)
	}
	if created.ID.Version() != 7 {
		t.Errorf("id should be a UUIDv7, got version %d", created.ID.Version())
	}
	if created.Report != nil {
		t.Errorf("report should start empty, got %s", created.Report)
	}

	got, err := q.GetInstanceTestRun(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.AspID != user || got.OrganizationID != org || got.Url != "http://example.test" || got.InstanceType != "AIU" || got.JobID != 101 || got.Status != "QUEUED" {
		t.Errorf("got %+v", got)
	}
}

func TestInstanceTestRunsRejectsBadValues(t *testing.T) {
	ctx := context.Background()
	q := sqlc.New(newPool(t))

	base := sqlc.CreateInstanceTestRunParams{AspID: uuid.New(), OrganizationID: uuid.New(), Url: "http://example.test", InstanceType: "AIP", JobID: 201, Status: "RUNNING"}

	badType := base
	badType.InstanceType = "XYZ"
	badType.JobID = 202
	if _, err := q.CreateInstanceTestRun(ctx, badType); err == nil {
		t.Error("instance_type XYZ should be rejected")
	}

	badStatus := base
	badStatus.Status = "done"
	badStatus.JobID = 203
	if _, err := q.CreateInstanceTestRun(ctx, badStatus); err == nil {
		t.Error("status done should be rejected")
	}

	if _, err := q.CreateInstanceTestRun(ctx, base); err != nil {
		t.Fatal(err)
	}
	if _, err := q.CreateInstanceTestRun(ctx, base); err == nil {
		t.Error("the same job_id twice should be rejected")
	}
}
