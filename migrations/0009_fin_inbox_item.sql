-- +goose Up

-- M3: what a transaction was recorded from. inbox_item_id is the inbox item that
-- keeps the owner's own words, NULL for a transaction that came another way, such as
-- an import. It is an id of another context: a plain uuid column with no foreign key,
-- like project_id. The use case stores the item first and gives its id.
ALTER TABLE fin_transaction
    ADD COLUMN inbox_item_id uuid;

-- +goose Down

-- Down restores the schema of 0008 and does not delete data: it stops with an error
-- when a transaction is linked to an inbox item, and leaves the database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_transaction WHERE inbox_item_id IS NOT NULL) THEN
        RAISE EXCEPTION 'cannot roll back 0009_fin_inbox_item: the database holds transactions that are linked to inbox items'
            USING HINT = 'Clear the links first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE fin_transaction
    DROP COLUMN inbox_item_id;
