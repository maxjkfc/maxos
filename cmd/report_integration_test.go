package cmd_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

func TestAMonthIsComparedWithTheSameDaysOfTheOnesBeforeThroughTheRealUseCases(t *testing.T) {
	w := newSpendingWorld(t, nil) // today is the 14th of November 2026
	compare := func(month time.Time) (usecase.GetSpendingComparisonOutput, []string) {
		t.Helper()
		out, err := w.GetSpendingComparison.GetSpendingComparison(context.Background(), usecase.GetSpendingComparisonInput{Month: month})
		if err != nil {
			t.Fatal(err)
		}
		line := func(name string, c usecase.ComparedSpending) string {
			return fmt.Sprintf("%s %s, %s (%s), %s (%s)", name, c.Amount, c.LastMonth, c.SinceLastMonth, c.LastYear, c.SinceLastYear)
		}
		lines := []string{line("total", out.Total)}
		for _, c := range out.Categories {
			lines = append(lines, line(w.names[c.CategoryID], c.ComparedSpending))
		}
		return out, lines
	}
	nov, oct, last := dateOn(2026, time.November, 14), dateOn(2026, time.October, 14), dateOn(2025, time.November, 14)
	w.spend(nov, &w.home, nil, w.cash, w.lunch, "100")
	w.spend(nov.AddDate(0, 0, -1), nil, &w.trip, w.cash, w.food, "50")
	w.expense(nov, &w.home, nil, w.cash, w.food, "9999") // a draft
	w.spend(nov.AddDate(0, 0, 1), &w.home, nil, w.cash, w.food, "7777")
	w.spend(oct, &w.home, nil, w.cash, w.food, "200")
	w.spend(oct, &w.home, nil, w.cash, w.rent, "30")
	w.spend(oct.AddDate(0, 0, 1), &w.home, nil, w.cash, w.food, "1000") // after the same day
	w.spend(last, &w.home, nil, w.cash, w.fun, "70")

	out, lines := compare(nov)
	// The budget of the area is compared with what the area spent itself, against 14 of 30 days.
	for amount, ahead := range map[string]bool{"200": true, "250": false} {
		w.setArea(w.home, nov, amount)
		w.setArea(w.work, nov, "60") // only a project spent in it
		got, err := w.GetAreaBudgets.GetAreaBudgets(context.Background(), usecase.GetAreaBudgetsInput{Month: nov})
		if err != nil {
			t.Fatal(err)
		}
		if got.DaysBegun != 14 || got.Days != 30 || len(got.Areas) != 2 {
			t.Fatalf("budgets %+v, want 14 of 30 days and two areas", got)
		}
		for _, a := range got.Areas {
			if want := ahead && a.AreaID == w.home; a.Ahead != want {
				t.Errorf("%s with %s: ahead = %v, want %v", w.names[a.AreaID], a.Budget, a.Ahead, want)
			}
		}
	}
	if want := []string{"total 150, 230 (-80), 70 (80)", "Food 150, 200 (-50), 0 (150)", "Rent 0, 30 (-30), 0 (0)", "Fun 0, 0 (0), 70 (-70)"}; !slices.Equal(lines, want) {
		t.Errorf("November:\n%q\nwant\n%q", lines, want)
	}
	if !out.Days.To.Equal(nov) || !out.LastMonth.To.Equal(oct) || !out.LastYear.To.Equal(last) {
		t.Errorf("days %v, %v and %v, want each to the 14th", out.Days, out.LastMonth, out.LastYear)
	}
	if _, lines := compare(oct); lines[0] != "total 1230, 0 (1230), 0 (1230)" {
		t.Errorf("October: %q, want the whole of it", lines)
	}
	if out, _ := compare(dateOn(2026, time.December, 1)); out.Begun || out.Categories != nil {
		t.Errorf("a month to come: %+v", out)
	}
}

