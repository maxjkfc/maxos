package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

// This file is the part of the bookkeeping use cases (see bookkeeping.go) that is not
// about single transactions: reconciling, reading what there is, budgets and projects.

var (
	// ErrPeriodReversed is returned for an active period that ends before it starts.
	ErrPeriodReversed = errors.New("the last day is before the first")
	// ErrOutsidePeriod is returned for an active period that is not within the period of
	// its project.
	ErrOutsidePeriod = errors.New("the days are not all within the period of the project")
	// ErrProjectHasArea is returned for a default area given for a project that is there
	// already and has another one, or none.
	ErrProjectHasArea = errors.New("a default area can only be given for a new project, and this one is there already without it")
	// ErrNotAnInvestment is returned for an instrument to add that is of another kind.
	ErrNotAnInvestment = errors.New("invalid kind of instrument to add")
	// ErrMonthNotBegun is returned for a review of a month to come.
	ErrMonthNotBegun = errors.New("the month has not begun")
)

// NoteReconciliation notes what an account really holds, and drafts the difference from
// what the ledger says; see Reconcile. The words, the key and the draft are as for the
// Note use cases. The difference of a currency other than the base currency gets its
// amount in the base currency from the exchange rate of the day unless it is given.
type NoteReconciliation interface {
	NoteReconciliation(ctx context.Context, in NoteReconciliationInput) (NoteReconciliationOutput, error)
}

// NoteReconciliationInput is what was seen; OccurredOn is the day it was seen.
type NoteReconciliationInput struct {
	NoteDetails
	Account string
	// Instrument is the code of any instrument.
	Instrument string
	// ActualBalance is negative for an account that owes.
	ActualBalance decimal.Decimal
	// DifferenceBaseAmount is positive whichever way the difference goes.
	DifferenceBaseAmount *decimal.Decimal
}

// NoteReconciliationOutput is what came of it.
type NoteReconciliationOutput struct {
	// Transaction is the draft of the difference; nil when there is none, and then
	// nothing was recorded.
	Transaction *NamedTransaction
	// Duplicate is as in NoteOutput; the balances are not worked out then.
	Duplicate       bool
	RecordedBalance decimal.Decimal
	Difference      decimal.Decimal
	Rates           []UsedRate
}

// GetNamedBalances is GetBalances by names.
type GetNamedBalances interface {
	GetNamedBalances(ctx context.Context, in GetNamedBalancesInput) (GetNamedBalancesOutput, error)
}

// GetNamedBalancesInput names the account, of any when empty, and the day, today when nil.
type GetNamedBalancesInput struct {
	Account string
	AsOf    *time.Time
}

// GetNamedBalancesOutput has the balances, by account and then instrument.
type GetNamedBalancesOutput struct {
	AsOf     time.Time
	Balances []NamedBalance
}

// NamedBalance is a Balance with its names.
type NamedBalance struct {
	Account            string
	Instrument         string
	Quantity           decimal.Decimal
	UnbilledInstalment decimal.Decimal
	// LastReconciled is the last day up to today that it was compared with what is really there,
	// and nil when it never was.
	LastReconciled *time.Time
}

// GetNamedDealings is GetDealings by names.
type GetNamedDealings interface {
	GetNamedDealings(ctx context.Context, in GetNamedDealingsInput) (GetNamedDealingsOutput, error)
}

// GetNamedDealingsInput names the party, of any when empty, and the day, today when nil.
type GetNamedDealingsInput struct {
	Party string
	AsOf  *time.Time
}

// GetNamedDealingsOutput has the dealings, by party and then currency.
type GetNamedDealingsOutput struct {
	AsOf     time.Time
	Dealings []NamedDealing
}

// NamedDealing is a Dealing with its names.
type NamedDealing struct {
	Party    string
	Currency string
	Quantity decimal.Decimal
}

// GetNamedBudgets returns where the areas stand in a month, and the projects in all; see
// GetAreaBudgets and GetProjectBudgets. Those with neither a budget nor an expense are
// not in it.
type GetNamedBudgets interface {
	// GetNamedBudgets reads the month that the day is in, and this month for nil.
	GetNamedBudgets(ctx context.Context, month *time.Time) (GetNamedBudgetsOutput, error)
}

// GetNamedBudgetsOutput has the budgets.
type GetNamedBudgetsOutput struct {
	// Month is its first day.
	Month    time.Time
	Areas    []NamedBudget
	Projects []NamedBudget
}

// NamedBudget is where an area or a project stands.
type NamedBudget struct {
	Name string
	// Budget is nil when it has none.
	Budget *decimal.Decimal
	// Spent is what the budget is compared with. SpentWithProjects, of an area only, adds
	// what its projects spent.
	Spent             decimal.Decimal
	SpentWithProjects *decimal.Decimal
	Allocations       []NamedAllocation
	Unallocated       decimal.Decimal
	Over              bool
}

// NamedAllocation is an AllocationStatus with its name.
type NamedAllocation struct {
	Category string
	Amount   decimal.Decimal
	Spent    decimal.Decimal
	Over     bool
}

// NamedShare is a share of a budget for a category, by its name.
type NamedShare struct {
	Category string
	Amount   decimal.Decimal
}

// SetNamedAreaBudget is SetAreaBudget by names. An amount of zero ends the budget from the
// month on. It returns the later months that a budget is set for (see AreaBudget).
type SetNamedAreaBudget interface {
	SetNamedAreaBudget(ctx context.Context, in SetNamedAreaBudgetInput) ([]time.Time, error)
}

// SetNamedAreaBudgetInput is the budget.
type SetNamedAreaBudgetInput struct {
	Area string
	// Month is the month it takes effect in: any day of it.
	Month       time.Time
	Amount      decimal.Decimal
	Allocations []NamedShare
}

// SetNamedProjectBudget is SetProjectBudget by names, and RemoveProjectBudget for no
// amount. Removing the budget of a project that has none is no error.
type SetNamedProjectBudget interface {
	SetNamedProjectBudget(ctx context.Context, in SetNamedProjectBudgetInput) error
}

// SetNamedProjectBudgetInput is the budget. An amount of zero is a budget of nothing;
// a nil one takes the budget away.
type SetNamedProjectBudgetInput struct {
	Project     string
	Amount      *decimal.Decimal
	Allocations []NamedShare
}

// StartProject adds a project, or gives one that has the name already its active period.
type StartProject interface {
	StartProject(ctx context.Context, in StartProjectInput) (StartProjectOutput, error)
}

// StartProjectInput is the project. The default area is that of a new project only.
type StartProjectInput struct {
	Name        string
	DefaultArea string
	// Create allows a project that is not there to be added; without it an unknown name
	// is an *UnknownNameError.
	Create bool
	// From and To are the first and the last day of the active period, both or neither.
	// With neither, an existing project keeps the active period it has, unless Clear says
	// to take it away.
	From, To *time.Time
	Clear    bool
}

// StartProjectOutput is the project as it is then.
type StartProjectOutput struct {
	Name        string
	DefaultArea string
	From, To    *time.Time
	Created     bool
	// Overlapping are the other projects that are active on some of the days: on those
	// no project is applied by itself.
	Overlapping []string
}
