// Package mcp exposes the bookkeeping use cases as MCP tools. It only converts between
// the tool formats and the use case inputs and outputs, and maps errors to messages a
// model can act on.
package mcp

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/shopspring/decimal"

	catalogusecase "github.com/maxjkfc/maxos/app/catalog/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/mcpserver"
)

// Ports are the use cases behind the tools.
type Ports struct {
	Context  usecase.GetBookkeepingContext
	Expense  usecase.NoteExpense
	Income   usecase.NoteIncome
	Transfer usecase.NoteTransfer
	Exchange usecase.NoteExchange
	Dealing  usecase.NoteDealing
	Reward   usecase.NoteReward
	Drafts   usecase.ListNotedDrafts
	Confirm  usecase.ConfirmNotedDrafts
	Discard  usecase.DiscardNotedDraft
	Find     usecase.FindTransactions
	Void     usecase.VoidNotedTransaction

	Reconcile     usecase.NoteReconciliation
	Balances      usecase.GetNamedBalances
	Dealings      usecase.GetNamedDealings
	Budgets       usecase.GetNamedBudgets
	AreaBudget    usecase.SetNamedAreaBudget
	ProjectBudget usecase.SetNamedProjectBudget
	Project       usecase.StartProject

	Trade      usecase.NoteTrade
	Shares     usecase.NoteShareChange
	Instrument usecase.AddInstrument
	Account    usecase.AddAccount
	Change     usecase.ChangeAccount
	NetWorth   usecase.GetNetWorth
	// Institutions names the institutions that the net worth is divided by.
	Institutions usecase.ListInstitutions
	Investments  usecase.GetInvestments
	Review       usecase.GetMonthlyReview

	Compare      usecase.CompareStatement
	PostingDates usecase.SetPostingDates

	SetCharge    usecase.SetNamedCharge
	StopCharge   usecase.StopNamedCharge
	Charges      usecase.GetNamedCharges
	RecordCharge usecase.RecordCharge
	SettleCharge usecase.SettleNamedCharge

	Cost     usecase.SetNamedCost
	Goal     usecase.SetGoal
	Mix      usecase.SetTargetMix
	CashFlow usecase.GetCashFlow

	// Now is the time in the timezone of the owner.
	Now func() time.Time
}

// NewRegistrar returns the registrar that adds the bookkeeping tools to an MCP server.
func NewRegistrar(p Ports) mcpserver.Registrar {
	return func(s *sdk.Server, caller mcpserver.Caller) {
		addContextTool(s, p.Context)
		addRecordExpenseTool(s, caller, p.Expense)
		addRecordIncomeTool(s, caller, p.Income)
		addRecordTransferTool(s, caller, p.Transfer)
		addRecordExchangeTool(s, caller, p.Exchange)
		addRecordDealingTool(s, caller, p.Dealing)
		addRecordRewardTool(s, caller, p.Reward)
		addListDraftsTool(s, p.Drafts)
		addConfirmDraftsTool(s, p.Confirm)
		addDiscardDraftTool(s, p.Discard)
		addFindTransactionsTool(s, p.Find)
		addVoidTransactionTool(s, p.Void)
		addReconcileTool(s, caller, p.Reconcile)
		addBalancesTool(s, p.Balances)
		addDealingsTool(s, p.Dealings)
		addBudgetsTool(s, p.Budgets)
		addAreaBudgetTool(s, p.AreaBudget)
		addProjectBudgetTool(s, p.ProjectBudget)
		addProjectTool(s, p.Project)
		addRecordTradeTool(s, caller, p.Trade)
		addRecordShareChangeTool(s, caller, p.Shares)
		addInstrumentTool(s, p.Instrument)
		addAccountTool(s, p.Account)
		changeAccountTool(s, p.Change)
		addNetWorthTool(s, p.NetWorth, p.Institutions)
		addCashFlowTool(s, p.CashFlow)
		addSetMixTool(s, p.Mix)
		addInvestmentsTool(s, p.Investments)
		addReviewTool(s, p.Review, p.Now)
		addCompareStatementTool(s, p.Compare)
		addPostingDatesTool(s, p.PostingDates)
		addSetChargeTool(s, p.SetCharge)
		addStopChargeTool(s, p.StopCharge)
		addGetChargesTool(s, p.Charges)
		addSettleChargesTool(s, caller, p.RecordCharge, p.SettleCharge)
		addSetCostTool(s, p.Cost, p.Now)
		addSetGoalTool(s, p.Goal)
	}
}

