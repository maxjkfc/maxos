package bookkeeping

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	catalogusecase "github.com/maxjkfc/maxos/app/catalog/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

var (
	_ usecase.NoteReconciliation    = (*Service)(nil)
	_ usecase.GetNamedBalances      = (*Service)(nil)
	_ usecase.GetNamedDealings      = (*Service)(nil)
	_ usecase.GetNamedBudgets       = (*Service)(nil)
	_ usecase.SetNamedAreaBudget    = (*Service)(nil)
	_ usecase.SetNamedProjectBudget = (*Service)(nil)
	_ usecase.StartProject          = (*Service)(nil)
)

// NoteReconciliation is one of the notes, except that there may be nothing to record.
//
// How much the difference is only the ledger knows. When it asks for the amount of it in
// the base currency, that is worked out and the ledger is asked again.
func (s *Service) NoteReconciliation(ctx context.Context, in usecase.NoteReconciliationInput) (usecase.NoteReconciliationOutput, error) {
	var found usecase.ReconcileOutput
	noted, err := s.note(ctx, model.KindReconciliation, in.NoteDetails, nil, func(_ context.Context, dir *directory, look *lookUp, conv *converter) (recorder, error) {
		request := usecase.ReconcileInput{
			AccountID:            look.id("account", in.Account, dir.accounts),
			InstrumentID:         look.id("instrument", in.Instrument, dir.instruments),
			ActualBalance:        in.ActualBalance,
			DifferenceBaseAmount: in.DifferenceBaseAmount,
		}
		if err := look.err(); err != nil {
			return nil, err
		}
		return func(ctx context.Context, d usecase.RecordDetails) (usecase.RecordOutput, error) {
			request.RecordDetails = d
			var err error
			found, err = s.d.Reconcile.Reconcile(ctx, request)
			var lacks *model.DifferenceBaseAmountRequiredError
			if errors.As(err, &lacks) {
				request.DifferenceBaseAmount, err = conv.base(ctx, "the difference", request.InstrumentID, lacks.Difference.Abs(), nil)
				if err != nil {
					return usecase.RecordOutput{}, err
				}
				found, err = s.d.Reconcile.Reconcile(ctx, request)
			}
			if err != nil || found.Transaction == nil {
				return usecase.RecordOutput{}, err
			}
			return usecase.RecordOutput{Transaction: *found.Transaction, Duplicate: found.Duplicate}, nil
		}, nil
	})
	if err != nil {
		return usecase.NoteReconciliationOutput{}, err
	}
	out := usecase.NoteReconciliationOutput{
		Duplicate: noted.Duplicate, RecordedBalance: found.RecordedBalance, Difference: found.Difference, Rates: noted.Rates,
	}
	if noted.Transaction.ID != uuid.Nil {
		out.Transaction = &noted.Transaction
	}
	return out, nil
}

// asOf returns the day a read counts up to.
func (s *Service) asOf(day *time.Time) time.Time {
	if day != nil {
		return model.DateOf(*day)
	}
	return model.DateOf(s.d.Clock.Now())
}

// GetNamedBalances reads the balances of the day.
func (s *Service) GetNamedBalances(ctx context.Context, in usecase.GetNamedBalancesInput) (usecase.GetNamedBalancesOutput, error) {
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.GetNamedBalancesOutput{}, err
	}
	var look lookUp
	day := s.asOf(in.AsOf)
	request := usecase.GetBalancesInput{AccountID: look.optionalOfAny("account", in.Account, dir.accounts), AsOf: &day}
	if err := look.err(); err != nil {
		return usecase.GetNamedBalancesOutput{}, err
	}
	balances, err := s.d.GetBalances.GetBalances(ctx, request)
	if err != nil {
		return usecase.GetNamedBalancesOutput{}, err
	}
	out := usecase.GetNamedBalancesOutput{AsOf: day, Balances: make([]usecase.NamedBalance, len(balances.Balances))}
	for i, b := range balances.Balances {
		out.Balances[i] = usecase.NamedBalance{
			Account: nameOf(b.AccountID, dir.accounts), Instrument: nameOf(b.InstrumentID, dir.instruments),
			Quantity: b.Quantity, UnbilledInstalment: b.UnbilledInstalment,
		}
	}
	return out, nil
}

