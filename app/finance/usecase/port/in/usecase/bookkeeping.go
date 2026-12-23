package usecase

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// The use cases of this file are the ledger as a model works it for the owner: things
// are named, not identified, the words of the owner are kept in the inbox, and what
// was done already can be asked for again. They act only on the drafts that were noted
// this way: a draft of an import is confirmed by the import.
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

// NotNotedError is returned for a draft that was not noted by NoteExpense, such as one
// of an import.
type NotNotedError struct{ ID uuid.UUID }

func (e *NotNotedError) Error() string {
	return fmt.Sprintf("transaction %s was not recorded with these tools", e.ID)
}

// NamedTransaction is a transaction with the names of what it refers to.
type NamedTransaction struct {
	ID          uuid.UUID
	Kind        string
	Status      string
	OccurredOn  time.Time
	Description string
	Merchant    string
	// Project and Area are empty when it has none.
	Project  string
	Area     string
	Tags     []string
	Postings []NamedPosting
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

// NoteExpense keeps the words of the owner in the inbox and records the expense they
// tell of as a draft linked to them. The words are kept even when the expense is
// refused; the same key, with the same words, then records it once it is put right.
// With other words the key is refused (ErrWordsDiffer), and so is one whose draft was
// discarded (ErrDiscarded).
type NoteExpense interface {
	NoteExpense(ctx context.Context, in NoteExpenseInput) (NoteExpenseOutput, error)
}

// NoteExpenseInput is an expense to note. The rules are those of RecordExpenseInput.
type NoteExpenseInput struct {
	// Source and Actor say where the words came from and who sent them.
	Source, Actor string
	// IdempotencyKey is the key of the inbox item, which the key of the transaction is
	// made from.
	IdempotencyKey string
	// Words are what the owner said, or what was read off a picture, verbatim.
	Words string
	// Unreadable, when set, is what the caller could not read of the rest of the
	// request, such as a date. The words are kept, and it is returned, unless the key has
	// recorded the expense already.
	Unreadable error

	OccurredOn time.Time
	// Account and PaidBy name what paid: exactly one of them is set.
	Account string
	PaidBy  string
	// Currency is a code, such as TWD.
	Currency    string
	Lines       []NoteLine
	Shares      []NoteShare
	Description string
	Merchant    string
	// Project, Area and Tags are optional names. NoProject keeps the expense out of the
	// project that is active on the day.
	Project   string
	NoProject bool
	Area      string
	Tags      []string
}

// NoteLine is one category of an expense.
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
}

// NoteExpenseOutput is the draft.
type NoteExpenseOutput struct {
	Transaction NamedTransaction
	// Duplicate is true when the key was used before: nothing was written, and
	// Transaction is what was recorded then.
	Duplicate bool
	// Rate is nil when no rate was needed.
	Rate *UsedRate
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
// left as it is, so that the call can be repeated.
type ConfirmNotedDrafts interface {
	ConfirmNotedDrafts(ctx context.Context, ids []uuid.UUID) (ConfirmNotedDraftsOutput, error)
}

// ConfirmNotedDraftsOutput has the transactions in the order of the ids, each once.
type ConfirmNotedDraftsOutput struct {
	Transactions []NamedTransaction
	// AlreadyConfirmed is how many of them were confirmed before the call.
	AlreadyConfirmed int
}

// DiscardNotedDraft deletes a draft; its words stay in the inbox. It returns false when
// there is no such transaction, which is what a repeated call finds.
type DiscardNotedDraft interface {
	DiscardNotedDraft(ctx context.Context, id uuid.UUID) (discarded bool, err error)
}

// GetBookkeepingContext returns what there is to name in an expense, and today.
type GetBookkeepingContext interface {
	GetBookkeepingContext(ctx context.Context) (BookkeepingContext, error)
}

// BookkeepingContext has the names in use only.
type BookkeepingContext struct {
	// Today is a date at midnight UTC.
	Today    time.Time
	Accounts []BookkeepingAccount
	// ExpenseCategories are paths, "parent/child" or "parent".
	ExpenseCategories []string
	Currencies        []string
	Areas             []string
	Projects          []BookkeepingProject
	Parties           []string
	Tags              []string
}

// BookkeepingAccount is an account and the currencies it has been used with.
type BookkeepingAccount struct {
	Name       string
	Kind       string
	Currencies []string
}

// BookkeepingProject is a project; ActiveToday says that an expense of today goes to it
// by itself.
type BookkeepingProject struct {
	Name        string
	ActiveToday bool
}
