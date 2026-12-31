package usecase

import (
	"context"

	"github.com/google/uuid"
)

// GetUse returns how many transactions of the last days up to today, drafts included and
// voided ones not, moved each account and were of each category: what a form puts first.
type GetUse interface {
	GetUse(ctx context.Context) (GetUseOutput, error)
}

// GetUseOutput has an entry for each account and category that was used, by id.
type GetUseOutput struct {
	Accounts   map[uuid.UUID]int
	Categories map[uuid.UUID]int
}
