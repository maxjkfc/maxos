-- name: UpsertPrices :exec
-- The prices of an instrument, by its code, one for each day: the days and the prices are two
-- lists of the same length, the prices as text. One that is kept as it is told again is left
-- alone. An instrument that there is none of by that code keeps nothing.
INSERT INTO fin_price (instrument_id, on_day, price)
SELECT i.id, d.on_day, v.price::numeric
FROM fin_instrument i
JOIN unnest(@days::date[]) WITH ORDINALITY AS d (on_day, n) ON true
JOIN unnest(@prices::text[]) WITH ORDINALITY AS v (price, n) ON v.n = d.n
WHERE i.code = @code
ON CONFLICT (instrument_id, on_day) DO UPDATE SET price = EXCLUDED.price, fetched_at = now()
WHERE fin_price.price IS DISTINCT FROM EXCLUDED.price;

-- name: ListPrices :many
SELECT p.on_day, p.price
FROM fin_price p
JOIN fin_instrument i ON i.id = p.instrument_id
WHERE i.code = @code AND p.on_day BETWEEN @from_day::date AND @to_day::date
ORDER BY p.on_day;
