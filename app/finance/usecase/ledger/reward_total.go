package ledger

import (
	"context"
	"fmt"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// GetRewards reads what the accounts were given up to today, and puts it under its years.
func (s *Service) GetRewards(ctx context.Context) (usecase.GetRewardsOutput, error) {
	rows, err := s.transactions.Rewards(ctx, s.day(nil))
	if err != nil {
		return usecase.GetRewardsOutput{}, fmt.Errorf("get the rewards: %w", err)
	}
	var out usecase.GetRewardsOutput
	for _, y := range model.RewardsByYear(rows) {
		year := usecase.RewardYear{Year: y.Year, Total: y.Total}
		for _, row := range y.Rows {
			year.Accounts = append(year.Accounts, usecase.AccountReward{AccountID: row.AccountID, Amount: row.Amount})
		}
		out.Years = append(out.Years, year)
	}
	return out, nil
}
