package usecase

import (
	"context"

	"github.com/google/uuid"
)

// GetUse returns how many expenses, incomes and transfers of the last days up to today
// used each account and category: what a form puts first. Drafts count; what is voided,
// what a rule added after another transaction and the periods of a plan do not.
type GetUse interface {
	GetUse(ctx context.Context) (GetUseOutput, error)
}

// GetUseOutput has an entry for each account and category that was used, by id.
type GetUseOutput struct {
	// Spending are the accounts of the expenses, and Earning those of the incomes.
	Spending, Earning map[uuid.UUID]int
	// From and To are the accounts the transfers took from and gave to.
	From, To map[uuid.UUID]int
	// Categories are those of the expenses and the incomes; one counts for itself and
	// not for those under it.
	Categories map[uuid.UUID]int
	// In is how many times each account was used in each instrument, whatever for.
	In map[uuid.UUID]map[uuid.UUID]int
}
