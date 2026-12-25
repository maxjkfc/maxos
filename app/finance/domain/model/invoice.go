package model

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// ErrInvoiceFetchLimit is returned when the invoices were fetched as often today as a day may have.
var ErrInvoiceFetchLimit = errors.New("the invoices are not fetched again today")

// Why a fetch of the invoices fails, beside why a model does not answer (AnalysisFailure).
const (
	// InvoiceFetchFailedKey: where the invoices are kept refused the key it was asked with:
	// it is mistyped, has run out, or was deleted.
	InvoiceFetchFailedKey AnalysisFailure = "invoice-key"
	// InvoiceFetchFailedSource: where the invoices are kept did not answer, or not with
	// what it is known to answer with.
	InvoiceFetchFailedSource AnalysisFailure = "invoices"
	// InvoiceFetchFailedAccount: the account that the drafts are to charge is none that
	// can pay an expense.
	InvoiceFetchFailedAccount AnalysisFailure = "account"
)

// InvoiceWaiting is what stands where an invoice says why it was not noted while it is
// still to be tried again: the model did not tell its category, the rate of its day was
// not to be had, or noting it failed for a reason that may pass.
const InvoiceWaiting ScanSkipped = "waiting"

// InvoiceFetch is one time the invoices were fetched, and what came of it. A fetch that
// failed keeps what was noted before it did: the invoices it dealt with are dealt with.
type InvoiceFetch struct {
	ID      uuid.UUID
	Status  AnalysisStatus
	Failure AnalysisFailure
	// Found is how many invoices it found that were not fetched before, and Unread how
	// many the source had that could not be read as invoices and were left out.
	Found, Unread int
	// Model is the model that was asked for the categories; empty when none was asked.
	Model        string
	InputTokens  int
	OutputTokens int
	Actor        string
	// Scheduled tells that the clock asked for it, and not the owner.
	Scheduled   bool
	RequestedAt time.Time
	FinishedAt  *time.Time
}

// NewInvoiceFetch returns a pending fetch, asked for at now.
func NewInvoiceFetch(id uuid.UUID, actor string, scheduled bool, now time.Time) InvoiceFetch {
	return InvoiceFetch{ID: id, Status: AnalysisPending, Actor: actor, Scheduled: scheduled, RequestedAt: now}
}

// Invoice is an invoice that was fetched and dealt with: noted as a draft, or not, with
// why. A number is of a term, the two months it was issued in, as 11512.
type Invoice struct {
	Term   string
	Number string
	// Day is the day it was issued, a date at midnight UTC.
	Day      time.Time
	Amount   decimal.Decimal
	Currency string
	Seller   string
	// Description is what a draft of it is described as: the seller and what was bought.
	Description string
	// Category is the category it was noted in; empty when none was told.
	Category string
	// TransactionID is the draft it was noted as; nil when it was not noted, or when the
	// draft is no longer there.
	TransactionID *uuid.UUID
	// Skipped is why it was not noted, in the words of a picture's entry (ScanSkipped);
	// empty when it was, and InvoiceWaiting while it is to be tried again.
	Skipped ScanSkipped
	// Attempts is how often it was tried and left waiting.
	Attempts int
	FetchID  uuid.UUID
	// FirstSeen is when it was first seen: one that waits is tried for so long after it.
	FirstSeen time.Time
}
