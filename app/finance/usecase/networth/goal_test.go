package networth_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/networth"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

func goalOf(g *usecase.NetWorthGoal) string {
	if g == nil {
		return "none"
	}
	text := func(d *decimal.Decimal) string {
		if d == nil {
			return "-"
		}
		return d.String()
	}
	months := func(n *int) string {
		if n == nil {
			return "-"
		}
		return fmt.Sprint(*n)
	}
	in := "-"
	if g.ExpectedIn != nil {
		in = g.ExpectedIn.Format("2006-01")
	}
	return fmt.Sprint(g.Amount, ": ", g.Left, " left, ", g.Percent, "%, ", text(g.MonthlySaved), " a month, ", months(g.MonthsToGo), " to go, in ", in,
		"; ", months(g.MonthsLeft), " left, ", text(g.NeededMonthly), " needed")
}

func TestTheGoalIsMeasuredByTheNetWorthAndWhatWasSaved(t *testing.T) {
	ctx := context.Background()
	b := livedBook() // 100,000 less 25,000 of the card, 1,000 dollars at 30, 7 shares at 100, and 9,999 owed by a party
	service := networth.New(&b.ledger, b.accounts, b.instruments, nil, b.goal, b.mix, b.charges, marketPrices, clockAt(today))
	amount := func(s string) *decimal.Decimal { return new(decimal.RequireFromString(s)) }

	// No goal: nothing of one, asked for or not.
	if out := b.read(t, usecase.GetNetWorthInput{Goal: true}, marketPrices); out.Goal != nil || !out.Total.Equal(decimal.RequireFromString("115699")) {
		t.Fatalf("without a goal: %s of %s", goalOf(out.Goal), out.Total)
	}
	// Taking away what is not set is done.
	if out, err := service.SetGoal(ctx, usecase.SetGoalInput{}); err != nil || out.Goal != nil || !out.Total.Equal(decimal.RequireFromString("115699")) {
		t.Errorf("taking away a goal that is not set: %+v, %v", out, err)
	}
	for _, bad := range []string{"0", "-5"} {
		if _, err := service.SetGoal(ctx, usecase.SetGoalInput{Amount: amount(bad)}); !errors.Is(err, model.ErrGoalNotPositive) || b.goal.set != nil {
			t.Errorf("a goal of %s: %v", bad, err)
		}
	}
	if _, err := service.SetGoal(ctx, usecase.SetGoalInput{Amount: amount("1000.001")}); !errors.Is(err, model.ErrTooManyDecimals) || b.goal.set != nil {
		t.Errorf("a goal with a third decimal place: %v", err)
	}
	for _, by := range []time.Time{today, today.AddDate(0, 0, -1)} {
		if _, err := service.SetGoal(ctx, usecase.SetGoalInput{Amount: amount("1"), ReachBy: &by}); !errors.Is(err, usecase.ErrGoalDayPast) || b.goal.set != nil {
			t.Errorf("a goal by %s: %v", by.Format(time.DateOnly), err)
		}
	}

	// 26,000 were saved in four months: 6,500 a month. 84,301 are missing: thirteen months.
	out, err := service.SetGoal(ctx, usecase.SetGoalInput{Amount: amount("200000")})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := goalOf(out.Goal), "200000: 84301 left, 57.8%, 6500 a month, 13 to go, in 2027-12; - left, - needed"; got != want || !out.Total.Equal(decimal.RequireFromString("115699")) {
		t.Errorf("set: %s of %s, want %s", got, out.Total, want)
	}
	// It is what the net worth says of it, and only when asked.
	if got := goalOf(b.read(t, usecase.GetNetWorthInput{Goal: true}, marketPrices).Goal); got != goalOf(out.Goal) {
		t.Errorf("read: %s", got)
	}
	if got := b.read(t, usecase.GetNetWorthInput{}, marketPrices).Goal; got != nil {
		t.Errorf("without asking: %s", goalOf(got))
	}

	// Set again, by a day: it takes the place of the other. January to March 2027, and December.
	by := time.Date(2027, time.March, 31, 0, 0, 0, 0, time.UTC)
	out, err = service.SetGoal(ctx, usecase.SetGoalInput{Amount: amount("120000"), ReachBy: &by})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := goalOf(out.Goal), "120000: 4301 left, 96.4%, 6500 a month, 1 to go, in 2026-12; 4 left, 1075.25 needed"; got != want {
		t.Errorf("set again: %s, want %s", got, want)
	}
	// One that is reached already.
	out, err = service.SetGoal(ctx, usecase.SetGoalInput{Amount: amount("100000")})
	if err != nil || !out.Goal.Reached || goalOf(out.Goal) != "100000: 0 left, 115.7%, 6500 a month, - to go, in -; - left, - needed" {
		t.Errorf("reached: %s, %v", goalOf(out.Goal), err)
	}
	// Without the price of the stock, the net worth is without it, and that is said.
	without, err := networth.New(&b.ledger, b.accounts, b.instruments, nil, b.goal, b.mix, b.charges, priceList{"USD": "30"}, clockAt(today)).SetGoal(ctx, usecase.SetGoalInput{Amount: amount("200000")})
	if err != nil || fmt.Sprint(without.Without) != "[2330]" || !without.Total.Equal(decimal.RequireFromString("114999")) {
		t.Errorf("without a price: %+v, %v", without, err)
	}

	// Taken away.
	out, err = service.SetGoal(ctx, usecase.SetGoalInput{})
	if err != nil || out.Goal != nil || b.goal.set != nil {
		t.Errorf("taken away: %s, %v", goalOf(out.Goal), err)
	}

	// A ledger with nothing in it has a net worth of nothing, and the goal is set and told,
	// to the cent of the base currency.
	empty := newBook()
	march := time.Date(2027, time.February, 28, 0, 0, 0, 0, time.UTC) // December, January and February
	out, err = networth.New(&empty.ledger, empty.accounts, empty.instruments, nil, empty.goal, empty.mix, empty.charges, marketPrices, clockAt(today)).SetGoal(ctx, usecase.SetGoalInput{Amount: amount("5000"), ReachBy: &march})
	if err != nil || goalOf(out.Goal) != "5000: 5000 left, 0%, - a month, - to go, in -; 3 left, 1666.67 needed" || empty.goal.set == nil {
		t.Errorf("of an empty ledger: %s, %v", goalOf(out.Goal), err)
	}
	if got := goalOf(empty.read(t, usecase.GetNetWorthInput{Goal: true}, marketPrices).Goal); got != goalOf(out.Goal) {
		t.Errorf("read of an empty ledger: %s", got)
	}
	if got := empty.read(t, usecase.GetNetWorthInput{}, marketPrices).Goal; got != nil {
		t.Errorf("of an empty ledger without asking: %s", goalOf(got))
	}
}
