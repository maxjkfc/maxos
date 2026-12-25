package repo

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

// AnalysisRepo stores the analyses that were asked for.
type AnalysisRepo interface {
	// Lock lets one caller at a time through until its database transaction ends: what
	// counts the analyses and then stores one takes it first, so that two requests cannot
	// both count before either stores. It must be called in a transaction.
	Lock(ctx context.Context) error
	// Create stores a pending analysis.
	Create(ctx context.Context, a model.Analysis) error
	// Finish makes a pending analysis done, with its answer, and Fail makes it failed, with
	// why. Each reports whether it did: an analysis that is not pending is left as it is.
	Finish(ctx context.Context, id uuid.UUID, answer model.AnalysisAnswer, at time.Time) (bool, error)
	Fail(ctx context.Context, id uuid.UUID, why model.AnalysisFailure, at time.Time) (bool, error)
	// Get returns one analysis, or model.ErrNotFound.
	Get(ctx context.Context, id uuid.UUID) (model.Analysis, error)
	// List returns the latest analyses, the last asked first, limit at most.
	List(ctx context.Context, limit int) ([]model.Analysis, error)
	// CountSince returns how many were asked for at since or after it, whatever became of them.
	CountSince(ctx context.Context, since time.Time) (int, error)
	// PendingSince returns the last analysis asked for at since or after it that is still
	// pending, or nil when there is none.
	PendingSince(ctx context.Context, since time.Time) (*uuid.UUID, error)
}
