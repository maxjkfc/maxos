-- +goose Up

-- How many hundredths of the net worth the owner wants each sort of thing to be: the base
-- currency, the other currencies, crypto, stocks and funds. There is one, or none, and its
-- shares add up to a hundred.
CREATE TABLE fin_target_mix (
    single      boolean PRIMARY KEY DEFAULT true,
    base_pct    numeric NOT NULL DEFAULT 0,
    foreign_pct numeric NOT NULL DEFAULT 0,
    crypto_pct  numeric NOT NULL DEFAULT 0,
    stock_pct   numeric NOT NULL DEFAULT 0,
    fund_pct    numeric NOT NULL DEFAULT 0,
    set_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT fin_target_mix_single_check CHECK (single),
    CONSTRAINT fin_target_mix_share_check CHECK (LEAST(base_pct, foreign_pct, crypto_pct, stock_pct, fund_pct) >= 0),
    CONSTRAINT fin_target_mix_places_check CHECK (
        base_pct = round(base_pct, 1) AND foreign_pct = round(foreign_pct, 1) AND crypto_pct = round(crypto_pct, 1)
        AND stock_pct = round(stock_pct, 1) AND fund_pct = round(fund_pct, 1)),
    CONSTRAINT fin_target_mix_whole_check CHECK (base_pct + foreign_pct + crypto_pct + stock_pct + fund_pct = 100)
);

-- +goose Down

-- Down does not delete data: it stops with an error when there is any, and leaves the
-- database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_target_mix) THEN
        RAISE EXCEPTION 'cannot roll back 0016_fin_target_mix: the database holds the mix that the owner set'
            USING HINT = 'Delete it first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE fin_target_mix;
