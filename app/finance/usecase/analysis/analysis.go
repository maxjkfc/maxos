// Package analysis implements the use cases of asking a model how a month's spending went:
// asking, and reading what it said.
package analysis

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"go.uber.org/fx"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/advisor"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/clock"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

const (
	// answerTimeout is how long reading the figures and the answer of the model may take.
	answerTimeout = 3 * time.Minute
	// lostAfter is how long an analysis may be pending before it is read as interrupted. It
	// is longer than answerTimeout, so that one that is still being answered never is.
	lostAfter = 5 * time.Minute
)

// Books are the reports that the figures sent to the model are read from.
type Books struct {
	Report     usecase.GetPeriodReport
	Spending   usecase.GetSpending
	Comparison usecase.GetSpendingComparison
	Trend      usecase.GetSpendingTrend
	List       usecase.ListTransactions
	Categories usecase.ListCategories
}

// Service implements usecase.RequestAnalysis, GetAnalysis and ListAnalyses.
type Service struct {
	repo    repo.AnalysisRepo
	advisor advisor.Advisor
	books   Books
	clock   clock.Clock
	logger  *slog.Logger
	// spawn runs the answering of an analysis apart from the request that asked for it.
	spawn func(func())
}

var (
	_ usecase.RequestAnalysis = (*Service)(nil)
	_ usecase.GetAnalysis     = (*Service)(nil)
	_ usecase.ListAnalyses    = (*Service)(nil)
)

// New returns the use cases. An analysis is answered in a goroutine of its own.
func New(r repo.AnalysisRepo, a advisor.Advisor, books Books, clk clock.Clock, logger *slog.Logger) *Service {
	return &Service{repo: r, advisor: a, books: books, clock: clk, logger: logger, spawn: func(f func()) { go f() }}
}

// Module provides the use cases to the Fx graph as usecase.RequestAnalysis, GetAnalysis and
// ListAnalyses, backed by one Service. It needs a repo.AnalysisRepo, an advisor.Advisor,
// the reports of Books, the clock and the logger.
func Module() fx.Option {
	return fx.Provide(fx.Annotate(
		func(
			r repo.AnalysisRepo, a advisor.Advisor,
			report usecase.GetPeriodReport, spending usecase.GetSpending, comparison usecase.GetSpendingComparison,
			trend usecase.GetSpendingTrend, list usecase.ListTransactions, categories usecase.ListCategories,
			clk clock.Clock, logger *slog.Logger,
		) *Service {
			return New(r, a, Books{Report: report, Spending: spending, Comparison: comparison, Trend: trend, List: list, Categories: categories}, clk, logger)
		},
		fx.As(new(usecase.RequestAnalysis)),
		fx.As(new(usecase.GetAnalysis)),
		fx.As(new(usecase.ListAnalyses)),
	))
}

// RequestAnalysis stores a pending analysis and has it answered apart from the request.
// Two requests at the same moment may both begin one: there is one owner, and the limit of
// the day still holds for the next.
func (s *Service) RequestAnalysis(ctx context.Context, in usecase.RequestAnalysisInput) (usecase.RequestAnalysisOutput, error) {
	now := s.clock.Now()
	a, err := model.NewAnalysis(uuid.New(), in.Month, in.Question, in.Actor, now)
	if err != nil {
		return usecase.RequestAnalysisOutput{}, err
	}
	pending, err := s.repo.PendingSince(ctx, now.Add(-lostAfter))
	if err != nil {
		return usecase.RequestAnalysisOutput{}, fmt.Errorf("ask for an analysis: %w", err)
	}
	if pending != nil {
		return usecase.RequestAnalysisOutput{ID: *pending, Already: true}, nil
	}
	asked, err := s.repo.CountSince(ctx, startOfDay(now))
	if err != nil {
		return usecase.RequestAnalysisOutput{}, fmt.Errorf("ask for an analysis: %w", err)
	}
	if asked >= usecase.MaxAnalysesADay {
		return usecase.RequestAnalysisOutput{}, model.ErrAnalysisLimit
	}
	if err := s.repo.Create(ctx, a); err != nil {
		return usecase.RequestAnalysisOutput{}, fmt.Errorf("ask for an analysis: %w", err)
	}
	s.spawn(func() { s.answer(a) })
	return usecase.RequestAnalysisOutput{ID: a.ID}, nil
}

