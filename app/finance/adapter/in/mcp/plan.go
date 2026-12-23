package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/mcpserver"
)

type reconcileInput struct {
	detailsInput
	Account       string `json:"account"`
	Currency      string `json:"currency" jsonschema:"The code of what was counted: a currency, or another instrument such as BTC."`
	ActualBalance string `json:"actual_balance" jsonschema:"What the account really holds at the end of date, as a plain number. What a credit card or a loan owes is negative, and is all that is owed now, what is not billed yet included: a card that owes 3000 in all is -3000. The amount of a bill is not a balance: do not use it. Instalments that are not due yet are not part of it, though some banks count them in the credit used."`
	DifferenceTWD string `json:"difference_twd,omitempty" jsonschema:"Only for another currency than TWD, and only when the owner says what the difference is worth in TWD, without a sign. Otherwise leave it out: the server uses the exchange rate of the day."`
}

type reconcileOutput struct {
	Draft           *transaction `json:"draft,omitempty" jsonschema:"The difference, to be confirmed. Left out when there is none: then the account is reconciled, and nothing is to be confirmed."`
	Duplicate       bool         `json:"duplicate" jsonschema:"True if this idempotency_key was already used: nothing was written, and this is what came of it then."`
	RecordedBalance string       `json:"recorded_balance,omitempty" jsonschema:"What the ledger said the account held."`
	Difference      string       `json:"difference,omitempty" jsonschema:"The actual balance minus the recorded one: negative when money is missing."`
	Rates           []string     `json:"exchange_rates,omitempty"`
}

func addReconcileTool(s *sdk.Server, caller mcpserver.Caller, uc usecase.NoteReconciliation) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "reconcile_account",
		Description: "Compare what the owner says an account really holds with what the ledger says, and record the difference as a draft: money that was spent or received and never recorded. " +
			"Use it only when the owner tells you a balance they have just looked at. First ask whether something they remember is missing, and record that instead: the difference is what is left. " +
			"The difference goes to no project, trips under way included, unless the owner names one in project. " +
			"Afterwards show the owner both balances and the difference, and ask whether to confirm it.",
		Annotations: &sdk.ToolAnnotations{
			Title: "Reconcile account", IdempotentHint: true, DestructiveHint: new(false), OpenWorldHint: new(false),
		},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in reconcileInput) (*sdk.CallToolResult, reconcileOutput, error) {
		r := &reader{}
		n := usecase.NoteReconciliationInput{
			Account: in.Account, Instrument: in.Currency,
			ActualBalance:        r.amount("actual_balance", in.ActualBalance),
			DifferenceBaseAmount: r.optionalAmount("difference_twd", in.DifferenceTWD),
		}
		n.NoteDetails = r.details(caller, in.detailsInput)
		out, err := uc.NoteReconciliation(ctx, n)
		var noRate *usecase.RateUnavailableError
		if errors.As(err, &noRate) {
			return nil, reconcileOutput{}, fmt.Errorf("%w. %s. Ask the owner what the difference is worth in TWD and give it in difference_twd; do not guess it", err, noDraft)
		}
		if err != nil {
			return nil, reconcileOutput{}, explainRecord(err)
		}
		result := reconcileOutput{Duplicate: out.Duplicate, Rates: rateTexts(out.Rates)}
		if out.Transaction != nil {
			result.Draft = new(toTransaction(*out.Transaction))
		}
		if !out.Duplicate || out.Transaction == nil {
			result.RecordedBalance, result.Difference = out.RecordedBalance.String(), out.Difference.String()
		}
		return nil, result, nil
	})
}

type balancesInput struct {
	Account string `json:"account,omitempty" jsonschema:"All accounts when left out."`
	Date    string `json:"date,omitempty" jsonschema:"The balance at the end of this day, YYYY-MM-DD. Today when left out."`
}

type balancesOutput struct {
	Date     string    `json:"date"`
	Balances []balance `json:"balances"`
}

