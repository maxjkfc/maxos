package repo

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

// CostBasisRepo stores what the owner says that instruments had cost.
type CostBasisRepo interface {
	// Set stores it, in place of that of the same instrument and day.
	Set(ctx context.Context, b model.CostBasis) error
	// Delete removes that of the instrument and the day, or returns model.ErrNotFound.
	Delete(ctx context.Context, instrumentID uuid.UUID, asOf time.Time) error
	// List returns those of the days up to the day, oldest first.
	List(ctx context.Context, day time.Time) ([]model.CostBasis, error)
}
