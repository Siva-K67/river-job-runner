-- +goose Up
-- Two schemas: "river" holds River's own tables (the server creates them at
-- startup) and "testserver" holds this app's tables.
CREATE SCHEMA IF NOT EXISTS river;
CREATE SCHEMA testserver;

-- One row per instance test run. job_id points at the River job that runs it.
CREATE TABLE testserver.instance_test_runs (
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
DROP TABLE IF EXISTS testserver.instance_test_runs;
DROP SCHEMA IF EXISTS testserver;
-- The river schema is left in place: River's tables live in it.
