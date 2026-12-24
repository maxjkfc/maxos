-- +goose Up

-- What the owner wants the net worth to reach, in the base currency, and by when if they say:
-- there is one, or none.
CREATE TABLE fin_goal (
    single   boolean PRIMARY KEY DEFAULT true,
    amount   numeric NOT NULL,
    reach_by date,
    set_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT fin_goal_single_check CHECK (single),
    CONSTRAINT fin_goal_amount_check CHECK (amount > 0)
);

-- +goose Down

-- Down does not delete data: it stops with an error when there is any, and leaves the
-- database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_goal) THEN
        RAISE EXCEPTION 'cannot roll back 0015_fin_goal: the database holds the goal that the owner set'
            USING HINT = 'Delete it first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE fin_goal;
