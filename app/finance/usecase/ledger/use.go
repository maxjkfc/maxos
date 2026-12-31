package ledger

import (
	"context"
	"fmt"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// GetUse counts the transactions of the last model.UseDays days, today included.
func (s *Service) GetUse(ctx context.Context) (usecase.GetUseOutput, error) {
	today := s.today()
	use, err := s.transactions.Use(ctx, today.AddDate(0, 0, 1-model.UseDays), today)
	if err != nil {
		return usecase.GetUseOutput{}, fmt.Errorf("get the use: %w", err)
	}
	return usecase.GetUseOutput{Accounts: use.Accounts, Categories: use.Categories}, nil
}
