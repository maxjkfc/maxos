package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// MaxNetWorthMonths is the most months GetNetWorth goes back.
const MaxNetWorthMonths = 120

// GetNetWorth returns what everything I have and owe is worth today in the base currency,
// and at the end of each of the last months, with why it changed. Only confirmed
// transactions count, up to today.
//
// An instrument is worth its price of the day, or of the last day before it that has one,
// but no more than two weeks before. One that has none is left out of the totals and named.
//
// What today's is made of is given, when it is asked for, three ways, each of which adds up
// to it: by what sort of thing is held, by the kind of account that holds it, and by the
// institution that keeps the account. What is still to be charged of instalments counts with
// its account, and what parties owe is a share of its own, for no account holds it.
type GetNetWorth interface {
	GetNetWorth(ctx context.Context, in GetNetWorthInput) (GetNetWorthOutput, error)
}

// GetNetWorthInput says how many months to go back, the one today is in included: 1 to
// MaxNetWorthMonths, and 12 when it is zero. Composition asks for what today's is made of,
// and for how long the money at hand would last, which take two more reads.
//
// Goal asks for how far the net worth is from the goal of the owner, which takes one more,
// and Mix for the mix that the owner wants beside what it is made of, which takes one more.
type GetNetWorthInput struct {
	Months      int
	Composition bool
	Goal        bool
	Mix         bool
}

// NetWorthLine is what I have of an instrument.
type NetWorthLine struct {
	InstrumentID uuid.UUID
	Code         string
	// Held is what the accounts hold, Unbilled what is still to be charged of instalments,
	// which is zero or less, and Dealings what parties owe me less what I owe them.
	Held, Unbilled, Dealings decimal.Decimal
	Quantity                 decimal.Decimal
	// Price is what one unit is worth, on PriceOn, and Value what the quantity is. They are
	// nil when there is no price. The base currency has a price of one, of today.
	Price   *decimal.Decimal
	PriceOn *time.Time
	Value   *decimal.Decimal
	// Percent is how much of the net worth Value is, to one place. It is nil when there is no
	// price, when the net worth is not above nothing, and when the composition is not asked for.
	Percent *decimal.Decimal
}

// NetWorthClass is a sort of thing that is held.
type NetWorthClass string

// The sorts of thing that are held: the base currency, the other currencies (USDT among
// them), and what is not a currency by its kind.
const (
	NetWorthClassBase    NetWorthClass = "base"
	NetWorthClassForeign NetWorthClass = "foreign"
	NetWorthClassCrypto  NetWorthClass = "crypto"
	NetWorthClassStock   NetWorthClass = "stock"
	NetWorthClassFund    NetWorthClass = "fund"
)

// NetWorthShare is a part of the net worth of today: what it is worth, which is negative
// for what is owed, and how much of the net worth that is, to one place. Percent is nil when
// the net worth is not above nothing.
type NetWorthShare struct {
	Value   decimal.Decimal
	Percent *decimal.Decimal
}

// NetWorthClassShare is what is held of one sort of thing.
type NetWorthClassShare struct {
	Class NetWorthClass
	NetWorthShare
}

// NetWorthHolderShare is what one kind of account, or the accounts of one institution, hold.
// Dealings is true for the share that no account holds: what parties owe me less what I owe
// them. Otherwise AccountKind is set in the shares by kind of account, and InstitutionID in
// those by institution, where nil is the accounts that have none.
type NetWorthHolderShare struct {
	Dealings      bool
	AccountKind   string
	InstitutionID *uuid.UUID
	NetWorthShare
}

// NetWorthChange is why the net worth changed. All but Expense, which is positive and takes
// away, add; together they are Total.
type NetWorthChange struct {
	Total      decimal.Decimal
	Income     decimal.Decimal
	Rewards    decimal.Decimal
	Expense    decimal.Decimal
	Investment decimal.Decimal
	FX         decimal.Decimal
	// Opening is what was there when it was first recorded, and Correction the quantities of
	// investments that a reconciliation put right.
	Opening    decimal.Decimal
	Correction decimal.Decimal
	// Other is the two of them together.
	Other decimal.Decimal
}

