// Package invoice implements the use cases of fetching the owner's invoices from where
// they are kept and noting each new one as a draft of an expense: fetching, and reading
// what came of it.
package invoice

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
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/invoices"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/tx"
)

const (
	// fetchTimeout is how long fetching the invoices and noting them may take, and
	// askTimeout how long of it may go to asking the model: what it chose by then is
	// still to be noted in what is left.
	fetchTimeout = 10 * time.Minute
	askTimeout   = 7 * time.Minute
	// lostAfter is how long a fetch may be pending before it is read as interrupted. It is
	// longer than fetchTimeout, so that one that is still at it never is.
	lostAfter = 13 * time.Minute
	// storeTimeout is how long storing what became of a fetch may take.
	storeTimeout = 10 * time.Second
	// source is where the inbox says the words of a draft that was noted from an invoice
	// came from.
	source = "invoice"
)

// Settings are what the app was told of the invoices.
type Settings struct {
	// Account is the name of the account that a draft charges when no expense at its
	// seller tells which one may have paid: an invoice does not.
	Account string
	// Since is the first day whose invoices are noted, a date at midnight UTC.
	Since time.Time
}

// Books are the use cases that a fetch reads names from and notes drafts with.
type Books struct {
	Context usecase.GetBookkeepingContext
	Note    usecase.NoteExpense
	Find    usecase.FindTransactions
}

// Service implements usecase.FetchInvoices, GetInvoices, GetInvoiceFetch, GetLikelyTwice
// and MoveInvoice.
type Service struct {
	repo     repo.InvoiceRepo
	tx       tx.Transactor
	source   invoices.Source
	advisor  advisor.Advisor
	books    Books
	settings Settings
	clock    clock.Clock
	logger   *slog.Logger
	// spawn runs a fetch apart from the request that asked for it.
	spawn func(func())
	// askTime is how long of a fetch may go to asking the model.
	askTime time.Duration
}

var (
	_ usecase.FetchInvoices   = (*Service)(nil)
	_ usecase.GetInvoices     = (*Service)(nil)
	_ usecase.GetInvoiceFetch = (*Service)(nil)
	_ usecase.GetLikelyTwice  = (*Service)(nil)
	_ usecase.MoveInvoice     = (*Service)(nil)
)

// New returns the use cases. A fetch runs in a goroutine of its own.
func New(r repo.InvoiceRepo, t tx.Transactor, src invoices.Source, a advisor.Advisor, books Books, settings Settings, clk clock.Clock, logger *slog.Logger) *Service {
	return &Service{
		repo: r, tx: t, source: src, advisor: a, books: books, settings: settings, clock: clk, logger: logger,
		spawn: func(f func()) { go f() }, askTime: askTimeout,
	}
}

// Module provides the use cases to the Fx graph as usecase.FetchInvoices, GetInvoices,
// GetInvoiceFetch, GetLikelyTwice and MoveInvoice, backed by one Service. It needs a
// repo.InvoiceRepo, a tx.Transactor, an invoices.Source, an advisor.Advisor, the Settings,
// the use cases of Books, the clock and the logger.
func Module() fx.Option {
	return fx.Provide(fx.Annotate(
		func(
			r repo.InvoiceRepo, t tx.Transactor, src invoices.Source, a advisor.Advisor, settings Settings,
			names usecase.GetBookkeepingContext, note usecase.NoteExpense, find usecase.FindTransactions,
			clk clock.Clock, logger *slog.Logger,
		) *Service {
			return New(r, t, src, a, Books{Context: names, Note: note, Find: find}, settings, clk, logger)
		},
		fx.As(new(usecase.FetchInvoices)),
		fx.As(new(usecase.GetInvoices)),
		fx.As(new(usecase.GetInvoiceFetch)),
		fx.As(new(usecase.GetLikelyTwice)),
		fx.As(new(usecase.MoveInvoice)),
	))
}

