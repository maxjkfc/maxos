package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

const (
	// MaxScansADay is how many pictures may be given in a day, whatever became of them:
	// each costs what the model charges for it.
	MaxScansADay = 30
	// MaxScanEntries is how many transactions are noted from one picture; what a picture
	// has beyond them is told as skipped.
	MaxScanEntries = 40
	// MaxScanPicture is the most bytes of a picture that RequestScan takes: what a model
	// takes of one, with room for how it is written when it is sent.
	MaxScanPicture = 3_500_000
)

// ErrScanPicture is returned for a picture that is of no kind a model takes, or is larger
// than MaxScanPicture.
var ErrScanPicture = errors.New("the picture is of no kind that is read, or too large")

// RequestScan gives a picture to a model to read the expenses off, a receipt, the screen of
// a payment or a list of them, and returns at once: what was read comes later, and GetScan
// has it when it does. Each expense that can be told whole is noted as a draft, as
// NoteExpense notes one, for the owner to confirm; nothing is confirmed here. The rest is
// told with why it was not noted (ScanEntry.Skipped).
//
// The picture leaves this machine, with the names of the accounts and of the categories of
// expenses, which the model chooses among. It is kept here, as it was sent, while a draft
// that was read off it waits, and deleted as the last of them is confirmed or discarded; one
// that nothing was noted from is not kept at all.
//
// While a scan is pending no other is begun: the one that is pending is returned
// (Already). A picture that is not taken is ErrScanPicture, an account to fall back on
// that is none in use an *UnknownNameError, and one more than MaxScansADay in a day
// model.ErrScanLimit.
type RequestScan interface {
	RequestScan(ctx context.Context, in RequestScanInput) (RequestScanOutput, error)
}

// RequestScanInput is the picture.
type RequestScanInput struct {
	// MediaType is "image/jpeg" or "image/png", and Picture the bytes of it. What a
	// camera adds to a photograph, such as where it was taken, goes on with it: the one
	// who gives it takes that out first.
	MediaType string
	Picture   []byte
	// Account, when set, is the name of the account that paid what the picture does not
	// tell the account of: one that can pay an expense, which a loan cannot.
	Account string
	// Actor is who gives it.
	Actor string
}

// RequestScanOutput is the scan that is now pending.
type RequestScanOutput struct {
	ID uuid.UUID
	// Already tells that it was pending before, and the picture was not taken.
	Already bool
}

// GetScan returns one scan, or model.ErrNotFound.
type GetScan interface {
	GetScan(ctx context.Context, id uuid.UUID) (Scan, error)
}

// GetScanPicture returns the picture of a scan, or model.ErrNotFound when it is not kept: no
// draft that was read off it waits any more.
type GetScanPicture interface {
	GetScanPicture(ctx context.Context, id uuid.UUID) (ScanPicture, error)
}

// ScanPicture is a picture as it was sent to the model.
type ScanPicture struct {
	// MediaType is "image/jpeg" or "image/png".
	MediaType string
	Data      []byte
}

// ListScanPictures returns the drafts that the picture they were read off is kept for, each
// with the scan of it.
type ListScanPictures interface {
	ListScanPictures(ctx context.Context) (map[uuid.UUID]uuid.UUID, error)
}

// ShareScanPicture has the picture that is kept for the draft from, if there is one, kept for
// the draft to as well, which from was changed into: before from is discarded, which may
// delete it. from has it still when it turns out that it stays.
type ShareScanPicture interface {
	ShareScanPicture(ctx context.Context, from, to uuid.UUID) error
}

// Scan is a picture that was given, and what came of it.
type Scan struct {
	ID uuid.UUID
	// Status is "pending", "done" or "failed", as that of an Analysis: one that was
	// pending for longer than reading may take is failed, as "interrupted". What was
	// noted before a scan failed is in Entries, and stays noted.
	Status  string
	Entries []ScanEntry
	// Remark is what the model said of the picture as a whole; it may be empty.
	Remark string
	// Failure is that of an Analysis, or "unread": the model answered, and not with what
	// it was asked for.
	Failure      string
	Model        string
	InputTokens  int
	OutputTokens int
	RequestedAt  time.Time
	FinishedAt   *time.Time
}

// ScanEntry is one transaction that was read off the picture.
type ScanEntry struct {
	// TransactionID is the draft it was noted as; nil when it was not.
	TransactionID *uuid.UUID
	// Skipped is why it was not noted, and empty when it was: "account" (the picture
	// does not tell which account paid), "category", "amount", "date", "currency", "kind"
	// (it is no expense), "twice" (a transaction of the same day, account and amount is
	// there already), "name" (the account or category that was read is none in use),
	// "rate" (no exchange rate of the day), "many" (the picture has more than
	// MaxScanEntries) or "other".
	Skipped string
	// What was read, as it was read: Day and Amount are nil when they were not.
	Day         *time.Time
	Amount      *decimal.Decimal
	Currency    string
	Account     string
	Category    string
	Description string
}
