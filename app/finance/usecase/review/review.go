// Package review implements the review of a month, which is put together of the other use cases.
package review

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"go.uber.org/fx"

	catalogusecase "github.com/maxjkfc/maxos/app/catalog/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/clock"
)

// Deps are what the review is put together of.
type Deps struct {
	fx.In

	NetWorth    usecase.GetNetWorth
	Comparison  usecase.GetSpendingComparison
	AreaBudgets usecase.GetAreaBudgets
	Drafts      usecase.GetDraftSummary
	Balances    usecase.GetBalances
	Reconciled  usecase.GetLastReconciled
	Accounts    usecase.ListAccounts
	Categories  usecase.ListCategories
	Areas       catalogusecase.ListAreas
	Clock       clock.Clock
}

// Service implements usecase.GetMonthlyReview.
type Service struct {
	d Deps
}

var _ usecase.GetMonthlyReview = (*Service)(nil)

// New returns the use case.
func New(d Deps) *Service { return &Service{d: d} }

// Module provides the use case to the Fx graph.
func Module() fx.Option {
	return fx.Provide(fx.Annotate(New, fx.As(new(usecase.GetMonthlyReview))))
}

// GetMonthlyReview asks each use case once.
func (s *Service) GetMonthlyReview(ctx context.Context, in usecase.GetMonthlyReviewInput) (usecase.MonthlyReview, error) {
	if in.Month.IsZero() {
		return usecase.MonthlyReview{}, model.ErrMonthRequired
	}
	month, today := model.MonthOf(in.Month), model.DateOf(s.d.Clock.Now())
	back := model.CountMonths(month, today)
	switch {
	case back == 0:
		return usecase.MonthlyReview{}, usecase.ErrMonthNotBegun
	case back > usecase.MaxNetWorthMonths:
		return usecase.MonthlyReview{}, model.ErrNetWorthMonths
	}

	compared, err := s.d.Comparison.GetSpendingComparison(ctx, usecase.GetSpendingComparisonInput{Month: month})
	if err != nil {
		return usecase.MonthlyReview{}, err
	}
	out := usecase.MonthlyReview{
		Days: compared.Days, LastMonth: compared.LastMonth, Over: today.After(model.LastDayOf(month)), Spent: compared.Total,
	}
	if out.Top, out.Rose, err = s.categories(ctx, compared.Categories); err != nil {
		return usecase.MonthlyReview{}, err
	}

	worth, err := s.d.NetWorth.GetNetWorth(ctx, usecase.GetNetWorthInput{Months: back})
	if err != nil {
		return usecase.MonthlyReview{}, err
	}
	for _, m := range worth.Months {
		if m.Month.Equal(month) {
			out.NetWorth = &m
			out.Income, out.Rewards, out.Expense, out.Saved, out.SavingRate = m.Income, m.Rewards, m.Expense, m.Saved, m.SavingRate
		}
	}

	if out.Budgets, err = s.budgets(ctx, in); err != nil {
		return usecase.MonthlyReview{}, err
	}
	drafts, err := s.d.Drafts.GetDraftSummary(ctx, usecase.GetDraftSummaryInput{})
	if err != nil {
		return usecase.MonthlyReview{}, err
	}
	for _, m := range drafts.Months {
		switch {
		case m.Month.Equal(month):
			out.Drafts = m.Count
		case m.Month.Before(month):
			out.EarlierDrafts += m.Count
		}
	}
	if out.Unreconciled, err = s.unreconciled(ctx, out.Days.To); err != nil {
		return usecase.MonthlyReview{}, err
	}
	return out, nil
}

// categories names those that most was spent on, and those that grew the most.
func (s *Service) categories(ctx context.Context, compared []usecase.ComparedCategory) (top, rose []usecase.ReviewedCategory, err error) {
	list, err := s.d.Categories.ListCategories(ctx, usecase.ListCategoriesInput{IncludeArchived: true})
	if err != nil {
		return nil, nil, err
	}
	names := make(map[uuid.UUID]string, len(list.Categories))
	for _, c := range list.Categories {
		names[c.ID] = c.Name
	}
	for _, c := range compared {
		named := usecase.ReviewedCategory{Name: names[c.CategoryID], ComparedSpending: c.ComparedSpending}
		if c.Amount.IsPositive() {
			top = append(top, named)
		}
		if c.SinceLastMonth.IsPositive() {
			rose = append(rose, named)
		}
	}
	slices.SortStableFunc(rose, func(a, b usecase.ReviewedCategory) int { return b.SinceLastMonth.Cmp(a.SinceLastMonth) })
	return top[:min(len(top), usecase.ReviewCategories)], rose[:min(len(rose), usecase.ReviewCategories)], nil
}

func (s *Service) budgets(ctx context.Context, in usecase.GetMonthlyReviewInput) ([]usecase.ReviewedBudget, error) {
	status, err := s.d.AreaBudgets.GetAreaBudgets(ctx, usecase.GetAreaBudgetsInput(in))
	if err != nil {
		return nil, err
	}
	list, err := s.d.Areas.ListAreas(ctx, catalogusecase.ListAreasInput{IncludeArchived: true})
	if err != nil {
		return nil, err
	}
	names := make(map[uuid.UUID]string, len(list.Areas))
	for _, a := range list.Areas {
		names[a.ID] = a.Name
	}
	var budgets []usecase.ReviewedBudget
	for _, a := range status.Areas {
		if a.Budget != nil {
			budgets = append(budgets, usecase.ReviewedBudget{Area: names[a.AreaID], Budget: *a.Budget, Spent: a.Spent, Over: a.Over, Ahead: a.Ahead})
		}
	}
	return budgets, nil
}

// unreconciled names the accounts, in the order of the list, that held something at the end of
// the day and have an instrument that was not reconciled on it or since.
func (s *Service) unreconciled(ctx context.Context, day time.Time) ([]usecase.UnreconciledAccount, error) {
	balances, err := s.d.Balances.GetBalances(ctx, usecase.GetBalancesInput{AsOf: &day})
	if err != nil {
		return nil, err
	}
	reconciled, err := s.d.Reconciled.GetLastReconciled(ctx)
	if err != nil {
		return nil, err
	}
	accounts, err := s.d.Accounts.ListAccounts(ctx, usecase.ListAccountsInput{})
	if err != nil {
		return nil, err
	}
	type holding struct{ account, instrument uuid.UUID }
	last := make(map[holding]time.Time, len(reconciled))
	for _, r := range reconciled {
		last[holding{r.AccountID, r.InstrumentID}] = r.Day
	}
	open := make(map[uuid.UUID]*time.Time)
	for _, b := range balances.Balances {
		if b.Quantity.IsZero() {
			continue
		}
		on, known := last[holding{b.AccountID, b.InstrumentID}]
		if known && !on.Before(day) {
			continue
		}
		oldest, listed := open[b.AccountID]
		switch {
		case !known:
			open[b.AccountID] = nil
		case !listed || oldest != nil && on.Before(*oldest):
			open[b.AccountID] = &on
		}
	}
	var out []usecase.UnreconciledAccount
	for _, a := range accounts.Accounts {
		if on, listed := open[a.ID]; listed {
			out = append(out, usecase.UnreconciledAccount{Account: a.Name, Last: on})
		}
	}
	return out, nil
}
