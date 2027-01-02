// Package modelcost keeps what asking a model costs: each call as it is answered, and how
// much they come to.
package modelcost

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"go.uber.org/fx"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/advisor"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/clock"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

// storeTimeout is how long storing what a call took may take.
const storeTimeout = 10 * time.Second

// Price is what so many tokens in and out of a model cost in USD, and whether it is known.
type Price func(name string, input, output int) (decimal.Decimal, bool)

// Meter is an advisor that stores what each call of another took.
type Meter struct {
	advisor advisor.Advisor
	price   Price
	repo    repo.ModelCallRepo
	clock   clock.Clock
	logger  *slog.Logger
}

var _ advisor.Advisor = (*Meter)(nil)

// NewMeter returns the advisor a, whose calls are stored at the price.
func NewMeter(a advisor.Advisor, price Price, r repo.ModelCallRepo, clk clock.Clock, logger *slog.Logger) *Meter {
	return &Meter{advisor: a, price: price, repo: r, clock: clk, logger: logger}
}

// Ask asks the other and stores what it took, also of an answer that is an error. That it
// could not be stored is logged, and is no reason to lose the answer, which is paid for.
func (m *Meter) Ask(ctx context.Context, q advisor.Question) (advisor.Answer, error) {
	at := m.clock.Now()
	said, err := m.advisor.Ask(ctx, q)
	if said.InputTokens == 0 && said.OutputTokens == 0 {
		return said, err
	}
	call := model.ModelCall{
		ID: uuid.New(), Purpose: q.For, SubjectID: q.Subject, Model: said.Model,
		InputTokens: said.InputTokens, OutputTokens: said.OutputTokens, AskedAt: at,
	}
	if cost, known := m.price(said.Model, said.InputTokens, said.OutputTokens); known {
		call.Cost = &cost
	} else {
		m.logger.Warn("model cost: the price of a model is not known", "model", said.Model)
	}
	// What was asked for may have run out of time by now.
	store, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if err := m.repo.Put(store, call); err != nil {
		m.logger.Error("model cost: a call was not stored", "for", q.For, "subject", q.Subject, "input", said.InputTokens, "output", said.OutputTokens, "err", err)
	}
	return said, err
}

// Service implements usecase.GetModelCosts and GetModelCost.
type Service struct {
	repo  repo.ModelCallRepo
	clock clock.Clock
}

var (
	_ usecase.GetModelCosts = (*Service)(nil)
	_ usecase.GetModelCost  = (*Service)(nil)
)

// New returns the use cases.
func New(r repo.ModelCallRepo, clk clock.Clock) *Service { return &Service{repo: r, clock: clk} }

// Module provides the use cases to the Fx graph as usecase.GetModelCosts and GetModelCost,
// backed by one Service. It needs a repo.ModelCallRepo and the clock.
func Module() fx.Option {
	return fx.Provide(fx.Annotate(New, fx.As(new(usecase.GetModelCosts)), fx.As(new(usecase.GetModelCost))))
}

// GetModelCosts returns what the calls took by the months of the owner, and the last calls.
func (s *Service) GetModelCosts(ctx context.Context) (usecase.ModelCosts, error) {
	now := s.clock.Now()
	begins := make([]time.Time, usecase.ModelCostMonths)
	out := usecase.ModelCosts{Months: make([]usecase.ModelCostOfMonth, usecase.ModelCostMonths)}
	for i := range begins {
		back := usecase.ModelCostMonths - 1 - i
		begins[i] = time.Date(now.Year(), now.Month()-time.Month(back), 1, 0, 0, 0, 0, now.Location())
		out.Months[back].Month = model.DateOf(begins[i])
	}
	spans, err := s.repo.Spans(ctx, begins)
	if err != nil {
		return usecase.ModelCosts{}, fmt.Errorf("get what the model cost: %w", err)
	}
	for _, span := range spans {
		month := &out.Months[usecase.ModelCostMonths-1-span.Span]
		month.Calls += span.Calls
		month.Cost = month.Cost.Add(span.Cost)
		month.Unpriced += span.Unpriced
		switch span.Purpose {
		case model.ModelForAnalysis:
			month.Analysis = usecase.ModelSpend(span.ModelSpend)
		case model.ModelForScan:
			month.Scan = usecase.ModelSpend(span.ModelSpend)
		case model.ModelForInvoices:
			month.Invoices = usecase.ModelSpend(span.ModelSpend)
		}
	}
	recent, err := s.repo.Recent(ctx, usecase.MaxRecentModelCalls)
	if err != nil {
		return usecase.ModelCosts{}, fmt.Errorf("get what the model cost: %w", err)
	}
	out.Recent = make([]usecase.ModelCall, len(recent))
	for i, c := range recent {
		out.Recent[i] = usecase.ModelCall{
			Purpose: string(c.Purpose), SubjectID: c.SubjectID, Model: c.Model,
			InputTokens: c.InputTokens, OutputTokens: c.OutputTokens, Cost: c.Cost, AskedAt: c.AskedAt,
		}
	}
	return out, nil
}

// GetModelCost returns what the calls for the subject took.
func (s *Service) GetModelCost(ctx context.Context, subject uuid.UUID) (usecase.ModelSpend, error) {
	spend, err := s.repo.Of(ctx, subject)
	if err != nil {
		return usecase.ModelSpend{}, fmt.Errorf("get what the model cost: %w", err)
	}
	return usecase.ModelSpend(spend), nil
}
