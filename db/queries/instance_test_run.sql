-- name: CreateInstanceTestRun :one
INSERT INTO testserver.instance_test_runs (asp_id, organization_id, url, instance_type, job_id, status)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, asp_id, organization_id, url, instance_type, job_id, status, report, created_at, updated_at;

-- name: GetInstanceTestRun :one
SELECT id, asp_id, organization_id, url, instance_type, job_id, status, report, created_at, updated_at
FROM testserver.instance_test_runs
WHERE id = $1;

-- name: UpdateInstanceTestRun :one
-- updated_at only moves when the status or the report actually changed.
UPDATE testserver.instance_test_runs
SET status = @status,
    report = @report::jsonb,
    updated_at = CASE
        WHEN status IS DISTINCT FROM @status OR report IS DISTINCT FROM @report::jsonb THEN now()
        ELSE updated_at
    END
WHERE id = @id
RETURNING id, asp_id, organization_id, url, instance_type, job_id, status, report, created_at, updated_at;

-- name: UpdateInstanceTestRunByJobID :exec
-- Used by the River worker while the job runs. updated_at only moves when the
-- status or the report actually changed.
UPDATE testserver.instance_test_runs
SET status = @status,
    report = @report::jsonb,
    updated_at = CASE
        WHEN status IS DISTINCT FROM @status OR report IS DISTINCT FROM @report::jsonb THEN now()
        ELSE updated_at
    END
WHERE job_id = @job_id;

-- name: GetLatestInstanceTestRun :one
-- The most recently updated run for one ASP, instance type and URL.
SELECT id, asp_id, organization_id, url, instance_type, job_id, status, report, created_at, updated_at
FROM testserver.instance_test_runs
WHERE asp_id = $1 AND instance_type = $2 AND url = $3
ORDER BY updated_at DESC
LIMIT 1;

-- name: GetLatestInstanceTestRunByOrganization :one
-- The most recently updated run of one organization for an instance type and
-- URL, whichever user started it.
SELECT id, asp_id, organization_id, url, instance_type, job_id, status, report, created_at, updated_at
FROM testserver.instance_test_runs
WHERE organization_id = $1 AND instance_type = $2 AND url = $3
ORDER BY updated_at DESC
LIMIT 1;
