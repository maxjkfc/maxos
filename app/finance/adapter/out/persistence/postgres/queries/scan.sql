-- name: LockScans :exec
-- An advisory lock, let go at the end of the database transaction: one request at a time
-- looks at the pictures that were given and takes one more.
SELECT pg_advisory_xact_lock(hashtextextended('fin_scan', 0));

-- name: InsertScan :exec
INSERT INTO fin_scan (id, actor, requested_at)
VALUES ($1, $2, $3);

-- name: FinishScan :execrows
UPDATE fin_scan
SET status = 'done', entries = $2, remark = $3, model = $4, input_tokens = $5, output_tokens = $6, finished_at = $7
WHERE id = $1 AND status = 'pending';

-- name: FailScan :execrows
-- What was noted before it failed is kept with it.
UPDATE fin_scan
SET status = 'failed', failure = $2, entries = $3, finished_at = $4
WHERE id = $1 AND status = 'pending';

-- name: GetScan :one
SELECT id, status, entries, remark, failure, model, input_tokens, output_tokens, actor, requested_at, finished_at
FROM fin_scan
WHERE id = $1;

-- name: ListScans :many
SELECT id, status, entries, remark, failure, model, input_tokens, output_tokens, actor, requested_at, finished_at
FROM fin_scan
ORDER BY requested_at DESC, id
LIMIT $1;

-- name: CountScansSince :one
SELECT count(*) FROM fin_scan WHERE requested_at >= $1;

-- name: GetPendingScanSince :one
SELECT id FROM fin_scan
WHERE status = 'pending' AND requested_at >= $1
ORDER BY requested_at DESC, id
LIMIT 1;
