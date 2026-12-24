package model

import (
	"bytes"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Flow is what the confirmed transactions of one kind added on a day to a book, in an
// instrument: the quantities of their postings added up, and their base amounts, which only
// an expense, an income and a reward have.
type Flow struct {
	Day          time.Time
	Kind         Kind
	Book         Book
	InstrumentID uuid.UUID
	Quantity     decimal.Decimal
	Base         decimal.Decimal
}

// Position is what I have of an instrument: what the accounts hold, what is still to be
// charged of instalments, which is negative, and what parties owe me less what I owe them.
type Position struct {
	InstrumentID             uuid.UUID
	Held, Unbilled, Dealings decimal.Decimal
}

// Quantity is all of it together.
func (p Position) Quantity() decimal.Decimal { return p.Held.Add(p.Unbilled).Add(p.Dealings) }

// PositionsOn adds up the flows of the days up to and including the day, for each instrument
// that something is left of, by instrument id.
func PositionsOn(flows []Flow, day time.Time) []Position {
	byID := make(map[uuid.UUID]*Position)
	for _, f := range flows {
		if f.Day.After(day) {
			continue
		}
		p := byID[f.InstrumentID]
		if p == nil {
			p = &Position{InstrumentID: f.InstrumentID}
			byID[f.InstrumentID] = p
		}
		switch f.Book {
		case BookAccount:
			p.Held = p.Held.Add(f.Quantity)
		case BookInstalment:
			p.Unbilled = p.Unbilled.Add(f.Quantity)
		case BookDealing:
			p.Dealings = p.Dealings.Add(f.Quantity)
		}
	}
	var positions []Position
	for _, p := range byID {
		if !p.Held.IsZero() || !p.Unbilled.IsZero() || !p.Dealings.IsZero() {
			positions = append(positions, *p)
		}
	}
	slices.SortFunc(positions, func(a, b Position) int { return bytes.Compare(a.InstrumentID[:], b.InstrumentID[:]) })
	return positions
}

// Valuer gives what a quantity of an instrument is worth in the base currency on a day, to
// the places of the base currency. ok is false when the instrument has no price then. What
// is nothing is worth nothing, whether there is a price or not.
type Valuer interface {
	Value(instrument uuid.UUID, quantity decimal.Decimal, day time.Time) (value decimal.Decimal, ok bool)
	IsCurrency(instrument uuid.UUID) bool
}

// Worth is the net worth on a day. Missing are the instruments that have no price, which are
// not in Total.
type Worth struct {
	Day     time.Time
	Total   decimal.Decimal
	Missing []uuid.UUID
	// currencies and investments are the parts of Total.
	currencies, investments decimal.Decimal
}

// WorthOn values the positions of the day.
func WorthOn(flows []Flow, day time.Time, v Valuer) Worth {
	w := Worth{Day: day}
	for _, p := range PositionsOn(flows, day) {
		value, ok := v.Value(p.InstrumentID, p.Quantity(), day)
		switch {
		case !ok:
			w.Missing = append(w.Missing, p.InstrumentID)
		case v.IsCurrency(p.InstrumentID):
			w.currencies = w.currencies.Add(value)
		default:
			w.investments = w.investments.Add(value)
		}
	}
	w.Total = w.currencies.Add(w.investments)
	return w
}

// PercentOf is how many hundredths of the whole a part is, to one place. ok is false when the
// whole is not above nothing: a share of what is owed says nothing.
func PercentOf(part, whole decimal.Decimal) (percent decimal.Decimal, ok bool) {
	if !whole.IsPositive() {
		return decimal.Zero, false
	}
	return part.Shift(2).DivRound(whole, 1), true
}

// SettleParts makes parts that were each rounded add up to the whole, which was rounded
// once: what they lack of it goes to the largest of them, the first of those that are as
// large. It does nothing when there are no parts.
func SettleParts(whole decimal.Decimal, parts []decimal.Decimal) {
	if len(parts) == 0 {
		return
	}
	largest, lack := 0, whole
	for i, p := range parts {
		lack = lack.Sub(p)
		if p.Abs().GreaterThan(parts[largest].Abs()) {
			largest = i
		}
	}
	parts[largest] = parts[largest].Add(lack)
}

// Earnings are what was earned and spent. Income and Rewards add to the net worth, and Expense,
// which is positive, takes away: their base amounts, what was missed and found by a
// reconciliation included.
type Earnings struct {
	Income, Rewards, Expense decimal.Decimal
}

// Saved is what is left of what was earned.
func (e Earnings) Saved() decimal.Decimal { return e.Income.Add(e.Rewards).Sub(e.Expense) }

// Any is whether anything was earned or spent. A month in which nothing was is one that the
// ledger does not have, and not one in which the owner lived on nothing.
func (e Earnings) Any() bool { return !e.Income.IsZero() || !e.Rewards.IsZero() || !e.Expense.IsZero() }

// SavingRate is how many hundredths of what was earned, the rewards with it, are left, to one
// place: below nothing when more was spent. ok is false when nothing was earned.
func (e Earnings) SavingRate() (percent decimal.Decimal, ok bool) {
	return PercentOf(e.Saved(), e.Income.Add(e.Rewards))
}

// Plus is the two together.
func (e Earnings) Plus(o Earnings) Earnings {
	return Earnings{Income: e.Income.Add(o.Income), Rewards: e.Rewards.Add(o.Rewards), Expense: e.Expense.Add(o.Expense)}
}

// EarningsBetween adds up the flows of the days after from, up to and including to.
func EarningsBetween(flows []Flow, from, to time.Time) Earnings {
	var e Earnings
	for _, f := range flows {
		if !f.Day.After(from) || f.Day.After(to) {
			continue
		}
		switch f.Book {
		case BookIncome:
			e.Income = e.Income.Sub(f.Base)
		case BookReward:
			e.Rewards = e.Rewards.Sub(f.Base)
		case BookExpense:
			e.Expense = e.Expense.Add(f.Base)
		}
	}
	return e
}

// WorthChange is why the net worth of one day is not that of an earlier one. The parts add
// up to Total.
type WorthChange struct {
	Total decimal.Decimal
	Earnings
	// Investment is what the instruments that are no currency gained in value or were sold
	// for, over what was paid for them.
	Investment decimal.Decimal
	// FX is what the currencies gained in value, and what an exchange gave over what it took.
	FX decimal.Decimal
	// Opening is what was there when it was first recorded, and Correction the quantities of
	// investments that a reconciliation put right: neither was earned.
	Opening, Correction decimal.Decimal
}

// Other is the part that was neither earned nor spent nor gained.
func (c WorthChange) Other() decimal.Decimal { return c.Opening.Add(c.Correction) }

// ChangeBetween explains the change from one day to a later one. ok is false when it cannot
// be done: an instrument has no price on one of the two days, or on a day that something
// happened to it which needs one.
//
// What an instrument gained is what its value changed by, less what was put into it. An
// expense, an income and a reward put in their base amounts. A trade puts what was paid,
// at the rate of its day, into the investment, and takes it out of the currency.
func ChangeBetween(flows []Flow, from, to Worth, v Valuer) (c WorthChange, ok bool) {
	if len(from.Missing) > 0 || len(to.Missing) > 0 {
		return WorthChange{}, false
	}
	var intoCurrencies, intoInvestments decimal.Decimal
	c.Earnings = EarningsBetween(flows, from.Day, to.Day)
	for _, f := range flows {
		if !f.Day.After(from.Day) || f.Day.After(to.Day) {
			continue
		}
		into := &intoInvestments
		if v.IsCurrency(f.InstrumentID) {
			into = &intoCurrencies
		}
		switch f.Book {
		case BookIncome, BookReward, BookExpense:
			*into = into.Sub(f.Base)
		case BookOpening, BookAdjustment:
			value, priced := v.Value(f.InstrumentID, f.Quantity.Neg(), f.Day)
			if !priced {
				return WorthChange{}, false
			}
			if f.Book == BookOpening {
				c.Opening = c.Opening.Add(value)
			} else {
				c.Correction = c.Correction.Add(value)
			}
			*into = into.Add(value)
		case BookConversion:
			// The currency's side of a trade says what the other side was bought or sold for.
			if f.Kind != KindTrade || !v.IsCurrency(f.InstrumentID) {
				continue
			}
			paid, priced := v.Value(f.InstrumentID, f.Quantity, f.Day)
			if !priced {
				return WorthChange{}, false
			}
			intoInvestments = intoInvestments.Add(paid)
			intoCurrencies = intoCurrencies.Sub(paid)
		}
	}
	c.Total = to.Total.Sub(from.Total)
	c.Investment = to.investments.Sub(from.investments).Sub(intoInvestments)
	c.FX = to.currencies.Sub(from.currencies).Sub(intoCurrencies)
	return c, true
}
