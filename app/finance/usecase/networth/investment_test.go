package networth_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/networth"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

// investments answers the reads that the investments make.
type investments struct {
	repo.TransactionRepo
	postings  []model.InvestmentPosting
	dividends []model.Dividend
}

func (i *investments) InvestmentPostings(context.Context, time.Time) ([]model.InvestmentPosting, error) {
	return i.postings, nil
}

func (i *investments) Dividends(context.Context, time.Time) ([]model.Dividend, error) {
	return i.dividends, nil
}

type costs struct {
	repo.CostBasisRepo
	bases []model.CostBasis
}

func (c costs) List(context.Context, time.Time) ([]model.CostBasis, error) { return c.bases, nil }

func dayOf(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

// portfolio is what was done with the stock (2330, 100 today), the fund (which has no price) and
// the coin (BTC, 500 today).
type portfolio struct {
	investments investments
	costs       costs
	n           int
	// prices are those that are asked, and marketPrices when nil.
	prices rate.History
}

// euro is a currency that has no rate.
var euro = id(6)

// trade buys the quantity for the amount, or with a quantity below nothing sells it.
func (p *portfolio) trade(day string, instrument uuid.UUID, quantity, amount string) {
	p.tradeIn(model.BaseCurrencyID, day, instrument, quantity, amount)
}

// tradeIn is a trade that is paid in the currency.
func (p *portfolio) tradeIn(currency uuid.UUID, day string, instrument uuid.UUID, quantity, amount string) {
	p.n++
	q, a := decimal.RequireFromString(quantity), decimal.RequireFromString(amount)
	if q.IsNegative() {
		a = a.Neg()
	}
	tx := uuid.NewSHA1(uuid.Nil, fmt.Append(nil, p.n))
	// A posting says where it went: what came in is below nothing.
	p.investments.postings = append(p.investments.postings,
		model.InvestmentPosting{TransactionID: tx, Day: dayOf(day), Kind: model.KindTrade, Book: model.BookConversion, InstrumentID: instrument, Quantity: q.Neg()},
		model.InvestmentPosting{TransactionID: tx, Day: dayOf(day), Kind: model.KindTrade, Book: model.BookConversion, InstrumentID: currency, Quantity: a})
}

// found is a quantity that a reconciliation found, or with a quantity below nothing missed.
func (p *portfolio) found(day string, instrument uuid.UUID, quantity string) {
	p.investments.postings = append(p.investments.postings, model.InvestmentPosting{
		Day: dayOf(day), Kind: model.KindReconciliation, Book: model.BookAdjustment, InstrumentID: instrument, Quantity: decimal.RequireFromString(quantity).Neg(),
	})
}

func (p *portfolio) dividend(day string, instrument uuid.UUID, amount string) {
	p.investments.dividends = append(p.investments.dividends, model.Dividend{InstrumentID: instrument, Day: dayOf(day), Amount: decimal.RequireFromString(amount)})
}

func (p *portfolio) cost(day string, instrument uuid.UUID, unit string) {
	p.costs.bases = append(p.costs.bases, model.CostBasis{InstrumentID: instrument, AsOf: dayOf(day), UnitCost: decimal.RequireFromString(unit)})
}

func (p *portfolio) read(t *testing.T) usecase.GetInvestmentsOutput {
	t.Helper()
	var prices rate.History = marketPrices
	if p.prices != nil {
		prices = p.prices
	}
	out, err := networth.New(&p.investments, nil, newBook().instruments, p.costs, nil, nil, nil, prices, clockAt(today)).GetInvestments(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func returned(r *usecase.InvestmentReturn) string {
	if r == nil {
		return "none"
	}
	return fmt.Sprint(r.Percent, " ", r.Annualised, " ", r.Since.Format(time.DateOnly))
}

// want is the return of the payments, each a day and an amount, and of the value today.
func want(t *testing.T, closed bool, value string, payments ...string) string {
	t.Helper()
	var paid []model.Payment
	for i := 0; i < len(payments); i += 2 {
		paid = append(paid, model.Payment{Day: dayOf(payments[i]), Amount: decimal.RequireFromString(payments[i+1])})
	}
	r, ok := model.ReturnOf(paid, decimal.RequireFromString(value), today, closed)
	if !ok {
		t.Fatalf("no return of %v", payments)
	}
	return returned(&usecase.InvestmentReturn{Percent: r.Percent, Annualised: r.Annualised, Since: r.Since})
}

func of(out usecase.GetInvestmentsOutput, instrument uuid.UUID) *usecase.InvestmentReturn {
	for _, i := range out.Investments {
		if i.InstrumentID == instrument {
			return i.Return
		}
	}
	return nil
}

func TestDividendsAreMoneyThatCameOutOfAnInvestment(t *testing.T) {
	// Ten shares for 800, which are worth 1,000 today, the 14th of November 2026.
	p := &portfolio{}
	p.trade("2025-01-02", stock, "10", "800")
	p.dividend("2024-12-01", stock, "50") // before anything was paid for it: of shares that are not recorded
	p.dividend("2025-07-01", stock, "40")
	p.dividend("2026-07-01", stock, "30")
	out := p.read(t)
	if got, want := returned(of(out, stock)), want(t, false, "1000", "2025-01-02", "800", "2025-07-01", "-40", "2026-07-01", "-30"); got != want {
		t.Errorf("with two dividends: %s, want %s", got, want)
	}
	if without := want(t, false, "1000", "2025-01-02", "800"); returned(of(out, stock)) == without {
		t.Errorf("the dividends change nothing: %s", without)
	}
	if returned(out.Return) != returned(of(out, stock)) || out.Dividends.String() != "120" {
		t.Errorf("all together: %s, with %s of dividends", returned(out.Return), out.Dividends)
	}

	// The owner says what they had cost on the 1st of January 2026: it begins there, with the
	// dividends after that day.
	p.cost("2026-01-01", stock, "90")
	p.dividend("2026-01-01", stock, "7")
	if got, want := returned(of(p.read(t), stock)), want(t, false, "1000", "2026-01-01", "900", "2026-07-01", "-30"); got != want {
		t.Errorf("from the day of a cost that was set: %s, want %s", got, want)
	}

	// All of them are sold, and a last dividend comes after: it ends with that.
	p = &portfolio{}
	p.trade("2025-01-02", stock, "10", "800")
	p.trade("2025-09-01", stock, "-10", "900")
	p.dividend("2025-10-01", stock, "20")
	if got, want := returned(of(p.read(t), stock)), want(t, true, "0", "2025-01-02", "800", "2025-09-01", "-900", "2025-10-01", "-20"); got != want {
		t.Errorf("sold, with a dividend after: %s, want %s", got, want)
	}
}

func TestPuttingAMissedTransferRightChangesNoReturn(t *testing.T) {
	// Ten shares for 800 are worth 1,000 today. They were moved to another account, which nobody
	// recorded: one account lacks them and the other has them, and each is put right.
	for _, bought := range []string{"2025-01-02", "2026-01-02"} {
		none := &portfolio{}
		none.trade(bought, stock, "10", "800")
		want := returned(of(none.read(t), stock))
		for name, days := range map[string][2]string{
			"both on one day":   {"2026-06-01", "2026-06-01"},
			"the missing first": {"2026-06-01", "2026-06-02"},
			"the found first":   {"2026-06-02", "2026-06-01"},
		} {
			p := &portfolio{}
			p.trade(bought, stock, "10", "800")
			p.found(days[1], stock, "10")
			p.found(days[0], stock, "-10")
			out := p.read(t)
			if got := returned(of(out, stock)); got != want || returned(out.Return) != want {
				t.Errorf("bought on %s, %s: %s, and all together %s, want %s", bought, name, got, returned(out.Return), want)
			}
		}
	}
}

func TestTheReturnOfAllIsOnlyToldWhenThatOfEachIs(t *testing.T) {
	stockAlone := func() *portfolio {
		p := &portfolio{}
		p.trade("2025-01-02", stock, "10", "800")
		return p
	}
	alone := want(t, false, "1000", "2025-01-02", "800")

	// With the coin, which is worth 500 and cost 400: both are in it.
	p := stockAlone()
	p.trade("2026-03-01", coin, "1", "400")
	out := p.read(t)
	if got, want := returned(out.Return), want(t, false, "1500", "2025-01-02", "800", "2026-03-01", "400"); got != want || got == alone {
		t.Errorf("two holdings: %s, want %s", got, want)
	}
	// One that was sold is still in it, and ends nothing while the other is held.
	p.trade("2026-04-01", coin, "-1", "450")
	if got, want := returned(p.read(t).Return), want(t, false, "1000", "2025-01-02", "800", "2026-03-01", "400", "2026-04-01", "-450"); got != want {
		t.Errorf("with one that was sold: %s, want %s", got, want)
	}

	for name, more := range map[string]func(p *portfolio){
		"one without a price":                   func(p *portfolio) { p.trade("2026-03-01", fund, "3", "300") },
		"one whose cost was set to nothing":     func(p *portfolio) { p.trade("2026-03-01", coin, "1", "400"); p.cost("2026-03-02", coin, "0") },
		"one that was sold before it was there": func(p *portfolio) { p.trade("2026-03-01", coin, "-1", "450") },
		"one that was bought and sold at a rate that is missing": func(p *portfolio) {
			p.tradeIn(euro, "2026-03-01", coin, "1", "10")
			p.tradeIn(euro, "2026-04-01", coin, "-1", "12")
		},
		"one that is held and was bought at a rate that is missing": func(p *portfolio) { p.tradeIn(euro, "2026-03-01", coin, "1", "10") },
	} {
		p := stockAlone()
		more(p)
		out := p.read(t)
		if out.Return != nil || returned(of(out, stock)) != alone {
			t.Errorf("with %s: all together %s, and the stock %s, want none and %s", name, returned(out.Return), returned(of(out, stock)), alone)
		}
		for _, i := range out.Investments {
			if i.InstrumentID != stock && i.Return != nil {
				t.Errorf("with %s: it has a return of %s", name, returned(i.Return))
			}
		}
	}

	// What was sold before it was recorded and bought back later is paid for when it is bought:
	// 50 were gained on 400.
	p = stockAlone()
	p.trade("2026-03-01", coin, "-1", "450")
	p.trade("2026-04-01", coin, "1", "400")
	out = p.read(t)
	if got := returned(of(out, coin)); got != "12.5 false 2026-03-01" || out.Return == nil {
		t.Errorf("sold before it was bought: %s, and all together %s", got, returned(out.Return))
	}

	// One that was bought and sold on one day, at a gain, has a return and takes none away.
	p = stockAlone()
	p.trade("2026-03-01", coin, "1", "400")
	p.trade("2026-03-01", coin, "-1", "440")
	out = p.read(t)
	if got := returned(of(out, coin)); got != "10 false 2026-03-01" || out.Return == nil {
		t.Errorf("bought and sold on one day: %s, and all together %s", got, returned(out.Return))
	}

	// One that only paid a dividend was never paid for: it is not in it, and takes nothing away.
	p = stockAlone()
	p.dividend("2026-05-01", coin, "25")
	out = p.read(t)
	if returned(out.Return) != alone || of(out, coin) != nil || out.Dividends.String() != "25" {
		t.Errorf("with one that only paid a dividend: %s, want %s", returned(out.Return), alone)
	}
	// Nothing at all has none.
	if out := (&portfolio{}).read(t); out.Return != nil {
		t.Errorf("of nothing: %s", returned(out.Return))
	}
}

// withMarket has the prices of marketPrices, and those of the benchmark by the day, which are
// only given when they are asked for with the splits and the dividends taken out.
type withMarket struct {
	t      *testing.T
	market map[string]string
}

func (w withMarket) Prices(ctx context.Context, i rate.Instrument, from, to time.Time) ([]rate.Rate, error) {
	if i.Code != usecase.BenchmarkCode {
		if i.Adjusted {
			w.t.Errorf("%s was asked for adjusted, which values nothing that is held", i.Code)
		}
		return marketPrices.Prices(ctx, i, from, to)
	}
	if !i.Adjusted || i.Kind != "stock" {
		w.t.Errorf("the benchmark was asked for as %+v", i)
	}
	if w.market == nil {
		return nil, errors.New("the source is down")
	}
	var out []rate.Rate
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		if p, ok := w.market[d.Format(time.DateOnly)]; ok {
			out = append(out, rate.Rate{Value: decimal.RequireFromString(p), On: d})
		}
	}
	return out, nil
}

func benchmarked(out usecase.GetInvestmentsOutput) string {
	b := out.Benchmark
	if b == nil {
		return "none: " + string(out.NoBenchmark)
	}
	return fmt.Sprint(b.Code, " of ", b.PriceOn.Format("01-02"), ": ", b.Held, " (", returned(&b.Own), ") against ", b.Value, " (", returned(&b.Market), ") leads by ", b.Lead, " without ", b.Without)
}

// The market was at 40, at 50 the day before the 1st of September, at 60, and is at 80 since
// yesterday.
var marketDays = map[string]string{"2026-08-03": "40", "2026-08-31": "50", "2026-10-01": "60", "2026-11-13": "80"}

func TestTheSameMoneyIsPutIntoTheMarketOnTheSameDays(t *testing.T) {
	// Ten shares for 800, of which five were sold for 600 and five are worth 500 today; a coin
	// for 400, which is worth 500. 600 are still in, of 1,200 at the most, and are worth 1,000.
	bought := func() *portfolio {
		p := &portfolio{prices: withMarket{t, marketDays}}
		p.trade("2026-08-03", stock, "10", "800")
		p.trade("2026-09-01", coin, "1", "400")
		p.trade("2026-10-01", stock, "-5", "600")
		return p
	}
	// 20 units of the market and 8 more, less 10, are 18, which are worth 1,440.
	p := bought()
	out := p.read(t)
	if got, want := returned(out.Return)+"; "+benchmarked(out), "33.3 false 2026-08-03; 0050 of 11-13: 1000 (33.3 false 2026-08-03) against 1440 (70 false 2026-08-03) leads by -440 without []"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	// A dividend of 60 came out of the coin when the market was at 60: a unit less of it.
	p.dividend("2026-10-01", coin, "60")
	if got, want := benchmarked(p.read(t)), "0050 of 11-13: 1000 (38.3 false 2026-08-03) against 1360 (68.3 false 2026-08-03) leads by -360 without []"; got != want {
		t.Errorf("with a dividend: %s, want %s", got, want)
	}

	// Without its prices there is none, and that is told; the return is as it was.
	p = bought()
	p.prices = withMarket{t: t}
	if got, want := returned(p.read(t).Return)+"; "+benchmarked(p.read(t)), "33.3 false 2026-08-03; none: no_prices"; got != want {
		t.Errorf("with the source down: %s, want %s", got, want)
	}
	// A price that is missing for a day that money went in on tells nothing either.
	p.prices = withMarket{t, map[string]string{"2026-10-01": "60", "2026-11-13": "80"}}
	if got, want := benchmarked(p.read(t)), "none: no_prices"; got != want {
		t.Errorf("without the price of the first day: %s, want %s", got, want)
	}
	// The 600 that came out are more than the market would have been worth: that is another reason.
	p.prices = withMarket{t, map[string]string{"2026-08-03": "40", "2026-08-31": "50", "2026-10-01": "10", "2026-11-13": "80"}}
	if got, want := benchmarked(p.read(t)), "none: short"; got != want {
		t.Errorf("sold short: %s, want %s", got, want)
	}
	// Once nothing is held, there is nothing to compare, and nothing is missing.
	p = bought()
	p.trade("2026-10-02", stock, "-5", "500")
	p.trade("2026-10-02", coin, "-1", "500")
	if out := p.read(t); out.Return == nil || benchmarked(out) != "none: " {
		t.Errorf("sold: %s; %s", returned(out.Return), benchmarked(out))
	}
}

func TestWhatCountsAtACostThatIsNotItsValueIsNotSetBesideTheMarket(t *testing.T) {
	held := func() *portfolio {
		p := &portfolio{prices: withMarket{t, marketDays}}
		p.trade("2026-08-03", stock, "10", "800") // worth 1,000 today
		p.trade("2026-09-01", coin, "1", "400")   // worth 500
		return p
	}
	// The coin alone: 400 bought 8 units of the market, which are worth 640.
	coinOnly := "0050 of 11-13: 500 (25 false 2026-09-01) against 640 (60 false 2026-09-01) leads by -140 without [2330]"

	// The owner said on the 1st of November what the shares had cost: that is not what they
	// were worth that day, and the market cannot be given as much on it.
	p := held()
	p.cost("2026-11-01", stock, "90")
	out := p.read(t)
	if got := benchmarked(out); got != coinOnly || out.Return == nil {
		t.Errorf("with a cost that was set: %s, want %s", got, coinOnly)
	}
	// Five shares that a reconciliation found count at what the others cost.
	p = held()
	p.found("2026-09-10", stock, "5")
	if got := benchmarked(p.read(t)); got != coinOnly {
		t.Errorf("with shares that were found: %s, want %s", got, coinOnly)
	}
	// Sold since, they are left out all the same, and named: the return of all has them.
	p = held()
	p.cost("2026-11-01", stock, "90")
	p.trade("2026-11-02", stock, "-10", "4000")
	out = p.read(t)
	if got := benchmarked(out); got != coinOnly || returned(out.Return) == returned(&out.Benchmark.Own) {
		t.Errorf("with a cost that was set, and sold: %s, want %s; of all %s", got, coinOnly, returned(out.Return))
	}
	// When that is so of all that is held, there is nothing to compare.
	p = held()
	p.cost("2026-11-01", stock, "90")
	p.cost("2026-11-01", coin, "450")
	if out := p.read(t); out.Return == nil || benchmarked(out) != "none: nothing_comparable" {
		t.Errorf("of costs that were all set: %s; %s", returned(out.Return), benchmarked(out))
	}
}

func TestWhatAReconciliationFoundOfNothingIsWorthThePriceOfItsDay(t *testing.T) {
	// Ten shares that were not recorded, found when the market was at 40: they count at the 100
	// that each was worth, which would have bought 25 units of it.
	p := &portfolio{prices: withMarket{t, marketDays}}
	p.found("2026-08-03", stock, "10")
	if got, want := benchmarked(p.read(t)), "0050 of 11-13: 1000 (0 false 2026-08-03) against 2000 (100 false 2026-08-03) leads by -1000 without []"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}