// transaction is a transaction as the tools show it.
type transaction struct {
	ID          string    `json:"id" jsonschema:"Id of the transaction, for confirm_drafts, discard_draft and void_transaction."`
	Status      string    `json:"status" jsonschema:"draft until the owner confirms it, then confirmed; void once it is taken back."`
	ByTools     bool      `json:"recorded_by_tools" jsonschema:"False for one of an import, which these tools can show and, but for its posting date, not change while the import is in use."`
	Kind        string    `json:"kind"`
	Date        string    `json:"date" jsonschema:"The day it happened, YYYY-MM-DD."`
	PostedOn    string    `json:"posted_on,omitempty" jsonschema:"The day the bank put it on the statement of the card, when it is set."`
	Description string    `json:"description,omitempty"`
	Merchant    string    `json:"merchant,omitempty"`
	DividendOf  string    `json:"dividend_of,omitempty" jsonschema:"What an income is the cash dividend of."`
	Project     string    `json:"project,omitempty"`
	Area        string    `json:"area,omitempty"`
	Tags        []string  `json:"tags,omitempty"`
	Follows     string    `json:"recorded_with,omitempty" jsonschema:"Only in list_drafts: the id of the expense that the rule of its account recorded this draft with. It is confirmed and discarded with that expense."`
	FollowKind  string    `json:"recorded_as,omitempty" jsonschema:"What it is of that expense: reward or fee."`
	Postings    []posting `json:"postings" jsonschema:"Where the money moved. In book account, negative leaves the account and positive comes in. In book expense, positive is spent. In books income and reward, negative is earned. In book dealing, positive is more that the party owes the owner and negative is less, or more that the owner owes. Books conversion, opening, adjustment and instalment only balance the rest."`
}

type posting struct {
	Book      string `json:"book" jsonschema:"account, expense, income, reward or dealing, among others."`
	Name      string `json:"name,omitempty" jsonschema:"The account, category or party."`
	Amount    string `json:"amount"`
	Currency  string `json:"currency"`
	AmountTWD string `json:"amount_twd,omitempty" jsonschema:"The amount in TWD, fixed once confirmed."`
	Discount  string `json:"discount,omitempty"`
	Memo      string `json:"memo,omitempty"`
}

func toTransaction(t usecase.NamedTransaction) transaction {
	out := transaction{
		ID:          t.ID.String(),
		Status:      t.Status,
		ByTools:     t.Noted,
		Kind:        t.Kind,
		Date:        t.OccurredOn.Format(time.DateOnly),
		PostedOn:    optionalDay(t.PostedOn),
		Description: t.Description,
		Merchant:    t.Merchant,
		DividendOf:  t.DividendOf,
		Project:     t.Project,
		Area:        t.Area,
		Tags:        t.Tags,
		FollowKind:  t.FollowKind,
		Postings:    make([]posting, len(t.Postings)),
	}
	if t.Follows != nil {
		out.Follows = t.Follows.String()
	}
	for i, p := range t.Postings {
		out.Postings[i] = posting{
			Book: p.Book, Name: p.Name, Amount: p.Quantity.String(), Currency: p.Currency,
			AmountTWD: optionalString(p.BaseAmount), Discount: optionalString(p.Discount), Memo: p.Memo,
		}
	}
	return out
}

func toTransactions(ts []usecase.NamedTransaction) []transaction {
	out := make([]transaction, len(ts))
	for i, t := range ts {
		out[i] = toTransaction(t)
	}
	return out
}

func optionalString(d *decimal.Decimal) string {
	if d == nil {
		return ""
	}
	return d.String()
}

// unreadableError is what could not be read of a request.
type unreadableError struct{ problems []error }

func (e *unreadableError) Error() string { return errors.Join(e.problems...).Error() }