// NetWorthMonth is the net worth at the end of a month, or today for the one that is not
// over.
type NetWorthMonth struct {
	Month time.Time
	Day   time.Time
	Total decimal.Decimal
	// Missing are the codes of the instruments that had no price, which are not in Total.
	Missing []string
	// Income, Rewards and Expense, which is positive, are what was earned and spent in the month,
	// and Saved what is left: they need no price.
	Income, Rewards, Expense, Saved decimal.Decimal
	// SavingRate is how much of what was earned Saved is, in hundredths to one place, and below
	// nothing when more was spent. It is nil when nothing was earned.
	SavingRate *decimal.Decimal
	// Change is since the end of the month before. It is nil when it cannot be worked out,
	// because a price is missing.
	Change *NetWorthChange
}

// MaxReserveMonths is how many months, the latest that are over and have something earned or
// spent, tell what a month costs.
const MaxReserveMonths = 6

// NetWorthSavings is what was earned and spent in some months together. Months is how many
// they are, from From to To, which are the first days of the first and the last of them; a
// month between them in which nothing was earned or spent is not one of them. Earned is Income
// and Rewards together, and Rate is as NetWorthMonth.SavingRate.
//
// A refund is an income, and what it gives back stays an expense: both are higher by it. What
// a reconciliation finds missing is an expense of its day, whenever it was spent.
type NetWorthSavings struct {
	Months                                  int
	From, To                                time.Time
	Income, Rewards, Earned, Expense, Saved decimal.Decimal
	Rate                                    *decimal.Decimal
}

// NetWorthReserve is how many months the money at hand would pay for.
//
// AtHand is what the accounts hold of currencies, the base currency and the others, at the
// rates of today, less what is owed in them and what is still to be charged of instalments.
// What parties owe is not in it, nor is anything that is not a currency: neither is at hand.
// Nor is what a loan owes, which is not due now.
// MonthlyExpense is what a month cost on average in the latest OverMonths months that are
// over and have something earned or spent, at most MaxReserveMonths of them. Months is the
// one over the other, to one place, and nothing when nothing is at hand.
type NetWorthReserve struct {
	AtHand, MonthlyExpense decimal.Decimal
	OverMonths             int
	Months                 decimal.Decimal
}

// GetNetWorthOutput holds the net worth.
type GetNetWorthOutput struct {
	Day   time.Time
	Total decimal.Decimal
	// Lines are the instruments that there is something of, by the size of their value, the
	// largest first, and those without a price last.
	Lines []NetWorthLine
	// Classes, AccountKinds and Institutions are what Total is made of, each the largest
	// first, without the shares that are worth nothing and without what has no price. They
	// are nil when the composition is not asked for. AccountKinds and Institutions are nil as
	// well when the balances of the accounts are not those that Total was worked out of,
	// because a transaction was confirmed or made void in between: then they would not add up.
	Classes      []NetWorthClassShare
	AccountKinds []NetWorthHolderShare
	Institutions []NetWorthHolderShare
	// Unsettled tells that AccountKinds and Institutions are left out for that reason: asking
	// again gives them.
	Unsettled bool
	// Months are oldest first, from the first month that has a transaction.
	Months []NetWorthMonth
	// Savings is what was saved in the months of Months that are over and in which something
	// was earned or spent, the one that the ledger begins in aside when it begins after its
	// 1st. It is nil when there is none.
	Savings *NetWorthSavings
	// Reserve is how long the money that is at hand would last. It is nil when the composition
	// is not asked for or is Unsettled, when there is no such month to tell what a month costs,
	// when they cost nothing, and when a currency that is held has no rate: ReserveWithout are
	// the codes of those.
	Reserve        *NetWorthReserve
	ReserveWithout []string
	// Goal is nil when it is not asked for, and when the owner has set none.
	Goal *NetWorthGoal
	// Mix is nil when it is not asked for, and when the owner has set none.
	Mix *NetWorthMix
}

// NetWorthMix is what the owner wants the net worth to be made of, beside what it is made of
// today. The sorts of thing are those of NetWorthClass, so what the cards owe and what
// parties owe count with their currency, and what has no price counts nowhere.
//
// Shares are the sorts that something is wanted of or that there is something of, in the
// order base, foreign, crypto, stock, fund. Compared is false when the net worth is not above
// nothing: then only what is wanted and what there is are said. Band is how many hundredths
// of the net worth a sort is away from what is wanted before NetWorthMixShare.Off tells it.
type NetWorthMix struct {
	Shares   []NetWorthMixShare
	Compared bool
	Band     decimal.Decimal
}

