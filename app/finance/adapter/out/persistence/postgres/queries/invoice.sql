-- name: LockInvoiceFetches :exec
-- An advisory lock, let go at the end of the database transaction: one request at a time
-- looks at the fetches and begins one more.
SELECT pg_advisory_xact_lock(hashtextextended('fin_invoice_fetch', 0));

-- name: InsertInvoiceFetch :exec
INSERT INTO fin_invoice_fetch (id, actor, scheduled, requested_at)
VALUES ($1, $2, $3, $4);

-- name: FinishInvoiceFetch :execrows
UPDATE fin_invoice_fetch
SET status = 'done', found = $2, unread = $3, model = $4, input_tokens = $5, output_tokens = $6, finished_at = $7
WHERE id = $1 AND status = 'pending';

-- name: FailInvoiceFetch :execrows
-- What it found and what the model took before it failed are kept with it.
UPDATE fin_invoice_fetch
SET status = 'failed', failure = $2, found = $3, unread = $4, model = $5, input_tokens = $6, output_tokens = $7, finished_at = $8
WHERE id = $1 AND status = 'pending';

-- name: GetLastInvoiceFetch :one
-- The ids are made in the order of time, which tells two of the same moment apart.
SELECT id, status, failure, found, unread, model, input_tokens, output_tokens, actor, scheduled, requested_at, finished_at
FROM fin_invoice_fetch
ORDER BY requested_at DESC, id DESC
LIMIT 1;

-- name: CountInvoiceFetchesSince :one
-- Those the clock asked for and those the owner asked for are counted apart.
SELECT count(*) FROM fin_invoice_fetch WHERE requested_at >= $1 AND scheduled = $2;

-- name: GetPendingInvoiceFetchSince :one
SELECT id FROM fin_invoice_fetch
WHERE status = 'pending' AND requested_at >= $1
ORDER BY requested_at DESC, id DESC
LIMIT 1;

-- name: PutInvoice :exec
-- An invoice that is waiting is stored anew, but for when it was first seen; one that was
-- dealt with stays as it is.
INSERT INTO fin_invoice (term, number, day, amount, currency, seller, description, category, transaction_id, skipped, attempts, fetch_id, first_seen_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
ON CONFLICT (term, number) DO UPDATE
SET day = EXCLUDED.day, amount = EXCLUDED.amount, currency = EXCLUDED.currency, seller = EXCLUDED.seller,
    description = EXCLUDED.description, category = EXCLUDED.category, transaction_id = EXCLUDED.transaction_id,
    skipped = EXCLUDED.skipped, attempts = EXCLUDED.attempts, fetch_id = EXCLUDED.fetch_id
WHERE fin_invoice.skipped = 'waiting';

-- name: ListInvoicesOfTerm :many
-- The invoices of a term that are stored, dealt with or waiting.
SELECT term, number, day, amount, currency, seller, description, category, transaction_id, skipped, attempts, fetch_id, first_seen_at
FROM fin_invoice WHERE term = $1;

-- name: ListInvoiceDraftsSince :many
-- The transactions that invoices were noted as, of a day at or after the one given:
-- the day of the invoice, or that of the transaction, which the owner may have changed.
SELECT i.transaction_id FROM fin_invoice i
JOIN fin_transaction t ON t.id = i.transaction_id
WHERE i.day >= $1 OR t.occurred_on >= $1;

-- name: CountInvoicesStandingFor :one
-- How many invoices of a day, a currency and an amount stand for an expense that is or may
-- be in the ledger and is not known as theirs: those not noted because an expense like
-- them was there already, and those noted whose draft is gone: discarded, or changed
-- into another transaction that the invoice could not be moved to.
SELECT count(*) FROM fin_invoice
WHERE day = $1 AND currency = $2 AND amount = $3
  AND (skipped = 'twice' OR (skipped = '' AND transaction_id IS NULL));

-- name: ListRecentInvoices :many
-- booked is whether an expense of the day of the invoice that is not void, and that no
-- invoice is noted as, charges an account its amount in its currency, at once or in
-- instalments: what a fetch takes for an expense like it. It is no count: two invoices
-- that are alike are both told of one such expense.
SELECT sqlc.embed(i), EXISTS (
    SELECT 1 FROM fin_transaction t
    JOIN fin_posting p ON p.transaction_id = t.id
    JOIN fin_instrument c ON c.id = p.instrument_id
    WHERE t.kind = 'expense' AND t.status <> 'void' AND t.occurred_on = i.day
      AND p.book IN ('account', 'instalment') AND c.code = i.currency AND p.quantity = -i.amount
      AND NOT EXISTS (SELECT 1 FROM fin_invoice o WHERE o.transaction_id = t.id)
) AS booked
FROM fin_invoice i
ORDER BY i.day DESC, i.term DESC, i.number DESC
LIMIT $1;

-- name: MoveInvoice :exec
-- The invoice that was noted as one transaction is noted as another from now on.
UPDATE fin_invoice SET transaction_id = sqlc.arg(to_id)::uuid WHERE transaction_id = sqlc.arg(from_id)::uuid;
