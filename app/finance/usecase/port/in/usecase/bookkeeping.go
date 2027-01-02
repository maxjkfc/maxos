package usecase

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// The use cases of this file are the ledger as a model works it for the owner: things
// are named, not identified, the words of the owner are kept in the inbox, and what
// was done already can be asked for again. They act only on the drafts that were noted
// this way: a draft of an import is confirmed by the import, until the owner has retired
// the import (see RetireImport). Reading is of all.
//
// Names are matched without regard to case and spaces, among the entries in use. A
// category is named by its path, "parent/child", or by its own name when only one
// category has it. A name that matches nothing, or more than one entry, is an
// *UnknownNameError.

// UnknownNameError is returned for a name that is not the name of exactly one entry.
type UnknownNameError struct {
	// What is the kind of thing named: "account", "expense category", "currency",
	// "party", "project", "area" or "tag".
	What string
	Name string
	// Candidates are the names it may have been meant as, the likeliest first. They are
	// the ones it matches when Ambiguous, and may be none otherwise.
	Candidates []string
	Ambiguous  bool
}

func (e *UnknownNameError) Error() string {
	problem := "no " + e.What + " is called"
	if e.Ambiguous {
		problem = "more than one " + e.What + " is called"
	}
	if len(e.Candidates) == 0 {
		return fmt.Sprintf("%s %q", problem, e.Name)
	}
	return fmt.Sprintf("%s %q; there is %s", problem, e.Name, strings.Join(e.Candidates, ", "))
}

// RateUnavailableError is returned for an expense in a currency whose rate could not
// be had. The amount in the base currency has to come from the caller.
type RateUnavailableError struct {
	Currency string
	Day      time.Time
	Err      error
}

func (e *RateUnavailableError) Error() string {
	return fmt.Sprintf("no exchange rate of %s for %s: %v", e.Currency, e.Day.Format(time.DateOnly), e.Err)
}

func (e *RateUnavailableError) Unwrap() error { return e.Err }

// ErrWorthTooLittle is returned for an amount that rounds to nothing in the base currency.
var ErrWorthTooLittle = errors.New("is worth less than the ledger can hold")

// NotNotedError is returned for a transaction that was not noted, such as one of an
// import, while the import is in use (see RetireImport).
type NotNotedError struct{ ID uuid.UUID }

// NotRecordableError is returned for discarding or voiding a transaction of an import
// that the tools have no way to record again, once the import is retired and could not
// either: an instalment plan, which would go whole, its periods that were charged
// too, and an opening balance. What is the sort of thing it is.
type NotRecordableError struct {
	ID   uuid.UUID
	What string
}

func (e *NotRecordableError) Error() string {
	return fmt.Sprintf("transaction %s is %s of the import, which these tools cannot record again", e.ID, e.What)
}

func (e *NotNotedError) Error() string {
	return fmt.Sprintf("transaction %s was not recorded with these tools", e.ID)
}

// NamedTransaction is a transaction with the names of what it refers to.
type NamedTransaction struct {
	ID     uuid.UUID
	Kind   string
	Status string
	// Noted is whether it was noted, so that it can be confirmed, discarded and voided
	// here.
	Noted      bool
	OccurredOn time.Time
	// PostedOn is the posting date; nil when it has none.
	PostedOn    *time.Time
	Description string
	Merchant    string
	// DividendOf is the code of what an income is the dividend of, and empty otherwise.
	DividendOf string
	// Project and Area are empty when it has none.
	Project  string
	Area     string
	Tags     []string
	Postings []NamedPosting
	// Follows is the expense that a rule noted it with, and FollowKind what it is of
	// that expense, "reward" or "fee"; nil and empty for one that was noted by itself.
	// Only ListNotedDrafts says so.
	Follows    *uuid.UUID
	FollowKind string
}

// NamedPosting is a posting with the name of the account, the category or the party it
// is made to; see Posting.
type NamedPosting struct {
	Book       string
	Name       string
	Currency   string
	Quantity   decimal.Decimal
	BaseAmount *decimal.Decimal
	Discount   *decimal.Decimal
	Memo       string
}

