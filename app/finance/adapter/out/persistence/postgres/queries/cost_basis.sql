-- name: UpsertCostBasis :exec
INSERT INTO fin_cost_basis (instrument_id, as_of, unit_cost) VALUES ($1, $2, $3)
ON CONFLICT (instrument_id, as_of) DO UPDATE SET unit_cost = EXCLUDED.unit_cost;

-- name: DeleteCostBasis :execrows
DELETE FROM fin_cost_basis WHERE instrument_id = $1 AND as_of = $2;

-- name: ListCostBases :many
SELECT instrument_id, as_of, unit_cost FROM fin_cost_basis WHERE as_of <= @up_to::date ORDER BY as_of, instrument_id;
