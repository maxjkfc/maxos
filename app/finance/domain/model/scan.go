package model

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// ErrScanLimit is returned when as many pictures were given today as a day may have.
var ErrScanLimit = errors.New("no more pictures today")

// ScanSkipped is why what was read off a picture was not noted, as a word.
type ScanSkipped string

// Why an entry of a picture is not noted.
const (
	// ScanSkippedAccount: the picture does not tell which account paid.
	ScanSkippedAccount ScanSkipped = "account"
	// ScanSkippedCategory: nothing tells what category it is of.
	ScanSkippedCategory ScanSkipped = "category"
	// ScanSkippedAmount: the amount cannot be read, or is nothing.
	ScanSkippedAmount ScanSkipped = "amount"
	// ScanSkippedDate: the day cannot be read, or has not come.
	ScanSkippedDate ScanSkipped = "date"
	// ScanSkippedCurrency: the currency is none of those in use.
	ScanSkippedCurrency ScanSkipped = "currency"
	// ScanSkippedKind: it is no expense: an income, a transfer, a refund.
	ScanSkippedKind ScanSkipped = "kind"
	// ScanSkippedTwice: a transaction of the same day, account and amount is there already.
	ScanSkippedTwice ScanSkipped = "twice"
	// ScanSkippedName: the account or the category that was read is none that is in use,
	// or names more than one.
	ScanSkippedName ScanSkipped = "name"
	// ScanSkippedRate: the exchange rate of the day cannot be had.
	ScanSkippedRate ScanSkipped = "rate"
	// ScanSkippedMany: the picture has more entries than are noted from one.
	ScanSkippedMany ScanSkipped = "many"
	// ScanSkippedOther: anything else, which the log has.
	ScanSkippedOther ScanSkipped = "other"
)

// ScanEntry is one transaction that was read off a picture, and what came of it: the draft
// it was noted as, or why it was not. What was read is kept as it was read, right or not.
type ScanEntry struct {
	// TransactionID is the draft it was noted as; nil when it was not noted.
	TransactionID *uuid.UUID
	// Skipped is why it was not noted; empty when it was.
	Skipped ScanSkipped
	// Day is nil when no day was read.
	Day *time.Time
	// Amount is nil when no amount was read.
	Amount      *decimal.Decimal
	Currency    string
	Account     string
	Category    string
	Description string
}

// Scan is a picture that the owner gave a model to read transactions off, and what came of
// it. The picture is kept apart, and only while a draft read off it waits. A scan that failed keeps what was noted before it did.
type Scan struct {
	ID      uuid.UUID
	Status  AnalysisStatus
	Entries []ScanEntry
	// Remark is what the model said of the picture as a whole.
	Remark string
	// Failure is why no answer came, in the words of an analysis that failed, and
	// AnalysisFailedUnread when the answer could not be read.
	Failure      AnalysisFailure
	Model        string
	InputTokens  int
	OutputTokens int
	Actor        string
	RequestedAt  time.Time
	FinishedAt   *time.Time
}

// AnalysisFailedUnread: the model answered, and the answer was not what it was asked for.
const AnalysisFailedUnread AnalysisFailure = "unread"

// NewScan returns a pending scan, asked for at now.
func NewScan(id uuid.UUID, actor string, now time.Time) Scan {
	return Scan{ID: id, Status: AnalysisPending, Actor: actor, RequestedAt: now}
}
