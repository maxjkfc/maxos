package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// GetInvestments returns what I hold of every instrument that is not a currency, what it cost
// and what it is worth today, in the base currency, and what was gained by selling. Only
// confirmed transactions count, up to today.
//
// The cost is the average cost, whatever account the instrument is in. What was paid in
// another currency is worth the rate of the day it was paid on, so the gain has the change of
// the rate in it. Fees are expenses, and are not in the cost.
//
// The return is what the money that was put in has earned: what is left at the price of
// today, with what sales gave and the cash dividends, less what was paid for purchases, over
// the most that was in at one time (model.Return). A cost that was set with SetCostBasis is
// the one payment that it begins with, on the day it was set for, and what was before is not
// in it.
type GetInvestments interface {
	GetInvestments(ctx context.Context) (GetInvestmentsOutput, error)
}

// Investment is an instrument that is or was held.
type Investment struct {
	InstrumentID uuid.UUID
	Code         string
	Quantity     decimal.Decimal
	// Cost and AverageCost are nil when the cost cannot be told, because a price or a rate that
	// it needs is missing, and Realised when something was sold while that was so.
	Cost        *decimal.Decimal
	AverageCost *decimal.Decimal
	Realised    *decimal.Decimal
	// Estimated tells that some of the cost is the price of the day it was first recorded on.
	Estimated bool
	// RealisedEstimated tells that something was sold while the cost was estimated.
	RealisedEstimated bool
	// CostSetOn is the last day that the cost was set for with SetCostBasis; nil when it is
	// worked out from the transactions alone.
	CostSetOn *time.Time
	// Price, PriceOn and Value are nil when there is no price.
	Price   *decimal.Decimal
	PriceOn *time.Time
	Value   *decimal.Decimal
	// Unrealised is Value less Cost: nil when either is.
	Unrealised *decimal.Decimal
	// Dividends is what it paid in cash, before the fees that were taken of it: they are income,
	// and in none of the gains.
	Dividends decimal.Decimal
	// Since is the day it was first recorded on.
	Since time.Time
	// Return is nil when it cannot be told: a price or a rate that it needs is missing, nothing
	// was paid for it, its cost was set to nothing, or more of it is sold than was recorded. It
	// rests on what the cost rests on: with Estimated, on the price of the day that some of it
	// was first recorded on.
	Return *InvestmentReturn
}

// InvestmentReturn is what the money that was put in has earned. Percent is in hundredths, to
// one place: of the whole time since Since, over the most money that was in at one time, or,
// when Annualised, of a year, which it is only when the money was in for a year or more.
// Since is the day of the first payment that is in it.
type InvestmentReturn struct {
	Percent    decimal.Decimal
	Annualised bool
	Since      time.Time
}

var (
	// ErrNotHeld is returned for setting the cost of what was not held on the day.
	ErrNotHeld = errors.New("none of it was held on that day")
	// ErrDayToCome is returned for setting a cost of a day that has not come.
	ErrDayToCome = errors.New("the day has not come yet")
	// ErrCostNegative is returned for a cost of less than nothing.
	ErrCostNegative = errors.New("the cost cannot be less than zero")
	// ErrNoCostBasis is returned for taking away a cost that was not set.
	ErrNoCostBasis = errors.New("no cost was set for that day")
)

// SetCostBasis says what one unit of an instrument that is not a currency had cost on average
// up to a day, for when the owner knows it better than the transactions tell: they
// lack trades, or decimal places. It takes the place of the cost that they come to until then;
// later ones go on from it. It changes no transaction, no quantity and no gain that was
// realised by then. Set again for the same day, it is replaced.
type SetCostBasis interface {
	SetCostBasis(ctx context.Context, in SetCostBasisInput) (Investment, error)
}

// SetCostBasisInput is a cost in the base currency, which may be zero. A nil UnitCost takes
// away what was set for the day.
type SetCostBasisInput struct {
	InstrumentID uuid.UUID
	AsOf         time.Time
	UnitCost     *decimal.Decimal
}

// SetNamedCost is SetCostBasis with the code of the instrument, and the cost in any currency,
// which counts at the rate of the day: the change of the rate since it was paid is then in the
// cost, and no longer in the gain.
type SetNamedCost interface {
	SetNamedCost(ctx context.Context, in SetNamedCostInput) (SetNamedCostOutput, error)
}