// FetchInvoices stores a pending fetch and has it run apart from the request. Looking at
// what was fetched and storing one more are one database transaction that holds the lock
// of the fetches, as for an analysis.
func (s *Service) FetchInvoices(ctx context.Context, in usecase.FetchInvoicesInput) (usecase.FetchInvoicesOutput, error) {
	now := s.clock.Now()
	// An id that is made in the order of time: of two fetches of the same moment, the
	// later is the last.
	id, err := uuid.NewV7()
	if err != nil {
		return usecase.FetchInvoicesOutput{}, fmt.Errorf("fetch the invoices: %w", err)
	}
	fetch := model.NewInvoiceFetch(id, in.Actor, in.Scheduled, now)
	// The clock and the owner have a day's fetches each: neither uses up the other's.
	most := usecase.MaxInvoiceFetchesADay
	if in.Scheduled {
		most = usecase.MaxScheduledInvoiceFetchesADay
	}
	var pending *uuid.UUID
	err = s.tx.WithinTx(ctx, func(ctx context.Context) error {
		if err := s.repo.Lock(ctx); err != nil {
			return err
		}
		var err error
		if pending, err = s.repo.PendingFetchSince(ctx, now.Add(-lostAfter)); err != nil || pending != nil {
			return err
		}
		asked, err := s.repo.CountFetchesSince(ctx, startOfDay(now), in.Scheduled)
		if err != nil {
			return err
		}
		if asked >= most {
			return model.ErrInvoiceFetchLimit
		}
		return s.repo.CreateFetch(ctx, fetch)
	})
	switch {
	case errors.Is(err, model.ErrInvoiceFetchLimit):
		return usecase.FetchInvoicesOutput{}, err
	case err != nil:
		return usecase.FetchInvoicesOutput{}, fmt.Errorf("fetch the invoices: %w", err)
	case pending != nil:
		return usecase.FetchInvoicesOutput{ID: *pending, Already: true}, nil
	}
	s.spawn(func() { s.fetch(fetch) })
	return usecase.FetchInvoicesOutput{ID: fetch.ID}, nil
}

// fetch reads the invoices, notes the new ones and stores what came of it. It outlives the
// request that asked for it: when the program stops before it is through, the fetch stays
// pending and is read as interrupted once it is old. The invoices it dealt with by then are
// dealt with, and the next fetch goes on from there.
func (s *Service) fetch(fetch model.InvoiceFetch) {
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()

	result, err := s.run(ctx, fetch)
	if err == nil {
		store, cancel := context.WithTimeout(context.Background(), storeTimeout)
		defer cancel()
		if _, err = s.repo.FinishFetch(store, fetch.ID, result, s.clock.Now()); err == nil {
			return
		}
		err = fmt.Errorf("store what was fetched: %w", err)
	}
	s.logger.Error("invoices: not fetched", "fetch", fetch.ID, "err", err)
	store, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	if _, err := s.repo.FailFetch(store, fetch.ID, whyNot(err), result, s.clock.Now()); err != nil {
		s.logger.Error("invoices: the failure was not stored", "fetch", fetch.ID, "err", err)
	}
}

// Why a fetch fails, where it is not that a model does not answer.
var (
	// errAccount: the account to charge is none that can pay an expense.
	errAccount = errors.New("the account of the invoices is none that can pay an expense")
	// errSource: the source of the invoices did not answer as it is known to.
	errSource = errors.New("the invoices could not be read")
	// errUnread: the model answered, and the answer is not what it was asked for.
	errUnread = errors.New("the answer of the model is not what it was asked for")
	// errStore: what was dealt with could not be stored, or what is there could not be read.
	errStore = errors.New("the database did not do what it was asked")
)

// whyNot is why a fetch failed, as the word that is stored of it.
func whyNot(err error) model.AnalysisFailure {
	switch {
	case errors.Is(err, invoices.ErrKey):
		return model.InvoiceFetchFailedKey
	case errors.Is(err, errSource):
		return model.InvoiceFetchFailedSource
	case errors.Is(err, errAccount):
		return model.InvoiceFetchFailedAccount
	case errors.Is(err, errUnread):
		return model.AnalysisFailedUnread
	case errors.Is(err, errStore):
		return model.AnalysisFailedOther
	}
	return advisor.WhyNot(err)
}

