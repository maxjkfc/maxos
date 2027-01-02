-- +goose Up

-- The picture of a scan, as it was sent to the model, for as long as a draft that was read
-- off it waits to be confirmed or discarded: the owner looks at it then. It is deleted with
-- the last of them, and is left out of the backups.
CREATE TABLE fin_scan_picture (
    scan_id    uuid PRIMARY KEY REFERENCES fin_scan (id),
    media_type text NOT NULL,
    data       bytea NOT NULL,
    CONSTRAINT fin_scan_picture_media_type_check CHECK (media_type IN ('image/jpeg', 'image/png'))
);

-- The drafts that a picture is kept for: those that were read off it, and what the owner
-- changed them into.
CREATE TABLE fin_scan_draft (
    transaction_id uuid PRIMARY KEY REFERENCES fin_transaction (id) ON DELETE CASCADE,
    scan_id        uuid NOT NULL REFERENCES fin_scan_picture (scan_id) ON DELETE CASCADE
);

CREATE INDEX fin_scan_draft_scan_id_idx ON fin_scan_draft (scan_id);

-- One time a model was asked and answered: for what, what it took, and what that cost by
-- the list price of the day, which a later price does not change.
CREATE TABLE fin_model_call (
    id            uuid PRIMARY KEY,
    purpose       text NOT NULL,
    -- The analysis, the scan or the fetch of invoices that it was asked for.
    subject_id    uuid NOT NULL,
    model         text NOT NULL,
    input_tokens  integer NOT NULL,
    output_tokens integer NOT NULL,
    -- In USD; nothing when the price of the model is not known.
    cost_usd      numeric,
    asked_at      timestamptz NOT NULL,
    CONSTRAINT fin_model_call_purpose_check CHECK (purpose IN ('analysis', 'scan', 'invoices')),
    CONSTRAINT fin_model_call_counts_check CHECK (input_tokens >= 0 AND output_tokens >= 0 AND cost_usd >= 0)
);

CREATE INDEX fin_model_call_asked_at_idx ON fin_model_call (asked_at DESC);
CREATE INDEX fin_model_call_subject_id_idx ON fin_model_call (subject_id);

-- What was asked before is taken over, a fetch of invoices as one call however often it
-- asked. The price is known of the one model that is the default: 2 USD for a million
-- tokens in and 10 for a million out.
INSERT INTO fin_model_call (id, purpose, subject_id, model, input_tokens, output_tokens, cost_usd, asked_at)
SELECT gen_random_uuid(), purpose, id, model, input_tokens, output_tokens,
       CASE WHEN model = 'claude-sonnet-5-6' THEN (input_tokens * 2::numeric + output_tokens * 10::numeric) / 1000000 END,
       requested_at
FROM (
    SELECT 'analysis' AS purpose, id, model, input_tokens, output_tokens, requested_at FROM fin_analysis
    UNION ALL
    SELECT 'scan', id, model, input_tokens, output_tokens, requested_at FROM fin_scan
    UNION ALL
    SELECT 'invoices', id, model, input_tokens, output_tokens, requested_at FROM fin_invoice_fetch
) before
WHERE input_tokens > 0 OR output_tokens > 0;

-- +goose Down

-- Down does not delete data: it stops with an error when a picture is kept or a model was
-- asked, and leaves the database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_scan_picture) OR EXISTS (SELECT 1 FROM fin_model_call) THEN
        RAISE EXCEPTION 'cannot roll back 0024_fin_scan_picture: there are pictures, or calls of a model'
            USING HINT = 'Delete the rows first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE fin_model_call;
DROP TABLE fin_scan_draft;
DROP TABLE fin_scan_picture;