// SetNamedCostInput is SetCostBasisInput with names. Currency is not read without a UnitCost.
type SetNamedCostInput struct {
	Instrument string
	AsOf       time.Time
	UnitCost   *decimal.Decimal
	Currency   string
}

// SetNamedCostOutput is the investment as it is now, and the rate that was needed.
type SetNamedCostOutput struct {
	Investment Investment
	Rates      []UsedRate
}

// GetInvestmentsOutput holds the instruments, by the size of their value, the largest first,
// and those without one last.
type GetInvestmentsOutput struct {
	Day         time.Time
	Investments []Investment
	// Cost, Value and Unrealised add up those of which all three are known, and are nil when
	// there is none. Realised adds up those of which it is known, which needs no price of today.
	Cost, Value, Unrealised *decimal.Decimal
	Realised                decimal.Decimal
	// Dividends adds up all of them.
	Dividends decimal.Decimal
	// Return is of all of them together, those that are no longer held too. It is nil when
	// that of any that is held or was paid for cannot be told. One that only paid dividends,
	// and was never recorded as held, is not in it.
	Return *InvestmentReturn
	// Benchmarks are what the same money would have come to in the market of what it was put
	// in: one for each of BenchmarkMarkets that something is still held of, in their order,
	// unless the return of anything of that market cannot be told. One that cannot be worked
	// out has its Gap, and no figures. A market does not wait for the other, nor for Return.
	Benchmarks []InvestmentBenchmark
	// Incomplete tells that something is not known, and is in none of the sums it belongs to.
	Incomplete bool
}

// BenchmarkMarket is a market that investments are compared with, by what they are.
type BenchmarkMarket string

const (
	// MarketStock is that of stocks and funds: the fund that holds the fifty largest
	// companies of Taiwan, with its dividends put back into it.
	MarketStock BenchmarkMarket = "stock"
	// MarketCrypto is that of crypto: bitcoin, in TWD at the rate of each day.
	MarketCrypto BenchmarkMarket = "crypto"
)

// BenchmarkMarkets are the markets, in the order they are given.
var BenchmarkMarkets = []BenchmarkMarket{MarketStock, MarketCrypto}

// BenchmarkCodes are what each market is measured by. They are fixed: the owner cannot
// choose another.
var BenchmarkCodes = map[BenchmarkMarket]string{MarketStock: "0050", MarketCrypto: "BTC"}

// BenchmarkGap is why there is no benchmark though something is held and its return is told.
type BenchmarkGap string

const (
	// BenchmarkNoPrices: the prices of the market are not to be had, or lack a day that money
	// moved on.
	BenchmarkNoPrices BenchmarkGap = "no_prices"
	// BenchmarkShort: on some day more came out than the market would have been worth by
	// then, so that the same money could not have been taken out of it. It says nothing of
	// who is ahead today, and a purchase that is not recorded does it too.
	BenchmarkShort BenchmarkGap = "short"
	// BenchmarkNothingComparable: nothing that is held was paid for at the value of its day:
	// see InvestmentBenchmark.Without.
	BenchmarkNothingComparable BenchmarkGap = "nothing_comparable"
)

// InvestmentBenchmark is what the investments of a market would be worth today had every
// payment of theirs bought Code on its day instead, and each that came out sold as much of
// it: purchases, what sales and dividends gave, and what was first recorded at the price of
// its day. The prices of 0050 have the dividends put back in; no fee and no tax is counted.
//
// It is of the investments whose payments are all such. One whose cost the owner set, or
// that a reconciliation or a change of shares put right, counts at a cost that is not what
// it was worth that day, and the market cannot be given the same: those are left out,
// whether they are still held or sold, and Without has their codes.
//
// Held is what the investments that are in it are worth and Own their return; Value is what
// the market would be worth at its last price, which is of PriceOn: today, or the last day
// before it that it was traded on, or that the source answered for. Return is the return of
// the same payments on it, worked out as Own is. Lead is Held less Value: below nothing when
// the market did better.
type InvestmentBenchmark struct {
	// Market is which of the markets it is, and Code what that is measured by.
	Market BenchmarkMarket
	Code   string
	// Gap is why the rest is not told, and empty when it is. Without is told either way.
	Gap               BenchmarkGap
	PriceOn           time.Time
	Held, Value, Lead decimal.Decimal
	// Own is the return of the investments, and Return that of the market.
	Own, Return InvestmentReturn
	Without     []string
}
