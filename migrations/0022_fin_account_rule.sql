-- +goose Up

-- What comes with an expense that is noted on an account, by the rule the owner set for
-- it: a reward, by how much the account has spent in the month, and the fee of a purchase
-- abroad. An account has one rule or none, and a rule has a reward, a fee, or both.
CREATE TABLE fin_account_rule (
    account_id           uuid PRIMARY KEY REFERENCES fin_account (id),
    -- What the reward is given in, and what the spending of its tiers is counted in. An
    -- expense in anything else is given none.
    reward_instrument_id uuid REFERENCES fin_instrument (id),
    -- The fee of a purchase abroad, in percent of it, and the category it is an expense of.
    fee_pct              numeric,
    fee_category_id      uuid REFERENCES fin_category (id),
    set_at               timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT fin_account_rule_some_check CHECK (reward_instrument_id IS NOT NULL OR fee_pct IS NOT NULL),
    CONSTRAINT fin_account_rule_fee_check CHECK ((fee_pct IS NULL) = (fee_category_id IS NULL) AND (fee_pct IS NULL OR (fee_pct > 0 AND fee_pct <= 100)))
);

-- A tier of the reward of a rule: what is spent in a month above so much is given back at
-- the rate, up to where the next tier begins.
CREATE TABLE fin_reward_tier (
    account_id uuid NOT NULL REFERENCES fin_account_rule (account_id) ON DELETE CASCADE,
    above      numeric NOT NULL,
    rate_pct   numeric NOT NULL,
    PRIMARY KEY (account_id, above),
    CONSTRAINT fin_reward_tier_above_check CHECK (above >= 0),
    CONSTRAINT fin_reward_tier_rate_check CHECK (rate_pct >= 0 AND rate_pct <= 100)
);

-- A draft that was noted because another was, by the rule of its account: the reward or
-- the fee of an expense. It is confirmed and discarded with the expense it came with.
CREATE TABLE fin_follow_on (
    transaction_id uuid PRIMARY KEY REFERENCES fin_transaction (id) ON DELETE CASCADE,
    origin_id      uuid NOT NULL REFERENCES fin_transaction (id) ON DELETE CASCADE,
    what           text NOT NULL,
    CONSTRAINT fin_follow_on_what_check CHECK (what IN ('reward', 'fee')),
    CONSTRAINT fin_follow_on_other_check CHECK (transaction_id <> origin_id)
);

CREATE INDEX fin_follow_on_origin_id_idx ON fin_follow_on (origin_id);

-- +goose Down

-- Down does not delete data: it stops with an error when a rule was set or something was
-- noted by one, and leaves the database as it was.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM fin_account_rule) OR EXISTS (SELECT 1 FROM fin_follow_on) THEN
        RAISE EXCEPTION 'cannot roll back 0022_fin_account_rule: rules were set, or drafts were noted by them'
            USING HINT = 'Delete the rows first: this migration does not delete data.';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE fin_follow_on;
DROP TABLE fin_reward_tier;
DROP TABLE fin_account_rule;
