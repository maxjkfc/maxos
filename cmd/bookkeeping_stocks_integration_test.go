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
