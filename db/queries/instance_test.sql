-- name: CreateInstanceTest :one
INSERT INTO instance_tests (user_id, url, instance_type, job_id, status)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, user_id, url, instance_type, job_id, status, report, created_at, updated_at;

-- name: GetInstanceTest :one
SELECT id, user_id, url, instance_type, job_id, status, report, created_at, updated_at
FROM instance_tests
WHERE id = $1;