// Each of the Note use cases keeps the words of the owner in the inbox and records the
// transaction they tell of as a draft linked to them. The words are kept even when the
// transaction is refused; the same key, with the same words, then records it once it is
// put right. With other words the key is refused (ErrWordsDiffer), and so is one whose
// draft was discarded (ErrDiscarded) or that recorded another kind of transaction
// (ErrKindDiffers).

// NoteDetails is what every kind of transaction is noted with.
type NoteDetails struct {
	// Source and Actor say where the words came from and who sent them.
	Source, Actor string
	// IdempotencyKey is the key of the inbox item, which the key of the transaction is
	// made from.
	IdempotencyKey string
	// Words are what the owner said, or what was read off a picture, verbatim.
	Words string
	// Unreadable, when set, is what the caller could not read of the rest of the
	// request, such as a date. The words are kept, and it is returned, unless the key has
	// recorded a transaction already.
	Unreadable error

	OccurredOn  time.Time
	Description string
	Merchant    string
	// Project, Area and Tags are optional names. NoProject keeps the transaction out of
	// the project that is active on the day.
	Project   string
	NoProject bool
	Area      string
	Tags      []string
	// Follows is set by the rule of an account for what it notes with an expense (see
	// RecordDetails.Follows). Every other caller leaves it nil.
	Follows *Follow
}

// NoteExpense notes an expense. When the account has a rule (SetAccountRule), what the
// rule gives is noted with it, each a draft of its own: the reward, and for a purchase
// abroad the fee. They are confirmed and discarded with the expense. An expense that a
// party paid has none.
type NoteExpense interface {
	NoteExpense(ctx context.Context, in NoteExpenseInput) (NoteOutput, error)
}

// NoteExpenseInput is an expense to note. The rules are those of RecordExpenseInput.
type NoteExpenseInput struct {
	NoteDetails
	// Account and PaidBy name what paid: exactly one of them is set.
	Account string
	PaidBy  string
	// Currency is a code, such as TWD.
	Currency string
	Lines    []NoteLine
	Shares   []NoteShare
	// Foreign says that it was bought abroad: the account's rule then notes the fee of
	// that, when it has one.
	Foreign bool
	// Replaces is the draft that this one takes the place of, which is discarded once
	// this is noted: it is not counted in what the account has spent in the month, so
	// that the reward of the rule is what it would be without it.
	Replaces *uuid.UUID
}

// NoteIncome notes an income.
type NoteIncome interface {
	NoteIncome(ctx context.Context, in NoteIncomeInput) (NoteOutput, error)
}

// NoteIncomeInput is an income to note; see RecordIncomeInput. Its categories are
// income categories.
type NoteIncomeInput struct {
	NoteDetails
	Account  string
	Currency string
	Lines    []NoteLine
	Fees     []NoteFee
	// DividendOf is the code of what it is the cash dividend of; empty when it is none.
	DividendOf string
}

// NoteTransfer notes a transfer between two accounts of the owner.
type NoteTransfer interface {
	NoteTransfer(ctx context.Context, in NoteTransferInput) (NoteOutput, error)
}

// NoteTransferInput is a transfer to note; see RecordTransferInput. Instrument is the
// code of any instrument, a currency or not.
type NoteTransferInput struct {
	NoteDetails
	FromAccount string
	ToAccount   string
	Instrument  string
	Amount      decimal.Decimal
	Fees        []NoteFee
}

// NoteExchange notes one currency changed into another.
type NoteExchange interface {
	NoteExchange(ctx context.Context, in NoteExchangeInput) (NoteOutput, error)
}

// NoteExchangeInput is an exchange to note; see RecordExchangeInput.
type NoteExchangeInput struct {
	NoteDetails
	FromAccount  string
	FromCurrency string
	FromAmount   decimal.Decimal
	ToAccount    string
	ToCurrency   string
	ToAmount     decimal.Decimal
	Fees         []NoteFee
}

