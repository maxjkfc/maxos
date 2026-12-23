package model

import (
	"bytes"
	"cmp"
	"slices"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// RewardRow is what an account was given in rewards in a year, in the base currency.
type RewardRow struct {
	Year      int
	AccountID uuid.UUID
	Amount    decimal.Decimal
}

// RewardYear is the rewards of a year: the Rows are of that year only, one for each
// account, and Total is what they add up to.
type RewardYear struct {
	Year  int
	Total decimal.Decimal
	Rows  []RewardRow
}

// RewardsByYear puts the rows, which have one for each year and account, under their years:
// the latest year first, and the largest amount first in it, then by account id.
func RewardsByYear(rows []RewardRow) []RewardYear {
	rows = slices.Clone(rows)
	slices.SortFunc(rows, func(a, b RewardRow) int {
		return cmp.Or(cmp.Compare(b.Year, a.Year), b.Amount.Cmp(a.Amount), bytes.Compare(a.AccountID[:], b.AccountID[:]))
	})
	var years []RewardYear
	for _, row := range rows {
		if len(years) == 0 || years[len(years)-1].Year != row.Year {
			years = append(years, RewardYear{Year: row.Year})
		}
		y := &years[len(years)-1]
		y.Total = y.Total.Add(row.Amount)
		y.Rows = append(y.Rows, row)
	}
	return years
}
