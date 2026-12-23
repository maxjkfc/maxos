package usecase

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// GetSpendingComparison returns what was spent in a month beside what was spent in the
// month before and in the same month of the year before, by top-level category, with the
// definition of spent that GetSpending has.
//
// The month today is in is not over, so it is compared with the same days of the other two:
// on the 14th, with their first 14 days. A month that is over is compared with the whole of
// them. A month that is not given is model.ErrMonthRequired.
type GetSpendingComparison interface {
	GetSpendingComparison(ctx context.Context, in GetSpendingComparisonInput) (GetSpendingComparisonOutput, error)
}

// GetSpendingComparisonInput is the month to read: any day of it.
type GetSpendingComparisonInput struct {
	Month time.Time
}

// DayRange is a range of days, both included, as dates at midnight UTC.
type DayRange struct {
	From, To time.Time
}

// ComparedSpending is what was spent in the month and in the two it is compared with, in the
// base currency. SinceLastMonth and SinceLastYear are how much more it is in the month:
// negative when it is less.
type ComparedSpending struct {
	Amount         decimal.Decimal
	LastMonth      decimal.Decimal
	SinceLastMonth decimal.Decimal
	LastYear       decimal.Decimal
	SinceLastYear  decimal.Decimal
}

// ComparedCategory is ComparedSpending of a top-level category, its subcategories included.
type ComparedCategory struct {
	CategoryID uuid.UUID
	ComparedSpending
}

// GetSpendingComparisonOutput holds the comparison.
type GetSpendingComparisonOutput struct {
	// Days are the days of the month that count, up to today, and LastMonth and LastYear
	// those they are compared with.
	Days, LastMonth, LastYear DayRange
	// Begun is false for a month to come: there is nothing to compare, and nothing else is
	// set.
	Begun bool
	Total ComparedSpending
	// Categories are those that something was spent on in any of the three, the largest in the
	// month first.
	Categories []ComparedCategory
}
