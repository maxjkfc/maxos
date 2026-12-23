-- name: UpsertRecurringCharge :exec
-- Stores a charge, or replaces all of the one with the id but when it was made.
INSERT INTO fin_recurring_charge (id, name, account_id, instrument_id, category_id, area_id, amount, every_months, starts_on, ends_on)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (id) DO UPDATE SET
    name = EXCLUDED.name, account_id = EXCLUDED.account_id, instrument_id = EXCLUDED.instrument_id,
    category_id = EXCLUDED.category_id, area_id = EXCLUDED.area_id, amount = EXCLUDED.amount,
    every_months = EXCLUDED.every_months, starts_on = EXCLUDED.starts_on, ends_on = EXCLUDED.ends_on;

-- name: ListRecurringCharges :many
SELECT * FROM fin_recurring_charge ORDER BY name;

-- name: ListRecurringSettled :many
-- With whether the transaction has been voided since.
SELECT s.charge_id, s.due_on, s.transaction_id, coalesce(t.status = 'void', false)::bool AS void
FROM fin_recurring_settled s
LEFT JOIN fin_transaction t ON t.id = s.transaction_id
ORDER BY s.charge_id, s.due_on;

-- name: UpsertRecurringSettled :exec
INSERT INTO fin_recurring_settled (charge_id, due_on, transaction_id)
VALUES ($1, $2, $3)
ON CONFLICT (charge_id, due_on) DO UPDATE SET transaction_id = EXCLUDED.transaction_id;

-- name: DeleteRecurringSettled :exec
DELETE FROM fin_recurring_settled WHERE charge_id = $1 AND due_on = $2;
