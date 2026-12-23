-- +goose Up

-- What an account really held on a day, when it was what the ledger said: a reconciliation
-- with no difference, which makes no transaction. With the confirmed transactions of the kind
-- reconciliation it says when each account was last reconciled. The key is that of the request,
-- so that a late repeat of it is answered with this and not worked out again.
CREATE TABLE fin_matched_balance (
    idempotency_key text PRIMARY KEY CHECK (char_length(idempotency_key) BETWEEN 8 AND 128),
    account_id      uuid NOT NULL REFERENCES fin_account (id),
    instrument_id   uuid NOT NULL REFERENCES fin_instrument (id),
    observed_on     date NOT NULL,
    quantity        numeric NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX fin_matched_balance_account_idx ON fin_matched_balance (account_id, instrument_id, observed_on);

-- +goose Down

-- Down does not delete data: it stops with an error when there is any, and leaves the
-- database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_matched_balance) THEN
        RAISE EXCEPTION 'cannot roll back 0010_fin_matched_balance: the database holds reconciliations that had no difference'
            USING HINT = 'Clear them first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE fin_matched_balance;
