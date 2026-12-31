-- name: InsertTransaction :one
-- Returns no row (pgx.ErrNoRows) when the idempotency key is already stored: the
-- statement waits for a concurrent transaction that holds the key to finish, and
-- when that one commits it does nothing. A transaction is inserted as a draft,
-- which has no confirmed time; the table's CHECK constraints refuse any other
-- status. The postings follow in the same database transaction: the deferred
-- balance trigger checks them at its commit. plan_id and plan_seq are both NULL
-- for a transaction that is in no instalment plan. The origin of a plan is
-- inserted before its periods, which refer to it. posted_on is NULL unless the
-- transaction was recorded with a posting date, which the table's CHECKs keep from
-- being before occurred_on and from being on a transaction of an instalment plan.
INSERT INTO fin_transaction (
    id, kind, status, occurred_on, occurred_at, description, merchant,
    project_id, area_id, idempotency_key, plan_id, plan_seq, posted_on, inbox_item_id, dividend_of
)
VALUES (
    @id, @kind, @status, @occurred_on, @occurred_at, @description, @merchant,
    @project_id, @area_id, @idempotency_key, @plan_id, @plan_seq, @posted_on, @inbox_item_id, @dividend_of
)
ON CONFLICT (idempotency_key) DO NOTHING
RETURNING *;

-- name: InsertPosting :exec
INSERT INTO fin_posting (id, transaction_id, seq, book, account_id, category_id, party_id, instrument_id, quantity, base_amount, discount, memo)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12);

-- name: InsertTransactionTag :exec
INSERT INTO fin_transaction_tag (transaction_id, tag_id) VALUES ($1, $2);

-- name: GetTransaction :one
SELECT * FROM fin_transaction WHERE id = $1;

-- name: GetTransactionForUpdate :one
-- Locks the row until the database transaction ends: whoever changes or deletes
-- the transaction meanwhile waits, and then sees what this one left.
SELECT * FROM fin_transaction WHERE id = $1 FOR UPDATE;

-- name: GetTransactionByIdempotencyKey :one
SELECT * FROM fin_transaction WHERE idempotency_key = $1;

-- name: GetTransactionsByIDs :many
-- In no particular order.
SELECT * FROM fin_transaction WHERE id = ANY(@ids::uuid[]);

-- name: ListPlanTransactions :many
-- The transactions of an instalment plan: its origin, which has plan_seq 0, and
-- then its periods in the order they fall due.
SELECT * FROM fin_transaction WHERE plan_id = $1 ORDER BY plan_seq;

-- name: ListPostings :many
SELECT * FROM fin_posting
WHERE transaction_id = ANY(@transaction_ids::uuid[])
ORDER BY transaction_id, seq;

-- name: ListTransactionTags :many
SELECT * FROM fin_transaction_tag
WHERE transaction_id = ANY(@transaction_ids::uuid[])
ORDER BY transaction_id, tag_id;

-- name: SetTransactionStatus :one
-- Moves the transaction to the status and stamps the time it got there. The
-- table's CHECK constraints refuse a status that skips a step.
UPDATE fin_transaction
SET status = @status::text,
    confirmed_at = CASE WHEN @status::text = 'confirmed' THEN now() ELSE confirmed_at END,
    voided_at = CASE WHEN @status::text = 'void' THEN now() ELSE voided_at END
WHERE id = @id
RETURNING *;

-- name: DeleteTransaction :one
-- Its postings and tags go with it. The inbox item it was recorded from, when it has
-- one, is remembered as discarded. Returns how many were deleted, none or one.
WITH gone AS (
    DELETE FROM fin_transaction WHERE id = $1 RETURNING inbox_item_id
), remembered AS (
    INSERT INTO fin_discarded_inbox_item (inbox_item_id)
    SELECT inbox_item_id FROM gone WHERE inbox_item_id IS NOT NULL
    ON CONFLICT DO NOTHING
)
SELECT count(*) FROM gone;

-- name: LockInboxItem :exec
-- An advisory lock, let go at the end of the database transaction.
SELECT pg_advisory_xact_lock(hashtextextended('fin_inbox_item:' || @inbox_item_id::uuid, 0));

