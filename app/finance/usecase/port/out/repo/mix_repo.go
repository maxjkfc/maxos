package repo

import (
	"context"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

// MixRepo stores what the owner wants the net worth to be made of: one mix, or none.
type MixRepo interface {
	// Set stores it, in place of the one there is.
	Set(ctx context.Context, m model.TargetMix) error
	// Get returns it, or model.ErrNotFound.
	Get(ctx context.Context) (model.TargetMix, error)
	// Delete removes it, or returns model.ErrNotFound.
	Delete(ctx context.Context) error
}
