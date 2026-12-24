package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// MaxPeriodYears is how many years a report of a period may cover at most.
const MaxPeriodYears = 30

// ErrPeriodTooLong is returned for a report of more than MaxPeriodYears.
var ErrPeriodTooLong = errors.New("the period is too long to report on")

// ErrInvalidSpan is returned for a span that is not one of a day, a week, a month and a year.
var ErrInvalidSpan = errors.New("the span is not day, week, month or year")

// GetPeriodReport returns what was earned and spent in a day, a week, a month, a year or any
// range of days, beside the period before it, by category and step by step. It counts what the
// monthly review and the spending count: the confirmed transactions up to today, in the base
// currency.
//
// A range that ends before it starts is model.ErrDateRangeReversed, and one without both of
// its ends model.ErrDateRangeRequired.
type GetPeriodReport interface {
	GetPeriodReport(ctx context.Context, in GetPeriodReportInput) (PeriodReport, error)
}

// GetPeriodReportInput says which days.
type GetPeriodReportInput struct {
	// Span is "day", "week", "month" or "year" for the one that From is in, and To is not
	// read; weeks start on Mondays. It is empty for the days from From to To.
	Span     string
	From, To time.Time
}

// PeriodAmounts are what was earned and spent, all of them positive but for a refund that is
// larger than what was spent, and what is left: Income and Rewards less Expense.
type PeriodAmounts struct {
	Income, Rewards, Expense, Saved decimal.Decimal
}

// PeriodReport is how a period went.
type PeriodReport struct {
	// Days is the period, and Before what it is compared with: the span before or as many days
	// before it, and only as far into them as today is into the period when it is not over.
	Days, Before DayRange
	// Begun is false for a period to come, of which there is nothing.
	Begun bool
	// Partial tells that Before is only a part of the period before, since this one is not over.
	Partial bool

	PeriodAmounts
	// Previous is of the days of Before, and Since is how much more it is now.
	Previous, Since PeriodAmounts

	// Categories are the top-level ones that something was spent on in either of the two, their
	// subcategories included, the largest in the period first.
	Categories []PeriodCategory

	// Step is how the period is divided: "day", "week", "month" or "year". Steps are all of
	// it, the oldest first; the first and the last may be cut short by the period.
	Step  string
	Steps []PeriodStep
}

// PeriodCategory is what was spent on a category.
type PeriodCategory struct {
	CategoryID              uuid.UUID
	Amount, Previous, Since decimal.Decimal
}

// PeriodStep is a part of a period.
type PeriodStep struct {
	Days DayRange
	PeriodAmounts
}
