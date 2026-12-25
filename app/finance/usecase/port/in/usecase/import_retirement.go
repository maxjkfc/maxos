package usecase

import (
	"context"
	"time"
)

// The ledger was filled by an import, which knows what it recorded by the names of the
// accounts and by its own keys, and takes what it finds changed for something to put
// back. While it is in use, the tools therefore leave alone what they did not record:
// they neither confirm, discard nor void it, and neither rename nor archive an account
// that has any of it.
//
// The owner retires the import when they stop using it. From then on the import
// records, confirms and voids nothing, and the tools treat every transaction as their
// own. It is one way: once the tools have changed what the import recorded, the import
// could not tell its own work any more.

// RetireImport retires the import. Asking again changes nothing.
type RetireImport interface {
	RetireImport(ctx context.Context) (RetireImportOutput, error)
}

// RetireImportOutput says when the import was retired, and whether it was before this
// call.
type RetireImportOutput struct {
	RetiredAt time.Time
	Already   bool
}

// GetImportRetirement returns when the import was retired, or nil when it is in use.
type GetImportRetirement interface {
	GetImportRetirement(ctx context.Context) (*time.Time, error)
}
