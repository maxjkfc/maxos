// Package period implements the report of a period: what was earned and spent in it.
package period

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/fx"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/clock"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

// Service implements usecase.GetPeriodReport.
type Service struct {
	transactions repo.TransactionRepo
	budgets      repo.BudgetRepo
	clock        clock.Clock
}

var _ usecase.GetPeriodReport = (*Service)(nil)

// New returns the use case.
func New(transactions repo.TransactionRepo, budgets repo.BudgetRepo, clk clock.Clock) *Service {
	return &Service{transactions: transactions, budgets: budgets, clock: clk}
}

// Module provides the use case to the Fx graph.
func Module() fx.Option {
	return fx.Provide(fx.Annotate(New, fx.As(new(usecase.GetPeriodReport))))
}

// GetPeriodReport reads the flows once, for the amounts and the steps, and what was spent by
// category once for each of the two periods.
func (s *Service) GetPeriodReport(ctx context.Context, in usecase.GetPeriodReportInput) (usecase.PeriodReport, error) {
	span, days, err := daysOf(in)
	if err != nil {
		return usecase.PeriodReport{}, err
	}
	today := model.DateOf(s.clock.Now())
	previous := days.Previous(span)
	before := days.Comparable(previous, span, today)
	step, steps := days.Steps()
	out := usecase.PeriodReport{
		Days: usecase.DayRange(days), Before: usecase.DayRange(before),
		Begun: !today.Before(days.From), Partial: before != previous,
		Step: string(step), Steps: make([]usecase.PeriodStep, len(steps)),
	}
	for i, d := range steps {
		out.Steps[i].Days = usecase.DayRange(d)
	}
	if !out.Begun {
		out.Partial = false
		return out, nil
	}

	flows, err := s.transactions.Flows(ctx, today)
	if err != nil {
		return usecase.PeriodReport{}, fmt.Errorf("get the flows: %w", err)
	}
	now, earlier := model.EarningsOf(flows, days), model.EarningsOf(flows, before)
	out.PeriodAmounts, out.Previous, out.Since = amounts(now), amounts(earlier), amounts(now.Since(earlier))
	flows = model.FlowsOf(flows, days)
	for i, d := range steps {
		out.Steps[i].PeriodAmounts = amounts(model.EarningsOf(flows, d))
	}

	spent, err := s.spent(ctx, days, today)
	if err != nil {
		return usecase.PeriodReport{}, err
	}
	spentBefore, err := s.spent(ctx, before, today)
	if err != nil {
		return usecase.PeriodReport{}, err
	}
	for _, c := range model.CompareSpending(spent, spentBefore, nil) {
		out.Categories = append(out.Categories, usecase.PeriodCategory{
			CategoryID: c.CategoryID, Amount: c.Amount, Previous: c.LastMonth, Since: c.Amount.Sub(c.LastMonth),
		})
	}
	return out, nil
}

// daysOf reads the period of the request.
func daysOf(in usecase.GetPeriodReportInput) (model.Span, model.Days, error) {
	if in.From.IsZero() || in.Span == "" && in.To.IsZero() {
		return "", model.Days{}, model.ErrDateRangeRequired
	}
	if in.Span != "" {
		span := model.Span(in.Span)
		days, ok := model.DaysOf(span, in.From)
		if !ok {
			return "", model.Days{}, fmt.Errorf("%w: %q", usecase.ErrInvalidSpan, in.Span)
		}
		return span, days, nil
	}
	days := model.Days{From: model.DateOf(in.From), To: model.DateOf(in.To)}
	switch {
	case days.To.Before(days.From):
		return "", model.Days{}, fmt.Errorf("%w: from %s, to %s", model.ErrDateRangeReversed, days.From.Format(time.DateOnly), days.To.Format(time.DateOnly))
	case !days.To.Before(days.From.AddDate(usecase.MaxPeriodYears, 0, 0)):
		return "", model.Days{}, usecase.ErrPeriodTooLong
	}
	return "", days, nil
}

// spent returns what was spent in the days, up to today, by top-level category.
func (s *Service) spent(ctx context.Context, d model.Days, today time.Time) ([]model.TopLevelSpending, error) {
	if today.Before(d.To) {
		d.To = today
	}
	rows, err := s.budgets.Spending(ctx, repo.SpendingFilter{From: &d.From, To: d.To})
	if err != nil {
		return nil, fmt.Errorf("get what was spent from %s to %s: %w", d.From.Format(time.DateOnly), d.To.Format(time.DateOnly), err)
	}
	topLevel, _ := model.TopLevelSpendingOf(rows)
	return topLevel, nil
}

func amounts(e model.Earnings) usecase.PeriodAmounts {
	return usecase.PeriodAmounts{Income: e.Income, Rewards: e.Rewards, Expense: e.Expense, Saved: e.Saved()}
}
