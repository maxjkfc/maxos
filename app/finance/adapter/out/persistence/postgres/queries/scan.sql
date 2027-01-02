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

-- name: CountScansSince :one
SELECT count(*) FROM fin_scan WHERE requested_at >= $1;

-- name: GetPendingScanSince :one
SELECT id FROM fin_scan
WHERE status = 'pending' AND requested_at >= $1
ORDER BY requested_at DESC, id
LIMIT 1;

-- name: KeepScanPicture :exec
-- The picture is kept only when one of the transactions is a draft still.
WITH waiting AS (
    SELECT id FROM fin_transaction WHERE id = ANY(sqlc.arg(drafts)::uuid[]) AND status = 'draft'
), kept AS (
    INSERT INTO fin_scan_picture (scan_id, media_type, data)
    SELECT sqlc.arg(scan_id)::uuid, sqlc.arg(media_type)::text, sqlc.arg(data)::bytea
    WHERE EXISTS (SELECT 1 FROM waiting)
    RETURNING scan_id
)
INSERT INTO fin_scan_draft (transaction_id, scan_id)
SELECT waiting.id, kept.scan_id FROM waiting, kept;

-- name: GetScanPicture :one
-- One whose drafts are all dealt with is none, though it may not be deleted yet.
SELECT p.media_type, p.data FROM fin_scan_picture p
WHERE p.scan_id = $1 AND EXISTS (
    SELECT 1 FROM fin_scan_draft d JOIN fin_transaction t ON t.id = d.transaction_id
    WHERE d.scan_id = p.scan_id AND t.status = 'draft');

-- name: ListPicturedDrafts :many
SELECT d.transaction_id, d.scan_id FROM fin_scan_draft d
JOIN fin_transaction t ON t.id = d.transaction_id AND t.status = 'draft';

-- name: MoveScanDraft :exec
-- The picture that is kept for one draft is kept for another from now on.
UPDATE fin_scan_draft SET transaction_id = sqlc.arg(to_id)::uuid WHERE transaction_id = sqlc.arg(from_id)::uuid;

-- name: DropSettledPictures :exec
-- Of two transactions that settle the last two drafts of a picture at the same moment,
-- neither sees the other's: the picture is then no longer shown, and goes the next time.
DELETE FROM fin_scan_picture p
WHERE NOT EXISTS (
    SELECT 1 FROM fin_scan_draft d JOIN fin_transaction t ON t.id = d.transaction_id
    WHERE d.scan_id = p.scan_id AND t.status = 'draft');
