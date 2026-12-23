package model

import (
	"bytes"
	"cmp"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// ComparableDays returns the days of the month other that what was spent in the month is
// fairly compared with, both included. For a month that is over they are the whole of
// other. For the month today is in, which has only been spent in up to today, they end on
// the same day of other, or on its last day when it is shorter; on the last day of the month
// that is the whole of other too. today is a date as DateOf makes it.
func ComparableDays(month, other, today time.Time) (from, through time.Time) {
	from, through = MonthOf(other), LastDayOf(other)
	if sameMonth(month, today) && today.Before(LastDayOf(today)) {
		if day := from.AddDate(0, 0, today.Day()-1); day.Before(through) {
			through = day
		}
	}
	return from, through
}

// SpendingComparison is what was spent on a top-level category, its subcategories
// included, in a month and in the two it is compared with.
type SpendingComparison struct {
	CategoryID                  uuid.UUID
	Amount, LastMonth, LastYear decimal.Decimal
}

// CompareSpending puts what was spent in a month beside what was spent in the month before
// and in the same month of the year before, for every top-level category that something was
// spent on in any of the three. The largest in the month come first, then the largest in the
// month before, and then by category id.
func CompareSpending(month, lastMonth, lastYear []TopLevelSpending) []SpendingComparison {
	var (
		compared []SpendingComparison
		index    = make(map[uuid.UUID]int) // the place of each category in compared
	)
	add := func(spending []TopLevelSpending, amount func(*SpendingComparison) *decimal.Decimal) {
		for _, s := range spending {
			i, seen := index[s.CategoryID]
			if !seen {
				i = len(compared)
				index[s.CategoryID] = i
				compared = append(compared, SpendingComparison{CategoryID: s.CategoryID})
			}
			*amount(&compared[i]) = s.Total
		}
	}
	add(month, func(c *SpendingComparison) *decimal.Decimal { return &c.Amount })
	add(lastMonth, func(c *SpendingComparison) *decimal.Decimal { return &c.LastMonth })
	add(lastYear, func(c *SpendingComparison) *decimal.Decimal { return &c.LastYear })
	slices.SortFunc(compared, func(a, b SpendingComparison) int {
		return cmp.Or(b.Amount.Cmp(a.Amount), b.LastMonth.Cmp(a.LastMonth), bytes.Compare(a.CategoryID[:], b.CategoryID[:]))
	})
	return compared
}

// MonthProgress returns how many days of the month have begun by today, today included,
// and how many it has: none of a month to come, all of one that is over.
func MonthProgress(month, today time.Time) (begun, days int) {
	last := LastDayOf(month)
	switch days = last.Day(); {
	case today.Before(MonthOf(month)):
		return 0, days
	case today.Before(last):
		return today.Day(), days
	default:
		return days, days
	}
}

// AheadOfTime reports whether more of the budget has been spent than of the month has gone
// by. It is never so of a month that has not begun or is over, nor of a budget of nothing.
func AheadOfTime(spent, budget decimal.Decimal, begun, days int) bool {
	if begun == 0 || begun >= days || !budget.IsPositive() {
		return false
	}
	return spent.Mul(decimal.NewFromInt(int64(days))).GreaterThan(budget.Mul(decimal.NewFromInt(int64(begun))))
}
