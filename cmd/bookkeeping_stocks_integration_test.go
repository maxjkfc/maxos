package cmd_test

import (
	"context"
	"testing"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// TestAStockFromItsPurchaseToItsDividends: a stock is added, bought, split, pays a dividend in
// cash and one in shares, and is sold in part. The day is the 14th of November.
func TestAStockFromItsPurchaseToItsDividends(t *testing.T) {
	b := newBooksOfAllKinds(t)
	ctx := context.Background()
	b.prices["0050"] = map[string]string{"2026-11-02": "180", "2026-11-13": "50"}
	record := func(tool string, more map[string]any) recorded {
		t.Helper()
		var got recorded
		b.ok(tool, asked(more), &got)
		b.confirm(got.Draft.ID)
		return got
	}
	b.refused("record_share_change", asked(map[string]any{"instrument": "0050", "account": "海妖", "change": "300"}), `no instrument is called "0050"`)
	b.ok("add_instrument", map[string]any{"code": "0050", "name": "元大台灣50", "kind": "stock"}, &struct{}{})
	b.ok("add_instrument", map[string]any{"code": "AAPL", "name": "Apple", "kind": "stock"}, &struct{}{})
	places := map[string]int{}
	list := made(b.ledger.ListInstruments.ListInstruments(ctx, usecase.ListInstrumentsInput{}))
	for _, i := range list.Instruments {
		places[i.Code] = i.Decimals
	}
	if places["0050"] != 0 || places["AAPL"] != 6 {
		t.Errorf("the places are %v, want none of a share of Taiwan and six of another", places)
	}

	buy := map[string]any{
		"date": "2026-11-02", "direction": "buy", "instrument": "0050", "quantity": "100", "account": "海妖", "cash_account": "國泰銀行", "currency": "TWD", "amount": "18000",
	}
	record("record_trade", buy)
	buy["quantity"] = "0.5"
	b.refused("record_trade", asked(buy), "decimal")
	record("record_share_change", map[string]any{"date": "2026-11-04", "instrument": "0050", "account": "海妖", "change": "300"}) // 1 into 4
	record("record_share_change", map[string]any{"date": "2026-11-05", "instrument": "0050", "account": "海妖", "change": "50"})  // a stock dividend
	paid := record("record_income", map[string]any{
		"date": "2026-11-06", "account": "國泰銀行", "currency": "TWD", "lines": []map[string]any{{"category": "薪水", "amount": "270"}}, "dividend_of": "0050",
	})
	if paid.Draft.DividendOf != "0050" {
		t.Errorf("the draft says it is the dividend of %q", paid.Draft.DividendOf)
	}
	var waits recorded // a draft is no dividend yet
	b.ok("record_income", asked(map[string]any{
		"account": "國泰銀行", "currency": "TWD", "lines": []map[string]any{{"category": "薪水", "amount": "999"}}, "dividend_of": "0050",
	}), &waits)
	record("record_trade", map[string]any{
		"date": "2026-11-09", "direction": "sell", "instrument": "0050", "quantity": "45", "account": "海妖", "cash_account": "國泰銀行", "currency": "TWD", "amount": "2250",
	})

	var held struct {
		Dividends   string `json:"dividends_twd"`
		Realised    string `json:"realised_gain_twd"`
		Investments []struct {
			Code, Quantity string
			Average        string `json:"average_cost_twd"`
			Value          string `json:"value_twd"`
			Gain           string `json:"unrealised_gain_twd"`
			Dividends      string `json:"dividends_twd"`
		}
	}
	b.ok("get_investments", map[string]any{}, &held)
	// 18,000 of 450 shares is 40 each: 45 of them were sold for 50, and 405 are worth 50.
	if len(held.Investments) != 1 || held.Realised != "450" || held.Dividends != "270" {
		t.Fatalf("investments %+v", held)
	}
	if i := held.Investments[0]; i.Quantity != "405" || i.Average != "40" || i.Value != "20250" || i.Gain != "4050" || i.Dividends != "270" {
		t.Errorf("0050 is %+v", i)
	}

	// The last close is six days before the 8th, which a price of crypto may not be.
	var charged recorded
	b.ok("record_trade", asked(map[string]any{
		"date": "2026-11-08", "direction": "buy", "instrument": "0050", "quantity": "1", "account": "海妖", "cash_account": "國泰銀行", "currency": "TWD", "amount": "50",
		"fees": []map[string]any{{"account": "海妖", "currency": "0050", "amount": "1", "category": "手續費"}},
	}), &charged)
	b.ok("discard_draft", map[string]any{"id": charged.Draft.ID}, &struct{}{})

	b.refused("record_income", asked(map[string]any{
		"account": "國泰銀行", "currency": "TWD", "lines": []map[string]any{{"category": "薪水", "amount": "1"}}, "dividend_of": "USD",
	}), "refused", "currency")
	b.refused("record_share_change", asked(map[string]any{"instrument": "0050", "account": "海妖", "change": "0"}), "refused")
	b.refused("record_share_change", asked(map[string]any{"instrument": "USDT", "account": "海妖", "change": "1"}), "refused", "currency")

	// The list of the instrument has all of it, the dividend in cash too.
	id := list.Instruments[0].ID
	for _, i := range list.Instruments {
		if i.Code == "0050" {
			id = i.ID
		}
	}
	listed := made(b.ledger.ListTransactions.ListTransactions(ctx, usecase.ListTransactionsInput{InstrumentID: &id}))
	if n := len(listed.Transactions); n != 6 {
		t.Errorf("%d transactions of 0050, want the two trades, the two changes and the two dividends", n)
	}
	// What it gained is in the review of the month as an investment, and the change of the shares
	// is nothing that was earned.
	var review struct {
		Income   string `json:"income_twd"`
		NetWorth struct {
			Investment string `json:"of_investments_twd"`
		} `json:"net_worth"`
	}
	b.ok("get_monthly_review", map[string]any{"month": "2026-11"}, &review)
	if review.Income != "270" || review.NetWorth.Investment != "4500" {
		t.Errorf("the review says %+v, want 270 of income and 450 and 4,050 of investments", review)
	}
}

// TestTheDividendsOfWhatIsNotHeld: what paid a dividend is listed, whether the ledger has shares of
// it or not, since the first of them; one that is taken back counts no more.
func TestTheDividendsOfWhatIsNotHeld(t *testing.T) {
	b := newBooksOfAllKinds(t)
	ctx := context.Background()
	b.prices["00679B"] = map[string]string{"2026-11-13": "27"}
	b.ok("add_instrument", map[string]any{"code": "00679b", "name": "元大美債20年", "kind": "stock"}, &struct{}{})
	list := made(b.ledger.ListInstruments.ListInstruments(ctx, usecase.ListInstrumentsInput{}))
	for _, i := range list.Instruments {
		if i.Code == "00679B" && i.Decimals != 0 {
			t.Errorf("a code of Taiwan in small letters has %d places", i.Decimals)
		}
	}
	dividend := func(day, amount string) string {
		t.Helper()
		var got recorded
		b.ok("record_income", asked(map[string]any{
			"date": day, "account": "國泰銀行", "currency": "TWD", "lines": []map[string]any{{"category": "薪水", "amount": amount}}, "dividend_of": "00679B",
		}), &got)
		b.confirm(got.Draft.ID)
		return got.Draft.ID
	}
	first := dividend("2026-08-03", "100")
	dividend("2026-11-03", "20")
	dividend("2026-11-15", "7") // has not come
	read := func() usecase.GetInvestmentsOutput { return made(b.invested.GetInvestments(ctx)) }
	got := read()
	if len(got.Investments) != 1 || got.Dividends.String() != "120" || got.Incomplete {
		t.Fatalf("investments %+v", got)
	}
	if i := got.Investments[0]; !i.Quantity.IsZero() || i.Dividends.String() != "120" || i.Since != dateOn(2026, 8, 3) {
		t.Errorf("listed %+v", i)
	}
	b.ok("void_transaction", map[string]any{"id": first}, &struct{}{})
	if got = read(); got.Dividends.String() != "20" || got.Investments[0].Since != dateOn(2026, 11, 3) {
		t.Errorf("without the first %+v", got)
	}

	var bought recorded
	for _, on := range []string{"2026-10-05", "2026-10-12"} {
		b.ok("record_trade", asked(map[string]any{
			"date": on, "direction": "buy", "instrument": "00679B", "quantity": "10", "account": "海妖", "cash_account": "國泰銀行", "currency": "TWD", "amount": "270",
		}), &bought)
		b.confirm(bought.Draft.ID)
	}
	if got = read(); len(got.Investments) != 1 || got.Investments[0].Since != dateOn(2026, 10, 5) || got.Investments[0].Quantity.String() != "20" {
		t.Errorf("once there are shares %+v", got.Investments)
	}
}