-- name: GetAccountUse :one
-- What stands in the way of changing an account: whether any transaction that moves it
-- was not recorded from an inbox item (an import made it, which knows the account by
-- its name), and whether any that moves it is still a draft. Voided ones count for the
-- first too: the export that they came from still names the account.
SELECT
    EXISTS (SELECT 1 FROM fin_posting p JOIN fin_transaction t ON t.id = p.transaction_id
            WHERE p.account_id = $1 AND t.inbox_item_id IS NULL) AS unnoted,
    EXISTS (SELECT 1 FROM fin_posting p JOIN fin_transaction t ON t.id = p.transaction_id
            WHERE p.account_id = $1 AND t.status = 'draft') AS drafted;

-- name: IsInboxItemDiscarded :one
SELECT EXISTS (SELECT 1 FROM fin_discarded_inbox_item WHERE inbox_item_id = $1);

-- name: ListBalances :many
-- What each account holds of each instrument on a day: the quantities of its
-- postings added up, counting only the confirmed transactions that happened on or
-- before the day (the day itself is in). Nothing is stored. quantity is what the
-- account holds, from its account postings. unbilled_instalment is the principal
-- of instalment plans that is not yet due, from its instalment postings: zero or
-- less, as what the account owes. There is a row for each account and instrument
-- with a posting of either book, so an account that only has unbilled instalment
-- is listed. With an account_id it is the balances of that account only, and with
-- an instrument_id of that instrument only.
SELECT a.id AS account_id, i.id AS instrument_id,
       COALESCE(sum(p.quantity) FILTER (WHERE p.book = 'account'), 0)::numeric AS quantity,
       COALESCE(sum(p.quantity) FILTER (WHERE p.book = 'instalment'), 0)::numeric AS unbilled_instalment
FROM fin_posting p
JOIN fin_transaction t ON t.id = p.transaction_id
JOIN fin_account a ON a.id = p.account_id
JOIN fin_instrument i ON i.id = p.instrument_id
WHERE t.status = 'confirmed' AND p.book IN ('account', 'instalment')
  AND t.occurred_on <= @day
  AND (sqlc.narg('account_id')::uuid IS NULL OR p.account_id = sqlc.narg('account_id'))
  AND (sqlc.narg('instrument_id')::uuid IS NULL OR p.instrument_id = sqlc.narg('instrument_id'))
GROUP BY a.id, a.name, i.id, i.code
ORDER BY a.name, a.id, i.code, i.id;

-- name: ListPreviewBalances :many
-- What each account would hold of each instrument on a day if every draft were
-- confirmed: ListBalances, with the drafts added in beside what is confirmed, in
-- each of its two figures. confirmed and unbilled_confirmed are its quantity and
-- its unbilled_instalment, the confirmed postings of the account book and of the
-- instalment book added up. drafts and unbilled_drafts are what confirming the
-- drafts that happened on or before the day (the day itself is in) would add to
-- them: the postings of the same two books of the transactions in the status
-- draft, added up. The periods of a draft plan are drafts of their own in the
-- table, so one that has fallen due is in and one that has not is not, as it is
-- dated, and the origin of a plan owes its principal from its day, as it does
-- once it is confirmed (ListBalances); a draft dated after the day and a void
-- transaction are not in. Once every draft is confirmed, ListBalances says of an
-- account and instrument what the two figures here add up to. The postings of the
-- account book are the ones that SummarizeDrafts makes the amounts of an account
-- of, in all the months, and the tests hold the two to each other. There is a row
-- for each account and instrument with a posting of either book of a confirmed
-- transaction or of a draft, however they add up. It is one statement, so what is
-- confirmed and the drafts are of one snapshot.
SELECT a.id AS account_id, i.id AS instrument_id,
       COALESCE(sum(p.quantity) FILTER (WHERE t.status = 'confirmed' AND p.book = 'account'), 0)::numeric AS confirmed,
       COALESCE(sum(p.quantity) FILTER (WHERE t.status = 'draft' AND p.book = 'account'), 0)::numeric AS drafts,
       COALESCE(sum(p.quantity) FILTER (WHERE t.status = 'confirmed' AND p.book = 'instalment'), 0)::numeric AS unbilled_confirmed,
       COALESCE(sum(p.quantity) FILTER (WHERE t.status = 'draft' AND p.book = 'instalment'), 0)::numeric AS unbilled_drafts
