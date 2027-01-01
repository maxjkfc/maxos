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
	return r.q.InsertInvoiceFetch(ctx, dbgen.InsertInvoiceFetchParams{ID: f.ID, Actor: f.Actor, Scheduled: f.Scheduled, RequestedAt: f.RequestedAt})
}

// FinishFetch implements repo.InvoiceRepo.
func (r *InvoiceRepo) FinishFetch(ctx context.Context, id uuid.UUID, result repo.InvoiceFetchResult, at time.Time) (bool, error) {
	n, err := r.q.FinishInvoiceFetch(ctx, dbgen.FinishInvoiceFetchParams{
		ID: id, Found: int32(result.Found), Unread: int32(result.Unread), Model: result.Model, //nolint:gosec // A fetch reads a few thousand invoices at the most.
		InputTokens: int32(result.InputTokens), OutputTokens: int32(result.OutputTokens), FinishedAt: &at, //nolint:gosec // The counts of a few answers are far below what an int32 holds.
	})
	return n > 0, err
}

// FailFetch implements repo.InvoiceRepo.
func (r *InvoiceRepo) FailFetch(ctx context.Context, id uuid.UUID, why model.AnalysisFailure, result repo.InvoiceFetchResult, at time.Time) (bool, error) {
	n, err := r.q.FailInvoiceFetch(ctx, dbgen.FailInvoiceFetchParams{
		ID: id, Failure: string(why), Found: int32(result.Found), Unread: int32(result.Unread), Model: result.Model, //nolint:gosec // As in FinishFetch.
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
		Found: int(row.Found), Unread: int(row.Unread), Model: row.Model, InputTokens: int(row.InputTokens), OutputTokens: int(row.OutputTokens),
		Actor: row.Actor, Scheduled: row.Scheduled, RequestedAt: row.RequestedAt, FinishedAt: row.FinishedAt,
	}, nil
}

// CountFetchesSince implements repo.InvoiceRepo.
func (r *InvoiceRepo) CountFetchesSince(ctx context.Context, since time.Time, scheduled bool) (int, error) {
	n, err := r.q.CountInvoiceFetchesSince(ctx, dbgen.CountInvoiceFetchesSinceParams{RequestedAt: since, Scheduled: scheduled})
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

// Put implements repo.InvoiceRepo.
func (r *InvoiceRepo) Put(ctx context.Context, inv model.Invoice) error {
	p := dbgen.PutInvoiceParams{
		Term: inv.Term, Number: inv.Number, Day: inv.Day, Amount: inv.Amount, Currency: inv.Currency,
		Seller: inv.Seller, Description: inv.Description, Category: inv.Category,
		Skipped: string(inv.Skipped), Attempts: int32(inv.Attempts), FetchID: inv.FetchID, FirstSeenAt: inv.FirstSeen, //nolint:gosec // An invoice is tried for some days.
	}
	if inv.TransactionID != nil {
		p.TransactionID = uuid.NullUUID{UUID: *inv.TransactionID, Valid: true}
	}
	return r.q.PutInvoice(ctx, p)
}

// OfTerm implements repo.InvoiceRepo.
func (r *InvoiceRepo) OfTerm(ctx context.Context, term string) (map[string]model.Invoice, error) {
	rows, err := r.q.ListInvoicesOfTerm(ctx, term)
	if err != nil {
		return nil, err
	}
	out := make(map[string]model.Invoice, len(rows))
	for _, row := range rows {
		out[row.Number] = invoiceOf(row)
	}
	return out, nil
}

func invoiceOf(row dbgen.FinInvoice) model.Invoice {
	inv := model.Invoice{
		Term: row.Term, Number: row.Number, Day: row.Day, Amount: row.Amount, Currency: row.Currency,
		Seller: row.Seller, Description: row.Description, Category: row.Category,
		Skipped: model.ScanSkipped(row.Skipped), Attempts: int(row.Attempts), FetchID: row.FetchID, FirstSeen: row.FirstSeenAt,
	}
	if row.TransactionID.Valid {
		id := row.TransactionID.UUID
		inv.TransactionID = &id
	}
	return inv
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

// StandingFor implements repo.InvoiceRepo.
func (r *InvoiceRepo) StandingFor(ctx context.Context, day time.Time, currency string, amount decimal.Decimal) (int, error) {
	n, err := r.q.CountInvoicesStandingFor(ctx, dbgen.CountInvoicesStandingForParams{Day: day, Currency: currency, Amount: amount})
	return int(n), err
}

// AccountsThatPaid implements repo.InvoiceRepo.
func (r *InvoiceRepo) AccountsThatPaid(ctx context.Context, seller, currency string, since, until time.Time, most int) ([]string, error) {
	return r.q.ListAccountsThatPaid(ctx, dbgen.ListAccountsThatPaidParams{
		Seller: seller, Currency: currency, Since: since, Until: until, Most: int32(most), //nolint:gosec // The most is a small number of the caller.
	})
}

// Recent implements repo.InvoiceRepo.
func (r *InvoiceRepo) Recent(ctx context.Context, limit int) ([]repo.RecentInvoice, error) {
	rows, err := r.q.ListRecentInvoices(ctx, int32(limit)) //nolint:gosec // A limit is a small number of the caller.
	if err != nil {
		return nil, err
	}
	out := make([]repo.RecentInvoice, len(rows))
	for i, row := range rows {
		out[i] = repo.RecentInvoice{Invoice: invoiceOf(row.FinInvoice), Booked: row.Booked}
	}
	return out, nil
}

// LikelyTwice implements repo.InvoiceRepo.
func (r *InvoiceRepo) LikelyTwice(ctx context.Context, days int, within decimal.Decimal) (map[uuid.UUID]repo.LikeExpense, error) {
	rows, err := r.q.ListLikelyTwice(ctx, dbgen.ListLikelyTwiceParams{Days: int32(days), Within: within}) //nolint:gosec // The days are a small number of the caller.
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]repo.LikeExpense, len(rows))
	for _, row := range rows {
		out[row.DraftID] = repo.LikeExpense{
			ID: row.ID, Day: row.OccurredOn, Description: row.Description, Account: row.Account, Amount: row.Amount, Currency: row.Currency,
		}
	}
	return out, nil
}

// Move implements repo.InvoiceRepo.
func (r *InvoiceRepo) Move(ctx context.Context, from, to uuid.UUID) error {
	return r.q.MoveInvoice(ctx, dbgen.MoveInvoiceParams{ToID: to, FromID: from})
}
