-- +goose Up

-- The owner may switch the fee of a rule off and keep what it was set to: while it is
-- off no fee is noted with an expense on the account.
ALTER TABLE fin_account_rule ADD COLUMN fee_off boolean NOT NULL DEFAULT false;

-- +goose Down

-- Down does not delete data: it stops with an error when a fee was switched off, and
-- leaves the database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_account_rule WHERE fee_off) THEN
        RAISE EXCEPTION 'cannot roll back 0023_fin_account_rule_fee_off: a fee was switched off'
            USING HINT = 'Switch it on or remove the rule first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE fin_account_rule DROP COLUMN fee_off;
