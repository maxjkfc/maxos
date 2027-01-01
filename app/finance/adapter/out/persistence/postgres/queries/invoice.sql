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

-- name: ListLikelyTwice :many
-- The drafts that invoices were noted as, each with the expense that is most like it and
-- that it may be once more: of at most so many days before or after it, not void, charging
-- its very amount in its currency, or in another currency what is worth about as much, each
-- at the rate it was recorded at. Left out are an expense that an invoice is noted as, what
-- a rule noted with another, and those of a day, currency and amount that as many invoices
-- stand for already as there are of them, as CountInvoicesStandingFor counts those.
SELECT d.id AS draft_id, o.id, o.occurred_on, o.description, o.account, o.amount, o.currency
FROM fin_invoice i
JOIN fin_transaction d ON d.id = i.transaction_id AND d.status = 'draft' AND d.kind = 'expense'
JOIN LATERAL (
    SELECT p.instrument_id, -sum(p.quantity) AS amount,
           (SELECT sum(e.base_amount) / sum(e.quantity) FROM fin_posting e
            WHERE e.transaction_id = d.id AND e.book = 'expense' HAVING sum(e.quantity) <> 0) AS rate
    FROM fin_posting p
    WHERE p.transaction_id = d.id AND p.book IN ('account', 'instalment')
    GROUP BY p.instrument_id
) mine ON true
JOIN LATERAL (
    SELECT t.id, t.occurred_on, t.description, a.name AS account, (-p.quantity)::numeric AS amount, c.code AS currency
    FROM fin_transaction t
    JOIN fin_posting p ON p.transaction_id = t.id AND p.book IN ('account', 'instalment') AND p.quantity < 0
    JOIN fin_instrument c ON c.id = p.instrument_id
    JOIN fin_account a ON a.id = p.account_id
    LEFT JOIN LATERAL (
        SELECT sum(e.base_amount) / sum(e.quantity) AS rate FROM fin_posting e
        WHERE e.transaction_id = t.id AND e.book = 'expense' HAVING sum(e.quantity) <> 0
    ) its ON true
    WHERE t.kind = 'expense' AND t.status <> 'void' AND t.id <> d.id
      AND t.occurred_on BETWEEN d.occurred_on - sqlc.arg(days)::int AND d.occurred_on + sqlc.arg(days)::int
      AND CASE WHEN p.instrument_id = mine.instrument_id THEN -p.quantity = mine.amount
               ELSE abs(-p.quantity * its.rate - mine.amount * mine.rate) <= mine.amount * mine.rate * sqlc.arg(within)::numeric END
      AND NOT EXISTS (SELECT 1 FROM fin_invoice n WHERE n.transaction_id = t.id)
      AND NOT EXISTS (SELECT 1 FROM fin_follow_on f WHERE f.transaction_id = t.id)
      AND (
          SELECT count(*) FROM fin_invoice s
          WHERE s.day = t.occurred_on AND s.currency = c.code AND s.amount = -p.quantity
            AND (s.skipped = 'twice' OR (s.skipped = '' AND s.transaction_id IS NULL))
      ) < (
          SELECT count(*) FROM fin_transaction u
          JOIN fin_posting q ON q.transaction_id = u.id AND q.book IN ('account', 'instalment')
          WHERE u.kind = 'expense' AND u.status <> 'void' AND u.occurred_on = t.occurred_on
            AND q.instrument_id = p.instrument_id AND q.quantity = p.quantity
            AND NOT EXISTS (SELECT 1 FROM fin_invoice n WHERE n.transaction_id = u.id))
    ORDER BY p.instrument_id <> mine.instrument_id, abs(t.occurred_on - d.occurred_on),
             abs(-p.quantity * its.rate - mine.amount * mine.rate), t.id
    LIMIT 1
) o ON true
ORDER BY d.occurred_on DESC, d.id;

-- name: MoveInvoice :exec
-- The invoice that was noted as one transaction is noted as another from now on.
UPDATE fin_invoice SET transaction_id = sqlc.arg(to_id)::uuid WHERE transaction_id = sqlc.arg(from_id)::uuid;

-- name: ListAccountsThatPaid :many
-- The accounts that paid a seller, the likeliest first: that of most of the last expenses
-- at it up to a day, and of those of as many the one that paid last. An expense is at the
-- seller when an invoice of the same company, whatever its branch, is noted as it or was
-- not noted because it was there already; only when there is none such, when its merchant
-- is how the name of the seller begins, and then those of the longest such merchant. Only
-- confirmed ones count, which the owner looked at, in the currency of the invoice, and none
-- that a rule noted with another.
SELECT last.account
FROM (
    SELECT near.account, near.occurred_on
    FROM (
        SELECT at.*, max(at.close) OVER () AS closest
        FROM (
            SELECT t.id, t.occurred_on, a.name AS account,
                   CASE WHEN EXISTS (
                            SELECT 1 FROM fin_invoice i
                            WHERE i.seller <> '' AND split_part(i.seller, '公司', 1) = split_part(sqlc.arg(seller)::text, '公司', 1)
                              AND (i.transaction_id = t.id OR (i.skipped = 'twice' AND i.day = t.occurred_on
                                                               AND i.currency = c.code AND i.amount = -p.quantity
                                                               AND NOT EXISTS (SELECT 1 FROM fin_invoice o WHERE o.transaction_id = t.id)))
                        ) THEN 1000000
                        WHEN char_length(t.merchant) >= 2 AND starts_with(sqlc.arg(seller)::text, t.merchant) THEN char_length(t.merchant)
                   END AS close
            FROM fin_transaction t
            JOIN fin_posting p ON p.transaction_id = t.id AND p.book IN ('account', 'instalment') AND p.quantity < 0
            JOIN fin_instrument c ON c.id = p.instrument_id AND c.code = sqlc.arg(currency)
            JOIN fin_account a ON a.id = p.account_id AND a.archived_at IS NULL
            WHERE t.kind = 'expense' AND t.status = 'confirmed'
              AND t.occurred_on BETWEEN sqlc.arg(since)::date AND sqlc.arg(until)::date
              AND NOT EXISTS (SELECT 1 FROM fin_follow_on f WHERE f.transaction_id = t.id)
        ) at
    ) near
    WHERE near.close = near.closest
    ORDER BY near.occurred_on DESC, near.id DESC
    LIMIT sqlc.arg(most)
) last
GROUP BY last.account
ORDER BY count(*) DESC, max(last.occurred_on) DESC, last.account;
