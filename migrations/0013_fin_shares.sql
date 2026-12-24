-- +goose Up

-- What happens to shares besides being bought and sold: a transaction of the kind share_change
-- is a split, a reverse split or a stock dividend, which changes how many there are and not what
-- they cost; and an income may be the cash dividend of an instrument, which dividend_of names.
ALTER TABLE fin_transaction DROP CONSTRAINT fin_transaction_kind_check;
ALTER TABLE fin_transaction ADD CONSTRAINT fin_transaction_kind_check
    CHECK (kind IN ('expense', 'income', 'transfer', 'exchange', 'opening', 'reward', 'dealing', 'reconciliation', 'instalment', 'trade', 'share_change'));

ALTER TABLE fin_transaction
    ADD COLUMN dividend_of uuid REFERENCES fin_instrument (id),
    ADD CONSTRAINT fin_transaction_dividend_of_check
        CHECK (dividend_of IS NULL OR kind = 'income');

-- +goose Down

-- Down does not delete data: it stops with an error when there is any, and leaves the
-- database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_transaction WHERE kind = 'share_change' OR dividend_of IS NOT NULL) THEN
        RAISE EXCEPTION 'cannot roll back 0013_fin_shares: the ledger holds changes of shares or dividends'
            USING HINT = 'Delete them first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE fin_transaction DROP COLUMN dividend_of;
ALTER TABLE fin_transaction DROP CONSTRAINT fin_transaction_kind_check;
ALTER TABLE fin_transaction ADD CONSTRAINT fin_transaction_kind_check
    CHECK (kind IN ('expense', 'income', 'transfer', 'exchange', 'opening', 'reward', 'dealing', 'reconciliation', 'instalment', 'trade'));
