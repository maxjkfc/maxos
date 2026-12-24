package networth

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

// cashKey is one payment: of a card on the day that a statement is due, or of another account
// on a day, for the recurring charge of the name or, without a name, for the periods of
// plans. A card that has no day to be paid by has one payment without a day for what it owes,
// and one on each day that it is charged after today.
type cashKey struct {
	account uuid.UUID
	day     time.Time
	charge  string
}

// cashPlan gathers the payments to come up to a day.
type cashPlan struct {
	book         *priceBook
	today, until time.Time
	accounts     map[uuid.UUID]model.Account
	payments     map[cashKey]*usecase.CashPayment
	// without are the codes of the currencies that had to be valued and have no rate.
	without map[string]bool
}

// worth is a quantity of a currency at the rate of today, and nothing when it has none.
func (p *cashPlan) worth(instrument uuid.UUID, quantity decimal.Decimal) decimal.Decimal {
	value, ok := p.book.Value(instrument, quantity, p.today)
	if !ok {
		p.without[p.book.codes[instrument]] = true
	}
	return value
}

func (p *cashPlan) at(k cashKey) *usecase.CashPayment {
	if pay, ok := p.payments[k]; ok {
		return pay
	}
	a := p.accounts[k.account]
	pay := &usecase.CashPayment{AccountID: k.account, Account: a.Name, Card: a.Kind == model.AccountKindCard, Charge: k.charge}
	if !k.day.IsZero() {
		pay.DueOn, pay.Late = &k.day, k.day.Before(p.today)
	}
	p.payments[k] = pay
	return pay
}

// paying is the payment that a charge of the account on the day is in, and nil when it is in
// none: a loan is charged without anything being paid, and what is paid after the last day
// is not looked at. A card is paid when the statement that the day is on is due, and one
// that has no such day not before it is charged.
func (p *cashPlan) paying(account uuid.UUID, day time.Time, charge string) *usecase.CashPayment {
	a := p.accounts[account]
	k := cashKey{account: account}
	switch {
	case a.Kind == model.AccountKindLoan:
		return nil
	case a.Kind != model.AccountKindCard:
		k.day, k.charge = day, charge
	case a.ClosingDay != nil && a.PaymentDueDay != nil:
		k.day = model.StatementContaining(*a.ClosingDay, day).DueDate(*a.PaymentDueDay)
	default:
		k.day = day
	}
	if k.day.After(p.until) {
		return nil
	}
	return p.at(k)
}

