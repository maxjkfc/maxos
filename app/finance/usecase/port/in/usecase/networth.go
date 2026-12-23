package usecase

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// MaxNetWorthMonths is the most months GetNetWorth goes back.
const MaxNetWorthMonths = 120

// GetNetWorth returns what everything I have and owe is worth today in the base currency,
// and at the end of each of the last months, with why it changed. Only confirmed
// transactions count, up to today.
//
// An instrument is worth its price of the day, or of the last day before it that has one,
// but no more than two weeks before. One that has none is left out of the totals and named.
type GetNetWorth interface {
	GetNetWorth(ctx context.Context, in GetNetWorthInput) (GetNetWorthOutput, error)
}

// GetNetWorthInput says how many months to go back, the one today is in included: 1 to
// MaxNetWorthMonths, and 12 when it is zero.
type GetNetWorthInput struct {
	Months int
}

// NetWorthLine is what I have of an instrument.
type NetWorthLine struct {
	InstrumentID uuid.UUID
	Code         string
	// Held is what the accounts hold, Unbilled what is still to be charged of instalments,
	// which is zero or less, and Dealings what parties owe me less what I owe them.
	Held, Unbilled, Dealings decimal.Decimal
	Quantity                 decimal.Decimal
	// Price is what one unit is worth, on PriceOn, and Value what the quantity is. They are
	// nil when there is no price. The base currency has a price of one, of today.
	Price   *decimal.Decimal
	PriceOn *time.Time
	Value   *decimal.Decimal
}

// NetWorthChange is why the net worth changed. All but Expense, which is positive and takes
// away, add; together they are Total.
type NetWorthChange struct {
	Total      decimal.Decimal
	Income     decimal.Decimal
	Rewards    decimal.Decimal
	Expense    decimal.Decimal
	Investment decimal.Decimal
	FX         decimal.Decimal
	// Opening is what was there when it was first recorded, and Correction the quantities of
	// investments that a reconciliation put right.
	Opening    decimal.Decimal
	Correction decimal.Decimal
	// Other is the two of them together.
	Other decimal.Decimal
}

// NetWorthMonth is the net worth at the end of a month, or today for the one that is not
// over.
type NetWorthMonth struct {
	Month time.Time
	Day   time.Time
	Total decimal.Decimal
	// Missing are the codes of the instruments that had no price, which are not in Total.
	Missing []string
	// Income, Rewards and Expense, which is positive, are what was earned and spent in the month,
	// and Saved what is left: they need no price.
	Income, Rewards, Expense, Saved decimal.Decimal
	// Change is since the end of the month before. It is nil when it cannot be worked out,
	// because a price is missing.
	Change *NetWorthChange
}

// GetNetWorthOutput holds the net worth.
type GetNetWorthOutput struct {
	Day   time.Time
	Total decimal.Decimal
	// Lines are the instruments that there is something of, by the size of their value, the
	// largest first, and those without a price last.
	Lines []NetWorthLine
	// Months are oldest first, from the first month that has a transaction.
	Months []NetWorthMonth
}