// NoteDealing notes money paid out for or lent to a party, or received from one.
type NoteDealing interface {
	NoteDealing(ctx context.Context, in NoteDealingInput) (NoteOutput, error)
}

// NoteDealingInput is a dealing to note; see RecordDealingInput.
type NoteDealingInput struct {
	NoteDetails
	Account   string
	Party     string
	Currency  string
	Amount    decimal.Decimal
	Direction string
	Fees      []NoteFee
}

// NoteReward notes a reward.
type NoteReward interface {
	NoteReward(ctx context.Context, in NoteRewardInput) (NoteOutput, error)
}

// NoteRewardInput is a reward to note; see RecordRewardInput. Instrument is the code of
// any instrument. BaseAmount may be left out, as in NoteLine.
type NoteRewardInput struct {
	NoteDetails
	Account    string
	Instrument string
	Amount     decimal.Decimal
	BaseAmount *decimal.Decimal
	Fees       []NoteFee
}

// NoteFee is a charge that comes with a transaction; see Fee. Instrument is the code of
// any instrument, and Category an expense category. BaseAmount may be left out, as in
// NoteLine.
type NoteFee struct {
	Account    string
	Instrument string
	Category   string
	Amount     decimal.Decimal
	BaseAmount *decimal.Decimal
	Memo       string
}

// NoteLine is one category of an expense or an income. Only that of an expense has a
// Discount.
type NoteLine struct {
	Category string
	Amount   decimal.Decimal
	// BaseAmount may be left out: for a currency other than the base currency it is
	// then worked out from the exchange rate of the day.
	BaseAmount *decimal.Decimal
	Discount   *decimal.Decimal
	Memo       string
}

// NoteShare is what was paid for a party.
type NoteShare struct {
	Party  string
	Amount decimal.Decimal
	Memo   string
}

// UsedRate is the exchange rate that amounts were worked out with.
type UsedRate struct {
	// Currency is the currency the rate is of; for USDT it is USD.
	Currency string
	Value    decimal.Decimal
	On       time.Time
	// Market is true for a price of what is not a currency, and false for a rate of the bank.
	Market bool
}

// NoteOutput is the draft.
type NoteOutput struct {
	Transaction NamedTransaction
	// Duplicate is true when the key was used before: nothing was written, and
	// Transaction is what was recorded then.
	Duplicate bool
	// Rates are the rates that were needed, one for each currency.
	Rates []UsedRate
	// FollowOns are the drafts that the rule of the account noted with an expense, the
	// reward first. FollowErr is why one that the rule gives was not noted: the expense
	// is noted all the same, and noting it again with its key tries once more.
	FollowOns []FollowOn
	FollowErr error
}

// ListNotedDrafts lists the drafts that were noted and wait to be confirmed, newest
// first.
type ListNotedDrafts interface {
	ListNotedDrafts(ctx context.Context, in ListNotedDraftsInput) (ListNotedDraftsOutput, error)
}

// ListNotedDraftsInput is the page; see ListTransactionsInput.
type ListNotedDraftsInput struct{ Limit, Offset int }

// ListNotedDraftsOutput is a page of drafts.
type ListNotedDraftsOutput struct {
	Drafts  []NamedTransaction
	HasMore bool
}

// ConfirmNotedDrafts confirms drafts, all or none. One that is confirmed already is
// left as it is, so that the call can be repeated. The drafts that a rule noted with
// one of them are confirmed with it.
type ConfirmNotedDrafts interface {
	ConfirmNotedDrafts(ctx context.Context, ids []uuid.UUID) (ConfirmNotedDraftsOutput, error)
}

// ConfirmNotedDraftsOutput has the transactions in the order of the ids, each once.
type ConfirmNotedDraftsOutput struct {
	Transactions []NamedTransaction
	// With are the drafts that a rule noted with one of them and that were confirmed
	// with it by this call.
	With []NamedTransaction
	// AlreadyConfirmed is how many of them were confirmed before the call.
	AlreadyConfirmed int
}