type balance struct {
	Account    string `json:"account"`
	Currency   string `json:"currency" jsonschema:"A currency or another instrument. Never add amounts of different ones."`
	Amount     string `json:"amount" jsonschema:"Negative is what the owner owes, as on a credit card."`
	Unbilled   string `json:"unbilled_instalments,omitempty" jsonschema:"What is still to be charged for purchases in instalments. It is not in amount."`
	Reconciled string `json:"last_reconciled,omitempty" jsonschema:"The last day the owner compared it with what is really there, YYYY-MM-DD. Left out when that was never done."`
}

func addBalancesTool(s *sdk.Server, uc usecase.GetNamedBalances) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "get_balances",
		Description: "Get what the owner's accounts hold. Only confirmed transactions count: drafts that wait are not in it, so say so when there are any.",
		Annotations: &sdk.ToolAnnotations{Title: "Account balances", ReadOnlyHint: true, OpenWorldHint: new(false)},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in balancesInput) (*sdk.CallToolResult, balancesOutput, error) {
		day, err := parseOptionalDate("date", in.Date)
		if err != nil {
			return nil, balancesOutput{}, err
		}
		out, err := uc.GetNamedBalances(ctx, usecase.GetNamedBalancesInput{Account: in.Account, AsOf: day})
		if err != nil {
			return nil, balancesOutput{}, explainRead(err)
		}
		result := balancesOutput{Date: out.AsOf.Format(time.DateOnly), Balances: make([]balance, len(out.Balances))}
		for i, b := range out.Balances {
			result.Balances[i] = balance{Account: b.Account, Currency: b.Instrument, Amount: b.Quantity.String()}
			if !b.UnbilledInstalment.IsZero() {
				result.Balances[i].Unbilled = b.UnbilledInstalment.String()
			}
			if b.LastReconciled != nil {
				result.Balances[i].Reconciled = b.LastReconciled.Format(time.DateOnly)
			}
		}
		return nil, result, nil
	})
}

type dealingsInput struct {
	Party string `json:"party,omitempty" jsonschema:"All parties when left out."`
	Date  string `json:"date,omitempty" jsonschema:"As it stood at the end of this day, YYYY-MM-DD. Today when left out."`
}

type dealingsOutput struct {
	Date     string        `json:"date"`
	Dealings []dealingItem `json:"dealings"`
}

type dealingItem struct {
	Party    string `json:"party"`
	Currency string `json:"currency"`
	Amount   string `json:"amount" jsonschema:"Positive: the party owes the owner. Negative: the owner owes the party. Zero: settled."`
}

func addDealingsTool(s *sdk.Server, uc usecase.GetNamedDealings) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "get_dealings",
		Description: "Get who owes whom: one amount for each party and currency, from confirmed transactions only.",
		Annotations: &sdk.ToolAnnotations{Title: "Who owes whom", ReadOnlyHint: true, OpenWorldHint: new(false)},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in dealingsInput) (*sdk.CallToolResult, dealingsOutput, error) {
		day, err := parseOptionalDate("date", in.Date)
		if err != nil {
			return nil, dealingsOutput{}, err
		}
		out, err := uc.GetNamedDealings(ctx, usecase.GetNamedDealingsInput{Party: in.Party, AsOf: day})
		if err != nil {
			return nil, dealingsOutput{}, explainRead(err)
		}
		result := dealingsOutput{Date: out.AsOf.Format(time.DateOnly), Dealings: make([]dealingItem, len(out.Dealings))}
		for i, d := range out.Dealings {
			result.Dealings[i] = dealingItem{Party: d.Party, Currency: d.Currency, Amount: d.Quantity.String()}
		}
		return nil, result, nil
	})
}

type budgetsInput struct {
	Month string `json:"month,omitempty" jsonschema:"YYYY-MM. This month when left out."`
}

type budgetsOutput struct {
	Month    string   `json:"month"`
	Areas    []budget `json:"areas" jsonschema:"The areas in the month: a budget is for each month, and nothing carries over."`
	Projects []budget `json:"projects" jsonschema:"The projects in all, whatever the month: a budget is one total for the whole project."`
}

