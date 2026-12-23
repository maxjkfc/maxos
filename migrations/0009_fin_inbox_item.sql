-- +goose Up

-- M3: what a transaction was recorded from. inbox_item_id is the inbox item that
-- keeps the owner's own words, NULL for a transaction that came another way, such as
-- an import. It is an id of another context: a plain uuid column with no foreign key,
-- like project_id. The use case stores the item first and gives its id.
ALTER TABLE fin_transaction
    ADD COLUMN inbox_item_id uuid;

-- The inbox items whose draft was discarded. Discarding deletes the transaction, and
-- with it the idempotency key; this is what keeps a late repeat of the request from
-- making the draft again.
CREATE TABLE fin_discarded_inbox_item (
    inbox_item_id uuid PRIMARY KEY,
    discarded_at  timestamptz NOT NULL DEFAULT now()
);

-- +goose Down

-- Down restores the schema of 0008 and does not delete data: it stops with an error
-- when a transaction is linked to an inbox item, or a discarded one is remembered, and
-- leaves the database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_transaction WHERE inbox_item_id IS NOT NULL)
        OR EXISTS (SELECT 1 FROM fin_discarded_inbox_item)
    THEN
        RAISE EXCEPTION 'cannot roll back 0009_fin_inbox_item: the database holds transactions that are linked to inbox items, or were'
            USING HINT = 'Clear the links first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE fin_discarded_inbox_item;

ALTER TABLE fin_transaction
    DROP COLUMN inbox_item_id;
