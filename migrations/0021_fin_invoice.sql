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
    -- The model that was asked for the categories, and what it took; nothing when there
    -- was no new invoice to ask of.
    model         text NOT NULL DEFAULT '',
    input_tokens  integer NOT NULL DEFAULT 0,
    output_tokens integer NOT NULL DEFAULT 0,
    actor         text NOT NULL,
    requested_at  timestamptz NOT NULL,
    finished_at   timestamptz,
    CONSTRAINT fin_invoice_fetch_status_check CHECK (status IN ('pending', 'done', 'failed')),
    CONSTRAINT fin_invoice_fetch_finished_check CHECK ((status = 'pending') = (finished_at IS NULL)),
    CONSTRAINT fin_invoice_fetch_counts_check CHECK (found >= 0 AND input_tokens >= 0 AND output_tokens >= 0)
);

CREATE INDEX fin_invoice_fetch_requested_at_idx ON fin_invoice_fetch (requested_at DESC);

-- An invoice that was fetched and dealt with: noted as a draft, or not noted, with why. It
-- is here so that it is dealt with once. A number is of a term: the same number comes
-- again in a later one.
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
    -- Why it was not noted, as a word; empty when it was.
    skipped        text NOT NULL DEFAULT '',
    fetch_id       uuid NOT NULL REFERENCES fin_invoice_fetch (id),
    created_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (term, number)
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
