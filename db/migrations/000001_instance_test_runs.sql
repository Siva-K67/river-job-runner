-- +goose Up
-- This app's tables go in the schema named by search_path in DATABASE_URL, so
-- nothing here names a schema. That schema must already exist (goose creates its
-- version table in it before running this file). River's own tables live in a
-- separate "river" schema, which the server fills at startup.
CREATE SCHEMA IF NOT EXISTS river;

-- One row per instance test run. job_id points at the River job that runs it.
CREATE TABLE instance_test_runs (
    id              UUID PRIMARY KEY DEFAULT uuidv7(),
    asp_id          UUID NOT NULL,
    organization_id UUID NOT NULL,
    url             TEXT NOT NULL,
    instance_type   TEXT NOT NULL CHECK (instance_type IN ('AIU', 'AIP')),
    job_id          BIGINT NOT NULL UNIQUE,
    status          TEXT NOT NULL CHECK (status IN ('QUEUED', 'RUNNING', 'PASS', 'FAIL', 'ERROR', 'ABORTED')),
    report          JSONB,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE IF EXISTS instance_test_runs;
-- The river schema is left in place: River's tables live in it.
