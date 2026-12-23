package budget

import (
	"context"
	"fmt"
	"time"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

// GetSpendingComparison reads the three months, each with the days that count, and puts them
// beside each other.
func (s *Service) GetSpendingComparison(ctx context.Context, in usecase.GetSpendingComparisonInput) (usecase.GetSpendingComparisonOutput, error) {
	if in.Month.IsZero() {
		return usecase.GetSpendingComparisonOutput{}, model.ErrMonthRequired
	}
	month, today := model.MonthOf(in.Month), s.today()
	from, through, begun := model.SpendingRange(month, month, today)
	if !begun {
		return usecase.GetSpendingComparisonOutput{}, nil
	}
	out := usecase.GetSpendingComparisonOutput{Begun: true, Days: usecase.DayRange{From: from, To: through}}
	out.LastMonth.From, out.LastMonth.To = model.ComparableDays(month, month.AddDate(0, -1, 0), today)
	out.LastYear.From, out.LastYear.To = model.ComparableDays(month, month.AddDate(-1, 0, 0), today)

	var (
		spent  [3][]model.TopLevelSpending
		totals [3]decimal.Decimal
	)
	for i, days := range []usecase.DayRange{out.Days, out.LastMonth, out.LastYear} {
		rows, err := s.budgets.Spending(ctx, repo.SpendingFilter{From: &days.From, To: days.To})
		if err != nil {
			return usecase.GetSpendingComparisonOutput{}, fmt.Errorf("get what was spent from %s to %s: %w",
				days.From.Format(time.DateOnly), days.To.Format(time.DateOnly), err)
		}
		spent[i], totals[i] = model.TopLevelSpendingOfMonth(days.From, rows)
	}

	out.Total = compared(totals[0], totals[1], totals[2])
	for _, c := range model.CompareSpending(spent[0], spent[1], spent[2]) {
		out.Categories = append(out.Categories, usecase.ComparedCategory{
			CategoryID: c.CategoryID, ComparedSpending: compared(c.Amount, c.LastMonth, c.LastYear),
		})
	}
	return out, nil
}

func compared(amount, lastMonth, lastYear decimal.Decimal) usecase.ComparedSpending {
	return usecase.ComparedSpending{
		Amount: amount, LastMonth: lastMonth, SinceLastMonth: amount.Sub(lastMonth), LastYear: lastYear, SinceLastYear: amount.Sub(lastYear),
	}
}
