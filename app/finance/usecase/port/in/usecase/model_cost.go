package usecase

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

const (
	// ModelCostMonths is how many months GetModelCosts goes back, this one among them.
	ModelCostMonths = 12
	// MaxRecentModelCalls is how many calls GetModelCosts lists.
	MaxRecentModelCalls = 50
)

// GetModelCosts returns what asking the model cost in each of the last months and by what
// it was asked for, and the last calls. Every call that the model answered is in it, one
// whose answer was of no use too. It is the list price of the tokens, in USD: what is
// billed may differ, by a discount or a tax, or by a call that was given up before its
// answer came, of which nothing is known here.
type GetModelCosts interface {
	GetModelCosts(ctx context.Context) (ModelCosts, error)
}

// GetModelCost returns what was asked for one analysis, scan or fetch of invoices cost.
type GetModelCost interface {
	GetModelCost(ctx context.Context, subject uuid.UUID) (ModelSpend, error)
}

// ModelSpend is what some calls took. Cost is in USD and of those whose price is known;
// Unpriced is how many are not among them.
type ModelSpend struct {
	Calls    int
	Cost     decimal.Decimal
	Unpriced int
}

// ModelCosts is what asking the model cost.
type ModelCosts struct {
	// Months are the last ModelCostMonths, the latest first, those without a call too.
	Months []ModelCostOfMonth
	Recent []ModelCall
}

// ModelCostOfMonth is what the calls of a month took, in all and by what they were for.
type ModelCostOfMonth struct {
	// Month is the first day of it, as a date at midnight UTC.
	Month time.Time
	ModelSpend
	Analysis, Scan, Invoices ModelSpend
}

// ModelCall is one time the model answered.
type ModelCall struct {
	// Purpose is "analysis", "scan" or "invoices", and SubjectID which of them.
	Purpose      string
	SubjectID    uuid.UUID
	Model        string
	InputTokens  int
	OutputTokens int
	// Cost is in USD; nil when the price of the model is not known.
	Cost    *decimal.Decimal
	AskedAt time.Time
}
