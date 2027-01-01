package repo

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

// InvoiceFetchResult is what a fetch found, how many invoices it could not read, and what
// the model it asked took.
type InvoiceFetchResult struct {
	Found        int
	Unread       int
	Model        string
	InputTokens  int
	OutputTokens int
}

// RecentInvoice is an invoice that is stored, and whether an expense of its day that is
// not void, and that no invoice is noted as, charges an account its amount in its
// currency. It says nothing of the transaction the invoice itself is noted as.
type RecentInvoice struct {
	model.Invoice
	Booked bool
}

// LikeExpense is an expense that the draft of an invoice is like.
type LikeExpense struct {
	ID          uuid.UUID
	Day         time.Time
	Description string
	// Account is the name of the account it charges, Amount in Currency.
	Account  string
	Amount   decimal.Decimal
	Currency string
}

// InvoiceRepo stores the fetches of the owner's invoices and the invoices they dealt with.
type InvoiceRepo interface {
	// Lock lets one caller at a time through until its database transaction ends, as
	// AnalysisRepo.Lock does. It must be called in a transaction.
	Lock(ctx context.Context) error
	// CreateFetch stores a pending fetch.
	CreateFetch(ctx context.Context, f model.InvoiceFetch) error
	// FinishFetch makes a pending fetch done and FailFetch makes it failed, with why.
	// Each reports whether it did: a fetch that is not pending is left as it is.
	FinishFetch(ctx context.Context, id uuid.UUID, result InvoiceFetchResult, at time.Time) (bool, error)
	FailFetch(ctx context.Context, id uuid.UUID, why model.AnalysisFailure, result InvoiceFetchResult, at time.Time) (bool, error)
	// LastFetch returns the fetch that was asked for last, or nil when there was none.
	LastFetch(ctx context.Context) (*model.InvoiceFetch, error)
	// CountFetchesSince returns how many were asked for at since or after it, by the clock
	// or by the owner.
	CountFetchesSince(ctx context.Context, since time.Time, scheduled bool) (int, error)
	// PendingFetchSince returns the last fetch asked for at since or after it that is
	// still pending, or nil when there is none.
	PendingFetchSince(ctx context.Context, since time.Time) (*uuid.UUID, error)

	// Put stores an invoice, anew when the one that is stored is waiting, but for when it
	// was first seen, which stays. One that was dealt with stays as it is.
	Put(ctx context.Context, inv model.Invoice) error
	// OfTerm returns the invoices of a term that are stored, by number.
	OfTerm(ctx context.Context, term string) (map[string]model.Invoice, error)
	// DraftsSince returns the transactions that invoices were noted as, where the invoice
	// or the transaction is of since or a later day.
	DraftsSince(ctx context.Context, since time.Time) ([]uuid.UUID, error)
	// StandingFor returns how many invoices of a day, a currency and an amount stand for
	// an expense that is or may be in the ledger and is not known as theirs: those that
	// were not noted because an expense like them was there already, and those that were
	// noted and whose draft is gone, discarded or changed into another transaction. A
	// later invoice like them is not told as there by those expenses again.
	StandingFor(ctx context.Context, day time.Time, currency string, amount decimal.Decimal) (int, error)
	// AccountsThatPaid returns the names of the accounts in use that paid the last
	// expenses at a seller, at most so many of the days from since to until, in a currency:
	// that of most of them first. It is empty when no confirmed expense is known as at it.
	AccountsThatPaid(ctx context.Context, seller, currency string, since, until time.Time, most int) ([]string, error)
	// Recent returns the invoices of the latest days, the latest first, at most limit.
	Recent(ctx context.Context, limit int) ([]RecentInvoice, error)
	// LikelyTwice returns the drafts that invoices were noted as and that an expense of at
	// most days before or after them is like, with the one that is most like each: of the
	// same amount in the same currency, or in another currency worth the same give or take
	// the part within of it. An expense that an invoice is noted as or stands for already,
	// and one that a rule noted with another, is like none.
	LikelyTwice(ctx context.Context, days int, within decimal.Decimal) (map[uuid.UUID]LikeExpense, error)
	// Move makes the invoice that was noted as the transaction from noted as to: the
	// draft was changed into it. It does nothing when from is the draft of no invoice.
	Move(ctx context.Context, from, to uuid.UUID) error
}
