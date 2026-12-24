-- name: UpsertGoal :exec
INSERT INTO fin_goal (amount, reach_by) VALUES (@amount, @reach_by)
ON CONFLICT (single) DO UPDATE SET amount = EXCLUDED.amount, reach_by = EXCLUDED.reach_by, set_at = now();

-- name: GetGoal :one
SELECT amount, reach_by FROM fin_goal;

-- name: DeleteGoal :execrows
DELETE FROM fin_goal;