// GetNamedDealings reads the dealings of the day.
func (s *Service) GetNamedDealings(ctx context.Context, in usecase.GetNamedDealingsInput) (usecase.GetNamedDealingsOutput, error) {
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.GetNamedDealingsOutput{}, err
	}
	var look lookUp
	day := s.asOf(in.AsOf)
	request := usecase.GetDealingsInput{PartyID: look.optionalOfAny("party", in.Party, dir.parties), AsOf: &day}
	if err := look.err(); err != nil {
		return usecase.GetNamedDealingsOutput{}, err
	}
	dealings, err := s.d.GetDealings.GetDealings(ctx, request)
	if err != nil {
		return usecase.GetNamedDealingsOutput{}, err
	}
	out := usecase.GetNamedDealingsOutput{AsOf: day, Dealings: make([]usecase.NamedDealing, len(dealings.Dealings))}
	for i, d := range dealings.Dealings {
		out.Dealings[i] = usecase.NamedDealing{
			Party: nameOf(d.PartyID, dir.parties), Currency: nameOf(d.InstrumentID, dir.instruments), Quantity: d.Quantity,
		}
	}
	return out, nil
}

// GetNamedBudgets reads the areas in the month and the projects in all.
func (s *Service) GetNamedBudgets(ctx context.Context, month *time.Time) (usecase.GetNamedBudgetsOutput, error) {
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.GetNamedBudgetsOutput{}, err
	}
	areas, err := s.d.GetAreaBudgets.GetAreaBudgets(ctx, usecase.GetAreaBudgetsInput{Month: s.asOf(month)})
	if err != nil {
		return usecase.GetNamedBudgetsOutput{}, err
	}
	projects, err := s.d.GetProjectBudgets.GetProjectBudgets(ctx, usecase.GetProjectBudgetsInput{})
	if err != nil {
		return usecase.GetNamedBudgetsOutput{}, err
	}
	out := usecase.GetNamedBudgetsOutput{
		Month:    areas.Month,
		Areas:    make([]usecase.NamedBudget, len(areas.Areas)),
		Projects: make([]usecase.NamedBudget, len(projects.Projects)),
	}
	for i, a := range areas.Areas {
		out.Areas[i] = usecase.NamedBudget{
			Name: nameOf(a.AreaID, dir.areas), Budget: a.Budget, Spent: a.Spent, SpentWithProjects: &a.SpentWithProjects,
			Allocations: dir.allocations(a.Allocations), Unallocated: a.Unallocated, Over: a.Over,
		}
	}
	for i, p := range projects.Projects {
		out.Projects[i] = usecase.NamedBudget{
			Name: nameOf(p.ProjectID, dir.projects), Budget: p.Budget, Spent: p.Spent,
			Allocations: dir.allocations(p.Allocations), Unallocated: p.Unallocated, Over: p.Over,
		}
	}
	return out, nil
}

func (dir *directory) allocations(statuses []usecase.AllocationStatus) []usecase.NamedAllocation {
	out := make([]usecase.NamedAllocation, len(statuses))
	for i, a := range statuses {
		out[i] = usecase.NamedAllocation{
			Category: nameOf(a.CategoryID, dir.expenseCategories), Amount: a.Amount, Spent: a.Spent, Over: a.Over,
		}
	}
	return out
}

// shares looks up the categories of the shares of a budget.
func (l *lookUp) shares(dir *directory, shares []usecase.NamedShare) []usecase.Allocation {
	out := make([]usecase.Allocation, len(shares))
	for i, share := range shares {
		out[i] = usecase.Allocation{CategoryID: l.id("expense category", share.Category, dir.expenseCategories), Amount: share.Amount}
	}
	return out
}

// SetNamedAreaBudget sets the budget. That of an archived area can be ended.
func (s *Service) SetNamedAreaBudget(ctx context.Context, in usecase.SetNamedAreaBudgetInput) error {
	dir, err := s.directory(ctx)
	if err != nil {
		return err
	}
	var look lookUp
	request := usecase.SetAreaBudgetInput{Month: in.Month, Amount: in.Amount, Allocations: look.shares(dir, in.Allocations)}
	if in.Amount.IsZero() && strings.TrimSpace(in.Area) != "" {
		if id := look.optionalOfAny("area", in.Area, dir.areas); id != nil {
			request.AreaID = *id
		}
	} else {
		request.AreaID = look.id("area", in.Area, dir.areas)
	}
	if err := look.err(); err != nil {
		return err
	}
	_, err = s.d.SetAreaBudget.SetAreaBudget(ctx, request)
	return err
}

