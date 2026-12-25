package cmd_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

func TestATradeIsNotedOfWhatWasAdded(t *testing.T) {
	b := newBooksOfAllKinds(t)
	trade := func(fields map[string]any) map[string]any {
		args := asked(map[string]any{
			"direction": "buy", "instrument": "eth", "quantity": "0.5", "account": "海妖", "currency": "USDT", "amount": "1000",
			"fees": fee("海妖", "ETH", "0.001"),
		})
		for k, v := range fields {
			args[k] = v
		}
		return args
	}
	b.refused("record_trade", trade(nil), `no instrument is called "eth"`)
	type instrument struct {
		Code, Name, Kind string
		Added            bool
	}
	for n := range 2 {
		var got instrument
		b.ok("add_instrument", map[string]any{"code": " eth", "name": "Ether", "kind": "crypto"}, &got)
		if want := (instrument{"ETH", "Ether", "crypto", n == 0}); got != want {
			t.Errorf("added %+v, want %+v", got, want)
		}
	}
	b.refused("add_instrument", map[string]any{"code": "EUR", "name": "Euro", "kind": "fiat"}, "refused", "want crypto, stock or fund")
	b.refused("add_instrument", map[string]any{"code": " ", "name": "x", "kind": "stock"}, "refused", "code is empty")

	b.refused("record_trade", trade(nil), "no exchange rate of ETH", "amount_twd") // of the fee, which only the owner can tell
	withFee := trade(nil)
	withFee["fees"] = []map[string]any{{"account": "海妖", "currency": "ETH", "amount": "0.001", "category": "手續費", "amount_twd": "66"}}
	var got recorded
	b.ok("record_trade", withFee, &got)
	want := []string{
		"account(海妖) -0.001 ETH", "account(海妖) -1000 USDT", "account(海妖) 0.5 ETH",
		"conversion() -0.5 ETH", "conversion() 1000 USDT", "expense(手續費) 0.001 ETH =66",
	}
	if m := moves(got.Draft); got.Draft.Kind != "trade" || !slices.Equal(slices.Sorted(slices.Values(m)), want) {
		t.Errorf("a %s of %q, want %q", got.Draft.Kind, m, want)
	}
	b.ok("record_trade", trade(map[string]any{"direction": "sell", "cash_account": "國泰銀行", "currency": "TWD", "fees": nil}), &got)
	if m := moves(got.Draft); !slices.Contains(m, "account(海妖) -0.5 ETH") || !slices.Contains(m, "account(國泰銀行) 1000 TWD") {
		t.Errorf("a sale is %q", m)
	}
	b.refused("record_trade", trade(map[string]any{"instrument": "USDT", "fees": nil}), "refused", "is a currency")
	b.refused("record_trade", trade(map[string]any{"direction": "short", "fees": nil}), "refused", "want buy or sell")
}

// part is a share of the net worth, in one of the ways it is divided.
type part struct {
	Name    string
	Value   string `json:"value_twd"`
	Percent string
}