// GetInvoiceFetch returns the last fetch as it stands now.
func (s *Service) GetInvoiceFetch(ctx context.Context) (*usecase.InvoiceFetch, error) {
	last, err := s.repo.LastFetch(ctx)
	if err != nil {
		return nil, fmt.Errorf("get the last fetch of the invoices: %w", err)
	}
	if last == nil {
		return nil, nil
	}
	out := &usecase.InvoiceFetch{
		ID: last.ID, Status: string(last.Status), Failure: string(last.Failure), Found: last.Found, Unread: last.Unread,
		Model: last.Model, InputTokens: last.InputTokens, OutputTokens: last.OutputTokens,
		Actor: last.Actor, RequestedAt: last.RequestedAt, FinishedAt: last.FinishedAt,
	}
	if last.Status == model.AnalysisPending && s.clock.Now().Sub(last.RequestedAt) > lostAfter {
		out.Status, out.Failure = string(model.AnalysisFailed), string(model.AnalysisFailedInterrupted)
	}
	return out, nil
}

// GetInvoices returns the last fetch as it stands now and the invoices of the latest days.
func (s *Service) GetInvoices(ctx context.Context) (usecase.Invoices, error) {
	out := usecase.Invoices{Account: s.settings.Account, Since: s.settings.Since}
	var err error
	if out.Last, err = s.GetInvoiceFetch(ctx); err != nil {
		return usecase.Invoices{}, err
	}
	recent, err := s.repo.Recent(ctx, usecase.MaxRecentInvoices)
	if err != nil {
		return usecase.Invoices{}, fmt.Errorf("get the invoices: %w", err)
	}
	out.Entries = make([]usecase.InvoiceEntry, len(recent))
	for i, inv := range recent {
		out.Entries[i] = usecase.InvoiceEntry{
			Number: inv.Number, TransactionID: inv.TransactionID, Skipped: string(inv.Skipped),
			Day: inv.Day, Amount: inv.Amount, Currency: inv.Currency, Category: inv.Category, Description: inv.Description,
			Booked: inv.Booked,
		}
	}
	return out, nil
}

// GetLikelyTwice implements usecase.GetLikelyTwice.
func (s *Service) GetLikelyTwice(ctx context.Context) (map[uuid.UUID]usecase.LikelyTwice, error) {
	like, err := s.repo.LikelyTwice(ctx, usecase.LikelyTwiceDays, usecase.LikelyTwiceWithin)
	if err != nil {
		return nil, fmt.Errorf("get the drafts of invoices that may be there already: %w", err)
	}
	out := make(map[uuid.UUID]usecase.LikelyTwice, len(like))
	for draft, e := range like {
		out[draft] = usecase.LikelyTwice(e)
	}
	return out, nil
}

// MoveInvoice implements usecase.MoveInvoice.
func (s *Service) MoveInvoice(ctx context.Context, from, to uuid.UUID) error {
	if err := s.repo.Move(ctx, from, to); err != nil {
		return fmt.Errorf("move the invoice of a draft that was changed: %w", err)
	}
	return nil
}

// startOfDay is when the day of now began, where now is.
func startOfDay(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}

// maxTerms is how many terms back a fetch reads at the most: a year of them.
const maxTerms = 6

// termOf is the term of a day: the year of the Republic, and the second of the two months
// the day is in.
func termOf(day time.Time) string {
	month := int(day.Month())
	return fmt.Sprintf("%03d%02d", day.Year()-1911, month+month%2)
}

// termsBetween are the terms from that of since to that of today, the earliest first, and
// at most maxTerms of them: the latest.
func termsBetween(since, today time.Time) []string {
	var out []string
	for day := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC); len(out) < maxTerms; day = day.AddDate(0, -2, 0) {
		term := termOf(day)
		if term < termOf(since) {
			break
		}
		out = append(out, term)
	}
	slices.Reverse(out)
	return out
}
