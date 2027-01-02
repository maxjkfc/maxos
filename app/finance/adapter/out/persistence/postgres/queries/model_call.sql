-- name: InsertModelCall :exec
INSERT INTO fin_model_call (id, purpose, subject_id, model, input_tokens, output_tokens, cost_usd, asked_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: ListModelCalls :many
SELECT id, purpose, subject_id, model, input_tokens, output_tokens, cost_usd, asked_at
FROM fin_model_call
ORDER BY asked_at DESC, id
LIMIT $1;

-- name: SumModelCalls :many
-- What the calls took by the spans that begin at the moments given, the earliest first, and
-- by what they were asked for. span is the place of its beginning, from 1; the last has no
-- end, and what was before the first is left out.
SELECT width_bucket(asked_at, sqlc.arg(begins)::timestamptz[])::int AS span, purpose, count(*) AS calls,
       COALESCE(sum(cost_usd), 0)::numeric AS cost, count(*) FILTER (WHERE cost_usd IS NULL) AS unpriced
FROM fin_model_call
WHERE asked_at >= sqlc.arg(since)::timestamptz
GROUP BY 1, 2
ORDER BY 1, 2;

-- name: SumModelCallsOf :one
SELECT count(*) AS calls, COALESCE(sum(cost_usd), 0)::numeric AS cost, count(*) FILTER (WHERE cost_usd IS NULL) AS unpriced
FROM fin_model_call WHERE subject_id = $1;