// SetNamedProjectBudget sets the budget, or takes it away.
func (s *Service) SetNamedProjectBudget(ctx context.Context, in usecase.SetNamedProjectBudgetInput) error {
	dir, err := s.directory(ctx)
	if err != nil {
		return err
	}
	var look lookUp
	shares := look.shares(dir, in.Allocations)
	project := look.id("project", in.Project, dir.projects)
	if err := look.err(); err != nil {
		return err
	}
	if in.Amount == nil {
		err := s.d.RemoveProjectBudget.RemoveProjectBudget(ctx, usecase.RemoveProjectBudgetInput{ProjectID: project})
		if errors.Is(err, model.ErrNotFound) {
			return nil // it has none, as asked
		}
		return err
	}
	_, err = s.d.SetProjectBudget.SetProjectBudget(ctx, usecase.SetProjectBudgetInput{ProjectID: project, Amount: *in.Amount, Allocations: shares})
	return err
}

// StartProject gives the project its active period, and adds it first when it is not there
// and that is allowed.
func (s *Service) StartProject(ctx context.Context, in usecase.StartProjectInput) (usecase.StartProjectOutput, error) {
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.StartProjectOutput{}, err
	}
	period, err := activePeriod(in.From, in.To)
	if err != nil {
		return usecase.StartProjectOutput{}, err
	}

	var project catalogusecase.Project
	id, err := find("project", in.Name, dir.projects)
	var unknown *usecase.UnknownNameError
	switch {
	case err == nil:
		for _, p := range dir.projectList {
			if p.ID == id {
				project = p
			}
		}
		if period != nil && project.Period != nil &&
			(period.From.Before(model.DateOf(project.Period.From)) || period.To.After(model.DateOf(project.Period.To))) {
			return usecase.StartProjectOutput{}, fmt.Errorf("%w, which is %s to %s", usecase.ErrOutsidePeriod,
				project.Period.From.Format(time.DateOnly), project.Period.To.Format(time.DateOnly))
		}
		if period != nil || in.Clear {
			project, err = s.d.SetProjectActivePeriod.SetProjectActivePeriod(ctx, catalogusecase.SetProjectActivePeriodInput{ID: id, ActivePeriod: period})
		}
	case errors.As(err, &unknown) && !unknown.Ambiguous && in.Create && strings.TrimSpace(in.Name) != "":
		var look lookUp
		area := look.optional("area", in.DefaultArea, dir.areas)
		if err := look.err(); err != nil {
			return usecase.StartProjectOutput{}, err
		}
		// The names of archived projects are taken too.
		if _, taken := find("project", in.Name, anyOf(dir.projects)); taken == nil {
			return usecase.StartProjectOutput{}, fmt.Errorf("project %q: %w", in.Name, model.ErrArchived)
		}
		project, err = s.d.CreateProject.CreateProject(ctx, catalogusecase.CreateProjectInput{Name: in.Name, ActivePeriod: period, DefaultAreaID: area})
	}
	if err != nil {
		return usecase.StartProjectOutput{}, err
	}

	out := usecase.StartProjectOutput{Name: project.Name, Created: id == uuid.Nil}
	if project.DefaultAreaID != nil {
		out.DefaultArea = nameOf(*project.DefaultAreaID, dir.areas)
	}
	if p := project.ActivePeriod; p != nil {
		out.From, out.To = &p.From, &p.To
		for _, other := range dir.projectList {
			if o := other.ActivePeriod; other.ID != project.ID && other.ArchivedAt == nil && o != nil && !o.From.After(p.To) && !o.To.Before(p.From) {
				out.Overlapping = append(out.Overlapping, other.Name)
			}
		}
	}
	return out, nil
}

// activePeriod is the period of the two days, and nil for neither.
func activePeriod(from, to *time.Time) (*catalogusecase.Period, error) {
	switch {
	case from == nil && to == nil:
		return nil, nil
	case from == nil || to == nil:
		return nil, fmt.Errorf("%w: an active period needs its first and its last day", model.ErrDateRangeRequired)
	}
	period := catalogusecase.Period{From: model.DateOf(*from), To: model.DateOf(*to)}
	if period.To.Before(period.From) {
		return nil, usecase.ErrPeriodReversed
	}
	return &period, nil
}
