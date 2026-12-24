package cmd_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/fx"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	financerate "github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
)

// fakeHistory has the prices of each code by day.
type fakeHistory map[string]map[string]string

func (f fakeHistory) Prices(_ context.Context, i financerate.Instrument, from, to time.Time) ([]financerate.Rate, error) {
	prices, ok := f[i.Code]
	if !ok {
		return nil, financerate.ErrNoSource
	}
	var out []financerate.Rate
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		if p, ok := prices[d.Format(time.DateOnly)]; ok {
			out = append(out, financerate.Rate{Value: dec(p), On: d})
		}
	}
	return out, nil
}

func historyOption(f fakeHistory) fx.Option {
	return fx.Provide(func() financerate.History { return f })
}

func TestNetWorthIsExplainedByWhereItCameFromThroughTheRealUseCases(t *testing.T) {
	prices := fakeHistory{
		"USD": {"2026-09-30": "30", "2026-10-05": "31", "2026-10-30": "32", "2026-11-13": "33"},
		"BTC": {"2026-10-05": "1000", "2026-10-31": "1500", "2026-11-02": "1600", "2026-11-14": "1200"},
	}
	w := newSpendingWorld(t, prices) // three accounts have 100,000 each from the 1st of October; today is the 14th of November
	ctx := context.Background()
	at := func(on time.Time) usecase.RecordDetails {
		d := w.details(w.key())
		d.OccurredOn = on
		return d
	}
	done := func(tx usecase.Transaction, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		w.confirm(t, tx)
	}
	recorded := func(out usecase.RecordOutput, err error) { t.Helper(); done(out.Transaction, err) }
	btc, err := w.CreateInstrument.CreateInstrument(ctx, usecase.CreateInstrumentInput{Code: "BTC", Name: "Bitcoin", Kind: "crypto", Decimals: 8})
	if err != nil {
		t.Fatal(err)
	}
	twd, oct, nov := model.BaseCurrencyID, dateOn(2026, time.October, 5), dateOn(2026, time.November, 2)

	recorded(w.RecordExchange.RecordExchange(ctx, usecase.RecordExchangeInput{
		RecordDetails: at(oct), FromAccountID: w.bank, FromInstrumentID: twd, FromAmount: dec("3200"),
		ToAccountID: w.bank, ToInstrumentID: w.usd, ToAmount: dec("100"),
	}))
	trade := func(on time.Time, direction, quantity, amount string) {
		t.Helper()
		recorded(w.RecordTrade.RecordTrade(ctx, usecase.RecordTradeInput{
			RecordDetails: at(on), Direction: direction, AccountID: w.wallet, InstrumentID: btc.ID, Quantity: dec(quantity),
			CashAccountID: w.bank, CurrencyID: w.usd, Amount: dec(amount),
		}))
	}
	trade(oct, "buy", "2", "60")
	trade(nov, "sell", "1", "50")
	w.spend(oct, &w.home, nil, w.cash, w.food, "500")
	fix, err := w.Reconcile.Reconcile(ctx, usecase.ReconcileInput{RecordDetails: at(nov), AccountID: w.wallet, InstrumentID: btc.ID, ActualBalance: dec("1.5")})
	if err != nil {
		t.Fatal(err)
	}
	done(*fix.Transaction, nil)
	recorded(w.RecordReward.RecordReward(ctx, usecase.RecordRewardInput{RecordDetails: at(nov), AccountID: w.card, InstrumentID: twd, Amount: dec("20")}))
	w.expense(nov, &w.home, nil, w.cash, w.food, "99999") // a draft

	out, err := w.GetNetWorth.GetNetWorth(ctx, usecase.GetNetWorthInput{Composition: true})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, m := range out.Months {
		c := m.Change
		if c == nil {
			t.Fatalf("%s: no change, missing %v", m.Month, m.Missing)
		}
		lines = append(lines, fmt.Sprintf("%s %s: total %s income %s rewards %s expense %s investment %s fx %s opening %s correction %s",
			m.Day.Format("01-02"), m.Total, c.Total, c.Income, c.Rewards, c.Expense, c.Investment, c.FX, c.Opening, c.Correction))
		if sum := c.Income.Add(c.Rewards).Sub(c.Expense).Add(c.Investment).Add(c.FX).Add(c.Opening).Add(c.Correction); !sum.Equal(c.Total) {
			t.Errorf("%s: the parts add up to %s, not %s", m.Month, sum, c.Total)
		}
	}
	// October: 3,200 became 100 dollars, worth 3,100 then; 60 of them (1,860) bought 2 BTC, worth
	// 3,000 at its end; the 40 that are left are worth 1,280, and not 1,240.
	// November: one BTC went for 50 dollars at 32, the last rate; half a BTC was found, at 1,600;
	// 1.5 BTC are 1,800 today; the 90 dollars are 2,970, of which 1,600 were put in.
	if want := []string{
		"10-31 300580: total 300580 income 0 rewards 0 expense 500 investment 1140 fx -60 opening 300000 correction 0",
		"11-14 301090: total 510 income 0 rewards 20 expense 0 investment -400 fx 90 opening 0 correction 800",
	}; !slices.Equal(lines, want) {
		t.Errorf("months:\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if !out.Total.Equal(dec("301090")) || len(out.Lines) != 3 || out.Lines[2].InstrumentID != btc.ID || !out.Lines[2].Value.Equal(dec("1800")) {
		t.Errorf("today %s of %+v", out.Total, out.Lines)
	}
	// What it is made of, three ways: the cash has 99,500, the bank 96,800 and 90 dollars at 33,
	// the wallet 100,000 and the 1.5 BTC, and the card the reward. No account has an institution.
	var classes, kinds, institutions []string
	for _, s := range out.Classes {
		classes = append(classes, fmt.Sprint(s.Class, " ", s.Value, " ", *s.Percent))
	}
	for _, s := range out.AccountKinds {
		kinds = append(kinds, fmt.Sprint(s.AccountKind, " ", s.Value, " ", *s.Percent))
	}
	for _, s := range out.Institutions {
		institutions = append(institutions, fmt.Sprint(s.InstitutionID, " ", s.Dealings, " ", s.Value, " ", *s.Percent))
	}
	if want := []string{"base 296320 98.4", "foreign 2970 1", "crypto 1800 0.6"}; !slices.Equal(classes, want) {
		t.Errorf("by what is held: %v, want %v", classes, want)
	}
	if want := []string{"wallet 101800 33.8", "bank 99770 33.1", "cash 99500 33", "card 20 0"}; !slices.Equal(kinds, want) {
		t.Errorf("by kind of account: %v, want %v", kinds, want)
	}
	if want := []string{"<nil> false 301090 100"}; !slices.Equal(institutions, want) {
		t.Errorf("by institution: %v, want %v", institutions, want)
	}
	if p := out.Lines[2].Percent; p == nil || !p.Equal(dec("0.6")) {
		t.Errorf("the bitcoin is %v of it, want 0.6", p)
	}
	// The two cost 60 dollars at 31; one of them, 930 of cost, went for 1,600, and the half that was
	// found keeps the average.
	held, err := w.GetInvestments.GetInvestments(ctx)
	if err != nil || len(held.Investments) != 1 || held.Incomplete {
		t.Fatalf("investments %+v, %v", held, err)
	}
	if i := held.Investments[0]; fmt.Sprint(i.Quantity, i.Cost, i.AverageCost, i.Realised, i.Value, i.Unrealised) != "1.5 1395 930 670 1800 405" {
		t.Errorf("bitcoin: %s for %s, realised %s, worth %s, %s over", i.Quantity, i.Cost, i.Realised, i.Value, i.Unrealised)
	}
	// 1,860 went in on the 5th of October; on the 2nd of November the half that was found came in
	// at the average, 465, and 1,600 came out; 1,800 are left. 1,075 were gained on the 2,325 that
	// were in at most, what came in on a day being in before what went out, and 40 days are not
	// made into a rate of a year.
	for name, r := range map[string]*usecase.InvestmentReturn{"the bitcoin": held.Investments[0].Return, "all": held.Return} {
		if r == nil || fmt.Sprint(r.Percent, " ", r.Annualised, " ", r.Since.Format(time.DateOnly)) != "46.2 false 2026-10-05" {
			t.Errorf("the return of %s is %+v", name, r)
		}
	}
	if on := out.Lines[1].PriceOn; !on.Equal(dateOn(2026, time.November, 13)) {
		t.Errorf("the dollar has the rate of %s, want the last one", on)
	}

	if fmt.Sprint(held.Cost, held.Value, held.Unrealised, held.Realised) != "1395 1800 405 670" {
		t.Errorf("in all: %+v", held)
	}
	// Without its price the BTC is named and left out, and nothing is explained by guessing.
	bitcoin := prices["BTC"]
	delete(prices, "BTC")
	out, err = w.GetNetWorth.GetNetWorth(ctx, usecase.GetNetWorthInput{Months: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Total.Equal(dec("299290")) || len(out.Months) != 1 || out.Months[0].Change != nil || !slices.Equal(out.Months[0].Missing, []string{"BTC"}) || out.Lines[2].Value != nil {
		t.Errorf("without a price: %+v", out)
	}
	// A price of two weeks ago is one, and an older one is not.
	prices["BTC"] = map[string]string{"2026-10-31": "1000"}
	if out, _ = w.GetNetWorth.GetNetWorth(ctx, usecase.GetNetWorthInput{Months: 1}); out.Lines[2].Value == nil {
		t.Error("a price of 14 days ago is not used")
	}
	prices["BTC"] = map[string]string{"2026-10-30": "1000"}
	if out, _ = w.GetNetWorth.GetNetWorth(ctx, usecase.GetNetWorthInput{Months: 1}); out.Lines[2].Value != nil {
		t.Error("a price of 15 days ago is used")
	}

	prices["BTC"] = bitcoin
	// One that has no price keeps what is known of it, and one whose cost needs a rate that is
	// missing has none. A purchase that is a draft is no purchase.
	other := func(code string) uuid.UUID {
		t.Helper()
		i, err := w.CreateInstrument.CreateInstrument(ctx, usecase.CreateInstrumentInput{Code: code, Name: code, Kind: "stock", Decimals: 2})
		if err != nil {
			t.Fatal(err)
		}
		return i.ID
	}
	buy := func(on time.Time, instrument, currency uuid.UUID) usecase.Transaction {
		t.Helper()
		out, err := w.RecordTrade.RecordTrade(ctx, usecase.RecordTradeInput{
			RecordDetails: at(on), Direction: "buy", AccountID: w.wallet, InstrumentID: instrument, Quantity: dec("1"),
			CashAccountID: w.bank, CurrencyID: currency, Amount: dec("10"),
		})
		if err != nil {
			t.Fatal(err)
		}
		return out.Transaction
	}
	stock, foreign := other("STOCK"), other("FOREIGN")
	w.confirm(t, buy(nov, stock, twd))
	w.confirm(t, buy(dateOn(2026, time.September, 1), foreign, w.usd))
	buy(nov, btc.ID, twd)
	held, err = w.GetInvestments.GetInvestments(ctx)
	if err != nil || !held.Incomplete || fmt.Sprint(held.Cost, held.Value, held.Unrealised, held.Realised) != "1395 1800 405 670" {
		t.Fatalf("with two that are not known: %+v, %v", held, err)
	}
	for _, i := range held.Investments {
		switch i.InstrumentID {
		case btc.ID:
			if !i.Quantity.Equal(dec("1.5")) {
				t.Errorf("%s BTC, and a draft is none", i.Quantity)
			}
		case stock:
			if i.Cost == nil || !i.Cost.Equal(dec("10")) || i.Realised == nil || i.Value != nil || i.Unrealised != nil {
				t.Errorf("the one without a price: %+v", i)
			}
		case foreign:
			if i.Cost != nil || i.Realised == nil || !i.Realised.IsZero() || i.AverageCost != nil || i.Unrealised != nil {
				t.Errorf("the one without a rate: %+v", i)
			}
		}
	}
}
