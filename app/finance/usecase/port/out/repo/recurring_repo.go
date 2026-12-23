package repo

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

// RecurringRepo stores the recurring charges and what became of them.
type RecurringRepo interface {
	// Save stores the charge, or replaces the one with its id. model.ErrAlreadyExists is
	// for a name that another has.
	Save(ctx context.Context, c model.RecurringCharge) error
	// List returns all charges, those that ended too, by name.
	List(ctx context.Context) ([]model.RecurringCharge, error)
	// Settled returns every due day of every charge that has been settled.
	Settled(ctx context.Context) ([]model.RecurringSettled, error)
	// Settle says what became of a due day, in place of what was said before.
	// model.ErrAlreadyExists is for a transaction that is another charge or due day.
	Settle(ctx context.Context, s model.RecurringSettled) error
	// Unsettle forgets what became of a due day, if anything was said.
	Unsettle(ctx context.Context, chargeID uuid.UUID, dueOn time.Time) error
}
