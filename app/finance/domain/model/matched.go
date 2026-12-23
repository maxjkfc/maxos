package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// MatchedBalance is a reconciliation that had no difference: what an account really held on a
// day was what the ledger said. It makes no transaction, and is kept to say when the account
// was last reconciled.
type MatchedBalance struct {
	IdempotencyKey string
	AccountID      uuid.UUID
	InstrumentID   uuid.UUID
	ObservedOn     time.Time
	Quantity       decimal.Decimal
}

// ReconciledOn is the last day that an account was reconciled in an instrument.
type ReconciledOn struct {
	AccountID    uuid.UUID
	InstrumentID uuid.UUID
	Day          time.Time
}
