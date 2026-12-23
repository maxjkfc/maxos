package model

import (
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Movement is an amount that an account moved on a day, as a statement of the bank or
// as the ledger has it: negative when it left the account.
type Movement struct {
	On           time.Time
	InstrumentID uuid.UUID
	Quantity     decimal.Decimal
}

// MatchMovements pairs the lines of a statement with the entries of the ledger, one to
// one: a pair moves the same quantity of the same instrument, on days at most days apart.
// It makes as many pairs as there can be and, among those, the ones with the fewest days
// between them in all, so that the same amount spent on several days goes to the entry of
// its own day. It returns the index of the entry of each line, and -1 for a line that has
// none.
func MatchMovements(lines, entries []Movement, days int) []int {
	type key struct {
		instrument uuid.UUID
		quantity   string
	}
	group := func(ms []Movement) map[key][]int {
		out := make(map[key][]int)
		for i, m := range ms {
			k := key{m.InstrumentID, m.Quantity.String()}
			out[k] = append(out[k], i)
		}
		for _, indexes := range out {
			slices.SortStableFunc(indexes, func(a, b int) int { return ms[a].On.Compare(ms[b].On) })
		}
		return out
	}

	matched := make([]int, len(lines))
	for i := range matched {
		matched[i] = -1
	}
	byKey := group(entries)
	for k, ls := range group(lines) {
		pairInOrder(lines, entries, ls, byKey[k], days, matched)
	}
	return matched
}

// pairInOrder pairs lines and entries that differ only in their day, both given oldest
// first. Pairs never need to cross: swapping the entries of two that do leaves the days
// between them the same or fewer. So the best pairs of the first l lines and e entries
// follow from those of one less of either.
func pairInOrder(lines, entries []Movement, ls, es []int, days int, matched []int) {
	if len(es) == 0 {
		return
	}
	// pair outweighs any sum of days.
	pair := (days + 1) * (len(ls) + 1)
	worth := func(l, e int) (int, bool) {
		apart := DaysApart(lines[ls[l]].On, entries[es[e]].On)
		return pair - apart, apart <= days
	}
	best := make([][]int, len(ls)+1)
	for l := range best {
		best[l] = make([]int, len(es)+1)
	}
	for l := range ls {
		for e := range es {
			best[l+1][e+1] = max(best[l][e+1], best[l+1][e])
			if w, ok := worth(l, e); ok {
				best[l+1][e+1] = max(best[l+1][e+1], best[l][e]+w)
			}
		}
	}
	for l, e := len(ls), len(es); l > 0 && e > 0; {
		switch w, ok := worth(l-1, e-1); {
		case ok && best[l][e] == best[l-1][e-1]+w:
			matched[ls[l-1]] = es[e-1]
			l, e = l-1, e-1
		case best[l][e] == best[l-1][e]:
			l--
		default:
			e--
		}
	}
}

// DaysApart returns how many days there are between two days, whichever is first.
func DaysApart(a, b time.Time) int {
	return int(DateOf(a).Sub(DateOf(b)).Abs() / (24 * time.Hour))
}

// AboutEqual reports whether two amounts have the same sign and are at most a tenth apart.
func AboutEqual(a, b decimal.Decimal) bool {
	return a.Sign() == b.Sign() && a.Sub(b).Abs().Mul(decimal.NewFromInt(10)).LessThanOrEqual(decimal.Max(a.Abs(), b.Abs()))
}
