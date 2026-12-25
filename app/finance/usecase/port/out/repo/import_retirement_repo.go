package repo

import (
	"context"
	"time"
)

// ImportRetirementRepo stores whether the owner has retired the import, and when.
type ImportRetirementRepo interface {
	// Retire stores that it is retired, unless it is already, and returns whether this
	// call was the one that did.
	Retire(ctx context.Context) (bool, error)
	// RetiredAt returns when it was retired, or nil when it is not.
	RetiredAt(ctx context.Context) (*time.Time, error)
}
