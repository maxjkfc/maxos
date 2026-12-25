package repo

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

// ScanResult is what came of a scan that is done: what was read, and what the model that
// read it said and took.
type ScanResult struct {
	Entries      []model.ScanEntry
	Remark       string
	Model        string
	InputTokens  int
	OutputTokens int
}

// ScanRepo stores the pictures that were given to be read, without the pictures.
type ScanRepo interface {
	// Lock lets one caller at a time through until its database transaction ends, as
	// AnalysisRepo.Lock does. It must be called in a transaction.
	Lock(ctx context.Context) error
	// Create stores a pending scan.
	Create(ctx context.Context, s model.Scan) error
	// Finish makes a pending scan done, with what came of it, and Fail makes it failed,
	// with why and with what was noted before it failed. Each reports whether it did: a
	// scan that is not pending is left as it is.
	Finish(ctx context.Context, id uuid.UUID, result ScanResult, at time.Time) (bool, error)
	Fail(ctx context.Context, id uuid.UUID, why model.AnalysisFailure, noted []model.ScanEntry, at time.Time) (bool, error)
	// Get returns one scan, or model.ErrNotFound.
	Get(ctx context.Context, id uuid.UUID) (model.Scan, error)
	// List returns the latest scans, the last asked for first, limit at most.
	List(ctx context.Context, limit int) ([]model.Scan, error)
	// CountSince returns how many were asked for at since or after it, whatever became of them.
	CountSince(ctx context.Context, since time.Time) (int, error)
	// PendingSince returns the last scan asked for at since or after it that is still
	// pending, or nil when there is none.
	PendingSince(ctx context.Context, since time.Time) (*uuid.UUID, error)
}
