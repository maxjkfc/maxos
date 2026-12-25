-- +goose Up

-- What the owner asked a model to say of a month's spending, and what it said. A row is
-- made as it is asked (pending) and is done or failed once, when the answer comes or does
-- not. The answer is the words of the model, not a figure of the ledger: nothing reads it
-- but the page that shows it.
CREATE TABLE fin_analysis (
    id            uuid PRIMARY KEY,
    -- The month that was asked about: its first day.
    month         date NOT NULL,
    -- What the owner asked besides, which may be nothing.
    question      text NOT NULL DEFAULT '',
    status        text NOT NULL DEFAULT 'pending',
    answer        text NOT NULL DEFAULT '',
    -- Whether the answer was cut short, because it reached the most a model may write.
    truncated     boolean NOT NULL DEFAULT false,
    -- Why it failed, as a word that the page has a sentence for.
    failure       text NOT NULL DEFAULT '',
    -- The model that answered and what the answer took, as the API says them.
    model         text NOT NULL DEFAULT '',
    input_tokens  integer NOT NULL DEFAULT 0,
    output_tokens integer NOT NULL DEFAULT 0,
    actor         text NOT NULL,
    requested_at  timestamptz NOT NULL,
    finished_at   timestamptz,
    CONSTRAINT fin_analysis_month_check CHECK (EXTRACT(DAY FROM month) = 1),
    CONSTRAINT fin_analysis_status_check CHECK (status IN ('pending', 'done', 'failed')),
    CONSTRAINT fin_analysis_finished_check CHECK ((status = 'pending') = (finished_at IS NULL)),
    CONSTRAINT fin_analysis_tokens_check CHECK (input_tokens >= 0 AND output_tokens >= 0)
);

CREATE INDEX fin_analysis_requested_at_idx ON fin_analysis (requested_at DESC);

-- +goose Down

-- Down does not delete data: it stops with an error when something was asked, and leaves
-- the database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_analysis) THEN
        RAISE EXCEPTION 'cannot roll back 0019_fin_analysis: there are analyses'
            USING HINT = 'Delete the rows first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE fin_analysis;
