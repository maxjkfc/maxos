package model_test

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

func TestTheDaysAMonthIsComparedWith(t *testing.T) {
	on := func(s string) time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for _, tt := range []struct{ name, month, other, today, through string }{
		{"the month under way ends on the same day", "2026-11-01", "2026-10-01", "2026-11-14", "2026-10-14"},
		{"a shorter month ends on its last day", "2027-03-01", "2027-02-01", "2027-03-30", "2027-02-28"},
		{"the last day of a short month is the whole of a longer one", "2027-02-01", "2027-01-01", "2027-02-28", "2027-01-31"},
		{"the 28th of February of a leap year is not its last", "2028-02-01", "2027-02-01", "2028-02-28", "2027-02-28"},
		{"a month that is over is compared with the whole", "2026-10-01", "2025-10-01", "2026-11-14", "2025-10-31"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			from, through := model.ComparableDays(on(tt.month), on(tt.other), on(tt.today))
			if !from.Equal(on(tt.other)) || !through.Equal(on(tt.through)) {
				t.Errorf("%s to %s, want %s to %s", from, through, tt.other, tt.through)
			}
		})
	}
}

func TestABudgetIsAheadOfTimeOnlyWhileItsMonthIsUnderWay(t *testing.T) {
	month := time.Date(2026, time.November, 1, 0, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name        string
		today       time.Time
		spent       string
		begun, days int
		ahead       bool
	}{
		{"half of it by the 15th of 30 is with the time", month.AddDate(0, 0, 14), "500", 15, 30, false},
		{"more than half is ahead", month.AddDate(0, 0, 14), "500.01", 15, 30, true},
		{"the last day", month.AddDate(0, 0, 29), "999", 30, 30, false},
		{"over", month.AddDate(0, 2, 0), "2000", 30, 30, false},
		{"to come", month.AddDate(0, 0, -1), "1", 0, 30, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			begun, days := model.MonthProgress(month, tt.today)
			if begun != tt.begun || days != tt.days {
				t.Errorf("%d of %d days, want %d of %d", begun, days, tt.begun, tt.days)
			}
			if got := model.AheadOfTime(decimal.RequireFromString(tt.spent), decimal.NewFromInt(1000), begun, days); got != tt.ahead {
				t.Errorf("ahead = %v, want %v", got, tt.ahead)
			}
		})
	}
	if model.AheadOfTime(decimal.NewFromInt(1), decimal.Zero, 1, 30) {
		t.Error("a budget of nothing is ahead of time")
	}
}
