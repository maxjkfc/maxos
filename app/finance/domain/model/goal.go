package model

import (
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

// ErrGoalNotPositive is returned for a goal of nothing or less.
var ErrGoalNotPositive = errors.New("the goal must be greater than zero")

// Goal is what the owner wants the net worth to reach, in the base currency, and the day they
// want it reached by, which is nil when they name none.
type Goal struct {
	Amount  decimal.Decimal
	ReachBy *time.Time
}

// NewGoal returns the goal, whose amount must be above nothing.
func NewGoal(amount decimal.Decimal, reachBy *time.Time) (Goal, error) {
	if !amount.IsPositive() {
		return Goal{}, ErrGoalNotPositive
	}
	if reachBy != nil {
		reachBy = new(DateOf(*reachBy))
	}
	return Goal{Amount: amount, ReachBy: reachBy}, nil
}

// GoalProgress is how far the net worth is from a goal.
type GoalProgress struct {
	// Left is what is missing, and nothing once it is reached. Percent is how many hundredths
	// of the goal the net worth is, to one place: below nothing for a net worth that is.
	Left, Percent decimal.Decimal
	Reached       bool
	// MonthsToGo is how many more months of saving as much as lately it takes: nil once it is
	// reached, and when nothing is saved in a month or it is not known.
	MonthsToGo *int
	// MonthsLeft is how many months there are until the one of ReachBy, that one counted and
	// the one of today not, and at least one; NeededMonthly is what has to be saved in each of
	// them. Both are nil without a ReachBy, and once it is reached. Late tells that the day
	// has passed.
	MonthsLeft    *int
	NeededMonthly *decimal.Decimal
	Late          bool
}

// Progress compares the goal with the net worth of today. monthlySaved is what was saved in a
// month on average lately, nil when that is not known: it says nothing of what investments
// gain or lose, so the months to go are as if those stood still. places are those of the base
// currency.
func (g Goal) Progress(worth decimal.Decimal, monthlySaved *decimal.Decimal, today time.Time, places int32) GoalProgress {
	p := GoalProgress{Left: decimal.Max(g.Amount.Sub(worth), decimal.Zero), Reached: worth.GreaterThanOrEqual(g.Amount)}
	p.Percent = worth.Shift(2).DivRound(g.Amount, 1)
	if g.ReachBy != nil {
		p.Late = g.ReachBy.Before(today)
	}
	if p.Reached {
		return p
	}
	if monthlySaved != nil && monthlySaved.IsPositive() {
		p.MonthsToGo = new(int(p.Left.Div(*monthlySaved).Ceil().IntPart()))
	}
	if g.ReachBy != nil {
		months := (g.ReachBy.Year()-today.Year())*12 + int(g.ReachBy.Month()) - int(today.Month())
		p.MonthsLeft = new(max(months, 1))
		p.NeededMonthly = new(p.Left.DivRound(decimal.NewFromInt(int64(*p.MonthsLeft)), places))
	}
	return p
}