FROM fin_posting p
JOIN fin_transaction t ON t.id = p.transaction_id
JOIN fin_account a ON a.id = p.account_id
JOIN fin_instrument i ON i.id = p.instrument_id
WHERE t.status IN ('confirmed', 'draft') AND p.book IN ('account', 'instalment')
  AND t.occurred_on <= @day
GROUP BY a.id, a.name, i.id, i.code
ORDER BY a.name, a.id, i.code, i.id;

-- name: CountDrafts :one
-- How many drafts wait, as SummarizeDrafts counts them: every transaction in the
-- status draft, whatever day it happened on and whatever it moves, a plan once, by
-- its origin. The periods of a plan are drafts of their own in the table, and are
-- not counted: the origin stands for the plan, which is confirmed, discarded and
-- voided as one.
SELECT count(*)
FROM fin_transaction t
WHERE t.status = 'draft' AND (t.plan_seq IS NULL OR t.plan_seq = 0);

-- name: CountPendingDrafts :one
-- How many drafts happened on or before the day and have a posting to the account
-- in the instrument. A draft counts once, however many such postings it has.
SELECT count(DISTINCT t.id)
FROM fin_posting p
JOIN fin_transaction t ON t.id = p.transaction_id
WHERE t.status = 'draft' AND p.book = 'account'
  AND p.account_id = @account_id AND p.instrument_id = @instrument_id
  AND t.occurred_on <= @day;

-- name: ListDealings :many
-- What each party owes me of each instrument on a day: the quantities of the
-- dealing postings made to it, added up, counting only the confirmed
-- transactions that happened on or before the day (the day itself is in).
-- Nothing is stored. With a party_id it is that party's only. party_id is a plain
-- uuid column, so no row of another table says which parties exist: the use case
-- orders them by name, and this by id and then instrument code.
SELECT p.party_id::uuid AS party_id, i.id AS instrument_id, sum(p.quantity)::numeric AS quantity
FROM fin_posting p
JOIN fin_transaction t ON t.id = p.transaction_id
JOIN fin_instrument i ON i.id = p.instrument_id
WHERE t.status = 'confirmed' AND p.book = 'dealing'
  AND t.occurred_on <= @day
  AND (sqlc.narg('party_id')::uuid IS NULL OR p.party_id = sqlc.narg('party_id'))
GROUP BY p.party_id, i.id, i.code
ORDER BY p.party_id, i.code, i.id;

-- name: ListInstalmentPlans :many
-- Where each confirmed instalment plan stands on a day. The origin of a plan has
-- an instalment posting of the whole principal, which is negative, and each of its
-- periods one of the principal it charges, which is positive. principal is the
-- former without its sign. charged is the principals of the periods that fall due
-- on or before the day (the day itself is in), and next_due_on is the first day
-- after it that a period falls due, NULL when none does. A plan is there from the
-- day of its origin, as its instalment posting is in ListBalances: one whose
-- origin is dated after the day is not listed. A plan is listed whatever it has
-- left to charge: telling the finished ones is for the use case. With an
-- account_id it is the plans that charge that account only. The newest plan is
-- first: by the day of its origin, then the latest made.
SELECT o.id AS plan_id,
       op.account_id::uuid AS account_id,
       op.instrument_id,
       (-op.quantity)::numeric AS principal,
       COALESCE(sum(pp.quantity) FILTER (WHERE pt.occurred_on <= @day), 0)::numeric AS charged,
       min(pt.occurred_on) FILTER (WHERE pt.occurred_on > @day) AS next_due_on
FROM fin_transaction o
JOIN fin_posting op ON op.transaction_id = o.id AND op.book = 'instalment'
LEFT JOIN fin_transaction pt ON pt.plan_id = o.id AND pt.plan_seq > 0 AND pt.status = 'confirmed'
LEFT JOIN fin_posting pp ON pp.transaction_id = pt.id AND pp.book = 'instalment'
WHERE o.status = 'confirmed' AND o.plan_seq = 0 AND o.occurred_on <= @day
  AND (sqlc.narg('account_id')::uuid IS NULL OR op.account_id = sqlc.narg('account_id'))
