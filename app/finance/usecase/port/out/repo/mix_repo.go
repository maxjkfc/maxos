package repo

import (
	"context"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

// MixRepo stores what the owner wants the net worth to be made of, and the band that a sort
// of thing may be away from it: one mix, or none.
type MixRepo interface {
	// Set stores them, in place of those there are.
	Set(ctx context.Context, m model.TargetMix, band decimal.Decimal) error
	// Get returns them, or model.ErrNotFound.
	Get(ctx context.Context) (model.TargetMix, decimal.Decimal, error)
	// Delete removes it, or returns model.ErrNotFound.
	Delete(ctx context.Context) error
}