type budget struct {
	Name              string       `json:"name"`
	Budget            string       `json:"budget,omitempty" jsonschema:"In TWD. Left out when there is none."`
	Spent             string       `json:"spent" jsonschema:"In TWD, what the budget is compared with. For an area, without what belongs to a project."`
	SpentWithProjects string       `json:"spent_with_projects,omitempty" jsonschema:"Of an area: all that was spent in it, projects included."`
	Over              bool         `json:"over"`
	Allocations       []allocation `json:"allocations,omitempty" jsonschema:"How the budget is divided among categories."`
	Unallocated       string       `json:"spent_unallocated,omitempty" jsonschema:"What of spent fell into no allocation."`
}

type allocation struct {
	Category string `json:"category"`
	Amount   string `json:"amount"`
	Spent    string `json:"spent"`
	Over     bool   `json:"over"`
}

func toBudgets(budgets []usecase.NamedBudget) []budget {
	out := make([]budget, len(budgets))
	for i, b := range budgets {
		out[i] = budget{
			Name: b.Name, Budget: optionalString(b.Budget), Spent: b.Spent.String(),
			SpentWithProjects: optionalString(b.SpentWithProjects), Over: b.Over,
		}
		for _, a := range b.Allocations {
			out[i].Allocations = append(out[i].Allocations, allocation{
				Category: a.Category, Amount: a.Amount.String(), Spent: a.Spent.String(), Over: a.Over,
			})
		}
		if len(b.Allocations) > 0 {
			out[i].Unallocated = b.Unallocated.String()
		}
	}
	return out
}

func addBudgetsTool(s *sdk.Server, uc usecase.GetNamedBudgets) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "get_budgets",
		Description: "Get what was spent against the budgets: each area in a month, and each project in all. " +
			"Only confirmed expenses count. An expense that belongs to a project counts against the budget of the project and not of its area.",
		Annotations: &sdk.ToolAnnotations{Title: "Budgets and spending", ReadOnlyHint: true, OpenWorldHint: new(false)},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in budgetsInput) (*sdk.CallToolResult, budgetsOutput, error) {
		var month *time.Time
		if strings.TrimSpace(in.Month) != "" {
			m, err := parseMonth("month", in.Month)
			if err != nil {
				return nil, budgetsOutput{}, err
			}
			month = &m
		}
		out, err := uc.GetNamedBudgets(ctx, month)
		if err != nil {
			return nil, budgetsOutput{}, explainRead(err)
		}
		return nil, budgetsOutput{Month: out.Month.Format("2006-01"), Areas: toBudgets(out.Areas), Projects: toBudgets(out.Projects)}, nil
	})
}

type shareInput struct {
	Category string `json:"category" jsonschema:"An expense category of bookkeeping_context. A parent stands for its subcategories too, so do not give both."`
	Amount   string `json:"amount" jsonschema:"In TWD."`
}

func (r *reader) shares(shares []shareInput) []usecase.NamedShare {
	out := make([]usecase.NamedShare, len(shares))
	for i, sh := range shares {
		out[i] = usecase.NamedShare{Category: sh.Category, Amount: r.amount(fmt.Sprintf("allocations[%d].amount", i), sh.Amount)}
	}
	return out
}

type doneOutput struct {
	Done bool `json:"done"`
}

// setAnnotations are those of the tools that replace what is set: the old value is gone,
// so that a client asks the owner first.
func setAnnotations(title string) *sdk.ToolAnnotations {
	return &sdk.ToolAnnotations{Title: title, IdempotentHint: true, DestructiveHint: new(true), OpenWorldHint: new(false)}
}

type areaBudgetInput struct {
	Area        string       `json:"area"`
	FromMonth   string       `json:"from_month" jsonschema:"The month it takes effect in, YYYY-MM. It stays in force until the next month that a budget was set for."`
	Amount      string       `json:"amount" jsonschema:"In TWD, for each month. 0 means no budget, from that month until the next one that a budget was set for."`
	Allocations []shareInput `json:"allocations,omitempty" jsonschema:"The whole division among categories, at most the amount in all. It replaces the one there was: leave it out only when there is to be none."`
}

