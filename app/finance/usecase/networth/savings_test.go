package networth_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

func on(month time.Month, day int) time.Time {
	return time.Date(2026, month, day, 0, 0, 0, 0, time.UTC)
}

// flow adds what a book got on a day. What is earned is below nothing in its book, as the
// postings have it.
func (b *book) flow(day time.Time, kind model.Kind, bookOf model.Book, instrument uuid.UUID, quantity, base string) {
	b.ledger.flows = append(b.ledger.flows, model.Flow{
		Day: day, Kind: kind, Book: bookOf, InstrumentID: instrument, Quantity: decimal.RequireFromString(quantity), Base: decimal.RequireFromString(base),
	})
}

func (b *book) earned(day time.Time, amount string) {
	b.flow(day, model.KindIncome, model.BookIncome, model.BaseCurrencyID, "-"+amount, "-"+amount)
}

func (b *book) rewarded(day time.Time, amount string) {
	b.flow(day, model.KindReward, model.BookReward, model.BaseCurrencyID, "-"+amount, "-"+amount)
}

func (b *book) spent(day time.Time, amount string) {
	b.flow(day, model.KindExpense, model.BookExpense, model.BaseCurrencyID, amount, amount)
}

// has is what an account holds of an instrument since the 1st of June, and what is still to be
// charged to it.
func (b *book) has(account, instrument uuid.UUID, held, unbilled string) {
	b.flow(on(time.June, 1), model.KindOpening, model.BookAccount, instrument, held, "0")
	b.flow(on(time.June, 1), model.KindInstalment, model.BookInstalment, instrument, unbilled, "0")
	b.ledger.balances = append(b.ledger.balances, model.Balance{
		AccountID: account, InstrumentID: instrument, Quantity: decimal.RequireFromString(held), UnbilledInstalment: decimal.RequireFromString(unbilled),
	})
}

var asked = usecase.GetNetWorthInput{Composition: true}

func saved(s *usecase.NetWorthSavings) string {
	if s == nil {
		return "none"
	}
	rate := "-"
	if s.Rate != nil {
		rate = s.Rate.String()
	}
	return fmt.Sprint(s.Months, " months ", s.From.Format("01"), "..", s.To.Format("01"), ": ", s.Income, " ", s.Rewards, " ", s.Expense, " ", s.Saved, " ", rate)
}

func reserved(r *usecase.NetWorthReserve) string {
	if r == nil {
		return "none"
	}
	return fmt.Sprint(r.AtHand, " / ", r.MonthlyExpense, " over ", r.OverMonths, " = ", r.Months)
}

// lived is a ledger of June to the 14th of November 2026, which is today.
func livedBook() *book {
	b := newBook()
	b.has(bankA, model.BaseCurrencyID, "100000", "0")
	b.has(card, model.BaseCurrencyID, "-20000", "-5000") // what the card owes, and 5,000 still to be charged to it
	b.has(bankB, dollar, "1000", "0")                    // at 30
	b.has(broker, stock, "7", "0")                       // which is not money at hand
	b.owed(model.BaseCurrencyID, "9999")                 // nor is what a party owes
	b.earned(on(time.June, 5), "50000")
	b.spent(on(time.June, 30), "30000")
	// Nothing in July: the ledger does not have it.
	b.earned(on(time.August, 1), "40000")
	b.rewarded(on(time.August, 2), "1000")
	b.spent(on(time.August, 31), "45000") // more than was earned
	b.spent(on(time.September, 10), "20000")
	b.earned(on(time.October, 5), "60000")
	b.spent(on(time.October, 6), "30000")
	// November is not over.
	b.earned(on(time.November, 5), "99999")
	b.spent(on(time.November, 6), "1")
	return b
}

func TestWhatWasSavedIsOfTheMonthsThatAreOverAndHaveSomething(t *testing.T) {
	out := livedBook().read(t, asked, marketPrices)
	if got, want := saved(out.Savings), "4 months 06..10: 150000 1000 125000 26000 17.2"; got != want || !out.Savings.Earned.Equal(decimal.NewFromInt(151000)) {
		t.Errorf("saved %s of %s, want %s of 151000", got, out.Savings.Earned, want)
	}
	// 75,000 and 1,000 dollars at 30, over the 31,250 that the four months cost on average.
	if got, want := reserved(out.Reserve), "105000 / 31250 over 4 = 3.4"; got != want {
		t.Errorf("the reserve is %s, want %s", got, want)
	}
	var rates []string
	for _, m := range out.Months {
		rate := "-"
		if m.SavingRate != nil {
			rate = m.SavingRate.String()
		}
		rates = append(rates, m.Month.Format("01")+"="+rate)
	}
	if got, want := fmt.Sprint(rates), "[06=40 07=- 08=-9.8 09=- 10=50 11=100]"; got != want {
		t.Errorf("by the month %s, want %s", got, want)
	}

	// Only the months that are asked for are in it.
	out = livedBook().read(t, usecase.GetNetWorthInput{Months: 2, Composition: true}, marketPrices)
	if got, want := saved(out.Savings)+"; "+reserved(out.Reserve), "1 months 10..10: 60000 0 30000 30000 50; 105000 / 30000 over 1 = 3.5"; got != want {
		t.Errorf("of two months: %s, want %s", got, want)
	}
	out = livedBook().read(t, usecase.GetNetWorthInput{Months: 1, Composition: true}, marketPrices)
	if out.Savings != nil || out.Reserve != nil {
		t.Errorf("of the month that is not over: %s; %s", saved(out.Savings), reserved(out.Reserve))
	}
	// What is saved needs no more reads; what is at hand is of the accounts, and is not asked for.
	out = livedBook().read(t, usecase.GetNetWorthInput{}, marketPrices)
	if out.Savings == nil || out.Reserve != nil {
		t.Errorf("without asking for the composition: %s; %s", saved(out.Savings), reserved(out.Reserve))
	}
}

