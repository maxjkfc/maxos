package networth

import (
	"cmp"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// lived are the months that are over and in which something was earned or spent, oldest
// first: those that tell how the owner lives. The month that today is in is not over, and a
// month with nothing is one that the ledger does not have. Neither does it have all of the
// month that it begins in, when its first day, which is first, is after the 1st.
func lived(months []usecase.NetWorthMonth, today, first time.Time) []usecase.NetWorthMonth {
	var out []usecase.NetWorthMonth
	for _, m := range months {
		begun := m.Month.Equal(model.MonthOf(first)) && first.Day() > 1
		if model.LastDayOf(m.Month).Before(today) && !begun && earningsOf(m).Any() {
			out = append(out, m)
		}
	}
	return out
}

func earningsOf(m usecase.NetWorthMonth) model.Earnings {
	return model.Earnings{Income: m.Income, Rewards: m.Rewards, Expense: m.Expense}
}

// savings adds up the months that were lived.
func savings(months []usecase.NetWorthMonth) *usecase.NetWorthSavings {
	if len(months) == 0 {
		return nil
	}
	var all model.Earnings
	for _, m := range months {
		all = all.Plus(earningsOf(m))
	}
	s := &usecase.NetWorthSavings{
		Months: len(months), From: months[0].Month, To: months[len(months)-1].Month,
		Income: all.Income, Rewards: all.Rewards, Earned: all.Income.Add(all.Rewards), Expense: all.Expense, Saved: all.Saved(),
	}
	if rate, ok := all.SavingRate(); ok {
		s.Rate = &rate
	}
	return s
}

// reserve is how long what the accounts hold of currencies, those that are loans aside, would
// pay for a month as the latest months that were lived cost. Without the rate of a currency
// that is held there is none, and the codes of those are returned.
func (b *priceBook) reserve(months []usecase.NetWorthMonth, balances []model.Balance, accounts map[uuid.UUID]model.Account, today time.Time) (*usecase.NetWorthReserve, []string) {
	if len(months) > usecase.MaxReserveMonths {
		months = months[len(months)-usecase.MaxReserveMonths:]
	}
	var spent decimal.Decimal
	for _, m := range months {
		spent = spent.Add(m.Expense)
	}
	if !spent.IsPositive() {
		return nil, nil
	}
	held := make(map[uuid.UUID]decimal.Decimal)
	for _, balance := range balances {
		if b.currency[balance.InstrumentID] && accounts[balance.AccountID].Kind != model.AccountKindLoan {
			held[balance.InstrumentID] = held[balance.InstrumentID].Add(balance.Quantity).Add(balance.UnbilledInstalment)
		}
	}
	r := &usecase.NetWorthReserve{OverMonths: len(months)}
	var without []string
	for id, quantity := range held {
		value, ok := b.Value(id, quantity, today)
		if !ok {
			without = append(without, b.codes[id])
		}
		r.AtHand = r.AtHand.Add(value)
	}
	if len(without) > 0 {
		slices.SortFunc(without, cmp.Compare)
		return nil, without
	}
	n := decimal.NewFromInt(int64(len(months)))
	r.MonthlyExpense = spent.DivRound(n, b.places)
	if r.AtHand.IsPositive() {
		r.Months = r.AtHand.Mul(n).DivRound(spent, 1)
	}
	return r, nil
}
