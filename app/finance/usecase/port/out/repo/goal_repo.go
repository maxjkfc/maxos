package repo

import (
	"context"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

// GoalRepo stores what the owner wants the net worth to reach: one goal, or none.
type GoalRepo interface {
	// Set stores it, in place of the one there is.
	Set(ctx context.Context, g model.Goal) error
	// Get returns it, or model.ErrNotFound.
	Get(ctx context.Context) (model.Goal, error)
	// Delete removes it, or returns model.ErrNotFound.
	Delete(ctx context.Context) error
}
