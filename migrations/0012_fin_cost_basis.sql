-- +goose Up

-- What one unit of an instrument that is not a currency had cost on average at the end of a
-- day, because the owner says so: from an exchange, say, whose trades the ledger does not
-- have or has without all their decimal places. The cost of what is held is worked out from
-- it from that day on, in place of what the transactions until then come to.
CREATE TABLE fin_cost_basis (
    instrument_id uuid NOT NULL REFERENCES fin_instrument (id),
    as_of         date NOT NULL,
    -- In the base currency, with as many decimal places as it takes.
    unit_cost     numeric NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (instrument_id, as_of),
    CONSTRAINT fin_cost_basis_unit_cost_check CHECK (unit_cost >= 0)
);

-- +goose Down

-- Down does not delete data: it stops with an error when there is any, and leaves the
-- database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_cost_basis) THEN
        RAISE EXCEPTION 'cannot roll back 0012_fin_cost_basis: the database holds costs that the owner gave'
            USING HINT = 'Delete them first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE fin_cost_basis;
