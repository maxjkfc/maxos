package model_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

func TestTheDaysARecurringChargeFallsDue(t *testing.T) {
	day := func(s string) time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for name, tt := range map[string]struct {
		starts, ends string
		every        int
		upTo         string
		want, next   string
	}{
		"every month":                    {"2026-09-20", "", 1, "2026-11-20", "2026-09-20 2026-10-20 2026-11-20", "2026-12-20"},
		"not before its first day":       {"2026-11-21", "", 1, "2026-11-20", "", "2026-11-21"},
		"on the last day of a short one": {"2026-12-31", "", 1, "2027-03-31", "2026-12-31 2027-01-31 2027-02-28 2027-03-31", "2027-04-30"},
		"every three months":             {"2026-05-10", "", 3, "2026-11-14", "2026-05-10 2026-08-10 2026-11-10", "2027-02-10"},
		"once a year":                    {"2025-11-10", "", 12, "2026-11-14", "2025-11-10 2026-11-10", "2027-11-10"},
		"up to its last day":             {"2026-09-20", "2026-10-20", 1, "2026-11-30", "2026-09-20 2026-10-20", ""},
		"stopped before it began":        {"2026-12-20", "2026-11-13", 1, "2027-11-30", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			c := model.RecurringCharge{StartsOn: day(tt.starts), EveryMonths: tt.every}
			if tt.ends != "" {
				c.EndsOn = new(day(tt.ends))
			}
			var got []string
			for _, d := range c.DueUpTo(day(tt.upTo)) {
				got = append(got, d.Format(time.DateOnly))
			}
			next := ""
			if d, ok := c.NextDueAfter(day(tt.upTo)); ok {
				next = d.Format(time.DateOnly)
			}
			if s := strings.Join(got, " "); s != tt.want || next != tt.next {
				t.Errorf("due %s, then %s; want %s, then %s", s, next, tt.want, tt.next)
			}
		})
	}
}

func TestARecurringChargeThatCannotBe(t *testing.T) {
	dollar := model.Instrument{Code: "USD", IsCurrency: true, Decimals: 2}
	good := model.RecurringCharge{Name: " Apple One ", EveryMonths: 1, StartsOn: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC), Amount: new(decimal.RequireFromString("3.10"))}
	if c, err := model.NewRecurringCharge(good, dollar); err != nil || c.Name != "Apple One" || c.StartsOn.Hour() != 0 {
		t.Errorf("got %+v, %v", c, err)
	}
	for want, change := range map[error]func(*model.RecurringCharge){
		model.ErrNameEmpty:             func(c *model.RecurringCharge) { c.Name = " " },
		model.ErrTextHasNUL:            func(c *model.RecurringCharge) { c.Name = "a\x00" },
		model.ErrEveryMonthsOutOfRange: func(c *model.RecurringCharge) { c.EveryMonths = 13 },
		model.ErrDateRequired:          func(c *model.RecurringCharge) { c.StartsOn = time.Time{} },
		model.ErrAmountNotPositive:     func(c *model.RecurringCharge) { c.Amount = new(decimal.Zero) },
		model.ErrTooManyDecimals:       func(c *model.RecurringCharge) { c.Amount = new(decimal.RequireFromString("3.101")) },
	} {
		c := good
		change(&c)
		if _, err := model.NewRecurringCharge(c, dollar); !errors.Is(err, want) {
			t.Errorf("got %v, want %v", err, want)
		}
	}
	if _, err := model.NewRecurringCharge(good, model.Instrument{Code: "BTC", Decimals: 8}); !errors.Is(err, model.ErrNotCurrency) {
		t.Errorf("paid in BTC: %v", err)
	}
}
