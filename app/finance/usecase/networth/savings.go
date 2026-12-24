package networth

import (
	"time"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// lived are the months that are over and in which something was earned or spent, oldest
// first: those that tell how the owner lives. The month that today is in is not over, and a
// month with nothing is one that the ledger does not have.
func lived(months []usecase.NetWorthMonth, today time.Time) []usecase.NetWorthMonth {
	var out []usecase.NetWorthMonth
	for _, m := range months {
		if model.LastDayOf(m.Month).Before(today) && earningsOf(m).Any() {
			out = append(out, m)
		}
	}
	return out
}

func earningsOf(m usecase.NetWorthMonth) model.Earnings {
	return model.Earnings{Income: m.Income, Rewards: m.Rewards, Expense: m.Expense}
}

// savings adds up the months that were lived.
func savings(months []usecase.NetWorthMonth, today time.Time) *usecase.NetWorthSavings {
	months = lived(months, today)
	if len(months) == 0 {
		return nil
	}
	var all model.Earnings
	for _, m := range months {
		all = all.Plus(earningsOf(m))
	}
	s := &usecase.NetWorthSavings{
		Months: len(months), From: months[0].Month, To: months[len(months)-1].Month,
		Income: all.Income, Rewards: all.Rewards, Expense: all.Expense, Saved: all.Saved(),
	}
	if rate, ok := all.SavingRate(); ok {
		s.Rate = &rate
	}
	return s
}

// reserve is how long what the accounts hold of currencies would pay for a month as the
// latest months that were lived cost.
func (b *priceBook) reserve(months []usecase.NetWorthMonth, lines []usecase.NetWorthLine, today time.Time) *usecase.NetWorthReserve {
	months = lived(months, today)
	if len(months) > usecase.MaxReserveMonths {
		months = months[len(months)-usecase.MaxReserveMonths:]
	}
	var spent decimal.Decimal
	for _, m := range months {
		spent = spent.Add(m.Expense)
	}
	if !spent.IsPositive() {
		return nil
	}
	r := &usecase.NetWorthReserve{OverMonths: len(months), MonthlyExpense: spent.DivRound(decimal.NewFromInt(int64(len(months))), b.places)}
	for _, l := range lines {
		if !b.currency[l.InstrumentID] {
			continue
		}
		value, ok := b.Value(l.InstrumentID, l.Held.Add(l.Unbilled), today)
		if !ok {
			return nil
		}
		r.AtHand = r.AtHand.Add(value)
	}
	if r.AtHand.IsPositive() {
		r.Months = r.AtHand.DivRound(r.MonthlyExpense, 1)
	}
	return r
}
