package usecase

import (
	"context"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// GetRewards returns what each account was given in rewards in each year: the base amounts
// of the confirmed rewards of days that are not after today. A year is that of the day the
// reward was given on.
type GetRewards interface {
	GetRewards(ctx context.Context) (GetRewardsOutput, error)
}

// GetRewardsOutput holds the years that have a reward, the latest first.
type GetRewardsOutput struct {
	Years []RewardYear
}

// RewardYear is the rewards of a year, in the base currency.
type RewardYear struct {
	Year  int
	Total decimal.Decimal
	// Accounts are those that were given something, the archived ones too, the largest
	// amount first.
	Accounts []AccountReward
}

// AccountReward is what an account was given in the year.
type AccountReward struct {
	AccountID uuid.UUID
	Amount    decimal.Decimal
}
