package usecase

import (
	"context"
	"errors"
	"fmt"
	"time"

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
// (a *BlockedError), as Apply does. It also refuses an export that ends before the import
// in the ledger does (an *OlderExportError) unless AfterExport is set, though Apply takes
// it: rows that were added or edited since it was made look like rows that are gone.
type Void interface {
	Void(ctx context.Context, in VoidInput) (VoidOutput, error)
}

// VoidInput says what to take back.
type VoidInput struct {
	Files
	// Expected is the user's word that it is to be done: how many transactions are to be
	// taken back, as the output of a call without it has them in Found. Another number is a
	// *VoidCountError, and nothing is changed: the export, the mapping or the ledger is not
	// what the user looked at. At zero nothing is changed.
	Expected int
	// BeforeExport is the user's word that the rows before the first one of the export
	// were deleted in MOZE, and that the export is not cut short: then what LaterStart has
	// in Before is what is taken back, and only that. It is ignored for an export that
	// does not begin later.
	BeforeExport bool
	// AfterExport is the user's word that the export is the newest one, and that the rows
	// after its last day were deleted in MOZE, or moved to an earlier one: then what the
	// ledger has after that day is what is taken back, and only that. It is ignored for an
	// export that the ledger has nothing after.
	AfterExport bool
}

// VoidOutput says what was found, and what was done. A call that fails has done what
// Voided and Discarded say.
type VoidOutput struct {
	// Warnings are what is odd in the mapping, which the plan tells too.
	Warnings []model.Warning
	// Export is the path of the export, and First and Last the days of its rows.
	Export      string
	First, Last time.Time
	// Stale, Orphans, Before and After are what is to be taken back, by why: see StaleUnit,
	// Orphan, LaterStart and AfterExport. Orphans are confirmed ones only.
	Stale   []StaleUnit
	Orphans []Orphan
	Before  []Orphan
	After   []Orphan
	// Found is how many transactions they are; Voided and Discarded are how many
	// confirmed ones were voided and drafts discarded.
	Found     int
	Voided    int
	Discarded int
}

// ErrOlderExport is what Void refuses an export that ends before the import in the ledger
// does with.
var ErrOlderExport = errors.New("the export ends before the import in the ledger does")

// OlderExportError is that refusal. Nothing was changed.
type OlderExportError struct {
	// Last is the last day of the export, and LedgerLast that of the import in the
	// ledger, which has Count transactions after Last.
	Last, LedgerLast time.Time
	Count            int
}

func (e *OlderExportError) Error() string {
	return fmt.Sprintf("%v: the export ends on %s, and the ledger has %d transactions of the import after it, the last on %s; nothing was changed",
		ErrOlderExport, e.Last.Format(time.DateOnly), e.Count, e.LedgerLast.Format(time.DateOnly))
}

// Is tells ErrOlderExport.
func (e *OlderExportError) Is(target error) bool { return target == ErrOlderExport }

// VoidCountError is what Void refuses a number with that is not how many transactions there
// are to take back. Nothing was changed.
type VoidCountError struct{ Expected, Found int }

func (e *VoidCountError) Error() string {
	return fmt.Sprintf("there are %d transactions to take back, not %d; nothing was changed", e.Found, e.Expected)
}
