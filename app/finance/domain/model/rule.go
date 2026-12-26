package model

import (
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// MaxRewardTiers is how many tiers the reward of a rule may have.
const MaxRewardTiers = 3

var (
	// ErrRuleEmpty is returned for a rule that has neither a reward nor a fee.
	ErrRuleEmpty = errors.New("a rule has a reward, a fee, or both")
	// ErrRuleTiers is returned for a reward whose tiers are none, too many, or begin at
	// the same amount, and for tiers without what the reward is given in.
	ErrRuleTiers = errors.New("a reward has what it is given in and one to three tiers, each beginning at another amount")
	// ErrRuleTierOutOfRange is returned for a tier that begins below nothing, or whose
	// rate is below nothing or above a hundred, and for tiers that all give nothing.
	ErrRuleTierOutOfRange = errors.New("a tier begins at 0 or more and gives back 0 to 100 percent, and one of them gives something")
	// ErrRuleFeeOutOfRange is returned for a fee that is not above nothing, is above a
	// hundred, or has no category.
	ErrRuleFeeOutOfRange = errors.New("a fee is above 0 and at most 100 percent, and has an expense category")
)

// FollowKind is what a draft that was noted by a rule is of the expense it came with.
type FollowKind string

const (
	FollowReward FollowKind = "reward"
	FollowFee    FollowKind = "fee"
)

// FollowOn says that a transaction was noted by a rule because its origin was.
type FollowOn struct {
	TransactionID uuid.UUID
	OriginID      uuid.UUID
	What          FollowKind
}

// RewardTier is a part of what an account spends in a month: what is spent above Above,
// up to where the next tier begins, is given back at RatePct hundredths.
type RewardTier struct {
	Above   decimal.Decimal
	RatePct decimal.Decimal
}

// AccountRule is what comes with an expense that is noted on an account.
type AccountRule struct {
	AccountID uuid.UUID
	// RewardInstrumentID is what the reward is given in, and what the spending of the
	// tiers is counted in; nil when the rule has no reward. Tiers are in the order they
	// begin in.
	RewardInstrumentID *uuid.UUID
	Tiers              []RewardTier
	// FeePct is the fee of a purchase abroad, in hundredths of it, an expense of
	// FeeCategoryID; both are nil when the rule has no fee.
	FeePct        *decimal.Decimal
	FeeCategoryID *uuid.UUID
	// FeeOff says the owner switched the fee off: the rule keeps it and notes none. It
	// is false for a rule with no fee.
	FeeOff bool
}

var hundred = decimal.NewFromInt(100)

// NewAccountRule returns the rule, with its tiers in order, or says what is wrong with it.
func NewAccountRule(r AccountRule) (AccountRule, error) {
	if r.RewardInstrumentID == nil && r.FeePct == nil {
		return AccountRule{}, ErrRuleEmpty
	}
	if (r.RewardInstrumentID == nil) != (len(r.Tiers) == 0) || len(r.Tiers) > MaxRewardTiers {
		return AccountRule{}, ErrRuleTiers
	}
	r.Tiers = slices.Clone(r.Tiers)
	slices.SortFunc(r.Tiers, func(a, b RewardTier) int { return a.Above.Cmp(b.Above) })
	gives := false
	for i, t := range r.Tiers {
		if i > 0 && t.Above.Equal(r.Tiers[i-1].Above) {
			return AccountRule{}, ErrRuleTiers
		}
		if t.Above.IsNegative() || t.RatePct.IsNegative() || t.RatePct.GreaterThan(hundred) {
			return AccountRule{}, fmt.Errorf("%w, not above %s at %s percent", ErrRuleTierOutOfRange, t.Above, t.RatePct)
		}
		gives = gives || t.RatePct.IsPositive()
	}
	if len(r.Tiers) > 0 && !gives {
		return AccountRule{}, ErrRuleTierOutOfRange
	}
	if (r.FeePct == nil) != (r.FeeCategoryID == nil) || (r.FeePct != nil && (!r.FeePct.IsPositive() || r.FeePct.GreaterThan(hundred))) {
		return AccountRule{}, ErrRuleFeeOutOfRange
	}
	r.FeeOff = r.FeeOff && r.FeePct != nil
	return r, nil
}

// Reward is what the rule gives back of an amount that is spent when spent was spent in
// the month already: each part of it at the rate of the tier it falls in. It is not
// rounded. A spent that is less than nothing counts as nothing spent.
func (r AccountRule) Reward(spent, amount decimal.Decimal) decimal.Decimal {
	from := decimal.Max(spent, decimal.Zero)
	to := from.Add(amount)
	var reward decimal.Decimal
	for i, t := range r.Tiers {
		low, high := decimal.Max(from, t.Above), to
		if i+1 < len(r.Tiers) {
			high = decimal.Min(to, r.Tiers[i+1].Above)
		}
		if high.GreaterThan(low) {
			reward = reward.Add(high.Sub(low).Mul(t.RatePct).Div(hundred))
		}
	}
	return reward
}

// Fee is the fee of a purchase abroad of the amount, not rounded; nothing when the rule
// has none, or has it switched off.
func (r AccountRule) Fee(amount decimal.Decimal) decimal.Decimal {
	if r.FeePct == nil || r.FeeOff {
		return decimal.Zero
	}
	return amount.Mul(*r.FeePct).Div(hundred)
}