// DiscardNotedDraft deletes a draft; its words stay in the inbox. It returns false when
// there is no such transaction, which is what a repeated call finds. The drafts that a
// rule noted with it go too; one of them that was confirmed since stays.
type DiscardNotedDraft interface {
	DiscardNotedDraft(ctx context.Context, id uuid.UUID) (discarded bool, err error)
}

// VoidNotedTransaction voids a confirmed transaction that was noted, or any once the
// import is retired but what nothing could record again (a *NotRecordableError), which stops
// counting and stays as a record. One that is void already is left as it is, so that
// the call can be repeated.
type VoidNotedTransaction interface {
	VoidNotedTransaction(ctx context.Context, id uuid.UUID) (VoidNotedTransactionOutput, error)
}

// VoidNotedTransactionOutput is the void transaction.
type VoidNotedTransactionOutput struct {
	Transaction NamedTransaction
	AlreadyVoid bool
}

// FindTransactions lists transactions of any origin, those of an import too, newest
// first.
type FindTransactions interface {
	FindTransactions(ctx context.Context, in FindTransactionsInput) (FindTransactionsOutput, error)
}

// FindTransactionsInput filters the list as ListTransactionsInput does, by names, those
// of archived entries too. What is empty is left open.
type FindTransactionsInput struct {
	Status, Kind                  string
	From, To                      *time.Time
	Account, Party, Project, Area string
	// Category is an expense category: those under it count as well.
	Category      string
	Limit, Offset int
}

// FindTransactionsOutput is a page of transactions.
type FindTransactionsOutput struct {
	Transactions []NamedTransaction
	HasMore      bool
}

// GetBookkeepingContext returns what there is to name in a transaction, and today.
type GetBookkeepingContext interface {
	GetBookkeepingContext(ctx context.Context) (BookkeepingContext, error)
}

// BookkeepingContext has the names in use only.
type BookkeepingContext struct {
	// Today is a date at midnight UTC.
	Today    time.Time
	Accounts []BookkeepingAccount
	// ExpenseCategories and IncomeCategories are paths, "parent/child" or "parent".
	ExpenseCategories []string
	IncomeCategories  []string
	Currencies        []string
	// OtherInstruments are those that are not currencies.
	OtherInstruments []string
	Areas            []string
	Projects         []BookkeepingProject
	Parties          []string
	Tags             []string
	// ChargesDue are the recurring charges that are due; see GetRecurringCharges.
	ChargesDue []NamedDue
}

// BookkeepingAccount is an account and the currencies it has been used with.
type BookkeepingAccount struct {
	Name       string
	Kind       string
	Currencies []string
}

// BookkeepingProject is a project; ActiveToday says that a transaction of today goes to it
// by itself. ActiveFrom and ActiveTo are its active period, when it has one.
type BookkeepingProject struct {
	Name                 string
	ActiveToday          bool
	ActiveFrom, ActiveTo *time.Time
	// DefaultArea is the area that a transaction of the project goes to by itself; empty
	// when it has none that is in use.
	DefaultArea string
}

// NoteTrade notes something that is not a currency bought or sold for one.
type NoteTrade interface {
	NoteTrade(ctx context.Context, in NoteTradeInput) (NoteOutput, error)
}

// NoteTradeInput is a trade to note; see RecordTradeInput. Account holds the instrument, and
// is CashAccount as well when it is empty.
type NoteTradeInput struct {
	NoteDetails
	Direction   string
	Instrument  string
	Quantity    decimal.Decimal
	Account     string
	CashAccount string
	Currency    string
	Amount      decimal.Decimal
	Fees        []NoteFee
}

// NoteShareChange notes a split, a stock dividend or a reverse split.
type NoteShareChange interface {
	NoteShareChange(ctx context.Context, in NoteShareChangeInput) (NoteOutput, error)
}

// NoteShareChangeInput is a change to note; see RecordShareChangeInput.
type NoteShareChangeInput struct {
	NoteDetails
	Instrument string
	Account    string
	Change     decimal.Decimal
}