type areaBudgetOutput struct {
	Done        bool     `json:"done"`
	LaterMonths []string `json:"later_months,omitempty" jsonschema:"Months after from_month that a budget was set for already: it takes over from the first of them on. To change those too, set them as well."`
}

func addAreaBudgetTool(s *sdk.Server, uc usecase.SetNamedAreaBudget) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "set_area_budget",
		Description: "Set what an area may spend each month, from a month on, when the owner asks for it. It replaces the budget set for that month, its allocations included: " +
			"read get_budgets of from_month first, and repeat the allocations that are to stay. When the answer has later_months, tell the owner that other budgets take over then.",
		Annotations: setAnnotations("Set area budget"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in areaBudgetInput) (*sdk.CallToolResult, areaBudgetOutput, error) {
		r := &reader{}
		month, err := parseMonth("from_month", in.FromMonth)
		r.check(err)
		request := usecase.SetNamedAreaBudgetInput{Area: in.Area, Month: month, Amount: r.amount("amount", in.Amount), Allocations: r.shares(in.Allocations)}
		if err := errors.Join(r.problems...); err != nil {
			return nil, areaBudgetOutput{}, err
		}
		later, err := uc.SetNamedAreaBudget(ctx, request)
		if err != nil {
			return nil, areaBudgetOutput{}, explainSet(err)
		}
		out := areaBudgetOutput{Done: true}
		for _, m := range later {
			out.LaterMonths = append(out.LaterMonths, m.Format("2006-01"))
		}
		return nil, out, nil
	})
}

type projectBudgetInput struct {
	Project     string       `json:"project"`
	Amount      string       `json:"amount,omitempty" jsonschema:"In TWD, for the whole project. 0 is a budget of nothing, which any expense exceeds. To have no budget use remove."`
	Remove      bool         `json:"remove,omitempty" jsonschema:"True to take the budget away. Leave amount and allocations out then."`
	Allocations []shareInput `json:"allocations,omitempty" jsonschema:"The whole division among categories, at most the amount in all. It replaces the one there was."`
}

func addProjectBudgetTool(s *sdk.Server, uc usecase.SetNamedProjectBudget) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "set_project_budget",
		Description: "Set what a project may spend in all, or take its budget away, when the owner asks for it. It replaces the budget there was, its allocations included: " +
			"read get_budgets first, and repeat the allocations that are to stay.",
		Annotations: setAnnotations("Set project budget"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in projectBudgetInput) (*sdk.CallToolResult, doneOutput, error) {
		r := &reader{}
		request := usecase.SetNamedProjectBudgetInput{Project: in.Project}
		switch given := strings.TrimSpace(in.Amount) != "" || len(in.Allocations) > 0; {
		case in.Remove && given:
			r.check(errors.New("give either remove or an amount with its allocations, not both"))
		case !in.Remove:
			request.Amount = new(r.amount("amount", in.Amount))
			request.Allocations = r.shares(in.Allocations)
		}
		if err := errors.Join(r.problems...); err != nil {
			return nil, doneOutput{}, err
		}
		if err := uc.SetNamedProjectBudget(ctx, request); err != nil {
			return nil, doneOutput{}, explainSet(err)
		}
		return nil, doneOutput{Done: true}, nil
	})
}

type projectInput struct {
	Name        string `json:"name" jsonschema:"The project, such as a trip."`
	Create      bool   `json:"create,omitempty" jsonschema:"True to add the project when there is none of this name. Look at bookkeeping_context first, so as not to add one twice under another name."`
	DefaultArea string `json:"default_area,omitempty" jsonschema:"Only for a new project: the area its transactions go to."`
	ActiveFrom  string `json:"active_from,omitempty" jsonschema:"The first day it is under way, YYYY-MM-DD."`
	ActiveTo    string `json:"active_to,omitempty" jsonschema:"The last day, YYYY-MM-DD, which is included. To end a trip today, give today here and the active_from that bookkeeping_context has."`
	Clear       bool   `json:"clear_active_days,omitempty" jsonschema:"True to take the active days away, so that nothing goes to the project by itself. Not for ending a trip: what is recorded late would miss it."`
}

