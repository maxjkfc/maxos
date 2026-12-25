package usecase

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// CashFlowMonths is how many months the cash flow looks at: the one of today and those after
// it.
const CashFlowMonths = 6

// MaxCashFlowMonths is the most months the cash flow looks at.
const MaxCashFlowMonths = 24

// GetCashFlowInput says how many months to look at, the one of today among them: nothing is
// CashFlowMonths, and less than one or more than MaxCashFlowMonths is
// model.ErrCashFlowMonths.
type GetCashFlowInput struct {
	Months int
}

// GetCashFlow returns what is known to be paid in the months to come, and whether the money
// in the accounts pays for it. Everything is in the base currency, at the rates of today, and
// only confirmed transactions count.
//
// What is paid is what the cards owe, what instalment plans are still to charge, and the
// recurring charges that fall due after today. A card is paid on the day that the statement
// is due which a charge is on; a card without a closing day or a payment due day has no such
// day: what it owes is one payment without a day, and what it is charged after today is a
// payment of the day it is charged, before which it cannot be paid. Anything else is paid on
// its own day, by the account it charges. What a card holds of a currency pays what it is
// charged in that currency first.
// What a loan is charged is not a payment: nothing leaves an account for it then, and what a
// loan is paid back is not known.
//
// It is not a guess of what will be spent, and not all that is known either. Not in it are:
// what is not charged yet and is no plan and no recurring charge; any income; a transaction
// that is confirmed for a day after today; and a recurring charge that fell due and is not
// recorded, which GetRecurringCharges has. One that was recorded a few days before its day is
// in it twice until that day: in what the account holds or the card owes, and as the charge
// to come.
//
// Average says what a month brought and cost lately, and CashMonth.AtHand what would be at
// hand if the months to come were like those.
type GetCashFlow interface {
	GetCashFlow(ctx context.Context, in GetCashFlowInput) (CashFlow, error)
}

// CashFlow is the payments to come and the months that they fall in.
type CashFlow struct {
	Day time.Time
	// Cash is what the accounts that are neither a card nor a loan hold of currencies: what
	// the payments are made of. An account that is overdrawn takes from it.
	Cash decimal.Decimal
	// Due is all Payments together, and Left is Cash less Due.
	Due, Left decimal.Decimal
	// Payments are by their day, those without one first.
	Payments []CashPayment
	// Months are the month of today and those after it, as many as were asked for.
	Months []CashMonth
	// Average is nil when no month tells what one costs, and when a currency that is held has
	// no rate.
	Average *CashAverage
	// Without are the codes of the currencies that have no rate today. What is held, owed or
	// charged in them is in nothing here.
	Without []string
}

// CashPayment is money that leaves the accounts on a day: a card that is paid, or a charge of
// an account that is no card.
type CashPayment struct {
	AccountID uuid.UUID
	Account   string
	// Card tells that the account is a card, which is paid; otherwise it is the account that
	// pays.
	Card bool
	// Charge is the name of the recurring charge, of a payment of one that no card is charged.
	Charge string
	// DueOn is nil for what a card owes that has no day to be paid by. What such a card is
	// charged after today has the day that it is charged.
	DueOn *time.Time
	// Late tells that DueOn is before today, and by the ledger it is not paid in full.
	Late bool
	// Billed is what statements that have closed are still owed, or all that a card without a
	// day owes. Open is what the statement that is open has charged so far, which grows until
	// it closes. Instalments is the periods of plans that fall due after today, with their
	// interest, and Charges the recurring charges that do. Credit is what the card holds, in
	// the currencies that it is charged in, and pays of it. Amount is the four together less
	// Credit: what leaves the accounts.
	Billed, Open, Instalments, Charges, Credit, Amount decimal.Decimal
	// Unknown are the names of the recurring charges that are in it and not in Amount,
	// because what they come to differs every time.
	Unknown []string
	// Left is Cash less this payment and all before it.
	Left decimal.Decimal
}

// CashMonth is what is paid in a month. The payments that are late or have no day are in the
// month of today.
type CashMonth struct {
	Month time.Time
	// Cards is what the cards are paid, Other the payments of the other accounts, and Due
	// both.
	Cards, Other, Due decimal.Decimal
	// Left is Cash less what is paid by the end of the month.
	Left decimal.Decimal
	// AtHand is what CashAverage.AtHand would be at the end of the month, if each month after
	// the one of today saved CashAverage.Saved. It is nil for the month of today, which is not
	// over, and without an average.
	AtHand *decimal.Decimal
}

// CashAverage is what a month brought and cost on average in the latest Months months that
// are over and have something earned or spent, as NetWorthReserve counts them. Earned is
// income and rewards, and Saved is Earned less Expense. AtHand is NetWorthReserve.AtHand: the
// money of today with what the cards owe and what is still to be charged of instalments taken
// off already, so that paying a card does not change it. Money that leaves without being an
// expense is not taken off what CashMonth.AtHand says: what is put into stocks, funds and
// crypto, what a loan is paid back, and what is paid for others.
type CashAverage struct {
	Months                         int
	Earned, Expense, Saved, AtHand decimal.Decimal
}
