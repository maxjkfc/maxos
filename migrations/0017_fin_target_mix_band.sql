-- +goose Up

-- How many hundredths of the net worth a sort of thing may be away from what is wanted of it
-- before that is pointed out. It was five for every mix, and is five for the one there is.
ALTER TABLE fin_target_mix
    ADD COLUMN band_pct numeric NOT NULL DEFAULT 5,
    ADD CONSTRAINT fin_target_mix_band_check CHECK (band_pct > 0 AND band_pct <= 100 AND band_pct = round(band_pct, 1));

-- +goose Down

-- Down does not delete data: it stops with an error when a band other than five is set, and
-- leaves the database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_target_mix WHERE band_pct <> 5) THEN
        RAISE EXCEPTION 'cannot roll back 0017_fin_target_mix_band: the database holds a band that the owner set'
            USING HINT = 'Set the mix again without a band first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE fin_target_mix DROP CONSTRAINT fin_target_mix_band_check, DROP COLUMN band_pct;