type projectOutput struct {
	Name        string   `json:"name"`
	Created     bool     `json:"created"`
	DefaultArea string   `json:"default_area,omitempty"`
	ActiveFrom  string   `json:"active_from,omitempty"`
	ActiveTo    string   `json:"active_to,omitempty"`
	Overlapping []string `json:"overlapping_projects,omitempty" jsonschema:"Other projects that are active on some of these days. On those days no project is applied by itself: tell the owner."`
}

func addProjectTool(s *sdk.Server, uc usecase.StartProject) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "set_active_project",
		Description: "Say on which days a project, such as a trip, is under way: what is recorded with a date on those days goes to it by itself. Use it when the owner starts, ends or plans a trip. " +
			"It replaces the days the project had, and changes no transaction that is recorded already. Ask for the last day when the owner does not say it; it can be changed later.",
		Annotations: setAnnotations("Set the active days of a project"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in projectInput) (*sdk.CallToolResult, projectOutput, error) {
		r := &reader{}
		from, err := parseOptionalDate("active_from", in.ActiveFrom)
		r.check(err)
		to, err := parseOptionalDate("active_to", in.ActiveTo)
		r.check(err)
		none := strings.TrimSpace(in.ActiveFrom+in.ActiveTo) == ""
		switch {
		case in.Clear && !none:
			r.check(errors.New("give either clear_active_days or the days, not both"))
		case none && !in.Clear && !in.Create:
			r.check(errors.New("give active_from and active_to, or clear_active_days to take the days away"))
		}
		if err := errors.Join(r.problems...); err != nil {
			return nil, projectOutput{}, err
		}
		out, err := uc.StartProject(ctx, usecase.StartProjectInput{
			Name: in.Name, Create: in.Create, DefaultArea: in.DefaultArea, From: from, To: to, Clear: in.Clear,
		})
		if err != nil {
			return nil, projectOutput{}, explainSet(err)
		}
		result := projectOutput{Name: out.Name, Created: out.Created, DefaultArea: out.DefaultArea, Overlapping: out.Overlapping}
		if out.From != nil && out.To != nil {
			result.ActiveFrom, result.ActiveTo = out.From.Format(time.DateOnly), out.To.Format(time.DateOnly)
		}
		return nil, result, nil
	})
}

func parseMonth(field, s string) (time.Time, error) {
	m, err := time.Parse("2006-01", strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, fmt.Errorf("%s must be a month written YYYY-MM", field)
	}
	return m, nil
}

func rateTexts(rates []usecase.UsedRate) []string {
	var out []string
	for _, r := range rates {
		source := "central bank of Taiwan"
		if r.Market {
			source = "the market, in dollars at the rate of the central bank"
		}
		out = append(out, fmt.Sprintf("1 %s = %s TWD on %s (%s)", r.Currency, r.Value, r.On.Format(time.DateOnly), source))
	}
	return out
}

// explainRecord is explain for what records a draft.
func explainRecord(err error) error {
	var unreadable *unreadableError
	if errors.As(err, &unreadable) {
		return fmt.Errorf("%w. %s: put it right and call again with the same idempotency_key and original_text", err, noDraft)
	}
	return explain(err, noDraft)
}

// explainRead and explainSet are explain for what takes no idempotency_key, which its
// advice about names speaks of.
func explainRead(err error) error {
	var name *usecase.UnknownNameError
	if errors.As(err, &name) {
		return err
	}
	return explain(err, noChange)
}

func explainSet(err error) error {
	var name *usecase.UnknownNameError
	if errors.As(err, &name) {
		return fmt.Errorf("%w. %s. Use a name exactly as bookkeeping_context gives it, or ask the owner", err, noChange)
	}
	if errors.Is(err, usecase.ErrProjectHasArea) {
		return fmt.Errorf("refused: %w. %s: leave default_area out, and tell the owner that these tools cannot change it", err, noChange)
	}
	return explain(err, noChange)
}
