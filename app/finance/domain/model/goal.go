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

// MaxMonthsToGo is the most months that a goal is said to be away: beyond a hundred years it
// is not said how long.
const MaxMonthsToGo = 1200

// GoalProgress is how far the net worth is from a goal.
type GoalProgress struct {
	// Left is what is missing, and nothing once it is reached. Percent is how many hundredths
	// of the goal the net worth is, to one place, and below nothing for a net worth that is:
	// rounded down until it is reached, so that it is not a hundred before that.
	Left, Percent decimal.Decimal
	Reached       bool
	// MonthsToGo is how many more months of saving as much as lately it takes: nil once it is
	// reached, when nothing is saved in a month or it is not known, and when it would be more
	// than MaxMonthsToGo.
	MonthsToGo *int
	// MonthsLeft is how many months there are after the one of today until the one of ReachBy,
	// that one counted: nothing when it is the one of today. NeededMonthly is what has to be
	// saved in each of them, or in this one when there is none after it, rounded up. Both are
	// nil without a ReachBy, once it is reached, and once its day has passed, which Late
	// tells, of a goal that is not reached.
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
	if p.Reached {
		p.Percent = worth.Shift(2).DivRound(g.Amount, 1)
		return p
	}
	p.Percent = worth.Shift(2).Div(g.Amount).RoundFloor(1)
	if monthlySaved != nil && monthlySaved.IsPositive() {
		if months := p.Left.Div(*monthlySaved).Ceil(); months.LessThanOrEqual(decimal.NewFromInt(MaxMonthsToGo)) {
			p.MonthsToGo = new(int(months.IntPart()))
		}
	}
	switch {
	case g.ReachBy == nil:
	case g.ReachBy.Before(today):
		p.Late = true
	default:
		months := (g.ReachBy.Year()-today.Year())*12 + int(g.ReachBy.Month()) - int(today.Month())
		p.MonthsLeft = &months
		p.NeededMonthly = new(p.Left.Div(decimal.NewFromInt(int64(max(months, 1)))).RoundCeil(places))
	}
	return p
}