func TestUseCountsTheTransactionsOfTheLastDaysThatAreNotVoided(t *testing.T) {
	w := newSpendingWorld(t, nil) // today is the 14th of November 2026
	today := dateOn(2026, time.November, 14)
	// What the world begins with moves accounts too: the test counts what it adds.
	before, err := w.GetUse.GetUse(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	w.spend(today, nil, nil, w.card, w.lunch, "100")
	w.spend(today.AddDate(0, 0, 1-model.UseDays), nil, nil, w.card, w.lunch, "100") // the first day counted
	w.expense(today, nil, nil, w.cash, w.rent, "100")                               // a draft counts
	w.spend(today.AddDate(0, 0, -model.UseDays), nil, nil, w.bank, w.fun, "100")    // a day too early
	w.spend(today.AddDate(0, 0, 1), nil, nil, w.bank, w.fun, "100")                 // tomorrow
	gone := w.spend(today, nil, nil, w.wallet, w.fees, "100")
	if _, err := w.VoidTransaction.VoidTransaction(context.Background(), gone.ID); err != nil {
		t.Fatal(err)
	}
	// An expense of two lines of one category is one use of it.
	d := w.details(w.key())
	d.OccurredOn = today
	if _, err := w.RecordExpense.RecordExpense(context.Background(), usecase.RecordExpenseInput{
		RecordDetails: d, AccountID: &w.cash, InstrumentID: model.BaseCurrencyID,
		Lines: []usecase.CategoryLine{{CategoryID: w.fun, Amount: dec("10")}, {CategoryID: w.fun, Amount: dec("20")}},
	}); err != nil {
		t.Fatal(err)
	}
	// A transfer counts the account it takes from and the one it gives to apart, and the
	// category of its fee not at all; the periods of a plan are not counted, its origin is.
	w.transfer(today, nil, "15") // from the bank to the wallet
	w.plan(today, nil)           // food on the card
	// A fee is no use of anything: neither of the account that pays it, be it the one an
	// income goes into or a third one of a transfer, nor of its category.
	pay, err := w.CreateCategory.CreateCategory(context.Background(), usecase.CreateCategoryInput{Direction: "income", Name: "Pay"})
	if err != nil {
		t.Fatal(err)
	}
	w.names[pay.ID] = "Pay"
	d = w.details(w.key())
	d.OccurredOn = today
	if _, err := w.RecordIncome.RecordIncome(context.Background(), usecase.RecordIncomeInput{
		RecordDetails: d, AccountID: w.bank, InstrumentID: model.BaseCurrencyID,
		Lines: []usecase.CategoryLine{{CategoryID: pay.ID, Amount: dec("500")}},
		Fees:  []usecase.Fee{{AccountID: w.bank, InstrumentID: model.BaseCurrencyID, CategoryID: w.fees, Amount: dec("5")}, {AccountID: w.cash, InstrumentID: model.BaseCurrencyID, CategoryID: w.fees, Amount: dec("5")}},
	}); err != nil {
		t.Fatal(err)
	}
	d = w.details(w.key())
	d.OccurredOn = today
	if _, err := w.RecordTransfer.RecordTransfer(context.Background(), usecase.RecordTransferInput{
		RecordDetails: d, FromAccountID: w.cash, ToAccountID: w.bank, InstrumentID: model.BaseCurrencyID, Amount: dec("50"),
		Fees: []usecase.Fee{{AccountID: w.card, InstrumentID: model.BaseCurrencyID, CategoryID: w.fees, Amount: dec("1")}, {AccountID: w.bank, InstrumentID: model.BaseCurrencyID, CategoryID: w.fees, Amount: dec("1")}},
	}); err != nil {
		t.Fatal(err)
	}

	out, err := w.GetUse.GetUse(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Each use of an account is in the instrument it was moved in.
	if got := out.In[w.card][model.BaseCurrencyID] - before.In[w.card][model.BaseCurrencyID]; got != 3 || len(out.In[w.card]) != 1 {
		t.Errorf("the card was used %d more times in the base currency, of %v, want 3 and in nothing else", got, out.In[w.card])
	}
	said := func(m, was map[uuid.UUID]int) string {
		var lines []string
		for id, times := range m {
			if added := times - was[id]; added != 0 {
				lines = append(lines, fmt.Sprintf("%s %d", w.names[id], added))
			}
		}
		slices.Sort(lines)
		return strings.Join(lines, ", ")
	}
	for _, tt := range []struct{ what, got, want string }{
		{"the accounts that spent", said(out.Spending, before.Spending), "card 3, cash 2"},
		{"the accounts that earned", said(out.Earning, before.Earning), "bank 1"},
		{"the accounts transfers took from", said(out.From, before.From), "bank 1, cash 1"},
		{"the accounts transfers gave to", said(out.To, before.To), "bank 1, wallet 1"},
		// A category counts for itself: the form adds what is under one to it.
		{"the categories", said(out.Categories, before.Categories), "Food 1, Fun 1, Lunch 2, Pay 1, Rent 1"},
	} {
		if tt.got != tt.want {
			t.Errorf("%s: %q, want %q", tt.what, tt.got, tt.want)
		}
	}
}

func TestRewardsAreAddedUpByYearAndAccountThroughTheRealUseCases(t *testing.T) {
	w := newSpendingWorld(t, nil)
	reward := func(on time.Time, account, instrument uuid.UUID, amount, base string, feeFrom ...uuid.UUID) usecase.Transaction {
		t.Helper()
		d := w.details(w.key())
		d.OccurredOn = on
		in := usecase.RecordRewardInput{RecordDetails: d, AccountID: account, InstrumentID: instrument, Amount: dec(amount)}
		if base != "" {
			in.BaseAmount = new(dec(base))
		}
		for _, from := range feeFrom {
			in.Fees = append(in.Fees, usecase.Fee{AccountID: from, InstrumentID: model.BaseCurrencyID, CategoryID: w.fees, Amount: dec("1")})
		}
		out, err := w.RecordReward.RecordReward(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		return out.Transaction
	}
	twd := model.BaseCurrencyID
	w.confirm(t, reward(dateOn(2026, time.January, 1), w.card, twd, "10", ""))
	w.confirm(t, reward(dateOn(2026, time.November, 14), w.card, w.usd, "1", "32"))
	w.confirm(t, reward(dateOn(2026, time.May, 1), w.bank, twd, "50", "", w.bank, w.wallet)) // its fees are none of it
	w.confirm(t, reward(dateOn(2025, time.December, 31), w.card, twd, "7", ""))
	w.confirm(t, reward(dateOn(2026, time.November, 15), w.card, twd, "1000", "")) // tomorrow
	reward(dateOn(2026, time.May, 1), w.card, twd, "2000", "")                     // a draft
	gone := reward(dateOn(2026, time.May, 1), w.card, twd, "3000", "")
	w.confirm(t, gone)
	if _, err := w.VoidTransaction.VoidTransaction(context.Background(), gone.ID); err != nil {
		t.Fatal(err)
	}

	out, err := w.GetRewards.GetRewards(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, y := range out.Years {
		lines = append(lines, fmt.Sprintf("%d %s", y.Year, y.Total))
		for _, a := range y.Accounts {
			lines = append(lines, w.names[a.AccountID]+" "+a.Amount.String())
		}
	}
	if want := []string{"2026 92", "bank 50", "card 42", "2025 7", "card 7"}; !slices.Equal(lines, want) {
		t.Errorf("rewards %q, want %q", lines, want)
	}
}
