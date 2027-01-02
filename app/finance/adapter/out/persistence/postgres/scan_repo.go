package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// ScanRepo implements repo.ScanRepo on the fin_scan table and those of its pictures.
type ScanRepo struct{ q *dbgen.Queries }

var _ repo.ScanRepo = (*ScanRepo)(nil)

// NewScanRepo returns a repo that reads and writes through pool.
func NewScanRepo(pool *pgxpool.Pool) *ScanRepo {
	return &ScanRepo{q: dbgen.New(pkgpostgres.NewDB(pool))}
}

// scanEntry is an entry as fin_scan.entries has it. An amount is text, so that no digit
// of it is lost, and a day is YYYY-MM-DD.
type scanEntry struct {
	TransactionID *uuid.UUID `json:"transaction_id,omitempty"`
	Skipped       string     `json:"skipped,omitempty"`
	Day           string     `json:"day,omitempty"`
	Amount        string     `json:"amount,omitempty"`
	Currency      string     `json:"currency,omitempty"`
	Account       string     `json:"account,omitempty"`
	Category      string     `json:"category,omitempty"`
	Description   string     `json:"description,omitempty"`
}

func writeEntries(entries []model.ScanEntry) ([]byte, error) {
	out := make([]scanEntry, len(entries))
	for i, e := range entries {
		out[i] = scanEntry{
			TransactionID: e.TransactionID, Skipped: string(e.Skipped),
			Currency: e.Currency, Account: e.Account, Category: e.Category, Description: e.Description,
		}
		if e.Day != nil {
			out[i].Day = e.Day.Format(time.DateOnly)
		}
		if e.Amount != nil {
			out[i].Amount = e.Amount.String()
		}
	}
	return json.Marshal(out)
}

func readEntries(raw []byte) ([]model.ScanEntry, error) {
	var stored []scanEntry
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, fmt.Errorf("read the entries of a scan: %w", err)
	}
	out := make([]model.ScanEntry, len(stored))
	for i, e := range stored {
		out[i] = model.ScanEntry{
			TransactionID: e.TransactionID, Skipped: model.ScanSkipped(e.Skipped),
			Currency: e.Currency, Account: e.Account, Category: e.Category, Description: e.Description,
		}
		if e.Day != "" {
			day, err := time.Parse(time.DateOnly, e.Day)
			if err != nil {
				return nil, fmt.Errorf("read the entries of a scan: %w", err)
			}
			out[i].Day = &day
		}
		if e.Amount != "" {
			amount, err := decimal.NewFromString(e.Amount)
			if err != nil {
				return nil, fmt.Errorf("read the entries of a scan: %w", err)
			}
			out[i].Amount = &amount
		}
	}
	return out, nil
}

// Lock implements repo.ScanRepo.
func (r *ScanRepo) Lock(ctx context.Context) error {
	return r.q.LockScans(ctx)
}

// Create implements repo.ScanRepo.
func (r *ScanRepo) Create(ctx context.Context, s model.Scan) error {
	return r.q.InsertScan(ctx, dbgen.InsertScanParams{ID: s.ID, Actor: s.Actor, RequestedAt: s.RequestedAt})
}

// Finish implements repo.ScanRepo.
func (r *ScanRepo) Finish(ctx context.Context, id uuid.UUID, result repo.ScanResult, at time.Time) (bool, error) {
	entries, err := writeEntries(result.Entries)
	if err != nil {
		return false, err
	}
	n, err := r.q.FinishScan(ctx, dbgen.FinishScanParams{
		ID: id, Entries: entries, Remark: result.Remark, Model: result.Model,
		InputTokens: int32(result.InputTokens), OutputTokens: int32(result.OutputTokens), FinishedAt: &at, //nolint:gosec // The counts of one answer are far below what an int32 holds.
	})
	return n > 0, err
}

// Fail implements repo.ScanRepo.
func (r *ScanRepo) Fail(ctx context.Context, id uuid.UUID, why model.AnalysisFailure, noted []model.ScanEntry, at time.Time) (bool, error) {
	entries, err := writeEntries(noted)
	if err != nil {
		return false, err
	}
	n, err := r.q.FailScan(ctx, dbgen.FailScanParams{ID: id, Failure: string(why), Entries: entries, FinishedAt: &at})
	return n > 0, err
}

// Get implements repo.ScanRepo.
func (r *ScanRepo) Get(ctx context.Context, id uuid.UUID) (model.Scan, error) {
	row, err := r.q.GetScan(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Scan{}, model.ErrNotFound
	}
	if err != nil {
		return model.Scan{}, err
	}
	return scanOf(row)
}

// CountSince implements repo.ScanRepo.
func (r *ScanRepo) CountSince(ctx context.Context, since time.Time) (int, error) {
	n, err := r.q.CountScansSince(ctx, since)
	return int(n), err
}

// PendingSince implements repo.ScanRepo.
func (r *ScanRepo) PendingSince(ctx context.Context, since time.Time) (*uuid.UUID, error) {
	id, err := r.q.GetPendingScanSince(ctx, since)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// KeepPicture implements repo.ScanRepo.
func (r *ScanRepo) KeepPicture(ctx context.Context, id uuid.UUID, picture repo.ScanPicture) error {
	return r.q.KeepScanPicture(ctx, dbgen.KeepScanPictureParams{ScanID: id, MediaType: picture.MediaType, Data: picture.Data})
}

// LinkDraft implements repo.ScanRepo.
func (r *ScanRepo) LinkDraft(ctx context.Context, id, draft uuid.UUID) error {
	return r.q.LinkScanDraft(ctx, dbgen.LinkScanDraftParams{ScanID: id, TransactionID: draft})
}

// DropPictures implements repo.ScanRepo.
func (r *ScanRepo) DropPictures(ctx context.Context) error { return r.q.DropSettledPictures(ctx) }

// Picture implements repo.ScanRepo.
func (r *ScanRepo) Picture(ctx context.Context, id uuid.UUID) (repo.ScanPicture, error) {
	row, err := r.q.GetScanPicture(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return repo.ScanPicture{}, model.ErrNotFound
	}
	return repo.ScanPicture(row), err
}

// PicturedDrafts implements repo.ScanRepo.
func (r *ScanRepo) PicturedDrafts(ctx context.Context) (map[uuid.UUID]uuid.UUID, error) {
	rows, err := r.q.ListPicturedDrafts(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]uuid.UUID, len(rows))
	for _, row := range rows {
		out[row.TransactionID] = row.ScanID
	}
	return out, nil
}

// SharePicture implements repo.ScanRepo.
func (r *ScanRepo) SharePicture(ctx context.Context, from, to uuid.UUID) error {
	return r.q.ShareScanPicture(ctx, dbgen.ShareScanPictureParams{FromID: from, ToID: to})
}

func scanOf(row dbgen.FinScan) (model.Scan, error) {
	entries, err := readEntries(row.Entries)
	if err != nil {
		return model.Scan{}, err
	}
	return model.Scan{
		ID: row.ID, Status: model.AnalysisStatus(row.Status), Entries: entries, Remark: row.Remark,
		Failure: model.AnalysisFailure(row.Failure), Model: row.Model,
		InputTokens: int(row.InputTokens), OutputTokens: int(row.OutputTokens),
		Actor: row.Actor, RequestedAt: row.RequestedAt, FinishedAt: row.FinishedAt,
	}, nil
}
