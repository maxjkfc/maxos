package usecase

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

const (
	// MaxInvoiceFetchesADay is how often the invoices may be fetched in a day, by the
	// owner and by the clock together.
	MaxInvoiceFetchesADay = 24
	// MaxInvoicesAFetch is how many invoices one fetch deals with; what there is beyond
	// them is left to the next.
	MaxInvoicesAFetch = 150
	// MaxRecentInvoices is how many invoices GetInvoices returns.
	MaxRecentInvoices = 200
)

// FetchInvoices reads the owner's invoices from where they are kept and returns at once:
// what came of it comes later, and GetInvoices has it when it does. Each invoice of the day
// the app was told to begin at or a later one, that was not dealt with before, is noted as
// a draft of an expense, as NoteExpense notes one, charging the account the app was told
// of, for the owner to confirm; nothing is confirmed here. An invoice does not tell what
// paid it, so the account is a guess, and what category it is of is asked of a model: the
// seller, what was bought and the amount of each new invoice leave this machine for it,
// with the names of the categories of expenses. An invoice whose day and amount an
// expense that is there already has, in any account, is not noted.
//
// While a fetch is pending no other is begun: the one that is pending is returned
// (Already). One more than MaxInvoiceFetchesADay in a day is model.ErrInvoiceFetchLimit.
type FetchInvoices interface {
	FetchInvoices(ctx context.Context, in FetchInvoicesInput) (FetchInvoicesOutput, error)
}

// FetchInvoicesInput is who asks.
type FetchInvoicesInput struct {
	Actor string
}

// FetchInvoicesOutput is the fetch that is now pending.
type FetchInvoicesOutput struct {
	ID uuid.UUID
	// Already tells that it was pending before.
	Already bool
}

// GetInvoices returns the fetch that was asked for last and the invoices that were dealt
// with, the latest first, at most MaxRecentInvoices.
type GetInvoices interface {
	GetInvoices(ctx context.Context) (Invoices, error)
}

// Invoices is what GetInvoices returns.
type Invoices struct {
	// Account is the account the drafts charge, and Since the day invoices are fetched from.
	Account string
	Since   time.Time
	// Last is the fetch that was asked for last; nil when there was none.
	Last    *InvoiceFetch
	Entries []InvoiceEntry
}

// InvoiceFetch is one time the invoices were fetched.
type InvoiceFetch struct {
	ID uuid.UUID
	// Status is "pending", "done" or "failed", as that of an Analysis.
	Status string
	// Failure is that of an Analysis, "unread" (the model answered, and not with what it
	// was asked for), "invoice-key" (the key of the invoices was refused), "invoices" (they
	// could not be read) or "account" (the account to charge is none that can pay). What
	// was noted before a fetch failed stays noted.
	Failure string
	// Found is how many invoices it found that were not fetched before.
	Found        int
	Model        string
	InputTokens  int
	OutputTokens int
	Actor        string
	RequestedAt  time.Time
	FinishedAt   *time.Time
}

// InvoiceEntry is an invoice that was dealt with.
type InvoiceEntry struct {
	Number string
	// TransactionID is the draft it was noted as; nil when it was not, or when the draft
	// was discarded since.
	TransactionID *uuid.UUID
	// Skipped is why it was not noted, and empty when it was: "twice" (an expense of the
	// same day and amount is there already), "category", "currency", "amount" or "name".
	Skipped     string
	Day         time.Time
	Amount      decimal.Decimal
	Currency    string
	Category    string
	Description string
}
