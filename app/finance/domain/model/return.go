package model

import (
	"math"
	"slices"
	"time"

	"github.com/shopspring/decimal"
)

// Payment is money that went into an investment on a day, in the base currency, or, below
// nothing, money that came out of it: what was paid for a purchase, what a sale gave, and
// what it paid in dividends.
type Payment struct {
	Day    time.Time
	Amount decimal.Decimal
}

// Return is what the money that was put into an investment has earned.
//
// What is gained is what is left and what came out, less what went in. It is given over the
// most money that was in at one time, in hundredths: a rate of the whole time, whatever its
// length, in which money that was out for a while earns nothing.
//
// When the money was in for a year or more, it is given by the year instead (Annualised): the
// one rate that, earned by every payment from its day on, makes them what is left, so that
// money that was in for longer weighs more. How long the money was in is the days that each
// amount was in, weighed by the amount, over the most that was in at one time: a thousand that
// was in for two weeks of two years was not in for a year, and its two weeks are not made into
// a year.
type Return struct {
	// Percent is the rate in hundredths, to one place.
	Percent    decimal.Decimal
	Annualised bool
	// Since is the day of the first payment.
	Since time.Time
}

const (
	yearDays = 365
	// The growth over the whole time is looked for between these, by halving returnSteps times.
	leastGrowth, mostGrowth = 1e-6, 1e6
	returnSteps             = 200
)

// ReturnOf works out the return of the payments and of what is left of them, which is worth
// value on the day. closed tells that nothing is left: then it ended with the last payment,
// whatever the day is.
//
// What is in at a time is what went in less what came out, and never less than nothing: what
// a sale gives beyond what was in is a gain that was taken out, and what was sold before it
// was recorded is paid for when it is bought back.
//
// ok is false when there is none to tell: nothing was ever in, or what is left is below
// nothing.
func ReturnOf(payments []Payment, value decimal.Decimal, day time.Time, closed bool) (r Return, ok bool) {
	if len(payments) == 0 || value.IsNegative() {
		return Return{}, false
	}
	payments = slices.Clone(payments)
	slices.SortStableFunc(payments, func(a, b Payment) int { return a.Day.Compare(b.Day) })
	first, end := payments[0].Day, day
	if closed || end.Before(payments[len(payments)-1].Day) {
		end = payments[len(payments)-1].Day
	}

	// in is what is in after each day, most the most of it, and inDays each amount times the
	// days it was in.
	var in, most, inDays, paid decimal.Decimal
	since := first
	for i := 0; i < len(payments); {
		on := payments[i].Day
		inDays = inDays.Add(in.Mul(daysBetween(since, on)))
		for ; i < len(payments) && payments[i].Day.Equal(on); i++ {
			in, paid = in.Add(payments[i].Amount), paid.Add(payments[i].Amount)
		}
		in, since = decimal.Max(in, decimal.Zero), on
		most = decimal.Max(most, in)
	}
	inDays = inDays.Add(in.Mul(daysBetween(since, end)))
	if !most.IsPositive() {
		return Return{}, false
	}
	r = Return{Since: first, Percent: value.Sub(paid).Shift(2).DivRound(most, 1)}
	if inDays.LessThan(most.Mul(decimal.NewFromInt(yearDays))) {
		return r, true
	}
	if percent, solved := yearly(payments, value, first, end); solved {
		r.Percent, r.Annualised = percent, true
	}
	return r, true
}

func daysBetween(from, to time.Time) decimal.Decimal {
	return decimal.NewFromInt(int64(to.Sub(from).Hours() / 24))
}

// yearly is the rate of a year that makes the payments what is left of them at the end, which
// is after the first of them, in hundredths to one place. solved is false when there is none
// between losing all but a millionth and a millionfold over the whole time, or when the less
// the money grows the less is left over, as of money that came out before it went in: that is
// the rate of a loan.
func yearly(payments []Payment, value decimal.Decimal, first, end time.Time) (percent decimal.Decimal, solved bool) {
	span := end.Sub(first).Hours() / 24
	// What went in is below nothing here and what came out above, each with how far into the
	// time it happened, from 0 to 1.
	type flow struct{ amount, at float64 }
	flows := make([]flow, 0, len(payments)+1)
	for _, p := range payments {
		flows = append(flows, flow{-p.Amount.InexactFloat64(), p.Day.Sub(first).Hours() / 24 / span})
	}
	flows = append(flows, flow{value.InexactFloat64(), 1})
	// worth is what the flows come to on the first day when the money grows so over the time.
	worth := func(growth float64) float64 {
		var sum float64
		for _, f := range flows {
			sum += f.amount / math.Pow(growth, f.at)
		}
		return sum
	}
	low, high := leastGrowth, mostGrowth
	if worth(low) <= 0 || worth(high) >= 0 {
		return decimal.Zero, false
	}
	for range returnSteps {
		if mid := math.Sqrt(low * high); worth(mid) > 0 {
			low = mid
		} else {
			high = mid
		}
	}
	rate := (math.Pow(math.Sqrt(low*high), yearDays/span) - 1) * 100
	if math.IsNaN(rate) || math.IsInf(rate, 0) {
		return decimal.Zero, false
	}
	return decimal.NewFromFloat(rate).Round(1), true
}
