-- +goose Up

-- One time the invoices of the owner were fetched from where they are kept, and what came
-- of it. A row is made as the fetch begins (pending) and is done or failed once.
CREATE TABLE fin_invoice_fetch (
    id            uuid PRIMARY KEY,
    status        text NOT NULL DEFAULT 'pending',
    -- Why it failed, as a word that the page has a sentence for.
    failure       text NOT NULL DEFAULT '',
    -- How many invoices it found that were not fetched before.
    found         integer NOT NULL DEFAULT 0,
    -- How many the source had that could not be read as invoices, and were left out.
    unread        integer NOT NULL DEFAULT 0,
    -- The model that was asked for the categories, and what it took; nothing when there
    -- was no new invoice to ask of.
    model         text NOT NULL DEFAULT '',
    input_tokens  integer NOT NULL DEFAULT 0,
    output_tokens integer NOT NULL DEFAULT 0,
    actor         text NOT NULL,
    -- Whether the clock asked for it, and not the owner: the two are counted apart.
    scheduled     boolean NOT NULL DEFAULT false,
    requested_at  timestamptz NOT NULL,
    finished_at   timestamptz,
    CONSTRAINT fin_invoice_fetch_status_check CHECK (status IN ('pending', 'done', 'failed')),
    CONSTRAINT fin_invoice_fetch_finished_check CHECK ((status = 'pending') = (finished_at IS NULL)),
    CONSTRAINT fin_invoice_fetch_counts_check CHECK (found >= 0 AND unread >= 0 AND input_tokens >= 0 AND output_tokens >= 0)
);

CREATE INDEX fin_invoice_fetch_requested_at_idx ON fin_invoice_fetch (requested_at DESC);

-- An invoice that was fetched: noted as a draft, not noted, with why, or waiting to be
-- tried again by the next fetch. It is here so that it is dealt with once. A number is of
-- a term: the same number comes again in a later one.
CREATE TABLE fin_invoice (
    term           text NOT NULL,
    number         text NOT NULL,
    day            date NOT NULL,
    amount         numeric NOT NULL,
    currency       text NOT NULL,
    seller         text NOT NULL DEFAULT '',
    description    text NOT NULL DEFAULT '',
    category       text NOT NULL DEFAULT '',
    -- The draft it was noted as. The draft may be discarded later; the invoice is then
    -- still dealt with, and is not noted again.
    transaction_id uuid REFERENCES fin_transaction (id) ON DELETE SET NULL,
    -- Why it was not noted, as a word; empty when it was, and 'waiting' while it is still
    -- to be tried again. One that waits with a category is one whose noting was begun.
    skipped        text NOT NULL DEFAULT '',
    -- How often it was tried and left waiting.
    attempts       integer NOT NULL DEFAULT 0,
    fetch_id       uuid NOT NULL REFERENCES fin_invoice_fetch (id),
    -- When it was first seen: one that waits is tried for so long after it, and no longer.
    first_seen_at  timestamptz NOT NULL,
    PRIMARY KEY (term, number),
    CONSTRAINT fin_invoice_noted_check CHECK (transaction_id IS NULL OR skipped = ''),
    CONSTRAINT fin_invoice_attempts_check CHECK (attempts >= 0)
);

CREATE INDEX fin_invoice_day_idx ON fin_invoice (day DESC);
CREATE INDEX fin_invoice_transaction_id_idx ON fin_invoice (transaction_id) WHERE transaction_id IS NOT NULL;

-- +goose Down

-- Down does not delete data: it stops with an error when invoices were fetched, and leaves
-- the database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_invoice_fetch) THEN
        RAISE EXCEPTION 'cannot roll back 0021_fin_invoice: invoices were fetched'
            USING HINT = 'Delete the rows first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE fin_invoice;
DROP TABLE fin_invoice_fetch;
