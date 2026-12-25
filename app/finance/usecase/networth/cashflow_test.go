package networth_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/networth"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

func (l *ledger) StatementFigures(_ context.Context, account uuid.UUID, periods []model.StatementPeriod, _ time.Time) ([][]model.StatementFigures, error) {
	l.statements = append(l.statements, periods...)
	return [][]model.StatementFigures{l.figures[account]}, nil
}

func (l *ledger) InstalmentPlans(context.Context, *uuid.UUID, time.Time) ([]model.InstalmentPlanSummary, error) {
	return l.summaries, nil
}

func (l *ledger) GetPlan(_ context.Context, id uuid.UUID) (model.InstalmentPlan, error) {
	plan, ok := l.plans[id]
	if !ok {
		return model.InstalmentPlan{}, model.ErrNotFound
	}
	return plan, nil
}

type chargeList struct {
	repo.RecurringRepo
	charges []model.RecurringCharge
}

func (c chargeList) List(context.Context) ([]model.RecurringCharge, error) { return c.charges, nil }

var cardB, loan = id(16), id(17)

// billedOn gives the card of the book a closing day and a day to be paid by.
func (b *book) billedOn(closing, due int) {
	for i, a := range b.accounts.accounts {
		if a.ID == card {
			b.accounts.accounts[i].ClosingDay, b.accounts.accounts[i].PaymentDueDay = &closing, &due
		}
	}
}

// comes adds a charge that comes back, and has no amount when it differs every time.
func (b *book) comes(name string, account, instrument uuid.UUID, amount string, every int, first time.Time, last *time.Time) {
	c := model.RecurringCharge{Name: name, AccountID: account, InstrumentID: instrument, EveryMonths: every, StartsOn: first, EndsOn: last}
	if amount != "" {
		c.Amount = new(decimal.RequireFromString(amount))
	}
	b.charges.charges = append(b.charges.charges, c)
}

// period is the transaction of a period of a plan of the card, with the interest that it has.
func period(day time.Time, principal, interest string) model.Transaction {
	p, i := decimal.RequireFromString(principal), decimal.RequireFromString(interest)
	return model.Transaction{OccurredOn: day, Status: model.StatusConfirmed, Postings: []model.Posting{
		{Book: model.BookInstalment, AccountID: &card, InstrumentID: model.BaseCurrencyID, Quantity: p},
		{Book: model.BookAccount, AccountID: &card, InstrumentID: model.BaseCurrencyID, Quantity: p.Add(i).Neg()},
	}}
}

func (b *book) cashFlow(t *testing.T, prices priceList) usecase.CashFlow {
	t.Helper()
	return b.cashFlowOf(t, prices, 0)
}