// GetCashFlow reads the recurring charges, what the net worth reads, with the rates of the
// currencies that the charges are in, the balances and the accounts, and then the statement
// that is open of each card that owes, and the plans that are not finished.
func (s *Service) GetCashFlow(ctx context.Context) (usecase.CashFlow, error) {
	charges, err := s.charges.List(ctx)
	if err != nil {
		return usecase.CashFlow{}, fmt.Errorf("list the recurring charges: %w", err)
	}
	charged := make([]uuid.UUID, len(charges))
	for i, c := range charges {
		charged[i] = c.InstrumentID
	}
	r, err := s.read(ctx, usecase.GetNetWorthInput{}, charged...)
	if err != nil {
		return usecase.CashFlow{}, err
	}
	today, book := r.out.Day, r.book
	if book == nil {
		// Nothing is confirmed, and what is to come may be set all the same.
		moved := make(movedInstruments, len(charged))
		for _, id := range charged {
			moved[id] = true
		}
		if book, err = s.priceBook(ctx, moved, today, today); err != nil {
			return usecase.CashFlow{}, err
		}
	}
	accounts, err := s.accounts.List(ctx, true)
	if err != nil {
		return usecase.CashFlow{}, fmt.Errorf("list the accounts: %w", err)
	}
	balances, err := s.transactions.Balances(ctx, repo.BalanceFilter{Day: today})
	if err != nil {
		return usecase.CashFlow{}, fmt.Errorf("get the balances: %w", err)
	}
	first := model.MonthOf(today)
	p := &cashPlan{
		book: book, today: today, until: model.LastDayOf(first.AddDate(0, usecase.CashFlowMonths-1, 0)),
		accounts: make(map[uuid.UUID]model.Account, len(accounts)), payments: make(map[cashKey]*usecase.CashPayment), without: make(map[string]bool),
	}
	for _, a := range accounts {
		p.accounts[a.ID] = a
	}

	out := usecase.CashFlow{Day: today}
	// billed are the cards that owe and have statements, which say how much of it is due when.
	// credit is what a card holds, which pays what it is charged before an account does.
	billed, credit := make(map[uuid.UUID]bool), make(map[uuid.UUID]decimal.Decimal)
	for _, b := range balances {
		a := p.accounts[b.AccountID]
		switch {
		case !book.currency[b.InstrumentID] || a.Kind == model.AccountKindLoan:
		case a.Kind != model.AccountKindCard:
			out.Cash = out.Cash.Add(p.worth(b.InstrumentID, b.Quantity))
		case !b.Quantity.IsNegative():
			credit[a.ID] = credit[a.ID].Add(p.worth(b.InstrumentID, b.Quantity))
		case a.ClosingDay == nil || a.PaymentDueDay == nil:
			pay := p.at(cashKey{account: a.ID})
			pay.Billed = pay.Billed.Add(p.worth(b.InstrumentID, b.Quantity.Neg()))
		default:
			billed[a.ID] = true
		}
	}
	for _, a := range accounts {
		if !billed[a.ID] {
			continue
		}
		open := model.StatementContaining(*a.ClosingDay, today)
		figures, err := s.transactions.StatementFigures(ctx, a.ID, []model.StatementPeriod{open}, today)
		if err != nil {
			return usecase.CashFlow{}, fmt.Errorf("get the statement of %s: %w", a.ID, err)
		}
		closed := model.StatementContaining(*a.ClosingDay, open.From.AddDate(0, 0, -1))
		for _, f := range figures[0] {
			if !book.currency[f.InstrumentID] {
				continue
			}
			before, since := f.Unpaid()
			if before.IsPositive() {
				pay := p.at(cashKey{account: a.ID, day: closed.DueDate(*a.PaymentDueDay)})
				pay.Billed = pay.Billed.Add(p.worth(f.InstrumentID, before))
			}
			if pay := p.paying(a.ID, today, ""); pay != nil && since.IsPositive() {
				pay.Open = pay.Open.Add(p.worth(f.InstrumentID, since))
			}
		}
	}

	plans, err := s.transactions.InstalmentPlans(ctx, nil, today)
	if err != nil {
		return usecase.CashFlow{}, fmt.Errorf("list the instalment plans: %w", err)
	}
	for _, summary := range plans {
		if summary.Finished() || !book.currency[summary.InstrumentID] || p.accounts[summary.AccountID].Kind == model.AccountKindLoan {
			continue
		}
		plan, err := s.transactions.GetPlan(ctx, summary.PlanID)
		if err != nil {
			return usecase.CashFlow{}, fmt.Errorf("get the instalment plan %s: %w", summary.PlanID, err)
		}
		for _, period := range plan.Periods {
			day := model.DateOf(period.OccurredOn)
			if !day.After(today) {
				continue
			}
			pay := p.paying(summary.AccountID, day, "")
			if pay == nil {
				continue
			}
			for _, posting := range period.Postings {
				if posting.Book == model.BookAccount && posting.AccountID != nil && *posting.AccountID == summary.AccountID {
					pay.Instalments = pay.Instalments.Add(p.worth(posting.InstrumentID, posting.Quantity.Neg()))
				}
			}
		}
	}

	for _, c := range charges {
		for _, day := range c.DueUpTo(p.until) {
			if !day.After(today) {
				continue
			}
			switch pay := p.paying(c.AccountID, day, c.Name); {
			case pay == nil:
			case c.Amount == nil:
				if !slices.Contains(pay.Unknown, c.Name) {
					pay.Unknown = append(pay.Unknown, c.Name)
				}
			default:
				pay.Charges = pay.Charges.Add(p.worth(c.InstrumentID, *c.Amount))
			}
		}
	}

	for _, pay := range p.payments {
		pay.Amount = pay.Billed.Add(pay.Open).Add(pay.Instalments).Add(pay.Charges)
		if !pay.Amount.IsZero() || len(pay.Unknown) > 0 {
			out.Payments = append(out.Payments, *pay)
		}
	}
	day := func(pay usecase.CashPayment) time.Time {
		if pay.DueOn == nil {
			return time.Time{}
		}
		return *pay.DueOn
	}
	slices.SortFunc(out.Payments, func(a, b usecase.CashPayment) int {
		return cmp.Or(day(a).Compare(day(b)), cmp.Compare(a.Account, b.Account), bytes.Compare(a.AccountID[:], b.AccountID[:]), cmp.Compare(a.Charge, b.Charge))
	})

	out.Months = make([]usecase.CashMonth, usecase.CashFlowMonths)
	for i := range out.Months {
		out.Months[i].Month = first.AddDate(0, i, 0)
	}
	out.Left = out.Cash
	for i := range out.Payments {
		pay := &out.Payments[i]
		if held := credit[pay.AccountID]; pay.Card && held.IsPositive() {
			pay.Credit = decimal.Min(held, pay.Amount)
			pay.Amount, credit[pay.AccountID] = pay.Amount.Sub(pay.Credit), held.Sub(pay.Credit)
		}
		out.Due, out.Left = out.Due.Add(pay.Amount), out.Left.Sub(pay.Amount)
		pay.Left = out.Left
		// What is late or has no day is to be paid now.
		m := &out.Months[0]
		if pay.DueOn != nil && !pay.Late {
			m = &out.Months[(pay.DueOn.Year()-first.Year())*12+int(pay.DueOn.Month()-first.Month())]
		}
		if pay.Card {
			m.Cards = m.Cards.Add(pay.Amount)
		} else {
			m.Other = m.Other.Add(pay.Amount)
		}
		m.Due = m.Due.Add(pay.Amount)
	}
	left := out.Cash
	for i := range out.Months {
		left = left.Sub(out.Months[i].Due)
		out.Months[i].Left = left
	}

	reserve, without := book.reserve(r.lived, balances, p.accounts, today)
	for _, code := range without {
		p.without[code] = true
	}
	if reserve != nil {
		var earned decimal.Decimal
		for _, m := range r.lived[len(r.lived)-reserve.OverMonths:] {
			earned = earned.Add(m.Income).Add(m.Rewards)
		}
		avg := &usecase.CashAverage{
			Months: reserve.OverMonths, Earned: earned.DivRound(decimal.NewFromInt(int64(reserve.OverMonths)), book.places),
			Expense: reserve.MonthlyExpense, AtHand: reserve.AtHand,
		}
		avg.Saved = avg.Earned.Sub(avg.Expense)
		out.Average = avg
		for i := 1; i < len(out.Months); i++ {
			out.Months[i].AtHand = new(avg.AtHand.Add(avg.Saved.Mul(decimal.NewFromInt(int64(i)))))
		}
	}
	out.Without = slices.Sorted(maps.Keys(p.without))
	return out, nil
}