func TestTheMonthThatTheLedgerBeginsInIsNotAWholeMonth(t *testing.T) {
	// The ledger begins on the 30th of September with 100 spent; October cost 30,000.
	b := newBook()
	b.flow(on(time.September, 30), model.KindOpening, model.BookAccount, model.BaseCurrencyID, "90000", "0")
	b.ledger.balances = append(b.ledger.balances, model.Balance{AccountID: bankA, InstrumentID: model.BaseCurrencyID, Quantity: decimal.NewFromInt(90000)})
	b.spent(on(time.September, 30), "100")
	b.spent(on(time.October, 20), "30000")
	out := b.read(t, asked, marketPrices)
	if got, want := saved(out.Savings)+"; "+reserved(out.Reserve), "1 months 10..10: 0 0 30000 -30000 -; 90000 / 30000 over 1 = 3"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	// One that begins on the 1st has all of its first month.
	b = newBook()
	b.has(bankA, model.BaseCurrencyID, "90000", "0")
	b.spent(on(time.June, 30), "100")
	if got, want := reserved(b.read(t, asked, marketPrices).Reserve), "90000 / 100 over 1 = 900"; got != want {
		t.Errorf("from the 1st: %s, want %s", got, want)
	}
}

func TestTheReserveIsOfTheLatestMonthsAndOfMoneyAtHand(t *testing.T) {
	// Two months that cost a fortune, and then six that cost 100: the six tell what a month costs.
	b := newBook()
	b.flow(on(time.January, 1), model.KindOpening, model.BookAccount, model.BaseCurrencyID, "1000", "0")
	b.ledger.balances = append(b.ledger.balances, model.Balance{AccountID: cash, InstrumentID: model.BaseCurrencyID, Quantity: decimal.NewFromInt(1000)})
	for month := time.January; month <= time.October; month++ {
		cost := "100"
		if month <= time.February {
			cost = "1000000"
		}
		if month == time.May || month == time.June {
			continue // which the ledger does not have
		}
		b.spent(on(month, 15), cost)
	}
	out := b.read(t, asked, marketPrices)
	if got, want := reserved(out.Reserve), "1000 / 100 over 6 = 10"; got != want {
		t.Errorf("the reserve is %s, want %s", got, want)
	}
	if out.Savings == nil || out.Savings.Rate != nil || out.Savings.Months != 8 {
		t.Errorf("with nothing earned: %s", saved(out.Savings))
	}

	// More is owed on the cards than is held: nothing is at hand, and it lasts no time.
	b = livedBook()
	b.has(card, model.BaseCurrencyID, "-200000", "0")
	if got, want := reserved(b.read(t, asked, marketPrices).Reserve), "-95000 / 31250 over 4 = 0"; got != want {
		t.Errorf("owing: %s, want %s", got, want)
	}
	// What a loan owes is not due now, and takes nothing from what is at hand.
	loan := id(16)
	b = livedBook()
	b.accounts.accounts = append(b.accounts.accounts, model.Account{ID: loan, Kind: model.AccountKindLoan})
	b.has(loan, model.BaseCurrencyID, "-5000000", "0")
	if got, want := reserved(b.read(t, asked, marketPrices).Reserve), "105000 / 31250 over 4 = 3.4"; got != want {
		t.Errorf("with a loan: %s, want %s", got, want)
	}
	// A currency that is held has no rate: what is at hand cannot be told, and what was saved can.
	out = livedBook().read(t, asked, priceList{"2330": "100"})
	if out.Reserve != nil || fmt.Sprint(out.ReserveWithout) != "[USD]" || out.Savings == nil {
		t.Errorf("without the rate of the dollar: %s without %v; %s", reserved(out.Reserve), out.ReserveWithout, saved(out.Savings))
	}
	// Months that cost nothing tell nothing.
	b = newBook()
	b.has(bankA, model.BaseCurrencyID, "1000", "0")
	b.earned(on(time.June, 5), "500")
	out = b.read(t, asked, marketPrices)
	if out.Reserve != nil || out.ReserveWithout != nil || saved(out.Savings) != "1 months 06..06: 500 0 0 500 100" {
		t.Errorf("with nothing spent: %s; %s", reserved(out.Reserve), saved(out.Savings))
	}
	// Months that cost next to nothing: a cent in three of them is no month that costs nothing.
	b = newBook()
	b.has(bankA, model.BaseCurrencyID, "1000", "0")
	b.spent(on(time.June, 5), "0.01")
	b.earned(on(time.July, 5), "1")
	b.earned(on(time.August, 5), "1")
	if got, want := reserved(b.read(t, asked, marketPrices).Reserve), "1000 / 0 over 3 = 300000"; got != want {
		t.Errorf("a cent in three months: %s, want %s", got, want)
	}
	// Balances that are not those of the flows: what is at hand is not told from them.
	b = livedBook()
	b.ledger.balances = b.ledger.balances[1:]
	if out = b.read(t, asked, marketPrices); out.Reserve != nil || !out.Unsettled || out.Savings == nil {
		t.Errorf("with balances of another moment: %s", reserved(out.Reserve))
	}
}
