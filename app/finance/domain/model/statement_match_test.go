package model_test

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

func movements(quantity string, days ...int) []model.Movement {
	out := make([]model.Movement, len(days))
	for i, d := range days {
		out[i] = model.Movement{On: time.Date(2026, 10, d, 0, 0, 0, 0, time.UTC), InstrumentID: dollarID, Quantity: decimal.RequireFromString(quantity)}
	}
	return out
}

func TestMatchMovements(t *testing.T) {
	for name, tt := range map[string]struct {
		lines, entries []model.Movement
		want           []int
	}{
		"each to its own day":                {movements("-30", 5, 6, 7), movements("-30", 7, 5, 6), []int{1, 2, 0}},
		"one of a pair is missing":           {movements("-30", 5, 5), movements("-30", 5), []int{-1, 0}},
		"as many as there can be":            {movements("-30", 5, 8), movements("-30", 2, 5), []int{0, 1}},
		"three days apart":                   {movements("-30", 5), movements("-30", 8), []int{0}},
		"four days apart":                    {movements("-30", 5), movements("-30", 9), []int{-1}},
		"trailing zeros":                     {movements("-30.00", 5), movements("-30", 5), []int{0}},
		"a payment is no charge":             {movements("30", 5), movements("-30", 5), []int{-1}},
		"nothing recorded":                   {movements("-30", 5), nil, []int{-1}},
		"the nearest, when there are others": {movements("-30", 6), movements("-30", 4, 7, 9), []int{1}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := model.MatchMovements(tt.lines, tt.entries, 3); !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
	other := movements("-30", 5)
	other[0].InstrumentID = coinID
	if got := model.MatchMovements(movements("-30", 5), other, 3); got[0] != -1 {
		t.Error("another currency matched")
	}
}

// TestMatchMovementsIsTheBest compares with trying every way to pair them.
func TestMatchMovementsIsTheBest(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	some := func() []model.Movement {
		days := make([]int, random.IntN(6))
		for i := range days {
			days[i] = 1 + random.IntN(12)
		}
		return movements("-30", days...)
	}
	for range 500 {
		lines, entries := some(), some()
		var try func(l int, used []bool) (pairs, days int)
		try = func(l int, used []bool) (int, int) {
			if l == len(lines) {
				return 0, 0
			}
			pairs, days := try(l+1, used)
			for e := range entries {
				apart := model.DaysApart(lines[l].On, entries[e].On)
				if used[e] || apart > 3 {
					continue
				}
				used[e] = true
				p, d := try(l+1, used)
				used[e] = false
				if p+1 > pairs || p+1 == pairs && d+apart < days {
					pairs, days = p+1, d+apart
				}
			}
			return pairs, days
		}
		wantPairs, wantDays := try(0, make([]bool, len(entries)))

		pairs, days, seen := 0, 0, map[int]bool{}
		for l, e := range model.MatchMovements(lines, entries, 3) {
			if e < 0 {
				continue
			}
			if seen[e] {
				t.Fatalf("entry %d is paired twice", e)
			}
			seen[e] = true
			pairs, days = pairs+1, days+model.DaysApart(lines[l].On, entries[e].On)
		}
		if pairs != wantPairs || days != wantDays {
			t.Fatalf("%v with %v: %d pairs %d days apart, want %d and %d", lines, entries, pairs, days, wantPairs, wantDays)
		}
	}
}
