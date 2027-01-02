// Package scan implements the use cases of giving a picture to a model to read expenses
// off, which are then noted as drafts: giving one, and reading what came of it.
package scan

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"go.uber.org/fx"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/advisor"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/clock"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/tx"
)

const (
	// readTimeout is how long reading a picture and noting what is on it may take.
	readTimeout = 5 * time.Minute
	// lostAfter is how long a scan may be pending before it is read as interrupted. It is
	// longer than readTimeout, so that one that is still being read never is.
	lostAfter = 8 * time.Minute
	// storeTimeout is how long storing what became of a scan may take.
	storeTimeout = 10 * time.Second
	// source is where the inbox says the words of a draft that was read off a picture
	// came from.
	source = "web-scan"
)

// The kinds of picture that are taken.
var mediaTypes = []string{"image/jpeg", "image/png"}

// Books are the use cases that a scan reads names from and notes drafts with.
type Books struct {
	Context usecase.GetBookkeepingContext
	Note    usecase.NoteExpense
	Find    usecase.FindTransactions
	// Use, Accounts and Instruments tell the currency an account is used in the most.
	Use         usecase.GetUse
	Accounts    usecase.ListAccounts
	Instruments usecase.ListInstruments
}

// Service implements usecase.RequestScan, GetScan, GetScanPicture, ListScanPictures and
// MoveScanDraft.
type Service struct {
	repo    repo.ScanRepo
	tx      tx.Transactor
	advisor advisor.Advisor
	books   Books
	clock   clock.Clock
	logger  *slog.Logger
	// spawn runs the reading of a picture apart from the request that gave it.
	spawn func(func())
}

var (
	_ usecase.RequestScan      = (*Service)(nil)
	_ usecase.GetScan          = (*Service)(nil)
	_ usecase.GetScanPicture   = (*Service)(nil)
	_ usecase.ListScanPictures = (*Service)(nil)
	_ usecase.MoveScanDraft    = (*Service)(nil)
)

// New returns the use cases. A picture is read in a goroutine of its own.
func New(r repo.ScanRepo, t tx.Transactor, a advisor.Advisor, books Books, clk clock.Clock, logger *slog.Logger) *Service {
	return &Service{repo: r, tx: t, advisor: a, books: books, clock: clk, logger: logger, spawn: func(f func()) { go f() }}
}

// Module provides the use cases to the Fx graph as usecase.RequestScan, GetScan,
// GetScanPicture, ListScanPictures and MoveScanDraft, backed by one Service. It needs a repo.ScanRepo, a tx.Transactor, an advisor.Advisor, the use
// cases of Books, the clock and the logger.
func Module() fx.Option {
	return fx.Provide(fx.Annotate(
		func(
			r repo.ScanRepo, t tx.Transactor, a advisor.Advisor,
			names usecase.GetBookkeepingContext, note usecase.NoteExpense, find usecase.FindTransactions,
			use usecase.GetUse, accounts usecase.ListAccounts, instruments usecase.ListInstruments,
			clk clock.Clock, logger *slog.Logger,
		) *Service {
			return New(r, t, a, Books{Context: names, Note: note, Find: find, Use: use, Accounts: accounts, Instruments: instruments}, clk, logger)
		},
		fx.As(new(usecase.RequestScan)),
		fx.As(new(usecase.GetScan)),
		fx.As(new(usecase.GetScanPicture)),
		fx.As(new(usecase.ListScanPictures)),
		fx.As(new(usecase.MoveScanDraft)),
	))
}

// RequestScan stores a pending scan and has the picture read apart from the request.
// Looking at what was given and storing one more are one database transaction that holds
// the lock of the scans, as for an analysis.
func (s *Service) RequestScan(ctx context.Context, in usecase.RequestScanInput) (usecase.RequestScanOutput, error) {
	if !slices.Contains(mediaTypes, in.MediaType) || len(in.Picture) == 0 || len(in.Picture) > usecase.MaxScanPicture {
		return usecase.RequestScanOutput{}, usecase.ErrScanPicture
	}
	if in.Account != "" {
		names, err := s.books.Context.GetBookkeepingContext(ctx)
		if err != nil {
			return usecase.RequestScanOutput{}, fmt.Errorf("give a picture: %w", err)
		}
		if !slices.Contains(paying(names), in.Account) {
			return usecase.RequestScanOutput{}, &usecase.UnknownNameError{What: "account", Name: in.Account}
		}
	}
	now := s.clock.Now()
	scan := model.NewScan(uuid.New(), in.Actor, now)
	var pending *uuid.UUID
	err := s.tx.WithinTx(ctx, func(ctx context.Context) error {
		if err := s.repo.Lock(ctx); err != nil {
			return err
		}
		var err error
		if pending, err = s.repo.PendingSince(ctx, now.Add(-lostAfter)); err != nil || pending != nil {
			return err
		}
		given, err := s.repo.CountSince(ctx, startOfDay(now))
		if err != nil {
			return err
		}
		if given >= usecase.MaxScansADay {
			return model.ErrScanLimit
		}
		return s.repo.Create(ctx, scan)
	})
	switch {
	case errors.Is(err, model.ErrScanLimit):
		return usecase.RequestScanOutput{}, err
	case err != nil:
		return usecase.RequestScanOutput{}, fmt.Errorf("give a picture: %w", err)
	case pending != nil:
		return usecase.RequestScanOutput{ID: *pending, Already: true}, nil
	}
	picture := advisor.Picture{MediaType: in.MediaType, Data: in.Picture}
	s.spawn(func() { s.read(scan, picture, in.Account) })
	return usecase.RequestScanOutput{ID: scan.ID}, nil
}

