package postgres_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/internal/testpg"
)

func TestAnAccountHasOneRuleOrNone(t *testing.T) {
	ctx := context.Background()
	pool := testpg.New(t)
	rules := postgres.NewRuleRepo(pool)
	card, other, fees := uuid.New(), uuid.New(), uuid.New()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO fin_account (id, name, kind) VALUES ($1, 'card', 'card'), ($2, 'other', 'card')`, []any{card, other}},
		{`INSERT INTO fin_category (id, direction, name) VALUES ($1, 'expense', 'fees')`, []any{fees}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := rules.List(ctx); err != nil || len(got) != 0 {
		t.Errorf("List with none: %+v, %v", got, err)
	}
	if err := rules.Delete(ctx, card); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Delete with none: %v", err)
	}

	base := model.BaseCurrencyID
	both := model.AccountRule{
		AccountID: card, RewardInstrumentID: &base,
		Tiers:  []model.RewardTier{{Above: dec("0"), RatePct: dec("3")}, {Above: dec("2000"), RatePct: dec("1")}},
		FeePct: decPtr("1.5"), FeeCategoryID: &fees,
	}
	if err := rules.Set(ctx, both); err != nil {
		t.Fatalf("Set: %v", err)
	}
	onlyFee := model.AccountRule{AccountID: other, FeePct: decPtr("2"), FeeCategoryID: &fees}
	if err := rules.Set(ctx, onlyFee); err != nil {
		t.Fatalf("Set a rule with a fee alone: %v", err)
	}
	told := func(r model.AccountRule) string {
		out := ""
		if r.RewardInstrumentID != nil {
			out += "reward"
		}
		for _, tier := range r.Tiers {
			out += " " + tier.Above.String() + ":" + tier.RatePct.String()
		}
		if r.FeePct != nil {
			out += " fee " + r.FeePct.String()
		}
		if r.FeeOff {
			out += " off"
		}
		return out
	}
	list := func() map[uuid.UUID]string {
		t.Helper()
		got, err := rules.List(ctx)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		out := make(map[uuid.UUID]string, len(got))
		for _, r := range got {
			out[r.AccountID] = told(r)
		}
		return out
	}
	if got, want := list(), map[uuid.UUID]string{card: "reward 0:3 2000:1 fee 1.5", other: " fee 2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("List: %v, want %v", got, want)
	}
	// Set again, it takes the place of the other: the tiers that are not in it go.
	if err := rules.Set(ctx, model.AccountRule{AccountID: card, RewardInstrumentID: &base, Tiers: []model.RewardTier{{Above: dec("0"), RatePct: dec("2")}}}); err != nil {
		t.Fatalf("Set again: %v", err)
	}
	if got := list()[card]; got != "reward 0:2" {
		t.Errorf("the rule after setting it again: %q", got)
	}
	// A fee that is switched off is kept, and on again when it is set so.
	onlyFee.FeeOff = true
	if err := rules.Set(ctx, onlyFee); err != nil {
		t.Fatalf("Set with the fee off: %v", err)
	}
	if got := list()[other]; got != " fee 2 off" {
		t.Errorf("the rule with its fee off: %q", got)
	}
	onlyFee.FeeOff = false
	if err := rules.Set(ctx, onlyFee); err != nil {
		t.Fatalf("Set with the fee on: %v", err)
	}
	if got := list()[other]; got != " fee 2" {
		t.Errorf("the rule with its fee on again: %q", got)
	}
	// Switched alone, the rest of the rule is as it was; a rule with no fee, and an
	// account with no rule, have nothing to switch.
	if err := rules.Set(ctx, both); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := rules.SwitchFee(ctx, card, true); err != nil {
		t.Fatalf("SwitchFee off: %v", err)
	}
	if got := list()[card]; got != "reward 0:3 2000:1 fee 1.5 off" {
		t.Errorf("the rule after its fee was switched off: %q", got)
	}
	if err := rules.SwitchFee(ctx, card, false); err != nil {
		t.Fatalf("SwitchFee on: %v", err)
	}
	if got := list()[card]; got != "reward 0:3 2000:1 fee 1.5" {
		t.Errorf("the rule after its fee was switched on: %q", got)
	}
	if err := rules.Set(ctx, model.AccountRule{AccountID: card, RewardInstrumentID: &base, Tiers: []model.RewardTier{{Above: dec("0"), RatePct: dec("2")}}}); err != nil {
		t.Fatalf("Set a rule with no fee: %v", err)
	}
	if err := rules.SwitchFee(ctx, card, true); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("SwitchFee of a rule with no fee: %v", err)
	}
	if err := rules.SwitchFee(ctx, uuid.New(), true); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("SwitchFee of an account with no rule: %v", err)
	}
	// The database refuses what the model does.
	wantConstraint(t, rules.Set(ctx, model.AccountRule{AccountID: card}), checkViolation, "fin_account_rule_some_check")
	wantConstraint(t, rules.Set(ctx, model.AccountRule{AccountID: card, FeePct: decPtr("101"), FeeCategoryID: &fees}), checkViolation, "fin_account_rule_fee_check")
	wantConstraint(t, rules.Set(ctx, model.AccountRule{AccountID: card, RewardInstrumentID: &base, Tiers: []model.RewardTier{{Above: dec("-1"), RatePct: dec("2")}}}), checkViolation, "fin_reward_tier_above_check")
	wantConstraint(t, rules.Set(ctx, model.AccountRule{AccountID: card, RewardInstrumentID: &base, Tiers: []model.RewardTier{{Above: dec("0"), RatePct: dec("101")}}}), checkViolation, "fin_reward_tier_rate_check")
	wantConstraint(t, rules.Set(ctx, model.AccountRule{AccountID: uuid.New(), FeePct: decPtr("1"), FeeCategoryID: &fees}), foreignKeyViolation, "fin_account_rule_account_id_fkey")

	if err := rules.Delete(ctx, card); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	var tiers int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM fin_reward_tier`).Scan(&tiers); err != nil || tiers != 0 {
		t.Errorf("%d tiers are left of a rule that is gone, %v", tiers, err)
	}
	if got := list(); len(got) != 1 || got[other] == "" {
		t.Errorf("after Delete: %v", got)
	}
}

