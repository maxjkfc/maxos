package usecase

import (
	"context"

	"github.com/maxjkfc/maxos/app/importer/domain/model"
)

// Void takes back what the import recorded and the ledger should not have any more, as
// Apply, Confirm, Verify and Status tell the user to: the confirmed transactions of the
// units that are stale, and the confirmed orphans. A plan of instalments that holds units
// back is one of the orphans. It never touches a transaction that is what the plan says,
// nor one that the import did not record. Apply then records what the plan says instead.
//
// It refuses an export that begins after the import in the ledger does (a
// *LaterStartError) unless BeforeExport is set, and a plan or a mapping that is not ready
// (a *BlockedError), as Apply does.
type Void interface {
	Void(ctx context.Context, in VoidInput) (VoidOutput, error)
}

// VoidInput says what to take back.
type VoidInput struct {
	Files
	// Confirmed is the user's word that it is to be done. Without it nothing is changed,
	// and the output says what would be.
	Confirmed bool
	// BeforeExport is the user's word that the rows before the first one of the export
	// were deleted in MOZE, and that the export is not cut short: then what LaterStart has
	// in Before is what is taken back, and only that. It is ignored for an export that
	// does not begin later.
	BeforeExport bool
}

// VoidOutput says what was found, and what was done. A call that fails has done what
// Voided and Discarded say.
type VoidOutput struct {
	// Warnings are what is odd in the mapping, which the plan tells too.
	Warnings []model.Warning
	// Stale, Orphans and Before are what is to be taken back, by why: see StaleUnit,
	// Orphan and LaterStart. Orphans are confirmed ones only.
	Stale   []StaleUnit
	Orphans []Orphan
	Before  []Orphan
	// Found is how many transactions they are; Voided and Discarded are how many
	// confirmed ones were voided and drafts discarded.
	Found     int
	Voided    int
	Discarded int
}
