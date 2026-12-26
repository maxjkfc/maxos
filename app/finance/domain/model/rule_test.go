package model_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

func tiers(pairs ...string) []model.RewardTier {
	var out []model.RewardTier
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, model.RewardTier{Above: decimal.RequireFromString(pairs[i]), RatePct: decimal.RequireFromString(pairs[i+1])})
	}
	return out
}

func TestARewardIsGivenByWhatWasSpentInTheMonth(t *testing.T) {
	usd := uuid.New()
	// Three hundredths of the first two thousand of a month, one of what is above it.
	rule, err := model.NewAccountRule(model.AccountRule{RewardInstrumentID: &usd, Tiers: tiers("2000", "1", "0", "3")})
	if err != nil {
		t.Fatal(err)
	}
	if rule.Tiers[0].Above.String() != "0" || rule.Tiers[1].Above.String() != "2000" {
		t.Errorf("the tiers are not in the order they begin in: %+v", rule.Tiers)
	}
	for _, tt := range []struct{ name, spent, amount, want string }{
		{"the first of the month", "0", "21.31", "0.6393"},
		{"all below where the next tier begins", "1000", "999", "29.97"},
		{"up to where it begins", "1900", "100", "3"},
		{"across it: a part at each rate", "1990", "30", "0.5"},
		{"all above it", "2500", "100", "1"},
		{"from where it begins", "2000", "100", "1"},
		{"more was given back than was spent: nothing spent", "-50", "100", "3"},
		{"nothing", "500", "0", "0"},
	} {
		got := rule.Reward(decimal.RequireFromString(tt.spent), decimal.RequireFromString(tt.amount))
		if !got.Equal(decimal.RequireFromString(tt.want)) {
			t.Errorf("%s: %s after %s gives back %s, want %s", tt.name, tt.amount, tt.spent, got, tt.want)
		}
	}
	// What is spent below where the first tier begins is given nothing.
	late, err := model.NewAccountRule(model.AccountRule{RewardInstrumentID: &usd, Tiers: tiers("100", "2")})
	if err != nil {
		t.Fatal(err)
	}
	if got := late.Reward(decimal.NewFromInt(50), decimal.NewFromInt(100)); got.String() != "1" {
		t.Errorf("a tier that begins at 100: %s, want 1", got)
	}
}

func TestTheFeeOfAPurchaseAbroad(t *testing.T) {
	fees, pct := uuid.New(), decimal.RequireFromString("1.5")
	rule, err := model.NewAccountRule(model.AccountRule{FeePct: &pct, FeeCategoryID: &fees})
	if err != nil {
		t.Fatal(err)
	}
	if got := rule.Fee(decimal.NewFromInt(99)); got.String() != "1.485" {
		t.Errorf("the fee of 99: %s", got)
	}
	if got := rule.Reward(decimal.Zero, decimal.NewFromInt(99)); !got.IsZero() {
		t.Errorf("a rule with no reward gives back %s", got)
	}
	if got := (model.AccountRule{}).Fee(decimal.NewFromInt(99)); !got.IsZero() {
		t.Errorf("a rule with no fee has one of %s", got)
	}
	// Switched off, the rule keeps its fee and charges none.
	off, err := model.NewAccountRule(model.AccountRule{FeePct: &pct, FeeCategoryID: &fees, FeeOff: true})
	if err != nil || !off.FeeOff || off.FeePct == nil {
		t.Fatalf("a rule with its fee off: %+v, %v", off, err)
	}
	if got := off.Fee(decimal.NewFromInt(99)); !got.IsZero() {
		t.Errorf("a fee that is off is %s", got)
	}
	// There is nothing to switch off in a rule with no fee.
	base := uuid.New()
	none, err := model.NewAccountRule(model.AccountRule{RewardInstrumentID: &base, Tiers: tiers("0", "3"), FeeOff: true})
	if err != nil || none.FeeOff {
		t.Errorf("a rule with no fee and its fee off: %+v, %v", none, err)
	}
}

func TestARuleThatIsNoRule(t *testing.T) {
	usd, fees := uuid.New(), uuid.New()
	pct := func(s string) *decimal.Decimal { return new(decimal.RequireFromString(s)) }
	for _, tt := range []struct {
		name string
		rule model.AccountRule
		want error
	}{
		{"neither a reward nor a fee", model.AccountRule{}, model.ErrRuleEmpty},
		{"a reward with no tiers", model.AccountRule{RewardInstrumentID: &usd}, model.ErrRuleTiers},
		{"tiers with nothing they are given in", model.AccountRule{Tiers: tiers("0", "3"), FeePct: pct("1"), FeeCategoryID: &fees}, model.ErrRuleTiers},
		{"four tiers", model.AccountRule{RewardInstrumentID: &usd, Tiers: tiers("0", "3", "1", "2", "2", "1", "3", "1")}, model.ErrRuleTiers},
		{"two tiers that begin at the same amount", model.AccountRule{RewardInstrumentID: &usd, Tiers: tiers("0", "3", "0.0", "1")}, model.ErrRuleTiers},
		{"a tier that begins below nothing", model.AccountRule{RewardInstrumentID: &usd, Tiers: tiers("-1", "3")}, model.ErrRuleTierOutOfRange},
		{"a rate above a hundred", model.AccountRule{RewardInstrumentID: &usd, Tiers: tiers("0", "100.1")}, model.ErrRuleTierOutOfRange},
		{"tiers that all give nothing", model.AccountRule{RewardInstrumentID: &usd, Tiers: tiers("0", "0", "5", "0")}, model.ErrRuleTierOutOfRange},
		{"a fee of nothing", model.AccountRule{FeePct: pct("0"), FeeCategoryID: &fees}, model.ErrRuleFeeOutOfRange},
		{"a fee above a hundred", model.AccountRule{FeePct: pct("101"), FeeCategoryID: &fees}, model.ErrRuleFeeOutOfRange},
		{"a fee with no category", model.AccountRule{FeePct: pct("1.5")}, model.ErrRuleFeeOutOfRange},
		{"a category with no fee", model.AccountRule{RewardInstrumentID: &usd, Tiers: tiers("0", "3"), FeeCategoryID: &fees}, model.ErrRuleFeeOutOfRange},
	} {
		if _, err := model.NewAccountRule(tt.rule); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.want)
		}
	}
	// A tier may give nothing when another gives something: nothing above a cap.
	if _, err := model.NewAccountRule(model.AccountRule{RewardInstrumentID: &usd, Tiers: tiers("0", "3", "5000", "0")}); err != nil {
		t.Errorf("a reward with a cap: %v", err)
	}
}
