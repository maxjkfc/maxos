package networth

import (
	"context"
	"errors"
	"fmt"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// goal compares the goal, when there is one, with the net worth of today, and with what was
// saved in a month lately.
func (s *Service) goal(ctx context.Context, out *usecase.GetNetWorthOutput, places int32) error {
	g, err := s.goals.Get(ctx)
	if errors.Is(err, model.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get the goal: %w", err)
	}
	goal := &usecase.NetWorthGoal{Amount: g.Amount, ReachBy: g.ReachBy}
	if sv := out.Savings; sv != nil {
		goal.MonthlySaved = new(sv.Saved.DivRound(decimal.NewFromInt(int64(sv.Months)), places))
	}
	p := g.Progress(out.Total, goal.MonthlySaved, out.Day, places)
	goal.Left, goal.Percent, goal.Reached, goal.Late = p.Left, p.Percent, p.Reached, p.Late
	goal.MonthsToGo, goal.MonthsLeft, goal.NeededMonthly = p.MonthsToGo, p.MonthsLeft, p.NeededMonthly
	if p.MonthsToGo != nil {
		goal.ExpectedIn = new(model.MonthOf(out.Day).AddDate(0, *p.MonthsToGo, 0))
	}
	out.Goal = goal
	return nil
}

// SetGoal stores the goal, or takes it away, and says how far the net worth is from it.
func (s *Service) SetGoal(ctx context.Context, in usecase.SetGoalInput) (usecase.SetGoalOutput, error) {
	today := model.DateOf(s.clock.Now())
	if in.Amount == nil {
		// Taking away what is not there is done: asking again after a failure is safe.
		if err := s.goals.Delete(ctx); err != nil && !errors.Is(err, model.ErrNotFound) {
			return usecase.SetGoalOutput{}, fmt.Errorf("take the goal away: %w", err)
		}
	} else {
		g, err := model.NewGoal(*in.Amount, in.ReachBy)
		if err != nil {
			return usecase.SetGoalOutput{}, err
		}
		base, err := s.instruments.Get(ctx, model.BaseCurrencyID)
		if err != nil {
			return usecase.SetGoalOutput{}, fmt.Errorf("get the base currency: %w", err)
		}
		if err := base.CheckQuantity(g.Amount); err != nil {
			return usecase.SetGoalOutput{}, err
		}
		if g.ReachBy != nil && !g.ReachBy.After(today) {
			return usecase.SetGoalOutput{}, usecase.ErrGoalDayPast
		}
		if err := s.goals.Set(ctx, g); err != nil {
			return usecase.SetGoalOutput{}, fmt.Errorf("set the goal: %w", err)
		}
	}
	worth, err := s.GetNetWorth(ctx, usecase.GetNetWorthInput{Goal: true})
	if err != nil {
		return usecase.SetGoalOutput{}, err
	}
	out := usecase.SetGoalOutput{Total: worth.Total, Goal: worth.Goal}
	for _, l := range worth.Lines {
		if l.Value == nil {
			out.Without = append(out.Without, l.Code)
		}
	}
	return out, nil
}
