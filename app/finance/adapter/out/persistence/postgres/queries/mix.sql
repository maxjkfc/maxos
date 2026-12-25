-- name: UpsertTargetMix :exec
INSERT INTO fin_target_mix (base_pct, foreign_pct, crypto_pct, stock_pct, fund_pct, band_pct)
VALUES (@base_pct, @foreign_pct, @crypto_pct, @stock_pct, @fund_pct, @band_pct)
ON CONFLICT (single) DO UPDATE SET
    base_pct = EXCLUDED.base_pct, foreign_pct = EXCLUDED.foreign_pct, crypto_pct = EXCLUDED.crypto_pct,
    stock_pct = EXCLUDED.stock_pct, fund_pct = EXCLUDED.fund_pct, band_pct = EXCLUDED.band_pct, set_at = now();

-- name: GetTargetMix :one
SELECT base_pct, foreign_pct, crypto_pct, stock_pct, fund_pct, band_pct FROM fin_target_mix;

-- name: DeleteTargetMix :execrows
DELETE FROM fin_target_mix;