GROUP BY o.id, o.occurred_on, op.account_id, op.instrument_id, op.quantity
ORDER BY o.occurred_on DESC, o.id DESC;

-- name: SetTransactionPostedOn :one
-- Sets the posting date of the transaction, or clears it with NULL. The table's
-- CHECKs refuse a date before the day the transaction happened, and any date on a
-- transaction of an instalment plan. Whether the transaction may have one is the
-- model's to say: the use case locks the row and asks the model first.
UPDATE fin_transaction SET posted_on = @posted_on WHERE id = @id RETURNING *;

-- name: ListStatementFigures :many
-- What each instrument did on each of several statements of one account. A
-- statement is a range of days, both ends included, given as the day it starts and
-- the day it closes: the two arrays are the statements, in the same order, and idx
-- is the position of one in them, from 1. Which days a statement has follows the
-- closing day of the account, which is the model's to work out.
--
-- A posting counts when it is an account posting to the account, of a confirmed
-- transaction, and on the statement date of that transaction: the day it was posted
-- when it has a posting date, otherwise the day it happened. Only the postings with
-- a statement date on or before the day the statement closes or today, whichever is
-- earlier, count: what is dated after today counts from its day, as it does in
-- ListBalances. previous is what the postings before the statement add up to,
-- charges the negative postings of the statement as a positive number, and credits
-- its positive postings. Closing, which is previous - charges + credits, is the
-- model's to work out. It is all one statement of SQL, so that previous and what
-- the statements did are of one snapshot.
--
-- An instrument is listed for a statement when something was posted to it on the
-- statement or the statement starts with a previous that is not zero; one that did
-- nothing and carries nothing has nothing to say. By statement, then instrument
-- code.
WITH statements AS (
    SELECT f.idx, f.from_day, LEAST(c.closing_day, @today::date) AS counted_to
    FROM unnest(@from_days::date[]) WITH ORDINALITY AS f(from_day, idx)
    JOIN unnest(@closing_days::date[]) WITH ORDINALITY AS c(closing_day, idx) ON c.idx = f.idx
), postings AS (
    SELECT p.instrument_id, p.quantity, COALESCE(t.posted_on, t.occurred_on) AS statement_on
    FROM fin_posting p
    JOIN fin_transaction t ON t.id = p.transaction_id
    WHERE t.status = 'confirmed' AND p.book = 'account' AND p.account_id = @account_id
)
SELECT s.idx::int AS idx, p.instrument_id,
       COALESCE(sum(p.quantity) FILTER (WHERE p.statement_on < s.from_day), 0)::numeric AS previous,
       COALESCE(-sum(p.quantity) FILTER (WHERE p.statement_on >= s.from_day AND p.quantity < 0), 0)::numeric AS charges,
       COALESCE(sum(p.quantity) FILTER (WHERE p.statement_on >= s.from_day AND p.quantity > 0), 0)::numeric AS credits
FROM statements s
JOIN postings p ON p.statement_on <= s.counted_to
JOIN fin_instrument i ON i.id = p.instrument_id
GROUP BY s.idx, p.instrument_id, i.code
HAVING count(*) FILTER (WHERE p.statement_on >= s.from_day) > 0
    OR COALESCE(sum(p.quantity) FILTER (WHERE p.statement_on < s.from_day), 0) <> 0
ORDER BY s.idx, i.code, p.instrument_id;

-- name: ListStatementTransactionIDs :many
-- The transactions on a statement of one account: the confirmed ones with an
-- account posting to the account whose statement date, the day it was posted when
-- it has a posting date and otherwise the day it happened, is from from_day to
-- to_day, both ends included. The caller gives as to_day the day the statement
-- closes, or today when that is earlier, as ListStatementFigures counts. Oldest
-- statement date first, the way the lines of a bank's statement run, then the day it
-- happened, oldest first, and for the same day the one made first (the ids are
-- UUIDv7). That is the opposite of ListTransactions, which lists the newest first.
SELECT t.id
FROM fin_transaction t
WHERE t.status = 'confirmed'
  AND COALESCE(t.posted_on, t.occurred_on) BETWEEN @from_day::date AND @to_day::date
  AND EXISTS (
      SELECT 1 FROM fin_posting p
      WHERE p.transaction_id = t.id AND p.book = 'account' AND p.account_id = @account_id)
