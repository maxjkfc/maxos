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

// Return is what the money that was put into an investment has earned: the one rate that,
// earned by every payment from its day on, makes them what the investment is worth, so that
// money that was in for longer weighs more.
type Return struct {
	// Percent is the rate in hundredths, to one place. It is of a year when Annualised, and
	// otherwise of the whole time since Since, which is less than a year: a rate of a few
	// weeks says little of a year.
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
// whatever the day is. When nothing came back and what is left is worth nothing, all of it is
// lost.
//
// ok is false when there is none to tell: nothing was paid in, what is left is below nothing,
// no rate between losing all and a millionfold makes them even, or the money came out before
// it went in, as when more was sold than was recorded and bought back later: the rate that
// makes those even is that of a loan, where more is worse.
func ReturnOf(payments []Payment, value decimal.Decimal, day time.Time, closed bool) (r Return, ok bool) {
	if len(payments) == 0 || value.IsNegative() {
		return Return{}, false
	}
	payments = slices.Clone(payments)
	slices.SortStableFunc(payments, func(a, b Payment) int { return a.Day.Compare(b.Day) })
	first, end := payments[0].Day, day
	if closed {
		end = payments[len(payments)-1].Day
	}
	span := end.Sub(first).Hours() / 24

	// What went in is below nothing here and what came out above, each with how far into the
	// time it happened, from 0 to 1.
	type flow struct{ amount, at float64 }
	flows := make([]flow, 0, len(payments)+1)
	var in, out float64
	add := func(amount float64, on time.Time) {
		at := 0.0
		if span > 0 {
			at = on.Sub(first).Hours() / 24 / span
		}
		flows = append(flows, flow{amount, at})
		if amount < 0 {
			in -= amount
		} else {
			out += amount
		}
	}
	for _, p := range payments {
		add(-p.Amount.InexactFloat64(), p.Day)
	}
	add(value.InexactFloat64(), end)
	if in <= 0 {
		return Return{}, false
	}
	if out == 0 {
		return Return{Percent: decimal.NewFromInt(-100), Annualised: span >= yearDays, Since: first}, true
	}

	growth := out / in // all of it on one day
	if span > 0 {
		// worth is what the flows come to on the first day when the money grows so over the time.
		worth := func(growth float64) float64 {
			var sum float64
			for _, f := range flows {
				sum += f.amount / math.Pow(growth, f.at)
			}
			return sum
		}
		// Of an investment, the less the money grows the more is left over: it is worth more
		// than nothing at the least growth and less at the most. One that is short even at
		// the least growth has lost all but nothing.
		low, high := leastGrowth, mostGrowth
		if worth(high) >= 0 {
			return Return{}, false
		}
		growth = 0
		if worth(low) > 0 {
			for range returnSteps {
				if mid := math.Sqrt(low * high); worth(mid) > 0 {
					low = mid
				} else {
					high = mid
				}
			}
			growth = math.Sqrt(low * high)
		}
	}
	r = Return{Since: first}
	if span >= yearDays {
		growth, r.Annualised = math.Pow(growth, yearDays/span), true
	}
	percent := (growth - 1) * 100
	if math.IsNaN(percent) || math.IsInf(percent, 0) {
		return Return{}, false
	}
	r.Percent = decimal.NewFromFloat(percent).Round(1)
	return r, true
}
