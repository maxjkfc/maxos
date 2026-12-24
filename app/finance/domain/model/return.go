package model

import (
	"cmp"
	"errors"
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
	// corrected tells that no money moved: a reconciliation, or a change of shares, put the
	// record right, and what it found or missed counts at a cost. One that undoes another, as
	// when a transfer between two accounts was missed and each is put right, takes it away.
	corrected bool
	// atCost tells, of such a payment, that it counts at what the rest had cost or at what was
	// lost before, and not at the price of its day.
	atCost bool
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
// was recorded is paid for when it is bought back. Of one day, what went in counts before what
// came out: what is bought and sold on a day was in.
//
// ok is false when there is none to tell: nothing was ever in, or what is left is below
// nothing.
func ReturnOf(payments []Payment, value decimal.Decimal, day time.Time, closed bool) (r Return, ok bool) {
	return returnOver(payments, value, day, closed, false, decimal.Zero)
}

// ReturnOfAll is the return of several investments together, each with its payments, which
// are worth value in all on the day; closed tells that nothing is left of any. What came out
// of one on a day and went into another was in once, not twice: the payments of a day are
// taken together. But no less was in than the most that was in any one of them.
func ReturnOfAll(each [][]Payment, value decimal.Decimal, day time.Time, closed bool) (r Return, ok bool) {
	var most decimal.Decimal
	for _, payments := range each {
		in, _, _ := walk(sortedByDay(payments), false)
		most = decimal.Max(most, in)
	}
	return returnOver(slices.Concat(each...), value, day, closed, true, most)
}

var (
	// ErrMirrorNoPrice is returned for mirroring payments of which one is of a day that has no
	// price, or onto a day that has none.
	ErrMirrorNoPrice = errors.New("a price that the payments are mirrored at is missing")
	// ErrMirrorShort is returned for mirroring payments that take out more than was in.
	ErrMirrorShort = errors.New("more would have been sold than was bought")
)

// mirrorSlack is how far below nothing the units of a mirror may be by the rounding of its
// divisions alone, which keep sixteen places.
var mirrorSlack = decimal.New(1, -9)

// Mirrored is what the payments would be worth on the day had each bought, at the price of its
// day, as much of something else as it paid, and each that came out sold as much of it as it
// gave. price is what a unit of that was worth on a day, and tells when it is not known. The
// payments are taken by their days, and of a day those that went in first.
//
// It is ErrMirrorNoPrice when a price is missing. It is ErrMirrorShort when, on any day, more
// would have been sold than was there, as when what came out had gained more than the other
// would have: that is no holding that a return can be told of, though more is bought later.
func Mirrored(payments []Payment, price func(time.Time) (decimal.Decimal, bool), day time.Time) (decimal.Decimal, error) {
	var units decimal.Decimal
	for _, p := range sortedByDay(payments) {
		at, known := price(p.Day)
		if !known || !at.IsPositive() {
			return decimal.Zero, ErrMirrorNoPrice
		}
		units = units.Add(p.Amount.Div(at))
		switch {
		case units.LessThan(mirrorSlack.Neg()):
			return decimal.Zero, ErrMirrorShort
		case units.IsNegative():
			// What a division left over, of payments that come to nothing.
			units = decimal.Zero
		}
	}
	now, known := price(day)
	if !known {
		return decimal.Zero, ErrMirrorNoPrice
	}
	return units.Mul(now), nil
}

// sortedByDay returns the payments by their days, and of one day those that went in first.
func sortedByDay(payments []Payment) []Payment {
	payments = slices.Clone(payments)
	slices.SortStableFunc(payments, func(a, b Payment) int { return cmp.Or(a.Day.Compare(b.Day), b.Amount.Cmp(a.Amount)) })
	return payments
}

// walk goes through the sorted payments: the most that was in at one time, each amount times
// the days it was in up to the last payment, and what is in after that. byDay takes the
// payments of a day together.
func walk(payments []Payment, byDay bool) (most, inDays, in decimal.Decimal) {
	for i, p := range payments {
		if i > 0 {
			inDays = inDays.Add(in.Mul(daysBetween(payments[i-1].Day, p.Day)))
		}
		in = in.Add(p.Amount)
		if !byDay || i == len(payments)-1 || !payments[i+1].Day.Equal(p.Day) {
			in = decimal.Max(in, decimal.Zero)
			most = decimal.Max(most, in)
		}
	}
	return most, inDays, in
}

// returnOver is the return of the payments, of which no less than least was in at one time.
func returnOver(payments []Payment, value decimal.Decimal, day time.Time, closed, byDay bool, least decimal.Decimal) (r Return, ok bool) {
	if len(payments) == 0 || value.IsNegative() {
		return Return{}, false
	}
	payments = sortedByDay(payments)
	first, end := payments[0].Day, day
	if closed || end.Before(payments[len(payments)-1].Day) {
		end = payments[len(payments)-1].Day
	}
	var paid decimal.Decimal
	for _, p := range payments {
		paid = paid.Add(p.Amount)
	}
	most, inDays, in := walk(payments, byDay)
	most = decimal.Max(most, least)
	inDays = inDays.Add(in.Mul(daysBetween(payments[len(payments)-1].Day, end)))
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
