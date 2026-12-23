package usecase

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// GetInvestments returns what I hold of every instrument that is not a currency, what it cost
// and what it is worth today, in the base currency, and what was gained by selling. Only
// confirmed transactions count, up to today.
//
// The cost is the average cost, whatever account the instrument is in. What was paid in
// another currency is worth the rate of the day it was paid on, so the gain has the change of
// the rate in it. Fees are expenses, and are not in the cost.
type GetInvestments interface {
	GetInvestments(ctx context.Context) (GetInvestmentsOutput, error)
}

// Investment is an instrument that is or was held.
type Investment struct {
	InstrumentID uuid.UUID
	Code         string
	Quantity     decimal.Decimal
	// Cost, AverageCost and Realised are nil when the cost cannot be told, because a price or
	// a rate that it needs is missing.
	Cost        *decimal.Decimal
	AverageCost *decimal.Decimal
	Realised    *decimal.Decimal
	// Estimated tells that some of the cost is the price of the day it was first recorded on.
	Estimated bool
	// Price, PriceOn and Value are nil when there is no price.
	Price   *decimal.Decimal
	PriceOn *time.Time
	Value   *decimal.Decimal
	// Unrealised is Value less Cost: nil when either is.
	Unrealised *decimal.Decimal
}

// GetInvestmentsOutput holds the instruments, by the size of their value, the largest first,
// and those without one last.
type GetInvestmentsOutput struct {
	Day         time.Time
	Investments []Investment
	// Cost, Value and Unrealised add up those of which all three are known, and are nil when
	// there is none. Realised adds up those of which it is known, which needs no price of today.
	Cost, Value, Unrealised *decimal.Decimal
	Realised                decimal.Decimal
	// Incomplete tells that something is not known, and is in none of the sums it belongs to.
	Incomplete bool
}
