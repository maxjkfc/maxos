package model_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

func TestAGoalIsAboveNothing(t *testing.T) {
	for _, amount := range []string{"0", "-1"} {
		if _, err := model.NewGoal(decimal.RequireFromString(amount), nil); !errors.Is(err, model.ErrGoalNotPositive) {
			t.Errorf("a goal of %s: %v", amount, err)
		}
	}
	by := time.Date(2030, time.June, 30, 15, 4, 0, 0, time.FixedZone("TPE", 8*3600))
	g, err := model.NewGoal(decimal.NewFromInt(1), &by)
	if err != nil || !g.ReachBy.Equal(time.Date(2030, time.June, 30, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("a goal by a time of a day: %+v, %v", g, err)
	}
}

func TestHowFarTheNetWorthIsFromAGoal(t *testing.T) {
	today := time.Date(2026, time.November, 14, 0, 0, 0, 0, time.UTC)
	day := func(s string) *time.Time {
		if s == "" {
			return nil
		}
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return &d
	}
	for _, tt := range []struct {
		name, goal, by, worth, saved string
		want                         string // left, percent, reached, months to go, months left, needed, late
	}{
		{"with nothing saved it is not told how long", "1000000", "", "400000", "", "600000 40 false - - - false"},
		{"at what is saved, rounded up to whole months", "1000000", "", "400000", "25000.50", "600000 40 false 24 - - false"},
		{"a month that is begun is a month, and it is not a hundred before it is reached", "1000000", "", "999999.99", "25000", "0.01 99.9 false 1 - - false"},
		{"at a cent a month it is not said how long", "1000000", "", "400000", "0.01", "600000 40 false - - - false"},
		{"a hundred years are said", "1200000", "", "0", "1000", "1200000 0 false 1200 - - false"},
		{"saving nothing never gets there", "1000000", "", "400000", "0", "600000 40 false - - - false"},
		{"nor does spending more than is earned", "1000000", "", "400000", "-500", "600000 40 false - - - false"},
		{"reached", "1000000", "2027-01-01", "1000000", "25000", "0 100 true - - - false"},
		{"more than reached", "1000000", "", "1500000", "25000", "0 150 true - - - false"},
		{"a net worth below nothing", "1000000", "", "-200000", "25000", "1200000 -20 false 48 - - false"},
		// December to June, that one counted: seven months.
		{"by a day: what each of the months until then has to save, rounded up", "1000000", "2027-06-30", "400000", "25000", "600000 40 false 24 7 85714.29 false"},
		{"which three months do not fall short of", "1000000", "2027-02-28", "999900", "", "100 99.9 false - 3 33.34 false"},
		{"by the first day of next month there is one month", "1000000", "2026-12-01", "400000", "", "600000 40 false - 1 600000 false"},
		{"by a day of this month there is none after it, and this one has to save it", "1000000", "2026-11-30", "400000", "", "600000 40 false - 0 600000 false"},
		{"by today", "1000000", "2026-11-14", "400000", "", "600000 40 false - 0 600000 false"},
		{"by a day that has passed there is nothing to be in time for", "1000000", "2026-01-31", "400000", "25000", "600000 40 false 24 - - true"},
		{"reached after its day is not late for anything", "1000000", "2026-01-31", "1000001", "", "0 100 true - - - false"},
	} {
		g, err := model.NewGoal(decimal.RequireFromString(tt.goal), day(tt.by))
		if err != nil {
			t.Fatal(err)
		}
		var saved *decimal.Decimal
		if tt.saved != "" {
			saved = new(decimal.RequireFromString(tt.saved))
		}
		p := g.Progress(decimal.RequireFromString(tt.worth), saved, today, 2)
		months := func(n *int) string {
			if n == nil {
				return "-"
			}
			return fmt.Sprint(*n)
		}
		needed := "-"
		if p.NeededMonthly != nil {
			needed = p.NeededMonthly.String()
		}
		if got := fmt.Sprint(p.Left, " ", p.Percent, " ", p.Reached, " ", months(p.MonthsToGo), " ", months(p.MonthsLeft), " ", needed, " ", p.Late); got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
	}
}
