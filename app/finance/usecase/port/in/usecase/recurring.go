package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

var (
	// ErrChargeNotDue is returned for a day that a recurring charge does not fall due on, or
	// has not yet.
	ErrChargeNotDue = errors.New("the charge does not fall due on that day, or not yet")
	// ErrChargeSettled is returned for recording a charge of a day that it was said not to
	// have been charged on.
	ErrChargeSettled = errors.New("the owner said that it was not charged that day")
	// ErrChargeAmountNeeded is returned for recording a charge whose amount differs every time
	// without one.
	ErrChargeAmountNeeded = errors.New("the amount of this charge differs every time, and none was given")
	// ErrChargeMaybeRecorded is returned for recording a charge that an expense may be already.
	ErrChargeMaybeRecorded = errors.New("it may be recorded already")
	// ErrNotTheExpense is returned for settling a charge with a transaction that cannot be it.
	ErrNotTheExpense = errors.New("the transaction is not an expense that counts, or is another recurring charge already")
	// ErrFirstDueTooOld is returned for a recurring charge that would be due for more than a
	// year of the past.
	ErrFirstDueTooOld = errors.New("the first day to record it for is more than a year ago")
	// ErrDueDaysDropped is returned for a change of a recurring charge that would leave out days
	// that are due.
	ErrDueDaysDropped = errors.New("the change would leave out days that are due and not recorded")
	// ErrChargeOutdated is returned for recording a charge whose account, currency, category or
	// area is no longer in use.
	ErrChargeOutdated = errors.New("the charge names something that is no longer in use")
	// ErrUnknownCharge is returned for a name that no recurring charge has.
	ErrUnknownCharge = errors.New("no recurring charge has that name")
)

// RecurringCharge is an expense that comes back every so many months; see
// model.RecurringCharge.
type RecurringCharge struct {
	ID           uuid.UUID
	Name         string
	AccountID    uuid.UUID
	InstrumentID uuid.UUID
	CategoryID   uuid.UUID
	AreaID       *uuid.UUID
	// Amount is nil when it differs every time.
	Amount      *decimal.Decimal
	EveryMonths int
	// FirstDue is the first day it falls due, which says on which day of the month it does.
	FirstDue time.Time
	// NextDue is the first day after today that it falls due; nil when it has ended.
	NextDue *time.Time
	EndsOn  *time.Time
}

// SaveRecurringCharge adds a recurring charge, or replaces the one of the same name, letter
// case and spaces aside. It changes no transaction, and what was settled stays so. A change that
// would leave out a day that is due is refused (ErrDueDaysDropped): that is recorded or settled
// first. With the FirstDue that it has, all its days stay.
type SaveRecurringCharge interface {
	SaveRecurringCharge(ctx context.Context, in SaveRecurringChargeInput) (RecurringCharge, error)
}

// SaveRecurringChargeInput is a charge. FirstDue is the first day that it is to be recorded for,
// at most a year ago unless it has that one already, and LastDue the last day it can fall due;
// nil when it goes on.
type SaveRecurringChargeInput struct {
	Name         string
	AccountID    uuid.UUID
	InstrumentID uuid.UUID
	CategoryID   uuid.UUID
	AreaID       *uuid.UUID
	Amount       *decimal.Decimal
	EveryMonths  int
	FirstDue     time.Time
	LastDue      *time.Time
}

// GetRecurringCharges returns the recurring charges and what is due of them.
//
// A day that a charge fell due on, today included, is due until it is recorded: until it
// was settled with SettleRecurringCharge, or an expense is there that can be nothing else.
// That is one in its currency at most MatchDays from the day, either with the name of the
// charge and an amount at most a tenth apart, or any when it differs every time, or of the
// same account, category and amount and with the name of no other charge. Drafts count, and
// void transactions do not. One expense is one charge. A day of more than a year ago is not due.
type GetRecurringCharges interface {
	GetRecurringCharges(ctx context.Context) (GetRecurringChargesOutput, error)
}

// GetRecurringChargesOutput has the charges by name, those that ended last.
type GetRecurringChargesOutput struct {
	Today   time.Time
	Charges []RecurringCharge
	// Due are the days that are due, oldest first, and Recorded those that are not.
	Due      []DueCharge
	Recorded []RecordedCharge
	// PerMonth is what the charges that go on come to in a month, in each instrument. Those
	// whose amount differs every time are not in it.
	PerMonth []InstrumentAmount
}

// InstrumentAmount is an amount of an instrument.
type InstrumentAmount struct {
	InstrumentID uuid.UUID
	Amount       decimal.Decimal
}

