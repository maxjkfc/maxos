-- name: UpsertAccountRule :exec
INSERT INTO fin_account_rule (account_id, reward_instrument_id, fee_pct, fee_category_id, fee_off)
VALUES (@account_id, @reward_instrument_id, @fee_pct, @fee_category_id, @fee_off)
ON CONFLICT (account_id) DO UPDATE SET
    reward_instrument_id = EXCLUDED.reward_instrument_id, fee_pct = EXCLUDED.fee_pct,
    fee_category_id = EXCLUDED.fee_category_id, fee_off = EXCLUDED.fee_off, set_at = now();

-- name: SwitchAccountRuleFee :execrows
-- Switches the fee of the rule of an account off or on, and nothing else of the rule. No
-- row is one for a rule that is gone or has no fee.
UPDATE fin_account_rule SET fee_off = @fee_off, set_at = now()
WHERE account_id = @account_id AND fee_pct IS NOT NULL;

-- name: DeleteRewardTiers :exec
DELETE FROM fin_reward_tier WHERE account_id = $1;

-- name: InsertRewardTier :exec
INSERT INTO fin_reward_tier (account_id, above, rate_pct) VALUES ($1, $2, $3);

-- name: ListAccountRules :many
SELECT account_id, reward_instrument_id, fee_pct, fee_category_id, fee_off FROM fin_account_rule ORDER BY account_id;

-- name: ListRewardTiers :many
SELECT account_id, above, rate_pct FROM fin_reward_tier ORDER BY account_id, above;

-- name: DeleteAccountRule :execrows
DELETE FROM fin_account_rule WHERE account_id = $1;

-- name: SumAccountSpend :one
-- What an account paid of an instrument for expenses and for parties in the days from and
-- to, both included. What a party paid it back is not counted, and a refund, which is an
-- income, takes nothing off it. Voided transactions are left out, and so are those that
-- are left out by name and those that were noted by a rule, as the fee of a purchase is.
SELECT COALESCE(sum(-p.quantity), 0)::numeric AS spent
FROM fin_posting p
JOIN fin_transaction t ON t.id = p.transaction_id
WHERE p.book = 'account' AND p.account_id = @account_id AND p.instrument_id = @instrument_id
  AND (t.kind = 'expense' OR (t.kind = 'dealing' AND p.quantity < 0))
  AND t.status <> 'void'
  AND t.occurred_on >= @from_day::date AND t.occurred_on <= @to_day::date
  AND t.id <> ALL(@but::uuid[])
  AND NOT EXISTS (SELECT 1 FROM fin_follow_on f WHERE f.transaction_id = t.id);

-- name: InsertFollowOn :exec
INSERT INTO fin_follow_on (transaction_id, origin_id, what) VALUES ($1, $2, $3)
ON CONFLICT (transaction_id) DO NOTHING;

-- name: ListFollowOns :many
-- The follow-ons that any of the transactions is one of, or is the origin of: for an
-- origin the reward before the fee.
SELECT transaction_id, origin_id, what FROM fin_follow_on
WHERE transaction_id = ANY(@ids::uuid[]) OR origin_id = ANY(@ids::uuid[])
ORDER BY origin_id, what DESC, transaction_id;