// NetWorthMixShare is a sort of thing. Target is how many hundredths of the net worth are
// wanted of it, and Value what there is. Percent is how many hundredths Value is, to one
// place; TargetValue what Target comes to, those of all sorts adding up to the net worth; and
// Move what is to be added to Value to make it that, below nothing for what is to be taken
// away, so that the moves of all sorts come to nothing. The three are nil when the mix is not
// Compared.
type NetWorthMixShare struct {
	Class                      NetWorthClass
	Target, Value              decimal.Decimal
	Percent, TargetValue, Move *decimal.Decimal
	Off                        bool
}

// SetTargetMix sets how many hundredths of the net worth the owner wants each sort of thing
// to be, in place of the mix there is, or takes it away, and returns it beside what the net
// worth is made of today. A sort that is not one of NetWorthClass is model.ErrMixClassUnknown,
// a share below nothing or with more than one decimal place model.ErrMixShareOutOfRange, and
// shares that do not add up to a hundred model.ErrMixNotWhole. Taking away when none is set
// changes nothing and is no error.
type SetTargetMix interface {
	SetTargetMix(ctx context.Context, in SetTargetMixInput) (SetTargetMixOutput, error)
}

// SetTargetMixInput is the mix. Nil Shares take away the one that is set. Band is how many
// hundredths of the net worth a sort of thing may be away from what is wanted of it before
// that is pointed out: nil is model.RebalanceBand, and one that is not above nothing, is
// above a hundred or has more than one decimal place is model.ErrMixBandOutOfRange.
type SetTargetMixInput struct {
	Shares map[NetWorthClass]decimal.Decimal
	Band   *decimal.Decimal
}

// SetTargetMixOutput is the net worth of today, the codes of what has no price and is not in
// it, and the mix as it is now: nil when it was taken away.
type SetTargetMixOutput struct {
	Total   decimal.Decimal
	Without []string
	Mix     *NetWorthMix
}

// NetWorthGoal is the goal of the owner, and how far the net worth of today is from it.
//
// Left is what is missing, and nothing once it is reached; Percent is how many hundredths of
// the goal the net worth is, to one place. MonthlySaved is what was saved in a month on
// average in the months of NetWorthSavings, nil when there are none. MonthsToGo is how many
// more months of saving so much it takes, and ExpectedIn the first day of the month that it
// would be reached in: nil once it is reached, and when nothing is saved. Neither counts
// what investments may gain or lose, nor a change of the rates.
//
// With a ReachBy that has not passed, and until it is reached, MonthsLeft is how many months
// there are after the one of today until its month, that one counted, which is none when it
// is the one of today; NeededMonthly is what has to be saved in each of them, or in this one
// when there is none after it. Late tells that the day has passed and it is not reached.
// MonthsToGo is at most model.MaxMonthsToGo: nil beyond that.
type NetWorthGoal struct {
	Amount        decimal.Decimal
	ReachBy       *time.Time
	Left, Percent decimal.Decimal
	Reached       bool
	MonthlySaved  *decimal.Decimal
	MonthsToGo    *int
	ExpectedIn    *time.Time
	MonthsLeft    *int
	NeededMonthly *decimal.Decimal
	Late          bool
}

// ErrGoalDayPast is returned for a goal that is to be reached by today or a day before.
var ErrGoalDayPast = errors.New("the day to reach the goal by must be after today")

// SetGoal sets what the owner wants the net worth to reach, in the base currency, in place of
// the goal there is, or takes it away, and returns how far the net worth is from it. A goal
// of nothing or less is model.ErrGoalNotPositive, and one with more decimal places than the
// base currency has model.ErrTooManyDecimals. Taking away when none is set changes nothing
// and is no error.
type SetGoal interface {
	SetGoal(ctx context.Context, in SetGoalInput) (SetGoalOutput, error)
}

// SetGoalInput is the goal. A nil Amount takes away the one that is set, and ReachBy is not
// read then.
type SetGoalInput struct {
	Amount  *decimal.Decimal
	ReachBy *time.Time
}

// SetGoalOutput is the net worth of today, the codes of what has no price and is not in it,
// and the goal as it is now: nil when it was taken away.
type SetGoalOutput struct {
	Total   decimal.Decimal
	Without []string
	Goal    *NetWorthGoal
}
