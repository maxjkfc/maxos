-- +goose Up

-- What one unit of an instrument was worth in the base currency on a day, as a source of
-- prices said when it was asked. It is kept so that the net worth of days gone by can still
-- be worked out when the source no longer answers, or no longer has those days.
CREATE TABLE fin_price (
    instrument_id uuid NOT NULL REFERENCES fin_instrument (id),
    on_day        date NOT NULL,
    -- In the base currency, with as many decimal places as the source gave.
    price         numeric NOT NULL,
    -- When a source last said so. The price of a day that was not over then is not its close.
    fetched_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (instrument_id, on_day),
    CONSTRAINT fin_price_price_check CHECK (price >= 0)
);

-- +goose Down

-- Down does not delete data: it stops with an error when there is any, and leaves the
-- database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_price) THEN
        RAISE EXCEPTION 'cannot roll back 0014_fin_price: the database holds prices that a source may no longer give'
            USING HINT = 'Delete them first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE fin_price;
