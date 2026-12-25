package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres/dbgen"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
	pkgpostgres "github.com/maxjkfc/maxos/pkg/postgres"
)

// InvoiceRepo implements repo.InvoiceRepo on the fin_invoice_fetch and fin_invoice tables.
type InvoiceRepo struct{ q *dbgen.Queries }

var _ repo.InvoiceRepo = (*InvoiceRepo)(nil)

// NewInvoiceRepo returns a repo that reads and writes through pool.
func NewInvoiceRepo(pool *pgxpool.Pool) *InvoiceRepo {
	return &InvoiceRepo{q: dbgen.New(pkgpostgres.NewDB(pool))}
}

// Lock implements repo.InvoiceRepo.
func (r *InvoiceRepo) Lock(ctx context.Context) error {
	return r.q.LockInvoiceFetches(ctx)
}

// CreateFetch implements repo.InvoiceRepo.
func (r *InvoiceRepo) CreateFetch(ctx context.Context, f model.InvoiceFetch) error {
	return r.q.InsertInvoiceFetch(ctx, dbgen.InsertInvoiceFetchParams{ID: f.ID, Actor: f.Actor, RequestedAt: f.RequestedAt})
}

// FinishFetch implements repo.InvoiceRepo.
func (r *InvoiceRepo) FinishFetch(ctx context.Context, id uuid.UUID, result repo.InvoiceFetchResult, at time.Time) (bool, error) {
	n, err := r.q.FinishInvoiceFetch(ctx, dbgen.FinishInvoiceFetchParams{
		ID: id, Found: int32(result.Found), Model: result.Model, //nolint:gosec // A fetch deals with at most usecase.MaxInvoicesAFetch.
		InputTokens: int32(result.InputTokens), OutputTokens: int32(result.OutputTokens), FinishedAt: &at, //nolint:gosec // The counts of a few answers are far below what an int32 holds.
	})
	return n > 0, err
}

// FailFetch implements repo.InvoiceRepo.
func (r *InvoiceRepo) FailFetch(ctx context.Context, id uuid.UUID, why model.AnalysisFailure, result repo.InvoiceFetchResult, at time.Time) (bool, error) {
	n, err := r.q.FailInvoiceFetch(ctx, dbgen.FailInvoiceFetchParams{
		ID: id, Failure: string(why), Found: int32(result.Found), Model: result.Model, //nolint:gosec // As in FinishFetch.
		InputTokens: int32(result.InputTokens), OutputTokens: int32(result.OutputTokens), FinishedAt: &at, //nolint:gosec // As in FinishFetch.
	})
	return n > 0, err
}

// LastFetch implements repo.InvoiceRepo.
func (r *InvoiceRepo) LastFetch(ctx context.Context) (*model.InvoiceFetch, error) {
	row, err := r.q.GetLastInvoiceFetch(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &model.InvoiceFetch{
		ID: row.ID, Status: model.AnalysisStatus(row.Status), Failure: model.AnalysisFailure(row.Failure),
		Found: int(row.Found), Model: row.Model, InputTokens: int(row.InputTokens), OutputTokens: int(row.OutputTokens),
		Actor: row.Actor, RequestedAt: row.RequestedAt, FinishedAt: row.FinishedAt,
	}, nil
}

// CountFetchesSince implements repo.InvoiceRepo.
func (r *InvoiceRepo) CountFetchesSince(ctx context.Context, since time.Time) (int, error) {
	n, err := r.q.CountInvoiceFetchesSince(ctx, since)
	return int(n), err
}

// PendingFetchSince implements repo.InvoiceRepo.
func (r *InvoiceRepo) PendingFetchSince(ctx context.Context, since time.Time) (*uuid.UUID, error) {
	id, err := r.q.GetPendingInvoiceFetchSince(ctx, since)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// Add implements repo.InvoiceRepo.
func (r *InvoiceRepo) Add(ctx context.Context, inv model.Invoice) error {
	p := dbgen.InsertInvoiceParams{
		Term: inv.Term, Number: inv.Number, Day: inv.Day, Amount: inv.Amount, Currency: inv.Currency,
		Seller: inv.Seller, Description: inv.Description, Category: inv.Category,
		Skipped: string(inv.Skipped), FetchID: inv.FetchID,
	}
	if inv.TransactionID != nil {
		p.TransactionID = uuid.NullUUID{UUID: *inv.TransactionID, Valid: true}
	}
	return r.q.InsertInvoice(ctx, p)
}

// Numbers implements repo.InvoiceRepo.
func (r *InvoiceRepo) Numbers(ctx context.Context, term string) ([]string, error) {
	return r.q.ListInvoiceNumbers(ctx, term)
}

// DraftsSince implements repo.InvoiceRepo.
func (r *InvoiceRepo) DraftsSince(ctx context.Context, since time.Time) ([]uuid.UUID, error) {
	rows, err := r.q.ListInvoiceDraftsSince(ctx, since)
	if err != nil {
		return nil, err
	}
	out := make([]uuid.UUID, 0, len(rows))
	for _, id := range rows {
		if id.Valid {
			out = append(out, id.UUID)
		}
	}
	return out, nil
}

// ToldAsThere implements repo.InvoiceRepo.
func (r *InvoiceRepo) ToldAsThere(ctx context.Context, day time.Time, currency string, amount decimal.Decimal) (int, error) {
	n, err := r.q.CountInvoicesToldAsThere(ctx, dbgen.CountInvoicesToldAsThereParams{Day: day, Currency: currency, Amount: amount})
	return int(n), err
}

// Recent implements repo.InvoiceRepo.
func (r *InvoiceRepo) Recent(ctx context.Context, limit int) ([]model.Invoice, error) {
	rows, err := r.q.ListRecentInvoices(ctx, int32(limit)) //nolint:gosec // A limit is a small number of the caller.
	if err != nil {
		return nil, err
	}
	out := make([]model.Invoice, len(rows))
	for i, row := range rows {
		out[i] = model.Invoice{
			Term: row.Term, Number: row.Number, Day: row.Day, Amount: row.Amount, Currency: row.Currency,
			Seller: row.Seller, Description: row.Description, Category: row.Category,
			Skipped: model.ScanSkipped(row.Skipped), FetchID: row.FetchID,
		}
		if row.TransactionID.Valid {
			id := row.TransactionID.UUID
			out[i].TransactionID = &id
		}
	}
	return out, nil
}