ORDER BY COALESCE(t.posted_on, t.occurred_on), t.occurred_on, t.id;

-- name: CountStatementDrafts :one
-- How many drafts with an account posting to the account have a statement date from
-- from_day to closing_day, both ends included: the drafts that would be on the
-- statement once confirmed, which the figures of the statement do not count. A draft
-- counts once, however many postings it has to the account. It does not stop at
-- today: a draft that is dated after it would be on the statement from its day.
SELECT count(*)
FROM fin_transaction t
WHERE t.status = 'draft'
  AND COALESCE(t.posted_on, t.occurred_on) BETWEEN @from_day::date AND @closing_day::date
  AND EXISTS (
      SELECT 1 FROM fin_posting p
      WHERE p.transaction_id = t.id AND p.book = 'account' AND p.account_id = @account_id);

-- name: ListDraftPostings :many
-- What the summary of the drafts is worked out from, which is the model's to do
-- (SummarizeDrafts): every transaction whose status is draft, whatever day it
-- happened on, with the postings that have an account (account_id is not NULL: those
-- of the account book and of the instalment book), one row for each, and one row with
-- no posting for a draft that has none, such as an expense that a party paid. The
-- periods of an instalment plan are drafts of their own in the table and are here
-- with the origin of their plan, as plan_id and plan_seq say: which of them is a draft
-- that counts, in which month, and which postings change a balance today is not
-- decided here. account_name and instrument_code are what the model puts the accounts
-- and the instruments in order by. By transaction, and in it by the position of its
-- postings. It is one statement, so every row is of one snapshot.
SELECT t.id AS transaction_id, t.kind, t.occurred_on, t.plan_id, t.plan_seq,
       p.account_id, a.name AS account_name, p.book,
       p.instrument_id, i.code AS instrument_code, p.quantity
FROM fin_transaction t
LEFT JOIN fin_posting p ON p.transaction_id = t.id AND p.account_id IS NOT NULL
LEFT JOIN fin_account a ON a.id = p.account_id
LEFT JOIN fin_instrument i ON i.id = p.instrument_id
WHERE t.status = 'draft'
ORDER BY t.id, p.seq;

-- name: ListRewards :many
-- What each account was given in rewards in each year: the base amounts of the reward
-- postings of the confirmed transactions that happened on or before the day, with their
-- sign turned, since what comes in is negative in the book it comes from. A reward has
-- one posting of the book account that adds, which is the account it was given to; the
-- others are of its fees, which take away.
SELECT extract(year FROM t.occurred_on)::int AS year, a.account_id::uuid AS account_id, sum(-r.base_amount)::numeric AS amount
FROM fin_posting r
JOIN fin_transaction t ON t.id = r.transaction_id
JOIN fin_posting a ON a.transaction_id = t.id AND a.book = 'account' AND a.quantity > 0
WHERE t.status = 'confirmed' AND r.book = 'reward' AND t.occurred_on <= @day
GROUP BY 1, a.account_id;

-- name: ListFlows :many
-- What the confirmed transactions up to and including the day added to each book, for each
-- day, kind of transaction and instrument. base_amount is zero for the books that have none.
SELECT t.occurred_on, t.kind, p.book, p.instrument_id,
       sum(p.quantity)::numeric AS quantity, COALESCE(sum(p.base_amount), 0)::numeric AS base_amount
FROM fin_posting p
JOIN fin_transaction t ON t.id = p.transaction_id
WHERE t.status = 'confirmed' AND t.occurred_on <= @day
GROUP BY t.occurred_on, t.kind, p.book, p.instrument_id;

-- name: ListInvestmentPostings :many
-- The postings of the confirmed transactions up to and including the day that move an
-- instrument that is not a currency, but for those of accounts, dealings and instalments: where
-- it came from or went to, and what it was traded for, oldest first.
SELECT t.id AS transaction_id, t.occurred_on, t.kind, p.book, p.instrument_id, p.quantity,
       COALESCE(p.base_amount, 0)::numeric AS base_amount