// AddInstrument adds an instrument that is not a currency, so that it can be traded. When there
// is one with the code already it is returned as it is, and nothing is added.
type AddInstrument interface {
	AddInstrument(ctx context.Context, in AddInstrumentInput) (AddInstrumentOutput, error)
}

// AddInstrumentInput is the instrument. Kind is "crypto", "stock" or "fund"; the places of its
// quantities are eight for the first, none for a security of Taiwan, which has whole shares, six
// for another stock and four for another fund.
type AddInstrumentInput struct {
	Code, Name, Kind string
}

// AddInstrumentOutput is the instrument, and whether it was added now.
type AddInstrumentOutput struct {
	Code, Name, Kind string
	Added            bool
}

// AddAccount adds an account, so that what it holds can be recorded. When there is one of the
// name already, letter case and spaces aside, it is returned as it is, and nothing is added
// or changed. It holds nothing until something is recorded for it: what it holds already is
// put in with a reconciliation.
type AddAccount interface {
	AddAccount(ctx context.Context, in AddAccountInput) (AddAccountOutput, error)
}

// ErrInstitutionUnnamed is returned for an account whose institution is said to be new, and
// not named.
var ErrInstitutionUnnamed = errors.New("new_institution needs the name of the institution")

// AddAccountInput is the account. Kind is "cash", "bank", "card", "exchange", "brokerage",
// "wallet" or "loan". Institution is the name of one that there is, and empty for an account
// that none keeps; one that there is not is an UnknownNameError that has all that there are,
// unless NewInstitution says to add it, and one that is archived is model.ErrArchived either
// way. The days are those of a card, as CreateAccountInput has them.
type AddAccountInput struct {
	Name, Kind, Institution   string
	NewInstitution            bool
	ClosingDay, PaymentDueDay *int
}

// ChangeAccount changes one thing of an account in use, which is named: its name, the days
// of a card, or whether it is in use. One change is made at a time (ErrOneChange), so that
// a call does all it says or nothing.
//
// A new name that another account has, letter case and spaces aside or archived, is
// model.ErrAlreadyExists. An account that has transactions which were not recorded with the
// tools is neither renamed nor archived (ErrAccountImported): the import that made them
// knows the account by its name, and would take every one of them for changed or add an
// account of the old name, and it does not run while an account that its export names is
// archived. Once the owner has retired the import (see RetireImport) such an account is
// changed as any other. Of the days of a card, the one that is not given stays as it is, and ClearDays
// takes both away. An account that still holds something, has instalments still to be
// charged, or has a draft that moves it, is not archived (ErrAccountHolds, which says
// what): the reports would go on counting what nothing can be recorded against.
type ChangeAccount interface {
	ChangeAccount(ctx context.Context, in ChangeAccountInput) (ChangeAccountOutput, error)
}

var (
	// ErrOneChange is returned for a change of an account that says none, or more than one.
	ErrOneChange = errors.New("give exactly one of new_name, the days of the card, and archive")
	// ErrAccountHolds is returned for archiving an account that holds something.
	ErrAccountHolds = errors.New("the account still holds something")
	// ErrAccountImported is returned for renaming or archiving an account that an import
	// knows by its name.
	ErrAccountImported = errors.New("the account has transactions that were not recorded with these tools, and what imported them knows it by its name")
)

// ChangeAccountInput is the account, by its name, and the one change. The days of a card
// are one change: ClosingDay, PaymentDueDay or both, or ClearDays without either.
type ChangeAccountInput struct {
	Account                   string
	NewName                   string
	ClosingDay, PaymentDueDay *int
	ClearDays                 bool
	Archive                   bool
}

// ChangeAccountOutput is the account as it is now.
type ChangeAccountOutput struct {
	Name, Kind                string
	ClosingDay, PaymentDueDay *int
	Archived                  bool
}

// AddAccountOutput is the account, whether it was added now, and whether its institution was.
type AddAccountOutput struct {
	Name, Kind, Institution   string
	ClosingDay, PaymentDueDay *int
	Added, InstitutionAdded   bool
}