// read has the model read the picture, notes what it read and stores what came of it. It
// outlives the request that gave the picture: when the program stops before it is through,
// the scan stays pending and is read as interrupted once it is old, and the drafts that
// were noted by then are noted.
func (s *Service) read(scan model.Scan, picture advisor.Picture, fallback string) {
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()

	result, err := s.note(ctx, scan, picture, fallback)
	s.keep(scan, picture, noted(result.Entries))
	why := advisor.WhyNot(err)
	if errors.Is(err, errUnread) {
		why = model.AnalysisFailedUnread
	}
	if err == nil {
		store, cancel := context.WithTimeout(context.Background(), storeTimeout)
		defer cancel()
		if _, err = s.repo.Finish(store, scan.ID, result, s.clock.Now()); err == nil {
			return
		}
		// What cannot be stored is a failure that is said, and not the model's.
		err, why = fmt.Errorf("store what was read: %w", err), model.AnalysisFailedOther
	}
	s.logger.Error("scan: not read", "scan", scan.ID, "err", err)
	store, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	if _, err := s.repo.Fail(store, scan.ID, why, noted(result.Entries), s.clock.Now()); err != nil {
		s.logger.Error("scan: the failure was not stored", "scan", scan.ID, "err", err)
	}
}

// keep keeps the picture beside the drafts that were read off it, before the scan is done
// and the owner is told of them. A picture that nothing was noted from is not kept, and one
// that could not be is no reason for the scan to fail.
func (s *Service) keep(scan model.Scan, picture advisor.Picture, noted []model.ScanEntry) {
	if len(noted) == 0 {
		return
	}
	drafts := make([]uuid.UUID, len(noted))
	for i, e := range noted {
		drafts[i] = *e.TransactionID
	}
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	if err := s.repo.KeepPicture(ctx, scan.ID, repo.ScanPicture(picture), drafts); err != nil {
		s.logger.Error("scan: the picture was not kept", "scan", scan.ID, "err", err)
	}
}

// noted are the entries that were noted as drafts.
func noted(entries []model.ScanEntry) []model.ScanEntry {
	return slices.DeleteFunc(slices.Clone(entries), func(e model.ScanEntry) bool { return e.TransactionID == nil })
}

// GetScan returns the scan as it stands now.
func (s *Service) GetScan(ctx context.Context, id uuid.UUID) (usecase.Scan, error) {
	scan, err := s.repo.Get(ctx, id)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return usecase.Scan{}, err
		}
		return usecase.Scan{}, fmt.Errorf("get the scan: %w", err)
	}
	out := usecase.Scan{
		ID: scan.ID, Status: string(scan.Status), Remark: scan.Remark, Failure: string(scan.Failure),
		Model: scan.Model, InputTokens: scan.InputTokens, OutputTokens: scan.OutputTokens,
		RequestedAt: scan.RequestedAt, FinishedAt: scan.FinishedAt, Entries: make([]usecase.ScanEntry, len(scan.Entries)),
	}
	for i, e := range scan.Entries {
		out.Entries[i] = usecase.ScanEntry{
			TransactionID: e.TransactionID, Skipped: string(e.Skipped), Day: e.Day, Amount: e.Amount,
			Currency: e.Currency, Account: e.Account, Category: e.Category, Description: e.Description,
		}
	}
	if scan.Status == model.AnalysisPending && s.clock.Now().Sub(scan.RequestedAt) > lostAfter {
		out.Status, out.Failure = string(model.AnalysisFailed), string(model.AnalysisFailedInterrupted)
	}
	return out, nil
}

// GetScanPicture implements usecase.GetScanPicture.
func (s *Service) GetScanPicture(ctx context.Context, id uuid.UUID) (usecase.ScanPicture, error) {
	picture, err := s.repo.Picture(ctx, id)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return usecase.ScanPicture{}, err
		}
		return usecase.ScanPicture{}, fmt.Errorf("get the picture of a scan: %w", err)
	}
	return usecase.ScanPicture(picture), nil
}

// ListScanPictures implements usecase.ListScanPictures.
func (s *Service) ListScanPictures(ctx context.Context) (map[uuid.UUID]uuid.UUID, error) {
	scans, err := s.repo.PicturedDrafts(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the drafts that have a picture: %w", err)
	}
	return scans, nil
}

// MoveScanDraft implements usecase.MoveScanDraft.
func (s *Service) MoveScanDraft(ctx context.Context, from, to uuid.UUID) error {
	if err := s.repo.MoveDraft(ctx, from, to); err != nil {
		return fmt.Errorf("keep the picture of a draft that was changed: %w", err)
	}
	return nil
}

// startOfDay is when the day of now began, where now is.
func startOfDay(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}
