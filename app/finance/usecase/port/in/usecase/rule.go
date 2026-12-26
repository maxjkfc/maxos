package usecase

import (
	"context"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// SetAccountRule sets what comes with an expense that is noted on an account, in place
// of the rule the account has: a reward by what the account has spent in the month, the
// fee of a purchase abroad, or both. The names are those of the Note use cases. What is
// wrong with the rule is one of the model's ErrRule errors.
type SetAccountRule interface {
	SetAccountRule(ctx context.Context, in SetAccountRuleInput) (NamedAccountRule, error)
}

// SetAccountRuleInput is the rule of Account.
type SetAccountRuleInput struct {
	Account string
	// RewardCurrency is the code of the currency the reward is given in, which the
	// spending of Tiers is counted in; empty, with no tiers, for a rule with no reward.
	RewardCurrency string
	Tiers          []RewardTier
	// FeePct is the fee of a purchase abroad, in hundredths of it, an expense of
	// FeeCategory; nil, with no category, for a rule with no fee.
	FeePct      *decimal.Decimal
	FeeCategory string
	// FeeOff keeps the fee and switches it off: none is noted while it is.
	FeeOff bool
}

// RewardTier is a tier of a reward: what is spent in a month above Above, up to where
// the next tier begins, is given back at RatePct hundredths.
type RewardTier struct {
	Above   decimal.Decimal
	RatePct decimal.Decimal
}

// NamedAccountRule is a rule with the names of what it points at.
type NamedAccountRule struct {
	AccountID uuid.UUID
	Account   string
	// RewardCurrency is empty, and Tiers has none, when the rule has no reward. Tiers
	// are in the order they begin in.
	RewardCurrency string
	Tiers          []RewardTier
	// FeePct is nil, and FeeCategory empty, when the rule has no fee. FeeOff says the
	// fee is switched off, and none is noted.
	FeePct      *decimal.Decimal
	FeeCategory string
	FeeOff      bool
}

// GetAccountRules returns the rules, by the name of the account.
type GetAccountRules interface {
	GetAccountRules(ctx context.Context) ([]NamedAccountRule, error)
}

// RemoveAccountRule removes the rule of an account. It returns false when the account
// has none, which is what a repeated call finds. What was noted by the rule stays.
type RemoveAccountRule interface {
	RemoveAccountRule(ctx context.Context, accountID uuid.UUID) (removed bool, err error)
}

// SwitchAccountFee switches the fee of the rule of an account off, or on again, and
// leaves the rest of the rule as it is. It returns false when the account has no rule
// with a fee. While the fee is off none is noted; what was noted stays.
type SwitchAccountFee interface {
	SwitchAccountFee(ctx context.Context, accountID uuid.UUID, off bool) (switched bool, err error)
}

// FollowOn is a draft that was noted with an expense by the rule of its account.
type FollowOn struct {
	// What is "reward" or "fee".
	What        string
	Transaction NamedTransaction
}