// parseAmount reads a decimal number. An exponent is refused: nobody writes an amount
// with one, and a short text with one can stand for a number of a million digits.
func parseAmount(field, s string) (decimal.Decimal, error) {
	s = strings.TrimSpace(s)
	d, err := decimal.NewFromString(s)
	if err != nil || len(s) > 40 || strings.ContainsAny(s, "eE") {
		return decimal.Zero, fmt.Errorf("%s must be a plain decimal number such as 120 or 12.50, without a currency or thousands separators", field)
	}
	return d, nil
}

// parseOptionalAmount is parseAmount for a field that may be left out.
func parseOptionalAmount(field, s string) (*decimal.Decimal, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	d, err := parseAmount(field, s)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func parseDate(field, s string) (time.Time, error) {
	d, err := time.Parse(time.DateOnly, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, fmt.Errorf("%s must be a date written YYYY-MM-DD", field)
	}
	return d, nil
}

func parseID(field, s string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(s))
	if err != nil {
		return uuid.Nil, fmt.Errorf("%s must be the id of a transaction as list_drafts or find_transactions gives it", field)
	}
	return id, nil
}

// refusals are the errors that asking again the same way meets again.
var refusals = []error{
	model.ErrDateRequired, model.ErrNoLines, model.ErrAmountNotPositive, model.ErrBaseAmountNotPositive, model.ErrTooManyDecimals,
	model.ErrBaseAmountMismatch, model.ErrNoPayer, model.ErrTwoPayers, model.ErrSharesWithPaidBy,
	model.ErrDuplicateParty, model.ErrProjectConflict, model.ErrReservedIdempotencyKey, model.ErrIdempotencyKeyHasNUL,
	model.ErrTextHasNUL, model.ErrWordsEmpty, model.ErrWordsTooLong, model.ErrArchived, model.ErrNotFound,
	model.ErrNotDraft, model.ErrPartOfPlan, model.ErrNoTransactions, model.ErrInvalidPage,
	model.ErrSameAccount, model.ErrSameInstrument, model.ErrNotCurrency, model.ErrInvalidDealingDirection,
	model.ErrNotConfirmed, model.ErrInvalidKind, model.ErrInvalidStatus, model.ErrDateRangeReversed,
	model.ErrBaseAmountNotAllowed, model.ErrBudgetAmountNegative, model.ErrDuplicateAllocation,
	model.ErrParentAndChildAllocated, model.ErrAllocationsExceedBudget, model.ErrDateRangeRequired,
	usecase.ErrPeriodReversed, usecase.ErrOutsidePeriod, usecase.ErrNotAnInvestment, model.ErrIsCurrency,
	model.ErrInvalidTradeDirection, model.ErrNetWorthMonths, model.ErrCodeEmpty, model.ErrCodeHasSpace, model.ErrNameEmpty,
	model.ErrNoCardPosting, model.ErrPostedBeforeOccurred, model.ErrTransactionVoid, usecase.ErrStatementUnusable,
	model.ErrEveryMonthsOutOfRange, usecase.ErrFirstDueTooOld, usecase.ErrChargeNotDue, usecase.ErrNotTheExpense, usecase.ErrUnknownCharge,
	usecase.ErrCostNegative, usecase.ErrDayToCome, usecase.ErrNoCostBasis,
	model.ErrGoalNotPositive, usecase.ErrGoalDayPast,
	model.ErrMixClassUnknown, model.ErrMixShareOutOfRange, model.ErrMixNotWhole, model.ErrMixBandOutOfRange, model.ErrCashFlowMonths,
	model.ErrInvalidAccountKind, model.ErrNotACard, model.ErrDayOutOfRange, model.ErrDueDayWithoutClosingDay, usecase.ErrInstitutionUnnamed,
	usecase.ErrOneChange, model.ErrAlreadyExists,
}

const (
	// noDraft is what a refused record left behind. The words may have been kept, so it
	// does not say that nothing was stored.
	noDraft = "No draft was made"
	// noChange is what the other tools left behind.
	noChange = "Nothing was changed"
)

