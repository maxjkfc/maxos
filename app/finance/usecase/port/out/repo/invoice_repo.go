package repo

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

// InvoiceFetchResult is what a fetch found and what the model it asked took.
type InvoiceFetchResult struct {
	Found        int
	Model        string
	InputTokens  int
	OutputTokens int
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
	// CountFetchesSince returns how many were asked for at since or after it.
	CountFetchesSince(ctx context.Context, since time.Time) (int, error)
	// PendingFetchSince returns the last fetch asked for at since or after it that is
	// still pending, or nil when there is none.
	PendingFetchSince(ctx context.Context, since time.Time) (*uuid.UUID, error)

	// Add stores an invoice that was dealt with. One that is stored already stays as it is.
	Add(ctx context.Context, inv model.Invoice) error
	// Numbers returns the numbers of the invoices of a term that are stored.
	Numbers(ctx context.Context, term string) ([]string, error)
	// DraftsSince returns the transactions that invoices of since or a later day were
	// noted as.
	DraftsSince(ctx context.Context, since time.Time) ([]uuid.UUID, error)
	// ToldAsThere returns how many invoices of a day, a currency and an amount were not
	// noted because an expense like them was there already: each stands for one such
	// expense, which a later invoice like them is then not told by again.
	ToldAsThere(ctx context.Context, day time.Time, currency string, amount decimal.Decimal) (int, error)
	// Recent returns the invoices of the latest days, the latest first, at most limit.
	Recent(ctx context.Context, limit int) ([]model.Invoice, error)
}
