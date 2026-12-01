-- +goose Up
-- One row per instance test run. job_id points at the River job that runs it.
CREATE TABLE instance_test_runs (
    id            UUID PRIMARY KEY DEFAULT uuidv7(),
    user_id       UUID NOT NULL,
    url           TEXT NOT NULL,
    instance_type TEXT NOT NULL CHECK (instance_type IN ('AIU', 'AIP')),
    job_id        BIGINT NOT NULL UNIQUE,
    status        TEXT NOT NULL CHECK (status IN ('started', 'queued', 'running', 'success', 'failure', 'error')),
    report        JSONB,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE IF EXISTS instance_test_runs;