// explain turns a failure into the message the model sees: what to put right when the
// request was refused, with the outcome it left, and otherwise that asking again is safe.
func explain(err error, outcome string) error {
	var (
		name      *usecase.UnknownNameError
		noRate    *usecase.RateUnavailableError
		notNoted  *usecase.NotNotedError
		notAgain  *usecase.NotRecordableError
		keyLength *model.IdempotencyKeyLengthError
		reference *catalogusecase.ReferenceError
	)
	switch {
	case errors.Is(err, model.ErrWordsDiffer):
		return fmt.Errorf("refused: %w, and may have recorded a transaction then. To retry the same one, call again with exactly the original_text of the first call, or look for its draft in list_drafts. Only for another transaction use a new idempotency_key", err)
	case errors.Is(err, model.ErrKindDiffers):
		return fmt.Errorf("refused: %w. %s. If this is one more transaction, leave that one and call again with a new idempotency_key. If that one is wrong, take it back first, when the owner agrees: discard_draft for a draft, void_transaction for a confirmed one", err, outcome)
	case errors.Is(err, model.ErrReconciliationDiffers):
		return fmt.Errorf("refused: %w. %s, and this balance was compared with nothing. Call again with a new idempotency_key", err, outcome)
	case errors.Is(err, model.ErrDiscarded):
		return fmt.Errorf("refused: %w. %s. If the owner wants it recorded after all, call again with a new idempotency_key", err, outcome)
	case errors.As(err, &name):
		return fmt.Errorf("%w. %s. Use a name exactly as bookkeeping_context gives it, or ask the owner, and call again with the same idempotency_key and original_text", err, outcome)
	case errors.As(err, &noRate):
		return fmt.Errorf("%w. %s. Ask the owner for the amount in TWD and give it in amount_twd, or try again later; do not guess it", err, outcome)
	case errors.Is(err, model.ErrPendingDrafts):
		return fmt.Errorf("refused: %w. %s. What the ledger says the account holds is not known until they are: show them to the owner with find_transactions (status draft, this account). Those of an import are for the owner to confirm, not for these tools, until the owner has retired the import", err, outcome)
	case errors.As(err, &notNoted):
		return fmt.Errorf("%w, so they cannot change it while the import that recorded it is in use. Leave it to the owner: only they can retire the import, with `maxos import moze retire`, and it cannot be undone", err)
	case errors.As(err, &notAgain):
		return fmt.Errorf("refused: %w, and the import is retired, so nothing could. %s. Tell the owner that it stays as it is", err, noChange)
	case errors.Is(err, usecase.ErrChargeMaybeRecorded):
		return fmt.Errorf("refused: %w. %s. Show the owner what is in maybe_recorded_as of get_recurring_charges: link it when it is this charge, and record with not_recorded_yet when it is not", err, outcome)
	case errors.Is(err, usecase.ErrChargeSettled):
		return fmt.Errorf("refused: %w. %s. If it was after all, use record_expense, and link it", err, outcome)
	case errors.Is(err, usecase.ErrWorthTooLittle):
		return fmt.Errorf("refused: %w. %s. When it is a fee, leave it out: reconcile_account puts the quantity right later", err, outcome)
	case errors.Is(err, usecase.ErrNotHeld):
		return fmt.Errorf("refused: %w. %s. When the owner does hold it, record what they hold first, with record_trade or reconcile_account, and have it confirmed", err, outcome)
	case errors.Is(err, usecase.ErrDueDaysDropped):
		return fmt.Errorf("refused: %w. %s. Record, link or skip those with settle_recurring_charges first, as the owner says, or give the first_due that the charge has", err, outcome)
	case errors.Is(err, usecase.ErrChargeOutdated):
		return fmt.Errorf("refused: %w. %s. Ask the owner what is right now, change it with set_recurring_charge and the first_due it has, and call again; or stop it", err, outcome)
	case errors.Is(err, usecase.ErrChargeAmountNeeded):
		return fmt.Errorf("refused: %w. %s. Ask the owner what was charged and give it in amount", err, outcome)
	case errors.As(err, &keyLength), errors.As(err, &reference):
		return fmt.Errorf("refused: %w. %s: put it right and call again", err, outcome)
	}
	for _, refusal := range refusals {
		if errors.Is(err, refusal) {
			return fmt.Errorf("refused: %w. %s: put it right and call again", err, outcome)
		}
	}
	return fmt.Errorf("it failed, and calling again with the same arguments is safe: %w", err)
}
