package model

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// ErrEveryMonthsOutOfRange is returned for a recurring charge that comes back in less than
// one month or more than twelve.
var ErrEveryMonthsOutOfRange = errors.New("a recurring charge comes back every 1 to 12 months")

// RecurringCharge (固定扣款) is an expense that comes back every so many months.
type RecurringCharge struct {
	ID           uuid.UUID
	Name         string
	AccountID    uuid.UUID
	InstrumentID uuid.UUID
	CategoryID   uuid.UUID
	AreaID       *uuid.UUID
	// Amount is nil when it differs every time.
	Amount      *decimal.Decimal
	EveryMonths int
	// StartsOn is the first day it falls due, and EndsOn the last it can; nil when it goes
	// on. An end before the start is a charge that never falls due.
	StartsOn time.Time
	EndsOn   *time.Time
}

// NewRecurringCharge validates a charge that is paid in the instrument, and returns it with
// its name trimmed and its times as days.
func NewRecurringCharge(c RecurringCharge, paidIn Instrument) (RecurringCharge, error) {
	name, err := normalizeName(c.Name)
	if err != nil {
		return RecurringCharge{}, err
	}
	switch {
	case strings.ContainsRune(name, 0):
		return RecurringCharge{}, ErrTextHasNUL
	case c.EveryMonths < 1 || c.EveryMonths > 12:
		return RecurringCharge{}, fmt.Errorf("%w, not %d", ErrEveryMonthsOutOfRange, c.EveryMonths)
	case c.StartsOn.IsZero():
		return RecurringCharge{}, ErrDateRequired
	case !paidIn.IsCurrency:
		return RecurringCharge{}, fmt.Errorf("%w: %s", ErrNotCurrency, paidIn.Code)
	}
	if c.Amount != nil {
		if !c.Amount.IsPositive() {
			return RecurringCharge{}, ErrAmountNotPositive
		}
		if err := paidIn.CheckQuantity(*c.Amount); err != nil {
			return RecurringCharge{}, err
		}
	}
	c.Name, c.StartsOn = name, DateOf(c.StartsOn)
	if c.EndsOn != nil {
		c.EndsOn = new(DateOf(*c.EndsOn))
	}
	return c, nil
}

// DueUpTo returns the days it falls due up to the day, which is one of them when it does,
// oldest first.
func (c RecurringCharge) DueUpTo(day time.Time) []time.Time {
	var days []time.Time
	for due, ok := c.StartsOn, c.lasts(c.StartsOn); ok && !due.After(day); due, ok = c.due(len(days)) {
		days = append(days, due)
	}
	return days
}

// NextDueAfter returns the first day it falls due after the day, and false when it does not.
func (c RecurringCharge) NextDueAfter(day time.Time) (time.Time, bool) {
	return c.due(len(c.DueUpTo(day)))
}

// due returns the nth day it falls due, from 0, and false when it has ended by then.
func (c RecurringCharge) due(n int) (time.Time, bool) {
	day := DateInMonth(MonthOf(c.StartsOn).AddDate(0, n*c.EveryMonths, 0), c.StartsOn.Day())
	return day, c.lasts(day)
}

func (c RecurringCharge) lasts(day time.Time) bool { return c.EndsOn == nil || !day.After(*c.EndsOn) }

// PerMonth is what it comes to in a month, and nil when it differs every time.
func (c RecurringCharge) PerMonth() *decimal.Decimal {
	if c.Amount == nil {
		return nil
	}
	return new(c.Amount.Div(decimal.NewFromInt(int64(c.EveryMonths))))
}

// RecurringSettled is what became of a charge on a day it fell due. TransactionID is nil when
// it was not charged. Void is true when the transaction has been voided since.
type RecurringSettled struct {
	ChargeID      uuid.UUID
	DueOn         time.Time
	TransactionID *uuid.UUID
	Void          bool
}