func (b *book) cashFlowOf(t *testing.T, prices priceList, months int) usecase.CashFlow {
	t.Helper()
	out, err := networth.New(&b.ledger, b.accounts, b.instruments, nil, b.goal, b.mix, b.charges, prices, clockAt(today)).
		GetCashFlow(context.Background(), usecase.GetCashFlowInput{Months: months})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func paid(payments []usecase.CashPayment) string {
	var lines []string
	for _, p := range payments {
		day := "no day"
		if p.DueOn != nil {
			day = p.DueOn.Format("01-02")
		}
		if p.Late {
			day += " late"
		}
		who := fmt.Sprint(p.AccountID[15])
		if p.Card {
			who += " card"
		}
		if p.Charge != "" {
			who += " " + p.Charge
		}
		credit := ""
		if !p.Credit.IsZero() {
			credit = "-" + p.Credit.String()
		}
		lines = append(lines, fmt.Sprintf("%s %s: %s+%s+%s+%s%s=%s%v left %s", day, who, p.Billed, p.Open, p.Instalments, p.Charges, credit, p.Amount, p.Unknown, p.Left))
	}
	return strings.Join(lines, "\n")
}

func months(out usecase.CashFlow) string {
	var lines []string
	for _, m := range out.Months {
		at := "-"
		if m.AtHand != nil {
			at = m.AtHand.String()
		}
		lines = append(lines, fmt.Sprintf("%s: %s+%s=%s left %s at hand %s", m.Month.Format("2006-01"), m.Cards, m.Other, m.Due, m.Left, at))
	}
	return strings.Join(lines, "\n")
}

func TestWhatIsToBePaidIsOfTheDaysThatItLeavesTheAccounts(t *testing.T) {
	// The ledger of livedBook: 100,000 and 1,000 dollars at 30 in the banks; the card owes 20,000
	// and has 5,000 still to be charged; four months earned 37,750 and cost 31,250 on average.
	b := livedBook()
	b.accounts.accounts = append(b.accounts.accounts, model.Account{ID: cardB, Kind: model.AccountKindCard}, model.Account{ID: loan, Kind: model.AccountKindLoan})
	b.has(cardB, model.BaseCurrencyID, "-2000", "0") // a card without days: all of it is to be paid, on no day
	b.has(cardB, dollar, "-10", "0")
	b.has(loan, model.BaseCurrencyID, "-500000", "0") // which nothing is paid for here
	// The card closes on the 5th and is paid by the 20th. It owed 18,000 when the statement that
	// is open began, of which 2,000 were paid since, and 4,000 were charged on it.
	b.billedOn(5, 20)
	b.ledger.figures = map[uuid.UUID][]model.StatementFigures{card: {
		model.NewStatementFigures(model.BaseCurrencyID, decimal.NewFromInt(-18000), decimal.NewFromInt(4000), decimal.NewFromInt(2000)),
	}}
	b.ledger.summaries = []model.InstalmentPlanSummary{
		{PlanID: id(31), AccountID: card, InstrumentID: model.BaseCurrencyID, Principal: decimal.NewFromInt(7500), Charged: decimal.NewFromInt(2500)},
		{PlanID: id(32), AccountID: card, InstrumentID: model.BaseCurrencyID, Principal: decimal.NewFromInt(900), Charged: decimal.NewFromInt(900)}, // finished, and not read
	}
	b.ledger.plans = map[uuid.UUID]model.InstalmentPlan{id(31): {Periods: []model.Transaction{
		period(on(time.October, 10), "2500", "50"), // charged already
		period(on(time.December, 1), "2500", "50"), // on the statement that is open
		period(time.Date(2027, time.January, 10, 0, 0, 0, 0, time.UTC), "2500", "0"),
	}}}
	october := on(time.October, 31)
	b.comes("Netflix", card, model.BaseCurrencyID, "390", 1, on(time.January, 15), nil) // tomorrow is on the statement that is open
	b.comes("rent", bankA, model.BaseCurrencyID, "15000", 1, on(time.June, 1), nil)
	b.comes("power", bankA, model.BaseCurrencyID, "", 2, on(time.October, 20), nil)   // which differs every time
	b.comes("VPN", bankB, euro, "10", 1, on(time.November, 20), nil)                  // in a currency without a rate
	b.comes("loan", loan, model.BaseCurrencyID, "10000", 1, on(time.January, 1), nil) // which makes the loan larger and pays nothing
	b.comes("old", bankA, model.BaseCurrencyID, "99", 1, on(time.January, 1), &october)

	out := b.cashFlow(t, marketPrices)
	if got, want := paid(out.Payments), strings.Join([]string{
		"no day 16 card: 2300+0+0+0=2300[] left 127700",
		"11-20 14 card: 16000+0+0+0=16000[] left 111700",
		"12-01 11 rent: 0+0+0+15000=15000[] left 96700",
		"12-20 11 power: 0+0+0+0=0[power] left 96700",
		"12-20 14 card: 0+4000+2550+390=6940[] left 89760",
		"01-01 11 rent: 0+0+0+15000=15000[] left 74760",
		"01-20 14 card: 0+0+0+390=390[] left 74370",
		"02-01 11 rent: 0+0+0+15000=15000[] left 59370",
		"02-20 11 power: 0+0+0+0=0[power] left 59370",
		"02-20 14 card: 0+0+2500+390=2890[] left 56480",
		"03-01 11 rent: 0+0+0+15000=15000[] left 41480",
		"03-20 14 card: 0+0+0+390=390[] left 41090",
		"04-01 11 rent: 0+0+0+15000=15000[] left 26090",
		"04-20 11 power: 0+0+0+0=0[power] left 26090",
		"04-20 14 card: 0+0+0+390=390[] left 25700",
	}, "\n"); got != want {
		t.Errorf("the payments are\n%s\nwant\n%s", got, want)
	}
	if got, want := fmt.Sprint(out.Cash, out.Due, out.Left, out.Without), "130000 104300 25700 [EUR]"; got != want {
		t.Errorf("in all %s, want %s", got, want)
	}
	// What has no day is to be paid now; what would be at hand goes on from the 102,700 of today.
	if got, want := months(out), strings.Join([]string{
		"2026-11: 18300+0=18300 left 111700 at hand -",
		"2026-12: 6940+15000=21940 left 89760 at hand 109200",
		"2027-01: 390+15000=15390 left 74370 at hand 115700",
		"2027-02: 2890+15000=17890 left 56480 at hand 122200",
		"2027-03: 390+15000=15390 left 41090 at hand 128700",
		"2027-04: 390+15000=15390 left 25700 at hand 135200",
	}, "\n"); got != want {
		t.Errorf("the months are\n%s\nwant\n%s", got, want)
	}
	if a := out.Average; a == nil || fmt.Sprint(a.Months, a.Earned, a.Expense, a.Saved, a.AtHand) != "4 37750 31250 6500 102700" {
		t.Errorf("the average is %+v", a)
	}
	// Only the statement that is open is asked for, of the card that has days.
	if got, want := fmt.Sprintln(len(b.ledger.statements), b.ledger.statements[0].From.Format("01-02"), b.ledger.statements[0].ClosingOn.Format("01-02")), "1 11-06 12-05\n"; got != want {
		t.Errorf("asked for %s, want %s", got, want)
	}
}

func TestAStatementThatIsPastItsDayIsToBePaidNow(t *testing.T) {
	// Closed on the 5th and to be paid by the 10th, which was four days ago; nothing since.
	b := newBook()
	b.billedOn(5, 10)
	b.has(bankA, model.BaseCurrencyID, "500", "0")
	b.has(card, model.BaseCurrencyID, "-700", "0")
	b.ledger.figures = map[uuid.UUID][]model.StatementFigures{card: {
		model.NewStatementFigures(model.BaseCurrencyID, decimal.NewFromInt(-700), decimal.Zero, decimal.Zero),
	}}
	out := b.cashFlow(t, marketPrices)
	if got, want := paid(out.Payments), "11-10 late 14 card: 700+0+0+0=700[] left -200"; got != want {
		t.Errorf("the payments are %s, want %s", got, want)
	}
	if m := out.Months[0]; !m.Cards.Equal(decimal.NewFromInt(700)) || !m.Left.Equal(decimal.NewFromInt(-200)) || out.Average != nil {
		t.Errorf("the month of today is %+v, and the average %+v", m, out.Average)
	}
}

func TestTheCashFlowLooksAsFarAsItIsAsked(t *testing.T) {
	b := newBook()
	b.comes("rent", bankA, model.BaseCurrencyID, "15000", 3, on(time.December, 1), nil)
	// The month of today alone has no rent; a year has four of them, and six months two.
	for months, want := range map[int]string{1: "0", 0: "30000", 12: "60000", 24: "120000"} {
		out := b.cashFlowOf(t, marketPrices, months)
		wantMonths := months
		if months == 0 {
			wantMonths = usecase.CashFlowMonths
		}
		if len(out.Months) != wantMonths || out.Due.String() != want {
			t.Errorf("asked for %d months: %d months that pay %s, want %d and %s", months, len(out.Months), out.Due, wantMonths, want)
		}
	}
	// A statement that closed and is due next month is not in the month of today alone.
	b.billedOn(10, 5)
	b.has(card, model.BaseCurrencyID, "-700", "0")
	b.ledger.figures = map[uuid.UUID][]model.StatementFigures{card: {
		model.NewStatementFigures(model.BaseCurrencyID, decimal.NewFromInt(-700), decimal.Zero, decimal.Zero),
	}}
	if out := b.cashFlowOf(t, marketPrices, 1); len(out.Months) != 1 || !out.Due.IsZero() {
		t.Errorf("of the month of today, with a statement due next month: %d months that pay %s", len(out.Months), out.Due)
	}
	if out := b.cashFlowOf(t, marketPrices, 2); !out.Months[1].Cards.Equal(decimal.NewFromInt(700)) {
		t.Errorf("of two months, the statement due next month: %+v", out.Months)
	}
	for _, months := range []int{-1, 25} {
		_, err := networth.New(&b.ledger, b.accounts, b.instruments, nil, b.goal, b.mix, b.charges, marketPrices, clockAt(today)).
			GetCashFlow(context.Background(), usecase.GetCashFlowInput{Months: months})
		if !errors.Is(err, model.ErrCashFlowMonths) {
			t.Errorf("asked for %d months: %v", months, err)
		}
	}
}

func TestWhatComesBackIsToBePaidBeforeAnythingIsConfirmed(t *testing.T) {
	b := newBook()
	b.comes("rent", bankA, model.BaseCurrencyID, "15000", 3, on(time.December, 1), nil)
	b.comes("cloud", bankA, dollar, "10", 6, on(time.December, 2), nil) // in a currency that the ledger has nothing of
	out := b.cashFlow(t, marketPrices)
	if got, want := paid(out.Payments), "12-01 11 rent: 0+0+0+15000=15000[] left -15000\n12-02 11 cloud: 0+0+0+300=300[] left -15300\n03-01 11 rent: 0+0+0+15000=15000[] left -30300"; got != want {
		t.Errorf("the payments are\n%s\nwant\n%s", got, want)
	}
	if len(out.Months) != usecase.CashFlowMonths || !out.Cash.IsZero() || out.Average != nil || len(out.Without) != 0 {
		t.Errorf("%d months, %s in the accounts, the average %+v, without %v", len(out.Months), out.Cash, out.Average, out.Without)
	}
}

func TestACardWithoutDaysIsPaidWhatItIsChargedOnTheDayOfTheCharge(t *testing.T) {
	b := newBook() // whose card has no days
	b.has(bankA, model.BaseCurrencyID, "1000", "0")
	b.has(card, model.BaseCurrencyID, "-100", "0")
	b.comes("gym", card, model.BaseCurrencyID, "390", 2, on(time.December, 10), nil)
	b.comes("power", card, model.BaseCurrencyID, "", 1, on(time.December, 10), nil)
	out := b.cashFlow(t, marketPrices)
	if got, want := paid(out.Payments), strings.Join([]string{
		"no day 14 card: 100+0+0+0=100[] left 900",
		"12-10 14 card: 0+0+0+390=390[power] left 510",
		"01-10 14 card: 0+0+0+0=0[power] left 510",
		"02-10 14 card: 0+0+0+390=390[power] left 120",
		"03-10 14 card: 0+0+0+0=0[power] left 120",
		"04-10 14 card: 0+0+0+390=390[power] left -270",
	}, "\n"); got != want {
		t.Errorf("the payments are\n%s\nwant\n%s", got, want)
	}
	// Only what it owes now is of the month of today.
	if got, want := fmt.Sprintln(out.Months[0].Cards, out.Months[1].Cards, out.Months[5].Left), "100 390 -270\n"; got != want {
		t.Errorf("the months have %swant %s", got, want)
	}
}

func TestWhatACardHoldsPaysWhatItIsChargedFirst(t *testing.T) {
	// The card was paid 500 more than it owed. Tomorrow's charge is on the statement that is
	// due on the 20th of December.
	b := newBook()
	b.billedOn(5, 20)
	b.has(bankA, model.BaseCurrencyID, "3000", "0")
	b.has(card, model.BaseCurrencyID, "500", "0")
	b.comes("gym", card, model.BaseCurrencyID, "390", 1, on(time.November, 15), nil)
	out := b.cashFlow(t, marketPrices)
	if got, want := paid(out.Payments), strings.Join([]string{
		"12-20 14 card: 0+0+0+390-390=0[] left 3000",
		"01-20 14 card: 0+0+0+390-110=280[] left 2720",
		"02-20 14 card: 0+0+0+390=390[] left 2330",
		"03-20 14 card: 0+0+0+390=390[] left 1940",
		"04-20 14 card: 0+0+0+390=390[] left 1550",
	}, "\n"); got != want || !out.Due.Equal(decimal.NewFromInt(1450)) || len(b.ledger.statements) != 0 {
		t.Errorf("the payments are\n%s\nwant\n%s\n%s to pay, %d statements read", got, want, out.Due, len(b.ledger.statements))
	}
}

func TestWhatACardHoldsThatPaysAllOfAPaymentLeavesNothingOfIt(t *testing.T) {
	// Two charges of a yen, at 0.335, are 0.34 each, and the two yen that the card holds 0.67.
	b := newBook()
	b.billedOn(5, 20)
	b.has(card, yen, "2", "0")
	b.comes("one", card, yen, "1", 12, on(time.November, 15), nil)
	b.comes("other", card, yen, "1", 12, on(time.November, 16), nil)
	if got, want := paid(b.cashFlow(t, marketPrices).Payments), "12-20 14 card: 0+0+0+0.68-0.68=0[] left 0"; got != want {
		t.Errorf("the payment is %s, want %s", got, want)
	}
}

func TestWhatACardHoldsOfOneCurrencyDoesNotPayWhatItOwesInAnother(t *testing.T) {
	// The card owes 3,000 of a statement that closed, and holds 100 dollars, at 30.
	b := newBook()
	b.billedOn(5, 20)
	b.has(bankA, model.BaseCurrencyID, "10000", "0")
	b.has(card, model.BaseCurrencyID, "-3000", "0")
	b.has(card, dollar, "100", "0")
	b.ledger.figures = map[uuid.UUID][]model.StatementFigures{card: {
		model.NewStatementFigures(model.BaseCurrencyID, decimal.NewFromInt(-3000), decimal.Zero, decimal.Zero),
		model.NewStatementFigures(dollar, decimal.NewFromInt(100), decimal.Zero, decimal.Zero),
	}}
	b.comes("cloud", card, dollar, "60", 2, on(time.November, 15), nil)
	b.comes("gym", card, model.BaseCurrencyID, "390", 12, on(time.November, 15), nil)
	out := b.cashFlow(t, marketPrices)
	if got, want := paid(out.Payments), strings.Join([]string{
		"11-20 14 card: 3000+0+0+0=3000[] left 7000",
		"12-20 14 card: 0+0+0+2190-1800=390[] left 6610", // the dollars pay the 60 dollars, and not the 390
		"02-20 14 card: 0+0+0+1800-1200=600[] left 6010", // 40 dollars are left of them
		"04-20 14 card: 0+0+0+1800=1800[] left 4210",
	}, "\n"); got != want {
		t.Errorf("the payments are\n%s\nwant\n%s", got, want)
	}
}

func TestTheStatementsOfACardThatOwesInTwoCurrenciesAndClosesToday(t *testing.T) {
	// Today, the 14th, is the day it closes, and is on the statement that is open: that one is
	// due on the 28th, and the one before it was due on the 28th of October.
	b := newBook()
	b.billedOn(14, 28)
	b.has(bankA, model.BaseCurrencyID, "1000", "0")
	b.has(bankA, euro, "100", "0") // which has no rate
	b.has(card, model.BaseCurrencyID, "-200", "0")
	b.has(card, dollar, "-10", "0")
	b.spent(on(time.October, 3), "50")
	b.ledger.figures = map[uuid.UUID][]model.StatementFigures{card: {
		model.NewStatementFigures(model.BaseCurrencyID, decimal.NewFromInt(-200), decimal.Zero, decimal.Zero),
		model.NewStatementFigures(dollar, decimal.Zero, decimal.NewFromInt(10), decimal.Zero),
	}}
	b.comes("gym", card, model.BaseCurrencyID, "390", 12, on(time.November, 15), nil) // tomorrow, on the next statement
	// A plan of a bank is paid by it on the day of the period, and one of a loan is not read.
	b.accounts.accounts = append(b.accounts.accounts, model.Account{ID: loan, Kind: model.AccountKindLoan})
	b.ledger.summaries = []model.InstalmentPlanSummary{
		{PlanID: id(31), AccountID: bankA, InstrumentID: model.BaseCurrencyID, Principal: decimal.NewFromInt(600)},
		{PlanID: id(33), AccountID: loan, InstrumentID: model.BaseCurrencyID, Principal: decimal.NewFromInt(600)},
	}
	due := period(on(time.December, 1), "600", "6")
	for i := range due.Postings {
		due.Postings[i].AccountID = &bankA
	}
	b.ledger.plans = map[uuid.UUID]model.InstalmentPlan{id(31): {Periods: []model.Transaction{due}}}

	out := b.cashFlow(t, marketPrices)
	if got, want := paid(out.Payments), strings.Join([]string{
		"10-28 late 14 card: 200+0+0+0=200[] left 800",
		"11-28 14 card: 0+300+0+0=300[] left 500",
		"12-01 11: 0+0+606+0=606[] left -106",
		"12-28 14 card: 0+0+0+390=390[] left -496",
	}, "\n"); got != want {
		t.Errorf("the payments are\n%s\nwant\n%s", got, want)
	}
	if s := b.ledger.statements; len(s) != 1 || s[0].From.Format("01-02") != "10-15" || s[0].ClosingOn.Format("01-02") != "11-14" {
		t.Errorf("asked for %v", s)
	}
	// October cost 50, but the euros that are held have no rate: nothing is said of the average.
	if out.Average != nil || fmt.Sprint(out.Without) != "[EUR]" {
		t.Errorf("the average is %+v, without %v", out.Average, out.Without)
	}
}
