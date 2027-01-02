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

// ScanPicture is a picture as it was sent to the model.
type ScanPicture struct {
	MediaType string
	Data      []byte
}

// ScanRepo stores the pictures that were given to be read: what came of each, and the
// picture itself while a draft that was read off it waits.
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
	// CountSince returns how many were asked for at since or after it, whatever became of them.
	CountSince(ctx context.Context, since time.Time) (int, error)
	// PendingSince returns the last scan asked for at since or after it that is still
	// pending, or nil when there is none.
	PendingSince(ctx context.Context, since time.Time) (*uuid.UUID, error)
	// KeepPicture keeps the picture of a scan that is pending, and LinkDraft has it kept for
	// a draft that was read off it. It goes with the last of them (DropPictures).
	KeepPicture(ctx context.Context, id uuid.UUID, picture ScanPicture) error
	LinkDraft(ctx context.Context, id, draft uuid.UUID) error
	// DropPictures deletes the pictures of which no draft is left, but those of a scan that
	// is pending, as TransactionRepo.DropPictures does.
	DropPictures(ctx context.Context) error
	// Picture returns the picture of a scan, or model.ErrNotFound when none is kept.
	Picture(ctx context.Context, id uuid.UUID) (ScanPicture, error)
	// PicturedDrafts returns the scan of each draft that a picture is kept for.
	PicturedDrafts(ctx context.Context) (map[uuid.UUID]uuid.UUID, error)
	// SharePicture has the picture that is kept for the draft from, if there is one, kept for
	// to as well.
	SharePicture(ctx context.Context, from, to uuid.UUID) error
}