// DueCharge is a charge on a day that it fell due and is not recorded for.
type DueCharge struct {
	ChargeID uuid.UUID
	DueOn    time.Time
	// Maybe are expenses that may be it: within MaybeDays, with its name, or of its account
	// and category with an amount at most a tenth apart.
	Maybe []Transaction
}

// MaybeDays is how far from its day a charge may have been recorded.
const MaybeDays = 15

// RecordedCharge is a charge on a day that is settled. TransactionID is nil when it was not
// charged.
type RecordedCharge struct {
	ChargeID      uuid.UUID
	DueOn         time.Time
	TransactionID *uuid.UUID
}

// StopRecurringCharge ends a charge: it falls due no more after today. Today, when it does,
// and days before that stay due. Stopping one that has ended changes nothing.
type StopRecurringCharge interface {
	StopRecurringCharge(ctx context.Context, id uuid.UUID) (RecurringCharge, error)
}

// SettleRecurringCharge says what became of a charge on a day that it fell due: the expense
// it is, or nil when it was not charged. It can be said again: then the transaction that it was
// before, when that still counts and is another, is returned, and stays as it is.
type SettleRecurringCharge interface {
	SettleRecurringCharge(ctx context.Context, in SettleRecurringChargeInput) (*Transaction, error)
}

// SettleRecurringChargeInput names the charge, its day and the expense.
type SettleRecurringChargeInput struct {
	ChargeID      uuid.UUID
	DueOn         time.Time
	TransactionID *uuid.UUID
}

// The use cases below are those above with names in place of ids, for a model that works the
// ledger for the owner; see bookkeeping.go.

// SetNamedCharge is SaveRecurringCharge by names.
type SetNamedCharge interface {
	SetNamedCharge(ctx context.Context, in SetNamedChargeInput) (NamedCharge, error)
}

// SetNamedChargeInput is SaveRecurringChargeInput with names. Area may be empty.
type SetNamedChargeInput struct {
	Name, Account, Currency, Category, Area string

	Amount      *decimal.Decimal
	EveryMonths int
	FirstDue    time.Time
	LastDue     *time.Time
}

// NamedCharge is a RecurringCharge with names.
type NamedCharge struct {
	Name, Account, Currency, Category, Area string

	Amount      *decimal.Decimal
	EveryMonths int
	FirstDue    time.Time
	NextDue     *time.Time
	EndsOn      *time.Time
}

// StopNamedCharge is StopRecurringCharge by the name.
type StopNamedCharge interface {
	StopNamedCharge(ctx context.Context, name string) (NamedCharge, error)
}

// GetNamedCharges is GetRecurringCharges with names.
type GetNamedCharges interface {
	GetNamedCharges(ctx context.Context) (NamedCharges, error)
}

// NamedCharges are the charges, and the days that they are due for, oldest first.
type NamedCharges struct {
	Charges  []NamedCharge
	Due      []NamedDue
	PerMonth []NamedAmount
}

// NamedAmount is an amount of a currency.
type NamedAmount struct {
	Currency string
	Amount   decimal.Decimal
}

// NamedDue is a DueCharge with names.
type NamedDue struct {
	Name     string
	DueOn    time.Time
	Currency string
	Amount   *decimal.Decimal
	Maybe    []NamedTransaction
}

// RecordCharge records a charge that is due, as a draft of the name, account, category and
// area of the charge and of no project, linked to words in the inbox that say so. A day that
// is recorded already is answered with its transaction. When an expense may be the charge
// already it is refused (ErrChargeMaybeRecorded), unless the owner has said that none is.
type RecordCharge interface {
	RecordCharge(ctx context.Context, in RecordChargeInput) (NoteOutput, error)
}

// RecordChargeInput names a charge and a day that it fell due.
type RecordChargeInput struct {
	Source, Actor string
	Name          string
	DueOn         time.Time
	// BaseAmount is the amount in the base currency, and may be left out; see NoteLine.
	BaseAmount *decimal.Decimal
	// Amount is what was charged, and may be left out when the charge has one. ChargedOn is
	// the day it was, and the zero time is DueOn.
	Amount    *decimal.Decimal
	ChargedOn time.Time
	// NotRecorded is that the owner has seen what may be the charge, and none is.
	NotRecorded bool
	// Seen is the same of these alone: one that may be the charge and is not among them
	// came since, and the owner has not seen it.
	Seen []uuid.UUID
	// Foreign is that it was a purchase abroad, for which the account may have a fee; see
	// NoteExpenseInput.
	Foreign bool
}

// SettleNamedCharge is SettleRecurringCharge by the name.
type SettleNamedCharge interface {
	SettleNamedCharge(ctx context.Context, name string, dueOn time.Time, transactionID *uuid.UUID) (*NamedTransaction, error)
}