// answer reads the figures, asks the model and stores what it said, or why it did not. It
// outlives the request that asked: when the program stops before it is through, the
// analysis stays pending, and is read as interrupted once it is old.
func (s *Service) answer(a model.Analysis) {
	ctx, cancel := context.WithTimeout(context.Background(), answerTimeout)
	defer cancel()

	said, err := s.ask(ctx, a)
	// What is stored is stored though the time to answer is used up.
	ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err != nil {
		s.logger.Error("analysis: no answer", "analysis", a.ID, "err", err)
		if _, err := s.repo.Fail(ctx, a.ID, failureOf(err), s.clock.Now()); err != nil {
			s.logger.Error("analysis: the failure was not stored", "analysis", a.ID, "err", err)
		}
		return
	}
	if _, err := s.repo.Finish(ctx, a.ID, model.AnalysisAnswer(said), s.clock.Now()); err != nil {
		s.logger.Error("analysis: the answer was not stored", "analysis", a.ID, "err", err)
	}
}

var errEmpty = errors.New("the model answered with nothing")

func (s *Service) ask(ctx context.Context, a model.Analysis) (advisor.Answer, error) {
	prompt, err := s.brief(ctx, a)
	if err != nil {
		return advisor.Answer{}, fmt.Errorf("read the figures: %w", err)
	}
	said, err := s.advisor.Ask(ctx, advisor.Question{System: system, Prompt: prompt})
	if err != nil {
		return advisor.Answer{}, err
	}
	if said.Text == "" {
		return advisor.Answer{}, errEmpty
	}
	return said, nil
}

func failureOf(err error) model.AnalysisFailure {
	switch {
	case errors.Is(err, advisor.ErrKey):
		return model.AnalysisFailedKey
	case errors.Is(err, advisor.ErrCredit):
		return model.AnalysisFailedCredit
	case errors.Is(err, advisor.ErrBusy), errors.Is(err, context.DeadlineExceeded):
		return model.AnalysisFailedBusy
	case errors.Is(err, errEmpty):
		return model.AnalysisFailedEmpty
	}
	return model.AnalysisFailedOther
}

// GetAnalysis returns the analysis as it stands now.
func (s *Service) GetAnalysis(ctx context.Context, id uuid.UUID) (usecase.Analysis, error) {
	a, err := s.repo.Get(ctx, id)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return usecase.Analysis{}, err
		}
		return usecase.Analysis{}, fmt.Errorf("get the analysis: %w", err)
	}
	return view(a, s.clock.Now()), nil
}

// ListAnalyses returns the latest analyses and how many may still be asked for today.
func (s *Service) ListAnalyses(ctx context.Context) (usecase.ListAnalysesOutput, error) {
	now := s.clock.Now()
	listed, err := s.repo.List(ctx, usecase.ListedAnalyses)
	if err != nil {
		return usecase.ListAnalysesOutput{}, fmt.Errorf("list the analyses: %w", err)
	}
	asked, err := s.repo.CountSince(ctx, startOfDay(now))
	if err != nil {
		return usecase.ListAnalysesOutput{}, fmt.Errorf("list the analyses: %w", err)
	}
	out := usecase.ListAnalysesOutput{Analyses: make([]usecase.Analysis, len(listed)), Left: max(0, usecase.MaxAnalysesADay-asked)}
	for i, a := range listed {
		out.Analyses[i] = view(a, now)
	}
	return out, nil
}

// view is the analysis as the port says it: one that has been pending for longer than an
// answer may take is failed, interrupted.
func view(a model.Analysis, now time.Time) usecase.Analysis {
	out := usecase.Analysis{
		ID: a.ID, Month: a.Month, Question: a.Question, Status: string(a.Status), Answer: a.Answer, Failure: string(a.Failure),
		Model: a.Model, InputTokens: a.InputTokens, OutputTokens: a.OutputTokens, RequestedAt: a.RequestedAt, FinishedAt: a.FinishedAt,
	}
	if a.Status == model.AnalysisPending && now.Sub(a.RequestedAt) > lostAfter {
		out.Status, out.Failure = string(model.AnalysisFailed), string(model.AnalysisFailedInterrupted)
	}
	return out
}

// startOfDay is when the day of now began, where now is.
func startOfDay(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}