FROM fin_posting p
JOIN fin_transaction t ON t.id = p.transaction_id
WHERE t.status = 'confirmed' AND t.occurred_on <= @day AND p.book NOT IN ('account', 'dealing', 'instalment')
  AND EXISTS (SELECT 1 FROM fin_posting x JOIN fin_instrument i ON i.id = x.instrument_id
              WHERE x.transaction_id = t.id AND NOT i.is_currency)
ORDER BY t.occurred_on, t.id, p.id;

-- name: ListDividends :many
-- What each instrument paid in cash dividends on each day up to and including the day: the incomes that are
-- said to be its dividends, of the confirmed transactions, in the base currency, with their
-- sign turned, oldest first.
SELECT t.dividend_of::uuid AS instrument_id, t.occurred_on::date AS day, sum(-p.base_amount)::numeric AS amount
FROM fin_transaction t
JOIN fin_posting p ON p.transaction_id = t.id AND p.book = 'income'
WHERE t.status = 'confirmed' AND t.dividend_of IS NOT NULL AND t.occurred_on <= @day
GROUP BY t.dividend_of, t.occurred_on
ORDER BY t.occurred_on, t.dividend_of;

-- name: InsertMatchedBalance :exec
INSERT INTO fin_matched_balance (idempotency_key, account_id, instrument_id, observed_on, quantity)
VALUES (@idempotency_key, @account_id, @instrument_id, @observed_on, @quantity);

-- name: GetMatchedBalance :one
SELECT * FROM fin_matched_balance WHERE idempotency_key = $1;

-- name: ListLastReconciled :many
-- The last day each account was reconciled in each instrument, of the days up to and including
-- the day: by a confirmed reconciliation, which made up for a difference, or by a balance that
-- had none.
SELECT account_id::uuid AS account_id, instrument_id::uuid AS instrument_id, max(observed_on)::date AS observed_on
FROM (
    SELECT p.account_id, p.instrument_id, t.occurred_on AS observed_on
    FROM fin_transaction t
    JOIN fin_posting p ON p.transaction_id = t.id AND p.book = 'account'
    WHERE t.status = 'confirmed' AND t.kind = 'reconciliation'
    UNION ALL
    SELECT account_id, instrument_id, observed_on FROM fin_matched_balance
) AS reconciled
WHERE observed_on <= @day
GROUP BY account_id, instrument_id;

-- name: ListUse :many
-- How many expenses, incomes and transfers of the days from since to day move each account
-- and are of each category. A posting names an account or a category and never both, so a
-- row is of one of the two; adds says whether the account was given something, which is
-- how the two sides of a transfer are told apart. Left out: what is voided, what a rule
-- added after another transaction (a reward, a fee), and the periods of a plan, since
-- nobody chose an account or a category for those. The postings of a fee are left out
-- too, for a fee is not what the transaction was of: a category counts when its book is
-- that of the kind (a fee is an expense, whatever it came with), an income counts the
-- account it adds to, and a transfer its first two postings, which are where it takes from
-- and where it gives to (model.NewTransfer puts the fees after them; seq begins at 1).
-- A row is of one instrument as well, which tells what an account is used in.
SELECT t.kind, p.account_id, p.category_id, p.instrument_id, (p.quantity > 0)::bool AS adds,
       count(DISTINCT p.transaction_id)::int AS times
FROM fin_posting p
JOIN fin_transaction t ON t.id = p.transaction_id
WHERE t.status <> 'void' AND t.kind IN ('expense', 'income', 'transfer')
  AND t.occurred_on >= @since AND t.occurred_on <= @day
  AND ((p.category_id IS NOT NULL AND p.book = t.kind)
       OR (p.account_id IS NOT NULL
           AND (t.kind = 'expense'
                OR (t.kind = 'income' AND p.quantity > 0)
                OR (t.kind = 'transfer' AND p.seq <= 2))))
  AND (t.plan_seq IS NULL OR t.plan_seq = 0)
  AND NOT EXISTS (SELECT 1 FROM fin_follow_on f WHERE f.transaction_id = t.id)
GROUP BY t.kind, p.account_id, p.category_id, p.instrument_id, (p.quantity > 0);
