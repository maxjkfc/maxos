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

// GetCashFlow returns what is known to be paid in the months to come, and whether the money
// in the accounts pays for it. Everything is in the base currency, at the rates of today, and
// only confirmed transactions count.
//
// What is paid is what the cards owe, what instalment plans are still to charge, and the
// recurring charges that fall due after today. A card is paid on the day that the statement
// is due which a charge is on; a card without a closing day or a payment due day has no such
// day, and what it owes is one payment without a day. Anything else is paid on its own day,
// by the account it charges. What a loan is charged is not a payment: nothing leaves an
// account for it then. A recurring charge that fell due and is not recorded is not in it:
// GetRecurringCharges has those.
//
// It is not a guess of what will be spent: what is not charged yet and is no plan and no
// recurring charge is not in it, and no income is counted. Average says what a month brought
// and cost lately, and CashMonth.AtHand what would be at hand if the months to come were
// like those.
type GetCashFlow interface {
	GetCashFlow(ctx context.Context) (CashFlow, error)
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
	// Months are the month of today and those after it, CashFlowMonths in all.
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
	// DueOn is nil for a card that has no day to be paid by.
	DueOn *time.Time
	// Late tells that DueOn is before today, and the ledger has no payment of it.
	Late bool
	// Billed is what statements that have closed are still owed, or all that a card without a
	// day owes. Open is what the statement that is open has charged so far, which grows until
	// it closes. Instalments is the periods of plans that fall due after today, with their
	// interest, and Charges the recurring charges that do. Amount is the four together.
	Billed, Open, Instalments, Charges, Amount decimal.Decimal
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
// off already, so that paying a card does not change it.
type CashAverage struct {
	Months                         int
	Earned, Expense, Saved, AtHand decimal.Decimal
}
