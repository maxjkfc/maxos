-- +goose Up

-- A recurring charge (固定扣款) is an expense that comes back every so many months, such as
-- a subscription. It moves nothing by itself: when it falls due, the owner has it recorded
-- as a draft, or says that it is recorded already or was not charged.
CREATE TABLE fin_recurring_charge (
    id            uuid PRIMARY KEY,
    name          text NOT NULL,
    account_id    uuid NOT NULL REFERENCES fin_account (id),
    instrument_id uuid NOT NULL REFERENCES fin_instrument (id),
    category_id   uuid NOT NULL REFERENCES fin_category (id),
    -- The id of a catalog entry, with no foreign key.
    area_id       uuid,
    -- NULL when it differs every time.
    amount        numeric,
    every_months  smallint NOT NULL,
    -- The first day it falls due. The others are on the same day of the month, or the last
    -- one of a shorter month.
    starts_on     date NOT NULL,
    -- The last day it can fall due; NULL when it goes on. One before starts_on is a charge
    -- that was stopped before it ever fell due.
    ends_on       date,
    created_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT fin_recurring_charge_name_key UNIQUE (name),
    CONSTRAINT fin_recurring_charge_name_check CHECK (name <> ''),
    CONSTRAINT fin_recurring_charge_amount_check CHECK (amount > 0),
    CONSTRAINT fin_recurring_charge_every_months_check CHECK (every_months BETWEEN 1 AND 12)
);

-- What became of a charge on a day it fell due, once the owner has said. transaction_id is
-- NULL when it was not charged. A due day that has no row is worked out from the expenses
-- there are; so is one whose draft was discarded, by the owner or by an import that records
-- it anew, as its row goes with the draft.
CREATE TABLE fin_recurring_settled (
    charge_id      uuid NOT NULL REFERENCES fin_recurring_charge (id),
    due_on         date NOT NULL,
    transaction_id uuid REFERENCES fin_transaction (id) ON DELETE CASCADE,
    created_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (charge_id, due_on),
    -- One expense is one charge. NULLs are distinct.
    CONSTRAINT fin_recurring_settled_transaction_id_key UNIQUE (transaction_id)
);

-- +goose Down

-- Down does not delete data: it stops with an error when there is any, and leaves the
-- database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_recurring_charge) THEN
        RAISE EXCEPTION 'cannot roll back 0011_fin_recurring_charge: the database holds recurring charges'
            USING HINT = 'Delete them first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE fin_recurring_settled;
DROP TABLE fin_recurring_charge;
