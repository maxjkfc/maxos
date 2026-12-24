package model

import (
	"cmp"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// InvestmentPosting is a posting of a confirmed transaction that moves an instrument that is
// not a currency: every posting of it that says where something came from or went to, those
// in currencies too, and none of the accounts, of the dealings and of the instalments.
type InvestmentPosting struct {
	TransactionID uuid.UUID
	Day           time.Time
	Kind          Kind
	Book          Book
	InstrumentID  uuid.UUID
	Quantity      decimal.Decimal
	Base          decimal.Decimal
}

// Holding is what is held of an instrument that is not a currency, with what it cost, in the
// base currency. The cost is the average one, of all accounts together: moving the instrument
// between accounts is no posting of an investment, and changes nothing.
type Holding struct {
	InstrumentID uuid.UUID
	Quantity     decimal.Decimal
	Cost         decimal.Decimal
	// Realised is what was gained by selling, and by paying with it, over the average cost.
	Realised decimal.Decimal
	// Estimated tells that some of the cost is the price of the day it was first recorded on,
	// and not what was paid.
	Estimated bool
	// Unknown tells that the cost, and so any gain, cannot be told: a price that it needs is
	// missing.
	Unknown bool
	// RealisedEstimated and RealisedUnknown tell the same of Realised: something was sold while
	// the cost was so. They stay when the owner says later what the rest had cost.
	RealisedEstimated, RealisedUnknown bool
	// CostSetOn is the last day that the owner said the cost of; nil when there is none, and
	// once nothing is left of it.
	CostSetOn *time.Time
	// missing is what reconciliations took away beyond what was held, which is negative. It is in
	// Quantity, and in no cost: another reconciliation finds it again, as when a transfer between
	// two accounts was not recorded and each is put right by itself.
	missing decimal.Decimal
	// lost and lostCost are what reconciliations took of what was held, and what it cost: what is
	// found later comes back at that cost.
	lost, lostCost decimal.Decimal
	// Payments are what was paid for it and what it gave back by being sold, by the order of
	// the days: what the cost and the gains come from. A cost that the owner set takes the
	// place of those until its day, as one payment of what was held then, and ReturnFrom is
	// that day: nil when they go back to the beginning.
	Payments   []Payment
	ReturnFrom *time.Time
	// PaymentsUnknown tells that one of them is not known: a price that it needs is missing, or
	// the owner set the cost of what is held to nothing, which is no payment to earn anything on.
	PaymentsUnknown bool
	// short tells that shares were taken away that are not recorded: while some are missing, the
	// cost of what is recorded is of more shares than there are.
	short bool
}

// PaidAtValue reports whether each of the payments is money that moved, or what was first
// recorded or found at the price of its day: none is a cost that the owner set for a later
// day, and none what a reconciliation or a change of shares counts at what the rest had cost. Only such payments say
// what the same money would have bought of anything else on their days.
func (h Holding) PaidAtValue() bool {
	return h.ReturnFrom == nil && !slices.ContainsFunc(h.Payments, func(p Payment) bool { return p.atCost })
}

// CostBasis is what one unit had cost on average at the end of a day, in the base currency, as
// the owner says.
type CostBasis struct {
	InstrumentID uuid.UUID
	AsOf         time.Time
	UnitCost     decimal.Decimal
}

// set makes the cost what the owner says, of what reconciliations took away too. It is
// nothing to what is not held.
func (h *Holding) set(b CostBasis) {
	if !h.Quantity.IsPositive() && h.lost.IsZero() {
		return
	}
	h.Cost = b.UnitCost.Mul(decimal.Max(h.Quantity, decimal.Zero))
	h.lostCost = b.UnitCost.Mul(h.lost)
	h.Estimated, h.Unknown = false, false
	h.CostSetOn = &b.AsOf
	h.Payments, h.PaymentsUnknown, h.ReturnFrom = nil, false, &b.AsOf
	if h.Cost.IsPositive() {
		h.Payments = []Payment{{Day: b.AsOf, Amount: h.Cost}}
	} else if h.Quantity.IsPositive() {
		h.PaymentsUnknown = true
	}
}

// undo takes a payment of a correction away from the earlier corrections that went the other
// way, the latest first, and returns what is left of it. So what one reconciliation finds and
// another misses, in whichever order, was never money that was in.
func (h *Holding) undo(paid decimal.Decimal) decimal.Decimal {
	for i := len(h.Payments) - 1; i >= 0 && !paid.IsZero(); i-- {
		p := &h.Payments[i]
		if !p.corrected || p.Amount.Sign() != -paid.Sign() {
			continue
		}
		cut := decimal.Min(p.Amount.Abs(), paid.Abs())
		if paid.IsNegative() {
			cut = cut.Neg()
		}
		p.Amount, paid = p.Amount.Add(cut), paid.Sub(cut)
	}
	h.Payments = slices.DeleteFunc(h.Payments, func(p Payment) bool { return p.corrected && p.Amount.IsZero() })
	return paid
}

// AverageCost is what one unit cost, and zero of nothing. What is missing carries no cost.
func (h Holding) AverageCost() decimal.Decimal {
	held := h.Quantity.Sub(h.missing)
	if !held.IsPositive() {
		return decimal.Zero
	}
	return h.Cost.Div(held)
}

// add puts a quantity in at a cost. What fills a quantity that was sold without being there
// is not held: its cost is what the sale is short of.
func (h *Holding) add(quantity, cost decimal.Decimal) {
	if h.Quantity.IsNegative() {
		filled := decimal.Min(quantity, h.Quantity.Neg())
		part := cost.Mul(filled).Div(quantity)
		h.Realised = h.Realised.Sub(part)
		cost = cost.Sub(part)
	}
	h.Quantity = h.Quantity.Add(quantity)
	h.Cost = h.Cost.Add(cost)
}

// take takes a quantity out, for what it was given for, at the average cost.
func (h *Holding) take(quantity, proceeds decimal.Decimal) {
	cost := h.costOf(quantity)
	h.Quantity = h.Quantity.Sub(quantity)
	h.Cost = h.Cost.Sub(cost)
	h.Realised = h.Realised.Add(proceeds.Sub(cost))
}

// costOf is the cost of a quantity of what is held, and all of it for as much or more, so
// that nothing is left of the cost when nothing is held.
func (h *Holding) costOf(quantity decimal.Decimal) decimal.Decimal {
	if quantity.GreaterThanOrEqual(h.Quantity) {
		return h.Cost
	}
	return h.Cost.Mul(quantity).Div(h.Quantity)
}

// changeShares changes how many shares there are and not what they cost. Those that it cannot
// tell of are of an account whose shares are not recorded, or were taken away by a reconciliation
// of another: then the change is of what was lost, at its cost, and is no sale. It reports false
// for new shares of nothing at all, whose cost is not known.
func (h *Holding) changeShares(change decimal.Decimal) bool {
	if change.IsNegative() {
		taken := decimal.Min(change.Neg(), decimal.Max(h.Quantity, decimal.Zero))
		h.Quantity = h.Quantity.Sub(taken)
		rest := change.Neg().Sub(taken)
		h.missing = h.missing.Sub(rest)
		h.short = h.short || rest.IsPositive()
		if rest.LessThan(h.lost) {
			h.lost = h.lost.Sub(rest)
		}
		return true
	}
	if h.Quantity.IsPositive() {
		h.Quantity = h.Quantity.Add(change)
		return true
	}
	if h.Quantity.IsNegative() || h.lost.IsZero() {
		return false
	}
	cost := h.lostCost.Mul(change).Div(h.lost.Add(change))
	h.lostCost = h.lostCost.Sub(cost)
	h.Quantity, h.Cost = change, h.Cost.Add(cost)
	return true
}

// changesShares is 1 for a change of shares and 0 for anything else.
func changesShares(p InvestmentPosting) int {
	if p.Kind == KindShareChange {
		return 1
	}
	return 0
}

// HoldingsOf works the holdings out of the postings, by the order of their days; on one day
// what comes in goes before what goes out. What a trade was paid with is worth the rate of
// its day.
//
// An opening balance comes in at the price of its day, since what was paid for it is not
// known. A quantity that a reconciliation found or missed is an error of the record and not a
// purchase or a sale: the average cost stays as it is, unless nothing was held, when what was
// found comes in at the price of the day. What one took away, the next
// one that finds something finds first, at what it cost: so it does not matter in which order
// two accounts are put right that a transfer was missed between.
//
// A change of shares comes before the trades of its day, which are of the new shares. It changes
// the quantity and not the cost, so each share costs less, or more when there are fewer.
//
// A cost basis takes the place of the cost that everything up to its day came to, what came in
// on the day too. What goes out on the day goes at that cost: it does not change the average.
// What was gained before stays as it was worked out.
func HoldingsOf(postings []InvestmentPosting, bases []CostBasis, v Valuer) []Holding {
	type move struct {
		InvestmentPosting
		paid  decimal.Decimal // of a trade, in the base currency
		known bool
	}
	trades := make(map[uuid.UUID]InvestmentPosting) // the side of the currency
	for _, p := range postings {
		if p.Book == BookConversion && v.IsCurrency(p.InstrumentID) {
			trades[p.TransactionID] = p
		}
	}
	var moves []move
	for _, p := range postings {
		if v.IsCurrency(p.InstrumentID) || p.Quantity.IsZero() {
			continue
		}
		m := move{InvestmentPosting: p, known: true}
		// A posting says where the quantity went: negative is what came in.
		m.Quantity = p.Quantity.Neg()
		switch p.Book {
		case BookConversion:
			if p.Kind == KindShareChange {
				break // nobody paid for it
			}
			side, found := trades[p.TransactionID]
			if !found {
				m.known = false
				break
			}
			m.paid, m.known = v.Value(side.InstrumentID, side.Quantity.Abs(), p.Day)
		case BookExpense, BookIncome, BookReward:
			m.paid = p.Base.Abs()
		case BookOpening:
			m.paid, m.known = v.Value(p.InstrumentID, m.Quantity.Abs(), p.Day)
		}
		moves = append(moves, m)
	}
	slices.SortStableFunc(moves, func(a, b move) int {
		return cmp.Or(a.Day.Compare(b.Day), changesShares(b.InvestmentPosting)-changesShares(a.InvestmentPosting), b.Quantity.Sign()-a.Quantity.Sign())
	})

	bases = slices.Clone(bases)
	slices.SortStableFunc(bases, func(a, b CostBasis) int { return a.AsOf.Compare(b.AsOf) })
	byID := make(map[uuid.UUID]*Holding)
	var order []uuid.UUID
	// setUntil applies the bases of before the day, and of the day when it is included.
	setUntil := func(day time.Time, included bool) {
		for len(bases) > 0 && (bases[0].AsOf.Before(day) || included && bases[0].AsOf.Equal(day)) {
			if h := byID[bases[0].InstrumentID]; h != nil {
				h.set(bases[0])
			}
			bases = bases[1:]
		}
	}
	// valued is whether a correction counted all of what it found at the price of its day,
	// because none was held: it is set by apply, for each move.
	valued := false
	// apply does to the holding what the move says, and reports whether what it paid is known.
	apply := func(h *Holding, m move) bool {
		size := m.Quantity.Abs()
		whole := size
		if m.Kind == KindShareChange && h.changeShares(m.Quantity) {
			return true
		}
		switch {
		case m.Kind == KindShareChange:
			// New shares of what is not there: something was not recorded, as when a
			// reconciliation finds it.
			m.paid, m.known = v.Value(m.InstrumentID, size, m.Day)
			valued = true
		case m.Book != BookAdjustment:
		case m.Quantity.IsNegative():
			taken := decimal.Min(size, decimal.Max(h.Quantity, decimal.Zero))
			cost := h.costOf(taken)
			h.take(taken, cost)
			h.lost, h.lostCost = h.lost.Add(taken), h.lostCost.Add(cost)
			h.missing = h.missing.Sub(size.Sub(taken))
			return true
		default:
			found := decimal.Min(size, h.missing.Neg())
			h.missing = h.missing.Add(found)
			size = size.Sub(found)
			if back := decimal.Min(size, h.lost); back.IsPositive() {
				cost := h.lostCost
				if back.LessThan(h.lost) {
					cost = cost.Mul(back).Div(h.lost)
				}
				h.lost, h.lostCost = h.lost.Sub(back), h.lostCost.Sub(cost)
				h.add(back, cost)
				size = size.Sub(back)
			}
			if size.IsZero() {
				return true
			}
			if h.Quantity.IsPositive() {
				h.Cost = h.Cost.Add(h.Cost.Mul(size).Div(h.Quantity))
				h.Quantity = h.Quantity.Add(size)
				return true
			}
			m.paid, m.known = v.Value(m.InstrumentID, size, m.Day)
			valued = size.Equal(whole)
		}
		if m.Quantity.IsPositive() {
			estimated := m.Book == BookOpening || m.Book == BookAdjustment || m.Kind == KindShareChange
			if h.Quantity.IsNegative() {
				// It is the cost of what was sold before it was there.
				h.RealisedUnknown = h.RealisedUnknown || !m.known
				h.RealisedEstimated = h.RealisedEstimated || estimated
			}
			h.add(size, m.paid)
			h.Unknown, h.Estimated = h.Unknown || !m.known, h.Estimated || estimated
		} else {
			h.RealisedUnknown = h.RealisedUnknown || h.Unknown || !m.known
			h.RealisedEstimated = h.RealisedEstimated || h.Estimated
			h.take(size, m.paid)
			if !h.Quantity.IsPositive() {
				h.CostSetOn = nil
			}
		}
		return m.known
	}
	for _, m := range moves {
		setUntil(m.Day, m.Quantity.IsNegative() && m.Kind != KindShareChange)
		h := byID[m.InstrumentID]
		if h == nil {
			h = &Holding{InstrumentID: m.InstrumentID}
			byID[m.InstrumentID] = h
			order = append(order, m.InstrumentID)
		}
		// What the cost grew by, less what was gained, is the money that went in: a sale takes
		// its cost out and gains the rest of what it gave, so what it gave came out.
		cost, realised := h.Cost, h.Realised
		valued = false
		known := apply(h, m)
		paid := h.Cost.Sub(cost).Sub(h.Realised.Sub(realised))
		corrected := m.Book == BookAdjustment || m.Kind == KindShareChange
		if corrected {
			paid = h.undo(paid)
		}
		if !paid.IsZero() {
			h.Payments = append(h.Payments, Payment{Day: m.Day, Amount: paid, corrected: corrected, atCost: corrected && !valued})
		}
		h.PaymentsUnknown = h.PaymentsUnknown || !known
	}
	if len(bases) > 0 {
		setUntil(bases[len(bases)-1].AsOf, true)
	}
	holdings := make([]Holding, len(order))
	for i, id := range order {
		holdings[i] = *byID[id]
		if holdings[i].short && !holdings[i].missing.IsZero() {
			holdings[i].Estimated = true
		}
		holdings[i].Quantity = holdings[i].Quantity.Add(holdings[i].missing)
	}
	return holdings
}
