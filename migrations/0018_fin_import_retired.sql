-- +goose Up

-- Whether the owner has retired the import, and when: there is a row once they have, and
-- none before. From then on the import records, confirms and voids nothing, and the tools
-- may change what they did not record themselves. It is not taken back.
CREATE TABLE fin_import_retired (
    single     boolean PRIMARY KEY DEFAULT true,
    retired_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT fin_import_retired_single_check CHECK (single)
);

-- +goose Down

-- Down does not delete data: it stops with an error when the import is retired, and leaves
-- the database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_import_retired) THEN
        RAISE EXCEPTION 'cannot roll back 0018_fin_import_retired: the owner has retired the import'
            USING HINT = 'Delete the row first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE fin_import_retired;
