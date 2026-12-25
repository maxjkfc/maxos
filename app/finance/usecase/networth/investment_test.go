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
	if i.Code != usecase.BenchmarkCodes[usecase.MarketStock] {
		if i.Adjusted {
			w.t.Errorf("%s was asked for adjusted, which values nothing that is held", i.Code)
		}
		// The coin of the other market is asked for as the coin that is held is.
		if i.Code == usecase.BenchmarkCodes[usecase.MarketCrypto] && i.Kind != "crypto" {
			w.t.Errorf("the market of crypto was asked for as %+v", i)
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

// benchmarked is what the stocks and funds are beside their market, and besideCoins what the
// crypto is beside its own.
func benchmarked(out usecase.GetInvestmentsOutput) string { return beside(out, usecase.MarketStock) }

func besideCoins(out usecase.GetInvestmentsOutput) string { return beside(out, usecase.MarketCrypto) }

func beside(out usecase.GetInvestmentsOutput, market usecase.BenchmarkMarket) string {
	for _, b := range out.Benchmarks {
		switch {
		case b.Market != market:
		case b.Gap != "":
			return fmt.Sprint("none: ", b.Gap, " without ", b.Without)
		default:
			return fmt.Sprint(b.Code, " of ", b.PriceOn.Format("01-02"), ": ", b.Held, " (", returned(&b.Own), ") against ", b.Value, " (", returned(&b.Return), ") leads by ", b.Lead, " without ", b.Without)
		}
	}
	return "none"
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
	// Each is beside its own market. The shares: 20 units of the market less 10 are 10, which
	// are worth 800. The coin, which never moved: 400 bought as much of itself as is worth 400.
	coins := "BTC of 11-14: 500 (25 false 2026-09-01) against 400 (0 false 2026-09-01) leads by 100 without []"
	p := bought()
	out := p.read(t)
	if got, want := returned(out.Return)+"; "+benchmarked(out), "33.3 false 2026-08-03; 0050 of 11-13: 500 (37.5 false 2026-08-03) against 800 (75 false 2026-08-03) leads by -300 without []"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	if got := besideCoins(out); got != coins {
		t.Errorf("the coin: %s, want %s", got, coins)
	}
	if len(out.Benchmarks) != 2 || out.Benchmarks[0].Market != usecase.MarketStock {
		t.Errorf("%d markets, want that of the shares and then that of the coin", len(out.Benchmarks))
	}
	// A dividend of 60 came out of the shares when the market was at 60: a unit less of it.
	p.dividend("2026-10-01", stock, "60")
	if got, want := benchmarked(p.read(t)), "0050 of 11-13: 500 (45 false 2026-08-03) against 720 (72.5 false 2026-08-03) leads by -220 without []"; got != want {
		t.Errorf("with a dividend: %s, want %s", got, want)
	}

	// Without its prices a market has no figures, and that is told; the return is as it was,
	// and so is the other market.
	p = bought()
	p.prices = withMarket{t: t}
	out = p.read(t)
	if got, want := returned(out.Return)+"; "+benchmarked(out), "33.3 false 2026-08-03; none: no_prices without []"; got != want {
		t.Errorf("with the source down: %s, want %s", got, want)
	}
	if got := besideCoins(out); got != coins {
		t.Errorf("the coin with the source of the other market down: %s, want %s", got, coins)
	}
	// A price that is missing for a day that money went in on tells nothing either.
	p.prices = withMarket{t, map[string]string{"2026-10-01": "60", "2026-11-13": "80"}}
	if got, want := benchmarked(p.read(t)), "none: no_prices without []"; got != want {
		t.Errorf("without the price of the first day: %s, want %s", got, want)
	}
	// The 600 that came out are more than the market would have been worth: that is another reason.
	p.prices = withMarket{t, map[string]string{"2026-08-03": "40", "2026-08-31": "50", "2026-10-01": "10", "2026-11-13": "80"}}
	if got, want := benchmarked(p.read(t)), "none: short without []"; got != want {
		t.Errorf("sold short: %s, want %s", got, want)
	}
	// A market that nothing is held of any more is not there, and nothing is missing.
	p = bought()
	p.trade("2026-10-02", stock, "-5", "500")
	if out := p.read(t); out.Return == nil || benchmarked(out) != "none" || besideCoins(out) != coins {
		t.Errorf("the shares sold: %s; %s; %s", returned(out.Return), benchmarked(out), besideCoins(out))
	}
	p.trade("2026-10-02", coin, "-1", "500")
	if out := p.read(t); out.Return == nil || len(out.Benchmarks) != 0 {
		t.Errorf("sold: %s; %+v", returned(out.Return), out.Benchmarks)
	}
}

func TestWhatCountsAtACostThatIsNotItsValueIsNotSetBesideTheMarket(t *testing.T) {
	held := func() *portfolio {
		p := &portfolio{prices: withMarket{t, marketDays}}
		p.trade("2026-08-03", stock, "10", "800") // worth 1,000 today
		p.trade("2026-09-01", coin, "1", "400")   // worth 500
		return p
	}
	// The shares are named as what their market is without, and it has no figures; the coin
	// is beside its own market as it was.
	apart := "none: nothing_comparable without [2330]"
	coins := "BTC of 11-14: 500 (25 false 2026-09-01) against 400 (0 false 2026-09-01) leads by 100 without []"

	// The owner said on the 1st of November what the shares had cost: that is not what they
	// were worth that day, and the market cannot be given as much on it.
	p := held()
	p.cost("2026-11-01", stock, "90")
	out := p.read(t)
	if got := benchmarked(out); got != apart || besideCoins(out) != coins || out.Return == nil {
		t.Errorf("with a cost that was set: %s and %s, want %s and %s", got, besideCoins(out), apart, coins)
	}
	// Five shares that a reconciliation found count at what the others cost.
	p = held()
	p.found("2026-09-10", stock, "5")
	if out := p.read(t); benchmarked(out) != apart || besideCoins(out) != coins {
		t.Errorf("with shares that were found: %s and %s, want %s and %s", benchmarked(out), besideCoins(out), apart, coins)
	}
	// Sold since, their market is not there; the return of all has them, and that of the coin has not.
	p = held()
	p.cost("2026-11-01", stock, "90")
	p.trade("2026-11-02", stock, "-10", "4000")
	out = p.read(t)
	if got := benchmarked(out); got != "none" || besideCoins(out) != coins || returned(out.Return) == "25 false 2026-09-01" {
		t.Errorf("with a cost that was set, and sold: %s and %s; of all %s", got, besideCoins(out), returned(out.Return))
	}
	// When that is so of all that is held, neither market has figures.
	p = held()
	p.cost("2026-11-01", stock, "90")
	p.cost("2026-11-01", coin, "450")
	if out := p.read(t); out.Return == nil || benchmarked(out) != apart || besideCoins(out) != "none: nothing_comparable without [BTC]" {
		t.Errorf("of costs that were all set: %s; %s; %s", returned(out.Return), benchmarked(out), besideCoins(out))
	}
}

// priced has prices of its own for some, and those of another for the rest.
type priced struct {
	rate.History
	own priceList
}

func (p priced) Prices(ctx context.Context, i rate.Instrument, from, to time.Time) ([]rate.Rate, error) {
	if _, ok := p.own[i.Code]; ok {
		return p.own.Prices(ctx, i, from, to)
	}
	return p.History.Prices(ctx, i, from, to)
}

func TestAMarketIsOfItsOwnKindAndNamesWhatItIsWithout(t *testing.T) {
	coins := "BTC of 11-14: 500 (25 false 2026-09-01) against 400 (0 false 2026-09-01) leads by 100 without []"
	held := func() *portfolio {
		// The fund is worth 30 a unit here.
		p := &portfolio{prices: priced{withMarket{t, marketDays}, priceList{"FND": "30"}}}
		p.trade("2026-08-03", stock, "10", "800") // worth 1,000 today
		p.trade("2026-09-01", fund, "5", "100")   // worth 150
		p.trade("2026-09-01", coin, "1", "400")
		return p
	}
	// A fund is of the market of the shares: 800 bought 20 units of it and 100 two more at 50,
	// which are worth 1,760. 900 went in, and are worth 1,150.
	p := held()
	out := p.read(t)
	if got, want := benchmarked(out), "0050 of 11-13: 1150 (27.8 false 2026-08-03) against 1760 (95.6 false 2026-08-03) leads by -610 without []"; got != want {
		t.Errorf("the shares and the fund: %s, want %s", got, want)
	}
	if got := besideCoins(out); got != coins {
		t.Errorf("the coin: %s, want %s", got, coins)
	}
	// The fund at a cost that the owner set is apart, and named beside the figures of the
	// shares alone; sold since, it is named all the same.
	sharesAlone := "0050 of 11-13: 1000 (25 false 2026-08-03) against 1600 (100 false 2026-08-03) leads by -600 without [FND]"
	p.cost("2026-11-01", fund, "25")
	if got := benchmarked(p.read(t)); got != sharesAlone {
		t.Errorf("with the fund apart: %s, want %s", got, sharesAlone)
	}
	p.trade("2026-11-02", fund, "-5", "150")
	if out := p.read(t); benchmarked(out) != sharesAlone || besideCoins(out) != coins {
		t.Errorf("with the fund apart and sold: %s and %s", benchmarked(out), besideCoins(out))
	}

	// A fund that has no price has no return: its market is not set beside, as that would be
	// beside the shares only. The other market does not wait for it, nor for the return of all.
	p = held()
	p.prices = withMarket{t, marketDays}
	out = p.read(t)
	if out.Return != nil || benchmarked(out) != "none" || besideCoins(out) != coins {
		t.Errorf("with a fund that has no price: %s; %s; %s", returned(out.Return), benchmarked(out), besideCoins(out))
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