func TestWhatARuleNotedGoesWithItsExpense(t *testing.T) {
	ctx := context.Background()
	e := newLedgerEnv(t)
	pool, rules := e.pool, postgres.NewRuleRepo(e.pool)
	expense, reward, fee, alone := e.store(e.expense("follow-on-a", "1000")).ID, e.store(e.expense("follow-on-b", "30")).ID, e.store(e.expense("follow-on-c", "15")).ID, e.store(e.expense("follow-on-d", "250")).ID
	gone := e.setStatus(e.storeConfirmed(e.expense("follow-on-e", "70")).ID, model.StatusVoid).ID
	first := time.Date(ledgerDay.Year(), ledgerDay.Month(), 1, 0, 0, 0, 0, time.UTC)
	spent := func(from, to time.Time, but ...uuid.UUID) string {
		t.Helper()
		got, err := rules.Spent(ctx, e.cash.ID, e.twd.ID, from, to, but...)
		if err != nil {
			t.Fatalf("Spent: %v", err)
		}
		return got.String()
	}
	// What is void is not counted, nor is the one that is asked about.
	if got := spent(first, ledgerDay, alone); got != "1045" {
		t.Errorf("spent but for the last: %s, want 1045", got)
	}
	if got := spent(first, ledgerDay, gone); got != "1295" {
		t.Errorf("spent in all: %s, want 1295", got)
	}
	if got := spent(ledgerDay.AddDate(0, 0, 1), ledgerDay.AddDate(0, 1, 0), gone); got != "0" {
		t.Errorf("spent after the day: %s, want nothing", got)
	}
	if got, err := rules.Spent(ctx, e.bank.ID, e.twd.ID, first, ledgerDay, gone); err != nil || !got.IsZero() {
		t.Errorf("spent by another account: %s, %v", got, err)
	}
	// What was paid for a party is spent, and what a party paid back is not; with none
	// left out, and with two.
	e.store(e.dealingOf("follow-on-f", ledgerDay, e.partyA, e.twd, "300", model.DealingPaidOut))
	e.store(e.dealingOf("follow-on-g", ledgerDay, e.partyA, e.twd, "120", model.DealingReceived))
	if got, err := rules.Spent(ctx, e.bank.ID, e.twd.ID, first, ledgerDay); err != nil || got.String() != "300" {
		t.Errorf("spent with what was paid for a party and what was paid back: %s, %v, want 300", got, err)
	}
	if got := spent(first, ledgerDay, alone, expense); got != "45" {
		t.Errorf("spent but for two: %s, want 45", got)
	}
	// The month is the days asked for: the day before it is not in it. Another currency
	// is another sum.
	e.store(e.expenseOf(e.header("follow-on-h", first.AddDate(0, 0, -1)), "999"))
	if got := spent(first, ledgerDay, gone); got != "1295" {
		t.Errorf("spent, with an expense of the day before the month: %s, want 1295", got)
	}
	if got, err := rules.Spent(ctx, e.cash.ID, e.usd.ID, first, ledgerDay); err != nil || !got.IsZero() {
		t.Errorf("spent of another currency: %s, %v", got, err)
	}
	if got, err := rules.FollowOns(ctx, nil); err != nil || got != nil {
		t.Errorf("FollowOns of none: %v, %v", got, err)
	}
	for _, f := range []model.FollowOn{
		{TransactionID: fee, OriginID: expense, What: model.FollowFee},
		{TransactionID: reward, OriginID: expense, What: model.FollowReward},
		// Kept again, and as something else: it stays what it was.
		{TransactionID: reward, OriginID: alone, What: model.FollowFee},
	} {
		if err := e.txns.Follow(ctx, f); err != nil {
			t.Fatalf("Follow: %v", err)
		}
	}
	want := []model.FollowOn{{TransactionID: reward, OriginID: expense, What: model.FollowReward}, {TransactionID: fee, OriginID: expense, What: model.FollowFee}}
	// Asked by the expense, and by what came with it: the reward before the fee.
	for name, ids := range map[string][]uuid.UUID{"the expense": {expense}, "what came with it": {fee, reward}, "all": {expense, reward, fee, alone}} {
		if got, err := rules.FollowOns(ctx, ids); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("FollowOns of %s: %+v, %v", name, got, err)
		}
	}
	if got, err := rules.FollowOns(ctx, []uuid.UUID{alone}); err != nil || len(got) != 0 {
		t.Errorf("FollowOns of one that nothing came with: %+v, %v", got, err)
	}
	// What a rule noted is not spending of its own.
	if got := spent(first, ledgerDay, gone); got != "1250" {
		t.Errorf("spent, without what the rule noted: %s, want 1250", got)
	}
	wantConstraint(t, e.txns.Follow(ctx, model.FollowOn{TransactionID: alone, OriginID: alone, What: model.FollowFee}), checkViolation, "fin_follow_on_other_check")
	wantConstraint(t, e.txns.Follow(ctx, model.FollowOn{TransactionID: alone, OriginID: expense, What: "tip"}), checkViolation, "fin_follow_on_what_check")
	// With an expense that is gone there is nothing to keep: the draft is not stored.
	wantConstraint(t, e.txns.Follow(ctx, model.FollowOn{TransactionID: alone, OriginID: uuid.New(), What: model.FollowFee}), foreignKeyViolation, "fin_follow_on_origin_id_fkey")
	// Gone with what it is of, and with its expense.
	if _, err := pool.Exec(ctx, `DELETE FROM fin_transaction WHERE id = $1`, fee); err != nil {
		t.Fatal(err)
	}
	if got, err := rules.FollowOns(ctx, []uuid.UUID{expense}); err != nil || !reflect.DeepEqual(got, want[:1]) {
		t.Errorf("after what came with it is gone: %+v, %v", got, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_transaction WHERE id = $1`, expense); err != nil {
		t.Fatal(err)
	}
	if got, err := rules.FollowOns(ctx, []uuid.UUID{reward}); err != nil || len(got) != 0 {
		t.Errorf("after the expense is gone: %+v, %v", got, err)
	}
}
