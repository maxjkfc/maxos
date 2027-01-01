package usecase

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

const (
	// MaxInvoiceFetchesADay is how often the owner may have the invoices fetched in a day,
	// and MaxScheduledInvoiceFetchesADay how often the clock may: neither uses up what
	// the other may.
	MaxInvoiceFetchesADay          = 24
	MaxScheduledInvoiceFetchesADay = 12
	// MaxInvoiceWait is how long after it was first seen an invoice is tried again before
	// it is left: the model did not tell its category, the rate of its day was not to be
	// had, or noting it failed for a reason that may pass. It is by time and not by how
	// often it was tried, so that a model or a source of rates that is out for a day or
	// two loses nothing.
	MaxInvoiceWait = 14 * 24 * time.Hour
	// MaxInvoicesAFetch is how many invoices one fetch deals with; what there is beyond
	// them is left to the next.
	MaxInvoicesAFetch = 150
	// MaxRecentInvoices is how many invoices GetInvoices returns.
	MaxRecentInvoices = 200
	// LikelyTwiceDays is how many days before or after the draft of an invoice an expense
	// may be to be told as likely the same.
	LikelyTwiceDays = 3
)

// LikelyTwiceWithin is how far, as a part of what the draft of an invoice is worth, an
// expense in another currency may be from it to be told as likely the same: a card does not
// charge at the rate that the ledger has of the day.
var LikelyTwiceWithin = decimal.New(5, -2)

// FetchInvoices reads the owner's invoices from where they are kept and returns at once:
// what came of it comes later, and GetInvoices has it when it does. Each invoice of the day
// the app was told to begin at or a later one, that was not dealt with before, is noted as
// a draft of an expense, as NoteExpense notes one, charging the account the app was told
// of, for the owner to confirm; nothing is confirmed here. An invoice does not tell what
// paid it, so the account is a guess, and what category it is of is asked of a model: the
// seller, what was bought, the amount and the currency of each invoice that is to be noted
// leave this machine for it, with the names of the categories of expenses. An invoice
// whose day and amount an expense that is there already has, in any account, is not
// noted, and nothing of it is sent. One that cannot be noted for a reason that may pass
// waits, and is tried again by later fetches, for MaxInvoiceWait at the most.
//
// While a fetch is pending no other is begun: the one that is pending is returned
// (Already). One more in a day than the one who asks may have is
// model.ErrInvoiceFetchLimit.
type FetchInvoices interface {
	FetchInvoices(ctx context.Context, in FetchInvoicesInput) (FetchInvoicesOutput, error)
}

// FetchInvoicesInput is who asks.
type FetchInvoicesInput struct {
	Actor string
	// Scheduled tells that the clock asks, and not the owner.
	Scheduled bool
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

// GetLikelyTwice returns the drafts that invoices were noted as and that may be an expense
// which is there already, by their ids: one that a fetch did not take for the same, as it
// is of another day or in another currency, or was recorded after the invoice was noted.
// Nothing is done to either: it is for the owner to tell. What it compares is read anew
// each time, so that an expense recorded since is among it.
type GetLikelyTwice interface {
	GetLikelyTwice(ctx context.Context) (map[uuid.UUID]LikelyTwice, error)
}

// LikelyTwice is the expense that the draft of an invoice may be once more: the one that is
// most like it, charging Account the Amount in Currency.
type LikelyTwice struct {
	ID          uuid.UUID
	Day         time.Time
	Description string
	Account     string
	Amount      decimal.Decimal
	Currency    string
}

// MoveInvoice has the invoice that was noted as the draft from noted as the transaction
// to, which the owner changed the draft into. It does nothing when no invoice was noted
// as from.
type MoveInvoice interface {
	MoveInvoice(ctx context.Context, from, to uuid.UUID) error
}

// GetInvoiceFetch returns the fetch that was asked for last, as GetInvoices has it, and
// nothing else; nil when there was none.
type GetInvoiceFetch interface {
	GetInvoiceFetch(ctx context.Context) (*InvoiceFetch, error)
}

// Invoices is what GetInvoices returns.
type Invoices struct {
	// Account is the account a draft charges when no expense at its seller tells another,
	// and Since the day invoices are fetched from.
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
	// Failure is that of an Analysis, "unread" (the model answered nothing that could be
	// read, of any invoice), "invoice-key" (the key of the invoices was refused),
	// "invoices" (they could not be read) or "account" (the account to charge is none that
	// can pay). What was noted before a fetch failed stays noted.
	Failure string
	// Found is how many invoices it found that were not fetched before, and Unread how
	// many the source had that could not be read as invoices and were left out.
	Found, Unread int
	Model         string
	InputTokens   int
	OutputTokens  int
	Actor         string
	RequestedAt   time.Time
	FinishedAt    *time.Time
}

// InvoiceEntry is an invoice that was dealt with.
type InvoiceEntry struct {
	Number string
	// TransactionID is the draft it was noted as, or what the owner changed that into;
	// nil when it was not noted, or when the draft was discarded since.
	TransactionID *uuid.UUID
	// Booked is whether an expense of its day that is not void, and that no invoice is
	// noted as, charges an account its amount in its currency.
	Booked bool
	// Skipped is why it was not noted, and empty when it was: "twice" (an expense of the
	// same day and amount is there already), "category", "currency", "amount", "name",
	// "rate" (no exchange rate of its day, for as long as it waited), "other", or
	// "waiting": it is tried again by the next fetch.
	Skipped     string
	Day         time.Time
	Amount      decimal.Decimal
	Currency    string
	Category    string
	Description string
}
