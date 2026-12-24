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

// has is what the accounts hold of an instrument since the 1st of June, and what is still to be
// charged to them.
func (b *book) has(instrument uuid.UUID, held, unbilled string) {
	b.flow(on(time.June, 1), model.KindOpening, model.BookAccount, instrument, held, "0")
	b.flow(on(time.June, 1), model.KindInstalment, model.BookInstalment, instrument, unbilled, "0")
}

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
	b.has(model.BaseCurrencyID, "80000", "-5000") // the accounts less what the card owes, and 5,000 still to be charged
	b.has(dollar, "1000", "0")                    // at 30
	b.has(stock, "7", "0")                        // which is not money at hand
	b.owed(model.BaseCurrencyID, "9999")          // nor is what a party owes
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
	out := livedBook().read(t, usecase.GetNetWorthInput{}, marketPrices)
	if got, want := saved(out.Savings), "4 months 06..10: 150000 1000 125000 26000 17.2"; got != want {
		t.Errorf("saved %s, want %s", got, want)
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
	out = livedBook().read(t, usecase.GetNetWorthInput{Months: 2}, marketPrices)
	if got, want := saved(out.Savings)+"; "+reserved(out.Reserve), "1 months 10..10: 60000 0 30000 30000 50; 105000 / 30000 over 1 = 3.5"; got != want {
		t.Errorf("of two months: %s, want %s", got, want)
	}
	out = livedBook().read(t, usecase.GetNetWorthInput{Months: 1}, marketPrices)
	if out.Savings != nil || out.Reserve != nil {
		t.Errorf("of the month that is not over: %s; %s", saved(out.Savings), reserved(out.Reserve))
	}
}

func TestTheReserveIsOfTheLatestMonthsAndOfMoneyAtHand(t *testing.T) {
	// Two months that cost a fortune, and then six that cost 100: the six tell what a month costs.
	b := newBook()
	b.flow(on(time.January, 1), model.KindOpening, model.BookAccount, model.BaseCurrencyID, "1000", "0")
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
	out := b.read(t, usecase.GetNetWorthInput{}, marketPrices)
	if got, want := reserved(out.Reserve), "1000 / 100 over 6 = 10"; got != want {
		t.Errorf("the reserve is %s, want %s", got, want)
	}
	if out.Savings == nil || out.Savings.Rate != nil || out.Savings.Months != 8 {
		t.Errorf("with nothing earned: %s", saved(out.Savings))
	}

	// More is owed than is held: nothing is at hand, and it lasts no time.
	b = livedBook()
	b.has(model.BaseCurrencyID, "-200000", "0")
	if got, want := reserved(b.read(t, usecase.GetNetWorthInput{}, marketPrices).Reserve), "-95000 / 31250 over 4 = 0"; got != want {
		t.Errorf("owing: %s, want %s", got, want)
	}
	// A currency that is held has no rate: what is at hand cannot be told, and what was saved can.
	out = livedBook().read(t, usecase.GetNetWorthInput{}, priceList{"2330": "100"})
	if out.Reserve != nil || out.Savings == nil {
		t.Errorf("without the rate of the dollar: %s; %s", reserved(out.Reserve), saved(out.Savings))
	}
	// Months that cost nothing tell nothing.
	b = newBook()
	b.has(model.BaseCurrencyID, "1000", "0")
	b.earned(on(time.June, 5), "500")
	out = b.read(t, usecase.GetNetWorthInput{}, marketPrices)
	if out.Reserve != nil || saved(out.Savings) != "1 months 06..06: 500 0 0 500 100" {
		t.Errorf("with nothing spent: %s; %s", reserved(out.Reserve), saved(out.Savings))
	}
}
