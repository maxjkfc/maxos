package usecase

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
)

// GetMonthlyReview returns how a month went, in one answer: what was earned, spent and saved,
// what the spending was on beside the month before, the budgets, the net worth, and what is
// still to be done before the month can be trusted. It is put together of what the other use
// cases say, and has no figure of its own.
//
// The month today is in is reviewed up to today. A month to come is ErrMonthNotBegun, and one
// of over MaxNetWorthMonths ago model.ErrNetWorthMonths.
type GetMonthlyReview interface {
	GetMonthlyReview(ctx context.Context, in GetMonthlyReviewInput) (MonthlyReview, error)
}

// GetMonthlyReviewInput is the month: any day of it.
type GetMonthlyReviewInput struct {
	Month time.Time
}

// MonthlyReview is how a month went. Amounts are in the base currency.
type MonthlyReview struct {
	// Days are the days of the month up to today, and LastMonth those it is compared with
	// (see GetSpendingComparison). Over is whether the month is.
	Days, LastMonth DayRange
	Over            bool

	Income, Rewards, Expense, Saved decimal.Decimal
	// SavingRate is how much of Income and Rewards Saved is, in hundredths to one place. It is
	// nil when nothing was earned.
	SavingRate *decimal.Decimal
	// Spent is Expense beside that of the days of the month before.
	Spent ComparedSpending
	// Top are the categories that most was spent on, at most ReviewCategories of them, and
	// Rose those that grew the most since the month before, the most first.
	Top, Rose []ReviewedCategory

	// NetWorth is at the end of the month, or today. It is nil for a month before the ledger
	// has anything.
	NetWorth *NetWorthMonth

	// Budgets are those of the areas that had one in the month.
	Budgets []ReviewedBudget

	// Drafts is how many transactions of the month wait to be confirmed, and EarlierDrafts
	// those of the months before, which would change LastMonth and NetWorth.
	Drafts, EarlierDrafts int
	// Unreconciled are the accounts in use that held something at the end of the days, and
	// were not reconciled on the last of them or since in every instrument that they held.
	Unreconciled []UnreconciledAccount
}

// UnreconciledAccount is an account by its name, and the last day that everything it held had
// been reconciled by, which is nil when something never was.
type UnreconciledAccount struct {
	Account string
	Last    *time.Time
}

// ReviewCategories is how many categories a review names in each list.
const ReviewCategories = 5

// ReviewedCategory is a top-level category by its name.
type ReviewedCategory struct {
	Name string
	ComparedSpending
}

// ReviewedBudget is a budget of an area by its name.
type ReviewedBudget struct {
	Area          string
	Budget, Spent decimal.Decimal
	Over, Ahead   bool
}
