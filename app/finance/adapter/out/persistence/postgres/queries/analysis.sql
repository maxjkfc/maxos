-- name: InsertAnalysis :exec
INSERT INTO fin_analysis (id, month, question, actor, requested_at)
VALUES ($1, $2, $3, $4, $5);

-- name: FinishAnalysis :execrows
UPDATE fin_analysis
SET status = 'done', answer = $2, model = $3, input_tokens = $4, output_tokens = $5, finished_at = $6, truncated = $7
WHERE id = $1 AND status = 'pending';

-- name: FailAnalysis :execrows
UPDATE fin_analysis
SET status = 'failed', failure = $2, finished_at = $3
WHERE id = $1 AND status = 'pending';

-- name: GetAnalysis :one
SELECT id, month, question, status, answer, truncated, failure, model, input_tokens, output_tokens, actor, requested_at, finished_at
FROM fin_analysis
WHERE id = $1;

-- name: ListAnalyses :many
SELECT id, month, question, status, answer, truncated, failure, model, input_tokens, output_tokens, actor, requested_at, finished_at
FROM fin_analysis
ORDER BY requested_at DESC, id
LIMIT $1;

-- name: LockAnalyses :exec
-- An advisory lock, let go at the end of the database transaction: one request at a time
-- looks at what was asked for and asks for one more.
SELECT pg_advisory_xact_lock(hashtextextended('fin_analysis', 0));

-- name: CountAnalysesSince :one
SELECT count(*) FROM fin_analysis WHERE requested_at >= $1;

-- name: GetPendingAnalysisSince :one
SELECT id FROM fin_analysis
WHERE status = 'pending' AND requested_at >= $1
ORDER BY requested_at DESC, id
LIMIT 1;