func TestTheReportsSayWhatIsKnownAndWhatIsNot(t *testing.T) {
	b := newBooksOfAllKinds(t)
	ctx := context.Background()
	b.prices["BTC"] = map[string]string{"2026-10-31": "2000000", "2026-11-14": "3000000"}
	income := func(date, amount string) {
		t.Helper()
		var got recorded
		b.ok("record_income", asked(map[string]any{
			"date": date, "account": "國泰銀行", "currency": "TWD", "lines": []map[string]any{{"category": "薪水", "amount": amount}},
		}), &got)
		b.confirm(got.Draft.ID)
	}
	income("2026-10-01", "100000")
	var got recorded
	b.ok("record_trade", asked(map[string]any{
		"date": "2026-10-05", "direction": "buy", "instrument": "BTC", "quantity": "0.01", "account": "海妖", "cash_account": "國泰銀行", "currency": "TWD", "amount": "15000",
	}), &got)
	b.confirm(got.Draft.ID)
	b.spend("300", map[string]any{"date": "2026-10-20", "account": "國泰銀行"})
	b.spend("500", map[string]any{"date": "2026-11-10", "account": "國泰銀行"})
	b.ok("record_expense", expense(map[string]any{"date": "2026-11-12"}), &struct{}{}) // waits, as does this one
	b.ok("record_expense", expense(map[string]any{"date": "2026-10-21"}), &struct{}{})
	b.ok("reconcile_account", asked(map[string]any{"account": "海妖", "currency": "BTC", "actual_balance": "0.01", "date": "2026-11-01"}), &struct{}{})
	made(b.ledger.SetAreaBudget.SetAreaBudget(ctx, usecase.SetAreaBudgetInput{AreaID: *b.trip.DefaultAreaID, Month: day, Amount: dec("100")}))
	var matched reconciled
	b.ok("reconcile_account", asked(map[string]any{"account": "國泰銀行", "currency": "TWD", "actual_balance": "84200", "date": "2026-11-14"}), &matched)
	if matched.Draft != nil {
		t.Fatalf("the bank differs by %s", matched.Difference)
	}

	var worth struct {
		Total    string   `json:"total_twd"`
		Missing  []string `json:"without_price"`
		Holdings []struct{ Code, Quantity string }
		ByClass  []part `json:"by_class"`
		ByKind   []part `json:"by_account_kind"`
		ByInst   []part `json:"by_institution"`
	}
	b.ok("get_net_worth", map[string]any{}, &worth)
	if worth.Total != "114200" || worth.Missing != nil || len(worth.Holdings) != 2 || worth.Holdings[1].Code != "BTC" {
		t.Errorf("net worth %+v, want 84,200 and 30,000 of BTC", worth)
	}
	// The three ways it is divided, each of which adds up to it; an institution is named.
	if got, want := fmt.Sprint(worth.ByClass), "[{twd 84200 73.7} {crypto 30000 26.3}]"; got != want {
		t.Errorf("by class %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(worth.ByKind), "[{bank 84200 73.7} {exchange 30000 26.3}]"; got != want {
		t.Errorf("by kind of account %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(worth.ByInst), "[{no_institution 114200 100}]"; got != want {
		t.Errorf("by institution %s, want %s", got, want)
	}
	var held struct {
		Realised    string `json:"realised_gain_twd"`
		Unrealised  string `json:"unrealised_gain_twd"`
		Incomplete  bool
		Investments []struct {
			Code    string
			Average string `json:"average_cost_twd"`
		}
	}
	b.ok("get_investments", map[string]any{}, &held)
	if held.Unrealised != "15000" || held.Realised != "0" || held.Incomplete || len(held.Investments) != 1 || held.Investments[0].Average != "1500000" {
		t.Errorf("investments %+v", held)
	}

	type review struct {
		From, To     string
		Over         bool                    `json:"month_over"`
		Income       string                  `json:"income_twd"`
		Expense      string                  `json:"expense_twd"`
		Saved        string                  `json:"saved_twd"`
		Before       string                  `json:"expense_month_before_twd"`
		Top          []struct{ Name string } `json:"top_categories"`
		Grew         []struct{ Name string } `json:"grew_most"`
		Drafts       int                     `json:"drafts_waiting"`
		Earlier      int                     `json:"earlier_drafts_waiting"`
		Unreconciled []struct {
			Account string
			Last    string `json:"last_reconciled"`
		} `json:"accounts_not_reconciled"`
		Budgets []struct {
			Area string
			Over bool
		} `json:"area_budgets"`
		NetWorth struct {
			Total      string `json:"total_twd"`
			Change     string `json:"change_twd"`
			Investment string `json:"of_investments_twd"`
		} `json:"net_worth"`
	}
	read := func(args map[string]any) (review, string) {
		t.Helper()
		var r review
		b.ok("get_monthly_review", args, &r)
		return r, fmt.Sprint(r.From, r.To, r.Over, r.Income, r.Expense, r.Saved, r.Before, r.Drafts, r.Earlier, fmt.Sprint(r.Unreconciled), r.NetWorth.Total, r.NetWorth.Change, r.NetWorth.Investment)
	}
	// Last month, when none is named: whole, before the spending of this one.
	r, s := read(map[string]any{})
	if want := fmt.Sprint("2026-10-01", "2026-10-31", true, "100000", "300", "99700", "0", 1, 0, "[]", "104700", "104700", "5000"); s != want {
		t.Errorf("October:\n%s\nwant\n%s", s, want)
	}
	// This month, up to today, beside the first 14 days of the last.
	r, s = read(map[string]any{"month": "2026-11"})
	if want := fmt.Sprint("2026-11-01", "2026-11-14", false, "0", "500", "-500", "0", 1, 1, "[{海妖 2026-11-01}]", "114200", "9500", "10000"); s != want {
		t.Errorf("November:\n%s\nwant\n%s", s, want)
	}
	if len(r.Top) != 1 || len(r.Grew) != 1 || len(r.Budgets) != 1 || r.Budgets[0].Over {
		t.Errorf("November: %+v, want one category that grew, and a budget that only a project spent of", r)
	}
	b.refused("get_monthly_review", map[string]any{"month": "2026-12"}, "has not begun")
	b.refused("get_monthly_review", map[string]any{"month": "11"}, "YYYY-MM")
	b.refused("get_monthly_review", map[string]any{"month": "1999-01"}, "refused", "out of range")

	delete(b.prices, "BTC")
	r, _ = read(map[string]any{"month": "2026-11"})
	b.ok("get_net_worth", map[string]any{}, &worth)
	if r.NetWorth.Change != "" || r.Expense != "500" || !slices.Equal(worth.Missing, []string{"BTC"}) || worth.Total != "84200" {
		t.Errorf("without a price: %+v and %+v", r, worth)
	}

	// What an account of an institution holds is under the name of the institution.
	b.ok("add_account", map[string]any{"name": "好銀行戶頭", "kind": "bank", "institution": "好銀行", "new_institution": true}, &struct{}{})
	var found reconciled
	b.ok("reconcile_account", asked(map[string]any{"account": "好銀行戶頭", "currency": "TWD", "actual_balance": "800", "date": "2026-11-14"}), &found)
	b.confirm(found.Draft.ID)
	worth.ByInst = nil
	b.ok("get_net_worth", map[string]any{}, &worth)
	if got, want := fmt.Sprint(worth.ByInst), "[{no_institution 84200 99.1} {好銀行 800 0.9}]"; got != want {
		t.Errorf("by institution %s, want %s", got, want)
	}
}

func TestTheOwnerSetsAGoalForTheNetWorth(t *testing.T) {
	b := newBooksOfAllKinds(t)
	type goal struct {
		Amount  string `json:"amount_twd"`
		ReachBy string `json:"reach_by"`
		Left    string `json:"left_twd"`
		Percent string
		Reached bool
		Needed  string `json:"needed_per_month_twd"`
		Months  *int   `json:"months_until_reach_by"`
	}
	type output struct {
		Total string `json:"net_worth_twd"`
		Goal  *goal
	}
	var worth struct {
		Total string `json:"total_twd"`
		Goal  *goal
	}
	b.ok("get_net_worth", map[string]any{}, &worth)
	if worth.Goal != nil || worth.Total == "" {
		t.Fatalf("before a goal is set: %+v", worth)
	}
	total := dec(worth.Total)

	b.refused("set_net_worth_goal", map[string]any{}, "give either amount_twd, or remove")
	b.refused("set_net_worth_goal", map[string]any{"amount_twd": "1000", "remove": true}, "give either amount_twd, or remove")
	b.refused("set_net_worth_goal", map[string]any{"amount_twd": "0"}, "refused", "greater than zero", "Nothing was changed")
	b.refused("set_net_worth_goal", map[string]any{"amount_twd": "1000", "reach_by": "2026-11-14"}, "refused", "after today")
	b.refused("set_net_worth_goal", map[string]any{"amount_twd": "1000.001"}, "refused", "decimal places")
	b.refused("set_net_worth_goal", map[string]any{"remove": true, "reach_by": "2027-01-31"}, "give no reach_by with remove")
	b.ok("set_net_worth_goal", map[string]any{"remove": true}, &struct{}{}) // none is set: it is done

	// Today is the 14th of November 2026: December and January are the two months until then.
	var got output
	left := dec("5000000").Sub(total)
	b.ok("set_net_worth_goal", map[string]any{"amount_twd": "5000000", "reach_by": "2027-01-31"}, &got)
	if g := got.Goal; g == nil || got.Total != worth.Total || g.Amount != "5000000" || g.ReachBy != "2027-01-31" || !dec(g.Left).Equal(left) ||
		!dec(g.Percent).Equal(total.Div(dec("50000")).Round(1)) || g.Reached || g.Months == nil || *g.Months != 2 || !dec(g.Needed).Equal(left.Div(dec("2")).Round(2)) {
		t.Errorf("set: %+v of %s", got.Goal, got.Total)
	}
	b.ok("get_net_worth", map[string]any{}, &worth)
	if worth.Goal == nil || worth.Goal.Amount != "5000000" || worth.Goal.Left != got.Goal.Left {
		t.Errorf("the net worth says of it: %+v", worth.Goal)
	}
	// Set again, without a day: it takes the place of the other.
	got = output{}
	b.ok("set_net_worth_goal", map[string]any{"amount_twd": "6000000.5"}, &got)
	if g := got.Goal; g == nil || g.Amount != "6000000.5" || g.ReachBy != "" || g.Months != nil || g.Needed != "" {
		t.Errorf("set again: %+v", got.Goal)
	}
	got = output{}
	b.ok("set_net_worth_goal", map[string]any{"remove": true}, &got)
	worth.Goal = nil
	b.ok("get_net_worth", map[string]any{}, &worth)
	if got.Goal != nil || worth.Goal != nil {
		t.Errorf("taken away: %+v and %+v", got.Goal, worth.Goal)
	}

	// October is a month that is over: 100,000 earned and 300 spent, which is what a month saves.
	// 4,900,300 are missing: fifty such months, from November 2026.
	var earned recorded
	b.ok("record_income", asked(map[string]any{
		"date": "2026-10-01", "account": "國泰銀行", "currency": "TWD", "lines": []map[string]any{{"category": "薪水", "amount": "100000"}},
	}), &earned)
	b.confirm(earned.Draft.ID)
	b.spend("300", map[string]any{"date": "2026-10-20", "account": "國泰銀行"})
	var paced struct {
		Goal struct {
			Left    string `json:"left_twd"`
			Percent string
			Saved   string `json:"saved_per_month_twd"`
			ToGo    *int   `json:"months_to_go"`
			In      string `json:"expected_in"`
			Late    bool   `json:"reach_by_passed"`
		}
	}
	b.ok("set_net_worth_goal", map[string]any{"amount_twd": "5000000"}, &paced)
	if g := paced.Goal; g.Left != "4900300" || g.Percent != "1.9" || g.Saved != "99700" || g.ToGo == nil || *g.ToGo != 50 || g.In != "2031-01" || g.Late {
		t.Errorf("at what was saved in October: %+v", g)
	}
	paced.Goal.ToGo = nil
	b.ok("get_net_worth", map[string]any{}, &paced)
	if g := paced.Goal; g.Saved != "99700" || g.ToGo == nil || *g.ToGo != 50 || g.In != "2031-01" {
		t.Errorf("the net worth says of it: %+v", g)
	}
}

func TestTheOwnerSetsWhatAnInvestmentCost(t *testing.T) {
	b := newBooksOfAllKinds(t)
	b.prices["BTC"] = map[string]string{"2026-11-10": "2000000", "2026-11-14": "3000000"}
	type investment struct {
		Code, Quantity string
		Average        string `json:"average_cost_twd"`
		Cost           string `json:"cost_twd"`
		Unrealised     string `json:"unrealised_gain_twd"`
		SetOn          string `json:"cost_set_on"`
	}
	type output struct {
		Investment investment
		Rates      []string `json:"exchange_rates"`
	}
	set := func(more map[string]any) map[string]any {
		args := map[string]any{"instrument": "BTC", "average_cost": "50000", "currency": "USD"}
		for k, v := range more {
			if v == nil {
				delete(args, k)
			} else {
				args[k] = v
			}
		}
		return args
	}
	b.refused("set_average_cost", set(nil), "refused", "none of it was held")
	var bought recorded
	b.ok("record_trade", asked(map[string]any{
		"date": "2026-11-10", "direction": "buy", "instrument": "BTC", "quantity": "0.01", "account": "海妖", "currency": "TWD", "amount": "15000",
	}), &bought)
	b.refused("set_average_cost", set(nil), "none of it was held") // a draft is not held
	b.confirm(bought.Draft.ID)

	var got output
	b.ok("set_average_cost", set(nil), &got)
	if want := (investment{"BTC", "0.01", "1655250", "16552.5", "13447.5", "2026-11-14"}); got.Investment != want || len(got.Rates) != 1 {
		t.Errorf("set %+v, want %+v", got, want)
	}
	// What is sold later that day goes at it: 0.002 for 8,000 and not at 1,500,000 each.
	var sold recorded
	b.ok("record_trade", asked(map[string]any{
		"direction": "sell", "instrument": "BTC", "quantity": "0.002", "account": "海妖", "currency": "TWD", "amount": "8000",
	}), &sold)
	b.confirm(sold.Draft.ID)
	var gained struct {
		Realised string `json:"realised_gain_twd"`
	}
	b.ok("get_investments", map[string]any{}, &gained)
	if gained.Realised != "4689.5" {
		t.Errorf("realised %s, want 8,000 less 3,310.50", gained.Realised)
	}
	// The cost of a unit stays when the quantity is put right.
	var counted reconciled
	b.ok("reconcile_account", asked(map[string]any{"account": "海妖", "currency": "BTC", "actual_balance": "0.00787654"}), &counted)
	b.confirm(counted.Draft.ID)
	var all struct{ Investments []investment }
	b.ok("get_investments", map[string]any{}, &all)
	if len(all.Investments) != 1 || all.Investments[0].Quantity != "0.00787654" || all.Investments[0].Average != "1655250" {
		t.Errorf("then %+v", all)
	}
	got = output{}
	b.ok("set_average_cost", set(map[string]any{"average_cost": nil, "currency": nil, "remove": true}), &got)
	if got.Investment.SetOn != "" || got.Investment.Average != "1500000" {
		t.Errorf("taken away %+v", got)
	}

	// All of it is sold, and the cost of the day was wrong.
	b.ok("record_trade", asked(map[string]any{
		"direction": "sell", "instrument": "BTC", "quantity": "0.00787654", "account": "海妖", "currency": "TWD", "amount": "20000",
	}), &sold)
	b.confirm(sold.Draft.ID)
	b.ok("set_average_cost", set(map[string]any{"average_cost": "1000000", "currency": "TWD"}), &got)
	b.ok("get_investments", map[string]any{}, &gained)
	if gained.Realised != "18123.46" {
		t.Errorf("realised %s, want 28,000 less 9,876.54", gained.Realised)
	}
	b.ok("set_average_cost", set(map[string]any{"average_cost": nil, "currency": nil, "remove": true}), &got)

	for want, more := range map[string]map[string]any{
		"no cost was set":          {"average_cost": nil, "remove": true},
		"has not come yet":         {"as_of": "2026-11-15"},
		"none of it was held":      {"as_of": "2026-11-09"},
		"must not be a currency":   {"instrument": "USDT"},
		"either average_cost":      {"remove": true},
		`currency is called "EUR"`: {"currency": "EUR"},
		"less than zero":           {"average_cost": "-1"},
	} {
		b.refused("set_average_cost", set(more), want)
	}
	b.rates.err = fmt.Errorf("down")
	b.refused("set_average_cost", set(nil), "average cost in TWD", "TWD as currency")
}

// TestWhatIsPaidInCryptoIsWorthItsPrice: a fee in ETH and a reward in BTC need no amount in
// TWD from the owner, when there is a price.
func TestWhatIsPaidInCryptoIsWorthItsPrice(t *testing.T) {
	b := newBooksOfAllKinds(t)
	b.prices["BTC"] = map[string]string{"2026-11-01": "2900000", "2026-11-12": "3000000"}
	var got recorded
	b.ok("record_reward", asked(map[string]any{"date": "2026-11-13", "account": "海妖", "currency": "BTC", "amount": "0.0001"}), &got)
	if m := moves(got.Draft); !slices.Contains(m, "reward() -0.0001 BTC =-300") || len(got.Rates) != 1 ||
		got.Rates[0] != "1 BTC = 3000000 TWD on 2026-11-12 (the market, in dollars at the rate of the central bank)" {
		t.Errorf("a reward is %q, at %q", m, got.Rates)
	}
	b.ok("record_transfer", asked(map[string]any{
		"date": "2026-11-20", "from_account": "海妖", "to_account": "國泰銀行", "currency": "BTC", "amount": "0.01", "fees": fee("海妖", "BTC", "0.0002"),
	}), &got) // of a day to come: at the price of today
	if m := moves(got.Draft); !slices.Contains(m, "expense(手續費) 0.0002 BTC =600") {
		t.Errorf("a fee is %q", m)
	}
	// A price of the market that is three days old is one that could not be had since.
	b.refused("record_reward", asked(map[string]any{"date": "2026-11-04", "account": "海妖", "currency": "BTC", "amount": "0.0001"}), "amount_twd")
	b.refused("record_transfer", asked(map[string]any{
		"from_account": "海妖", "to_account": "國泰銀行", "currency": "USDT", "amount": "10", "fees": fee("海妖", "BTC", "0.000000001"), "date": "2026-11-01",
	}), "worth less than the ledger can hold", "leave it out")
	b.refused("record_reward", asked(map[string]any{"date": "2026-10-20", "account": "海妖", "currency": "BTC", "amount": "0.0001"}), "no exchange rate of BTC for 2026-10-20", "amount_twd")
}

func TestTheCashFlowSaysWhatIsToBePaidAndWhen(t *testing.T) {
	b := newBooksOfAllKinds(t) // the 14th of November
	ctx := context.Background()
	// The card closes on the 5th and is paid by the 20th.
	made(b.ledger.SetAccountStatementDays.SetAccountStatementDays(ctx, usecase.SetAccountStatementDaysInput{ID: b.cash.ID, ClosingDay: new(5), PaymentDueDay: new(20)}))
	confirmed := func(tool string, args map[string]any) {
		t.Helper()
		var got recorded
		b.ok(tool, asked(args), &got)
		b.confirm(got.Draft.ID)
	}
	confirmed("record_income", map[string]any{"date": "2026-10-01", "account": "國泰銀行", "currency": "TWD", "lines": []map[string]any{{"category": "薪水", "amount": "50000"}}})
	b.spend("3000", map[string]any{"date": "2026-10-20"}) // on the statement that closed on the 5th of November
	// 1,000 of it is paid since, and 1,200 is charged on the statement that is open.
	confirmed("record_transfer", map[string]any{"date": "2026-11-08", "from_account": "國泰銀行", "to_account": "國泰Cube 信用卡", "currency": "TWD", "amount": "1000"})
	b.spend("1200", map[string]any{"date": "2026-11-10"})
	b.ok("record_expense", expense(map[string]any{"date": "2026-11-11"}), &struct{}{}) // a draft, which is not owed yet
	b.charge("Apple One", "2026-11-20", nil)                                           // of the card, on the statement that is open
	b.charge("房租", "2026-12-01", map[string]any{"account": "國泰銀行", "amount": "15000"})

	type payment struct {
		Account string
		Charge  string `json:"recurring_charge"`
		DueOn   string `json:"due_on"`
		Amount  string `json:"amount_twd"`
		Billed  string `json:"billed_twd"`
		Open    string `json:"open_statement_twd"`
		Charges string `json:"recurring_charges_twd"`
		Left    string `json:"left_twd"`
	}
	var flow struct {
		Cash     string `json:"in_accounts_twd"`
		Due      string `json:"to_pay_twd"`
		Left     string `json:"left_twd"`
		Payments []payment
		Months   []struct {
			Month  string
			Cards  string `json:"cards_twd"`
			Other  string `json:"other_twd"`
			Left   string `json:"left_twd"`
			AtHand string `json:"at_hand_by_average_twd"`
		}
		Average *struct {
			Months int
			Saved  string `json:"saved_per_month_twd"`
			AtHand string `json:"at_hand_twd"`
		}
	}
	// One month is asked for, and more than are read is refused.
	b.ok("get_cash_flow", map[string]any{"months": 1}, &flow)
	if len(flow.Months) != 1 || flow.Due != "2000" {
		t.Errorf("of one month: %d months that pay %s, want only the 2,000 that is past due", len(flow.Months), flow.Due)
	}
	b.refused("get_cash_flow", map[string]any{"months": 25}, "refused", "1 to 24")
	b.refused("get_cash_flow", map[string]any{"months": 0}, "refused", "0 months", "1 to 24")
	b.ok("get_cash_flow", map[string]any{}, &flow)
	if got, want := fmt.Sprintln(flow.Cash, flow.Due, flow.Left, len(flow.Payments), len(flow.Months)), "49000 80150 -31150 11 6\n"; got != want {
		t.Fatalf("in all %swant %s%+v", got, want, flow)
	}
	// What is still owed of the statement that closed, then the rent, then the statement that is open with the charge that falls on it.
	for i, want := range []payment{
		{Account: "國泰Cube 信用卡", DueOn: "2026-11-20", Amount: "2000", Billed: "2000", Left: "47000"},
		{Account: "國泰銀行", Charge: "房租", DueOn: "2026-12-01", Amount: "15000", Charges: "15000", Left: "32000"},
		{Account: "國泰Cube 信用卡", DueOn: "2026-12-20", Amount: "1590", Open: "1200", Charges: "390", Left: "30410"},
	} {
		if flow.Payments[i] != want {
			t.Errorf("payment %d is %+v, want %+v", i, flow.Payments[i], want)
		}
	}
	// October earned 50,000 and cost 3,000; 49,000 less the 3,200 that the card owes are at hand.
	december := flow.Months[1]
	if got, want := fmt.Sprintln(december.Month, december.Cards, december.Other, december.Left, december.AtHand, flow.Months[0].AtHand == ""), "2026-12 1590 15000 30410 92800 true\n"; got != want {
		t.Errorf("December: %swant %s", got, want)
	}
	if a := flow.Average; a == nil || a.Months != 1 || a.Saved != "47000" || a.AtHand != "45800" {
		t.Errorf("the average is %+v", a)
	}
}

func TestTheOwnerSetsTheMixTheyWant(t *testing.T) {
	b := newBooksOfAllKinds(t)
	b.prices["BTC"] = map[string]string{"2026-11-14": "3000000"}
	confirmed := func(tool string, args map[string]any) {
		t.Helper()
		var got recorded
		b.ok(tool, asked(args), &got)
		b.confirm(got.Draft.ID)
	}
	// 100,000 earned, of which 30,000 bought 0.01 BTC, which is worth 30,000 today; 2,000 are owed on the card.
	confirmed("record_income", map[string]any{"date": "2026-10-01", "account": "國泰銀行", "currency": "TWD", "lines": []map[string]any{{"category": "薪水", "amount": "100000"}}})
	confirmed("record_trade", map[string]any{
		"date": "2026-10-05", "direction": "buy", "instrument": "BTC", "quantity": "0.01", "account": "海妖", "cash_account": "國泰銀行", "currency": "TWD", "amount": "30000",
	})
	b.spend("2000", map[string]any{"date": "2026-10-20"})

	type share struct {
		Class   string
		Target  string `json:"target_percent"`
		Value   string `json:"value_twd"`
		Percent string
		Wanted  string `json:"target_value_twd"`
		Move    string `json:"move_twd"`
		Off     bool   `json:"off_target"`
	}
	type mix struct {
		Compared bool
		Band     string `json:"band_percent"`
		Shares   []share
	}
	var worth struct {
		Total string `json:"total_twd"`
		Mix   *mix   `json:"target_mix"`
	}
	b.ok("get_net_worth", map[string]any{}, &worth)
	if worth.Mix != nil || worth.Total != "98000" {
		t.Fatalf("before a mix is set: %+v", worth)
	}
	b.refused("set_target_mix", map[string]any{}, "give either the percents, or remove")
	b.refused("set_target_mix", map[string]any{"twd_percent": "100", "remove": true}, "give either the percents, or remove")
	b.refused("set_target_mix", map[string]any{"twd_percent": "60", "crypto_percent": "30"}, "refused", "add up to 100, not 90", "Nothing was changed")
	b.refused("set_target_mix", map[string]any{"twd_percent": "60.25", "crypto_percent": "39.75"}, "refused", "one decimal place")
	b.refused("set_target_mix", map[string]any{"twd_percent": "110", "crypto_percent": "-10"}, "refused", "0 or more")
	// A percent that cannot be read is the only thing that is wrong with it.
	if text := toolText(b.call("set_target_mix", map[string]any{"twd_percent": "100%"})); !strings.Contains(text, "twd_percent") || strings.Contains(text, "give either") {
		t.Errorf("a percent that is no number: %s", text)
	}
	b.ok("set_target_mix", map[string]any{"remove": true}, &struct{}{}) // none is set: it is done

	var got struct {
		Total string `json:"net_worth_twd"`
		Mix   *mix   `json:"target_mix"`
	}
	b.ok("set_target_mix", map[string]any{"twd_percent": "40", "foreign_currency_percent": "25", "crypto_percent": "27.5", "stock_percent": "4.5", "fund_percent": "3"}, &got)
	want := mix{Compared: true, Band: "5", Shares: []share{
		{Class: "twd", Target: "40", Value: "68000", Percent: "69.4", Wanted: "39200", Move: "-28800", Off: true},
		{Class: "foreign_currency", Target: "25", Value: "0", Percent: "0", Wanted: "24500", Move: "24500", Off: true},
		{Class: "crypto", Target: "27.5", Value: "30000", Percent: "30.6", Wanted: "26950", Move: "-3050"},
		{Class: "stock", Target: "4.5", Value: "0", Percent: "0", Wanted: "4410", Move: "4410"},
		{Class: "fund", Target: "3", Value: "0", Percent: "0", Wanted: "2940", Move: "2940"},
	}}
	if got.Total != "98000" || got.Mix == nil || fmt.Sprint(*got.Mix) != fmt.Sprint(want) {
		t.Fatalf("set: %+v of %s, want %+v", got.Mix, got.Total, want)
	}
	b.ok("get_net_worth", map[string]any{}, &worth)
	if worth.Mix == nil || fmt.Sprint(*worth.Mix) != fmt.Sprint(want) {
		t.Errorf("the net worth says of it: %+v", worth.Mix)
	}
	// With a band of their own, what is 3 hundredths away is off too; without one it is five again.
	b.refused("set_target_mix", map[string]any{"twd_percent": "100", "band_percent": "0"}, "refused", "above 0 and at most 100")
	b.refused("set_target_mix", map[string]any{"remove": true, "band_percent": "3"}, "give no band_percent with remove")
	b.refused("set_target_mix", map[string]any{"band_percent": "3"}, "give them again")
	got.Mix = nil
	b.ok("set_target_mix", map[string]any{"twd_percent": "40", "foreign_currency_percent": "25", "crypto_percent": "27.5", "stock_percent": "4.5", "fund_percent": "3", "band_percent": "2.5"}, &got)
	if m := got.Mix; m == nil || m.Band != "2.5" || !m.Shares[2].Off || !m.Shares[4].Off {
		t.Errorf("with a band of 2.5: %+v", m)
	}
	got.Mix = nil
	b.ok("set_target_mix", map[string]any{"twd_percent": "40", "foreign_currency_percent": "25", "crypto_percent": "27.5", "stock_percent": "4.5", "fund_percent": "3"}, &got)
	if got.Mix == nil || fmt.Sprint(*got.Mix) != fmt.Sprint(want) {
		t.Errorf("set again without a band: %+v", got.Mix)
	}
	// Set again, it takes the place of all of the other: the stock is no longer wanted, and is not listed.
	got.Mix = nil
	b.ok("set_target_mix", map[string]any{"twd_percent": "69.5", "crypto_percent": "30.5"}, &got)
	if m := got.Mix; len(m.Shares) != 2 || m.Shares[0].Off || m.Shares[1].Off || m.Shares[1].Move != "-110" {
		t.Errorf("set again: %+v", m)
	}
	b.ok("set_target_mix", map[string]any{"remove": true}, &got)
	worth.Mix, got.Mix = nil, nil
	b.ok("get_net_worth", map[string]any{}, &worth)
	if got.Mix != nil || worth.Mix != nil || b.count(`SELECT count(*) FROM fin_target_mix`) != 0 {
		t.Errorf("taken away: %+v and %+v", got.Mix, worth.Mix)
	}
}

func TestTheInvestmentsAreSetBesideTheMarket(t *testing.T) {
	b := newBooksOfAllKinds(t) // the 14th of November
	b.prices["BTC"] = map[string]string{"2026-10-05": "3000000", "2026-11-14": "3600000"}
	var got recorded
	b.ok("record_trade", asked(map[string]any{
		"date": "2026-10-05", "direction": "buy", "instrument": "BTC", "quantity": "0.01", "account": "海妖", "cash_account": "國泰銀行", "currency": "TWD", "amount": "30000",
	}), &got)
	b.confirm(got.Draft.ID)
	type rate struct {
		Percent    string
		Annualised bool
		Since      string
	}
	type market struct {
		Market  string
		Code    string
		Gap     string `json:"no_benchmark"`
		Without []string
		Held    string `json:"held_value_twd"`
		Value   string `json:"value_twd"`
		PriceOn string `json:"price_of"`
		Lead    string `json:"lead_twd"`
		Own     *rate  `json:"own_return"`
		Return  *rate  `json:"market_return"`
	}
	type held struct {
		Return     *rate
		Benchmarks []market
	}
	said := func(m market) string {
		if m.Gap != "" {
			return fmt.Sprint(m.Market, " ", m.Code, " ", m.Gap, " ", m.Without, " ", m.Held, m.Value, m.Lead, m.Own == nil && m.Return == nil)
		}
		return fmt.Sprint(m.Market, " ", m.Code, " ", m.PriceOn, " ", m.Held, " ", m.Value, " ", m.Lead, " ", *m.Own, " ", *m.Return, " ", m.Without)
	}
	// The coin is beside bitcoin, which it is: the same money is worth the same, and it leads by nothing.
	coins := "crypto BTC 2026-11-14 36000 36000 0 {20 false 2026-10-05} {20 false 2026-10-05} []"
	var out held
	b.ok("get_investments", map[string]any{}, &out)
	if out.Return == nil || out.Return.Percent != "20" || len(out.Benchmarks) != 1 || said(out.Benchmarks[0]) != coins {
		t.Fatalf("the coin alone: %+v", out)
	}
	// A share is beside the market of shares, which has no prices: that is told, with no figures.
	b.ok("add_instrument", map[string]any{"code": "2330", "name": "台積電", "kind": "stock"}, &struct{}{})
	b.prices["2330"] = map[string]string{"2026-10-05": "1000", "2026-11-14": "1200"}
	b.ok("record_trade", asked(map[string]any{
		"date": "2026-10-05", "direction": "buy", "instrument": "2330", "quantity": "10", "account": "海妖", "cash_account": "國泰銀行", "currency": "TWD", "amount": "10000",
	}), &got)
	b.confirm(got.Draft.ID)
	out = held{}
	b.ok("get_investments", map[string]any{}, &out)
	if len(out.Benchmarks) != 2 || said(out.Benchmarks[0]) != "stock 0050 no_prices [] true" || said(out.Benchmarks[1]) != coins {
		t.Fatalf("without the prices of the market of shares: %+v", out.Benchmarks)
	}
	// It went from 50 to 55 since: the 10,000 would be 11,000, and the share is 1,000 ahead.
	b.prices["0050"] = map[string]string{"2026-10-02": "50", "2026-11-13": "55"}
	out = held{}
	b.ok("get_investments", map[string]any{}, &out)
	if len(out.Benchmarks) != 2 || said(out.Benchmarks[0]) != "stock 0050 2026-11-13 12000 11000 1000 {20 false 2026-10-05} {10 false 2026-10-05} []" || said(out.Benchmarks[1]) != coins {
		t.Errorf("beside the markets: %+v", out.Benchmarks)
	}
	// The owner says what the coin had cost: that is not what it was worth, and its market has
	// nothing left to compare; that of the share is as it was.
	b.ok("set_average_cost", map[string]any{"instrument": "BTC", "average_cost": "2500000", "currency": "TWD"}, &struct{}{})
	out = held{}
	b.ok("get_investments", map[string]any{}, &out)
	if out.Return == nil || len(out.Benchmarks) != 2 || said(out.Benchmarks[1]) != "crypto BTC nothing_comparable [BTC] true" || out.Benchmarks[0].Gap != "" {
		t.Errorf("with a cost that was set: %+v", out)
	}
}

func TestAnAccountIsAddedOnceAndHoldsNothing(t *testing.T) {
	b := newBooksOfAllKinds(t)
	type account struct {
		Name, Kind, Institution string
		Closing                 *int `json:"closing_day"`
		Due                     *int `json:"payment_due_day"`
		Added                   bool
		NewInstitution          bool `json:"institution_added"`
	}
	said := func(a account) string {
		day := func(d *int) string {
			if d == nil {
				return "-"
			}
			return fmt.Sprint(*d)
		}
		return fmt.Sprint(a.Name, " ", a.Kind, " of ", a.Institution, " ", day(a.Closing), "/", day(a.Due), " added ", a.Added, " ", a.NewInstitution)
	}
	b.refused("add_account", map[string]any{"name": "國泰證券交割戶", "kind": "bank", "institution": "國泰"}, "there is no institution yet", "new_institution")
	var got account
	b.ok("add_account", map[string]any{"name": " 國泰證券交割戶 ", "kind": "bank", "institution": "國泰", "new_institution": true}, &got)
	if s := said(got); s != "國泰證券交割戶 bank of 國泰 -/- added true true" {
		t.Fatalf("added %s", s)
	}
	// Again, in another case and with other details: it is the one there is, as it is.
	got = account{}
	b.ok("add_account", map[string]any{"name": "國泰 證券交割戶", "kind": "wallet"}, &got)
	if s := said(got); s != "國泰證券交割戶 bank of 國泰 -/- added false false" {
		t.Errorf("again %s", s)
	}
	// A card with its days, of an institution that is new and said to be.
	b.refused("add_account", map[string]any{"name": "玉山卡", "kind": "card", "institution": "玉山", "closing_day": 5, "payment_due_day": 20}, "no institution is called", "國泰")
	got = account{}
	b.ok("add_account", map[string]any{"name": "玉山卡", "kind": "card", "institution": "玉山", "new_institution": true, "closing_day": 5, "payment_due_day": 20}, &got)
	if s := said(got); s != "玉山卡 card of 玉山 5/20 added true true" {
		t.Errorf("a card %s", s)
	}
	// One that no institution keeps.
	got = account{}
	b.ok("add_account", map[string]any{"name": "零錢包", "kind": "cash"}, &got)
	if s := said(got); s != "零錢包 cash of  -/- added true false" {
		t.Errorf("cash %s", s)
	}
	// What the ledger refuses adds nothing, the institution neither.
	b.refused("add_account", map[string]any{"name": "x", "kind": "savings"}, "refused", "invalid account kind")
	b.refused("add_account", map[string]any{"name": " ", "kind": "bank"}, "refused", "name is empty")
	b.refused("add_account", map[string]any{"name": "台新戶頭", "kind": "bank", "institution": "台新", "new_institution": true, "closing_day": 5}, "refused", "only a card")
	b.refused("add_account", map[string]any{"name": "台新卡", "kind": "card", "institution": "台新", "new_institution": true, "payment_due_day": 5}, "refused", "needs a closing day")
	if n := b.count(`SELECT count(*) FROM fin_institution WHERE name = '台新'`); n != 0 {
		t.Errorf("%d institutions were added for accounts that were refused", n)
	}
	b.refused("add_account", map[string]any{"name": "台新戶頭", "kind": "bank", "new_institution": true}, "refused", "needs the name of the institution")
	// An institution that there is, in another case and spacing, is the one: none is added.
	got = account{}
	b.ok("add_account", map[string]any{"name": "玉山活存", "kind": "bank", "institution": " 玉 山 ", "new_institution": true}, &got)
	if s := said(got); s != "玉山活存 bank of 玉山 -/- added true false" {
		t.Errorf("of an institution that there is: %s", s)
	}
	// One that is not there: all that there are are said, not only those that are like it.
	b.ok("add_account", map[string]any{"name": "國泰世華戶頭", "kind": "bank", "institution": "國泰世華銀行", "new_institution": true}, &struct{}{})
	b.refused("add_account", map[string]any{"name": "台新戶頭", "kind": "bank", "institution": "台新銀行"}, "no institution is called", "國泰世華銀行", "玉山", "new_institution")
	// What is archived has its name taken: neither used nor added again.
	if _, err := b.pool.Exec(t.Context(), `UPDATE fin_institution SET archived_at = now() WHERE name = '玉山'`); err != nil {
		t.Fatal(err)
	}
	if _, err := b.pool.Exec(t.Context(), `UPDATE fin_account SET archived_at = now() WHERE name = '玉山活存'`); err != nil {
		t.Fatal(err)
	}
	b.refused("add_account", map[string]any{"name": "玉山外幣", "kind": "bank", "institution": "玉山"}, "refused", "archived")
	b.refused("add_account", map[string]any{"name": "玉山外幣", "kind": "bank", "institution": "玉 山", "new_institution": true}, "refused", "archived")
	b.refused("add_account", map[string]any{"name": "玉山 活存", "kind": "bank"}, "refused", "archived")
	if n := b.count(`SELECT count(*) FROM fin_institution WHERE replace(name, ' ', '') = '玉山'`); n != 1 {
		t.Errorf("%d institutions called 玉山, want the archived one alone", n)
	}
	// It is there for the record tools, and holds nothing until something is recorded.
	var known struct{ Accounts []struct{ Name string } }
	b.ok("bookkeeping_context", map[string]any{}, &known)
	names := make([]string, len(known.Accounts))
	for i, a := range known.Accounts {
		names[i] = a.Name
	}
	if !slices.Contains(names, "國泰證券交割戶") || !slices.Contains(names, "玉山卡") || len(b.balances()) != 0 {
		t.Errorf("the accounts are %v, and hold %v", names, b.balances())
	}
	b.spend("100", map[string]any{"account": "國泰證券交割戶"})
	if got := b.balances(); !slices.Equal(got, []string{"國泰證券交割戶 -100 TWD"}) {
		t.Errorf("after an expense: %v", got)
	}
}

func TestTheOwnerChangesAnAccount(t *testing.T) {
	b := newBooks(t)
	type account struct {
		Name, Kind    string
		ClosingDay    *int `json:"closing_day"`
		PaymentDueDay *int `json:"payment_due_day"`
		Archived      bool
	}
	said := func(a account) string {
		day := func(d *int) string {
			if d == nil {
				return "-"
			}
			return fmt.Sprint(*d)
		}
		return fmt.Sprintf("%s %s %s/%s %t", a.Name, a.Kind, day(a.ClosingDay), day(a.PaymentDueDay), a.Archived)
	}
	b.ok("add_account", map[string]any{"name": "舊錢包", "kind": "wallet"}, &struct{}{})
	b.spend("100", nil)

	// One change a call, of an account that there is.
	for _, bad := range []map[string]any{
		{"account": "國泰Cube 信用卡"},
		{"account": "國泰Cube 信用卡", "new_name": "Cube", "archive": true},
		{"account": "國泰Cube 信用卡", "new_name": "Cube", "closing_day": 5},
		{"account": "國泰Cube 信用卡", "closing_day": 5, "clear_days": true},
		{"account": "國泰Cube 信用卡", "clear_days": true, "archive": true},
		{"account": "國泰Cube 信用卡", "new_name": "  "},
	} {
		b.refused("change_account", bad, "refused", "exactly one")
	}
	b.refused("change_account", map[string]any{"account": "沒有這個", "archive": true}, "no account is called")

	// Its name: the transactions it has are under the new one, and the old one is free.
	var got account
	b.ok("change_account", map[string]any{"account": "國泰cube信用卡", "new_name": " Cube 卡 "}, &got)
	if s := said(got); s != "Cube 卡 card -/- false" {
		t.Errorf("renamed: %s", s)
	}
	if held := b.balances(); !slices.Equal(held, []string{"Cube 卡 -100 TWD"}) {
		t.Errorf("after the name changed the accounts hold %v", held)
	}
	b.refused("change_account", map[string]any{"account": "國泰Cube 信用卡", "archive": true}, "no account is called")
	// A name that another has, in another spelling too, is refused, and its own in another spelling is not.
	b.refused("change_account", map[string]any{"account": "Cube 卡", "new_name": "舊 錢包"}, "refused", "already exists")
	b.ok("change_account", map[string]any{"account": "Cube 卡", "new_name": "CUBE卡"}, &got)
	if got.Name != "CUBE卡" {
		t.Errorf("renamed to another spelling of its own name: %s", got.Name)
	}

	// The days of a card, which only a card has.
	b.ok("change_account", map[string]any{"account": "CUBE卡", "closing_day": 3, "payment_due_day": 18}, &got)
	if s := said(got); s != "CUBE卡 card 3/18 false" {
		t.Errorf("the days: %s", s)
	}
	// The day that is not given stays as it is.
	b.ok("change_account", map[string]any{"account": "CUBE卡", "closing_day": 5}, &got)
	if s := said(got); s != "CUBE卡 card 5/18 false" {
		t.Errorf("the closing day alone: %s", s)
	}
	b.ok("change_account", map[string]any{"account": "CUBE卡", "payment_due_day": 20}, &got)
	if s := said(got); s != "CUBE卡 card 5/20 false" {
		t.Errorf("the payment due day alone: %s", s)
	}
	got = account{}
	b.ok("change_account", map[string]any{"account": "CUBE卡", "clear_days": true}, &got)
	if s := said(got); s != "CUBE卡 card -/- false" {
		t.Errorf("the days cleared: %s", s)
	}
	b.refused("change_account", map[string]any{"account": "CUBE卡", "payment_due_day": 18}, "refused")
	b.refused("change_account", map[string]any{"account": "CUBE卡", "closing_day": 32}, "refused")
	b.refused("change_account", map[string]any{"account": "舊錢包", "closing_day": 5}, "refused", "card")

	// One that holds something is not archived, and the refusal says what it holds.
	b.refused("change_account", map[string]any{"account": "CUBE卡", "archive": true}, "still holds", "-100 TWD", "record_transfer")
	// Nor one that a draft moves: confirmed after, it would hold what nothing can take out.
	var draft recorded
	b.ok("record_expense", expense(map[string]any{"account": "舊錢包", "lines": []map[string]any{{"category": "午餐", "amount": "30"}}}), &draft)
	b.refused("change_account", map[string]any{"account": "舊錢包", "archive": true}, "still holds", "a draft that moves it")
	b.ok("discard_draft", map[string]any{"id": draft.Draft.ID}, &struct{}{})
	// An account that the import made transactions of keeps its name: the import knows it by that.
	b.ok("add_account", map[string]any{"name": "匯入的戶頭", "kind": "bank"}, &struct{}{})
	if _, err := b.pool.Exec(t.Context(), `UPDATE fin_transaction SET inbox_item_id = NULL WHERE id IN
		(SELECT transaction_id FROM fin_posting p JOIN fin_account a ON a.id = p.account_id WHERE a.name = 'CUBE卡')`); err != nil {
		t.Fatal(err)
	}
	b.refused("change_account", map[string]any{"account": "CUBE卡", "new_name": "新卡"}, "not recorded with these tools", "cannot be renamed or archived")
	// Nor is it archived, emptied or not: the import does not run while it is.
	if _, err := b.pool.Exec(t.Context(), `UPDATE fin_transaction SET status = 'void', voided_at = now() WHERE inbox_item_id IS NULL`); err != nil {
		t.Fatal(err)
	}
	b.refused("change_account", map[string]any{"account": "CUBE卡", "archive": true}, "not recorded with these tools", "cannot be renamed or archived")
	b.ok("change_account", map[string]any{"account": "CUBE卡", "closing_day": 7}, &struct{}{})
	b.ok("change_account", map[string]any{"account": "匯入的戶頭", "new_name": "新戶頭"}, &struct{}{})
	got = account{}
	b.ok("change_account", map[string]any{"account": "舊錢包", "archive": true}, &got)
	if s := said(got); s != "舊錢包 wallet -/- true" {
		t.Errorf("archived: %s", s)
	}
	// It is gone from what the record tools can name, and its name stays taken.
	b.refused("record_expense", expense(map[string]any{"account": "舊錢包"}), "no account is called")
	b.refused("change_account", map[string]any{"account": "舊錢包", "new_name": "新錢包"}, "no account is called")
	b.refused("change_account", map[string]any{"account": "新戶頭", "new_name": "舊錢包"}, "refused", "already exists")
	if n := b.count(`SELECT count(*) FROM fin_account WHERE archived_at IS NOT NULL`); n != 1 {
		t.Errorf("%d accounts are archived, want the wallet alone", n)
	}
	// Once the owner has retired the import, no account is known by its name any more: the
	// one of the import is renamed, and archived, as it holds nothing.
	b.retire()
	b.ok("change_account", map[string]any{"account": "CUBE卡", "new_name": "新卡"}, &struct{}{})
	got = account{}
	b.ok("change_account", map[string]any{"account": "新卡", "archive": true}, &got)
	if !got.Archived {
		t.Errorf("the account of the import after the import was retired: %s", said(got))
	}
}
