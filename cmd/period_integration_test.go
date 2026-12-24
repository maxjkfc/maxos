package cmd_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// TestThePeriodReportAgreesWithTheOtherReports: what a month earned and spent is what the review
// and the spending page say, whichever way it is asked, and its steps add up to it.
func TestThePeriodReportAgreesWithTheOtherReports(t *testing.T) {
	w := newSpendingWorld(t, nil) // today is the 14th of November
	ctx := context.Background()
	oct, nov := func(d int) time.Time { return dateOn(2026, time.October, d) }, func(d int) time.Time { return dateOn(2026, time.November, d) }
	w.spend(oct(5), &w.home, nil, w.cash, w.lunch, "100")
	w.spend(oct(14), &w.home, nil, w.cash, w.food, "40")
	w.spend(oct(20), &w.home, nil, w.cash, w.rent, "7000") // after the days that are compared
	w.spend(nov(2), &w.home, nil, w.cash, w.lunch, "250")
	w.spend(nov(14), &w.home, &w.trip, w.cash, w.food, "30")
	w.spend(nov(20), &w.home, nil, w.cash, w.food, "555")   // still to come
	w.expense(nov(3), &w.home, nil, w.cash, w.food, "9999") // a draft
	reward, err := w.RecordReward.RecordReward(ctx, usecase.RecordRewardInput{
		RecordDetails: func() usecase.RecordDetails { d := w.details(w.key()); d.OccurredOn = nov(2); return d }(),
		AccountID:     w.card, InstrumentID: model.BaseCurrencyID, Amount: dec("20"),
	})
	if err != nil {
		t.Fatal(err)
	}
	w.confirm(t, reward.Transaction)

	report := func(in usecase.GetPeriodReportInput) usecase.PeriodReport {
		t.Helper()
		out, err := w.GetPeriodReport.GetPeriodReport(ctx, in)
		if err != nil {
			t.Fatalf("GetPeriodReport(%+v): %v", in, err)
		}
		return out
	}
	same := func(what string, got usecase.PeriodAmounts, income, rewards, expense, saved string) {
		t.Helper()
		if !got.Income.Equal(dec(income)) || !got.Rewards.Equal(dec(rewards)) || !got.Expense.Equal(dec(expense)) || !got.Saved.Equal(dec(saved)) {
			t.Errorf("%s = %+v, want %s %s %s %s", what, got, income, rewards, expense, saved)
		}
	}

	month := report(usecase.GetPeriodReportInput{Span: "month", From: nov(9)})
	same("November", month.PeriodAmounts, "0", "20", "280", "-260")
	same("October up to the 14th", month.Previous, "0", "0", "140", "-140")
	same("the difference", month.Since, "0", "20", "140", "-120")
	if !month.Partial || !month.Begun || len(month.Steps) != 30 || month.Step != "day" {
		t.Errorf("November is compared in part %v, begun %v, %d of a %s", month.Partial, month.Begun, len(month.Steps), month.Step)
	}
	// The subcategory is in the category it is under, and the rent of the 20th is not compared.
	if len(month.Categories) != 1 || month.Categories[0].CategoryID != w.food || !month.Categories[0].Since.Equal(dec("140")) {
		t.Errorf("categories = %+v", month.Categories)
	}
	spent, err := w.GetSpending.GetSpending(ctx, usecase.GetSpendingInput{Month: nov(1)})
	if err != nil || !spent.Total.Equal(month.Expense) {
		t.Errorf("the spending page says %s, %v", spent.Total, err)
	}
	review, err := w.GetMonthlyReview.GetMonthlyReview(ctx, usecase.GetMonthlyReviewInput{Month: nov(1)})
	if err != nil || !review.Saved.Equal(month.Saved) || !review.Spent.SinceLastMonth.Equal(month.Since.Expense) {
		t.Errorf("the review says %s saved and %s more, %v", review.Saved, review.Spent.SinceLastMonth, err)
	}

	days := report(usecase.GetPeriodReportInput{From: nov(1), To: nov(30)})
	same("the same days as a range", days.PeriodAmounts, "0", "20", "280", "-260")
	var steps usecase.PeriodAmounts
	for _, s := range month.Steps {
		steps.Expense, steps.Saved = steps.Expense.Add(s.Expense), steps.Saved.Add(s.Saved)
	}
	if !steps.Expense.Equal(month.Expense) || !steps.Saved.Equal(month.Saved) {
		t.Errorf("the steps add up to %+v", steps)
	}
	year := report(usecase.GetPeriodReportInput{Span: "year", From: nov(1)})
	same("the year", year.PeriodAmounts, "0", "20", "7420", "-7400")
	same("its October", year.Steps[9].PeriodAmounts, "0", "0", "7140", "-7140")
	same("a day", report(usecase.GetPeriodReportInput{Span: "day", From: nov(14)}).PeriodAmounts, "0", "0", "30", "-30")
	same("a week", report(usecase.GetPeriodReportInput{Span: "week", From: nov(8)}).PeriodAmounts, "0", "20", "250", "-230")
	if next := report(usecase.GetPeriodReportInput{Span: "month", From: dateOn(2026, time.December, 1)}); next.Begun || !next.Expense.IsZero() {
		t.Errorf("December = %+v", next)
	}
}

// TestTheListOfADayIsInTheOrderOfTheClock: those of a day come by their time, whenever they were
// recorded, and those of which no time is known after them. A category lists its subcategories.
func TestTheListOfADayIsInTheOrderOfTheClock(t *testing.T) {
	w := newSpendingWorld(t, nil)
	ctx := context.Background()
	record := func(category uuid.UUID, hour int) uuid.UUID {
		t.Helper()
		d := w.details(w.key())
		d.OccurredOn = dateOn(2026, time.November, 3)
		if hour > 0 {
			at := time.Date(2026, time.November, 3, hour, 0, 0, 0, time.UTC)
			d.OccurredAt = &at
		}
		out, err := w.RecordExpense.RecordExpense(ctx, usecase.RecordExpenseInput{
			RecordDetails: d, AccountID: &w.cash, InstrumentID: model.BaseCurrencyID,
			Lines: []usecase.CategoryLine{{CategoryID: category, Amount: dec("1")}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return out.Transaction.ID
	}
	evening, unknown, morning := record(w.lunch, 11), record(w.food, 0), record(w.rent, 1)
	from := dateOn(2026, time.November, 3)
	list := func(category *uuid.UUID) []uuid.UUID {
		t.Helper()
		out, err := w.ListTransactions.ListTransactions(ctx, usecase.ListTransactionsInput{From: &from, To: &from, CategoryID: category})
		if err != nil {
			t.Fatal(err)
		}
		var ids []uuid.UUID
		for _, tx := range out.Transactions {
			ids = append(ids, tx.ID)
		}
		return ids
	}
	if got := list(nil); len(got) != 3 || got[0] != evening || got[1] != morning || got[2] != unknown {
		t.Errorf("listed %v, want %v", got, []uuid.UUID{evening, morning, unknown})
	}
	if got := list(&w.food); len(got) != 2 || got[0] != evening || got[1] != unknown {
		t.Errorf("of food %v, want the lunch and the food", got)
	}
	if got := list(&w.lunch); len(got) != 1 || got[0] != evening {
		t.Errorf("of lunch %v", got)
	}
}
