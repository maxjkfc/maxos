-- +goose Up

-- A picture that the owner gave a model to read transactions off, and what came of it. A
-- row is made as the picture is given (pending) and is done or failed once. The picture
-- itself is not kept: only what was read off it, and which of that was noted as a draft.
CREATE TABLE fin_scan (
    id            uuid PRIMARY KEY,
    status        text NOT NULL DEFAULT 'pending',
    -- What was read, one object for each transaction on the picture: whether it was
    -- noted, the draft it was noted as, and otherwise why it was not.
    entries       jsonb NOT NULL DEFAULT '[]',
    -- What the model said of the picture as a whole, which may be nothing.
    remark        text NOT NULL DEFAULT '',
    -- Why it failed, as a word that the page has a sentence for.
    failure       text NOT NULL DEFAULT '',
    model         text NOT NULL DEFAULT '',
    input_tokens  integer NOT NULL DEFAULT 0,
    output_tokens integer NOT NULL DEFAULT 0,
    actor         text NOT NULL,
    requested_at  timestamptz NOT NULL,
    finished_at   timestamptz,
    CONSTRAINT fin_scan_status_check CHECK (status IN ('pending', 'done', 'failed')),
    CONSTRAINT fin_scan_finished_check CHECK ((status = 'pending') = (finished_at IS NULL)),
    CONSTRAINT fin_scan_entries_check CHECK (jsonb_typeof(entries) = 'array'),
    CONSTRAINT fin_scan_tokens_check CHECK (input_tokens >= 0 AND output_tokens >= 0)
);

CREATE INDEX fin_scan_requested_at_idx ON fin_scan (requested_at DESC);

-- +goose Down

-- Down does not delete data: it stops with an error when a picture was given, and leaves
-- the database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_scan) THEN
        RAISE EXCEPTION 'cannot roll back 0020_fin_scan: there are scans'
            USING HINT = 'Delete the rows first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE fin_scan;
