// Package recurring implements the use cases of the charges that come back every so many
// months, and works out which of them are still to be recorded. Nothing runs by the clock:
// what is due is worked out when it is asked for.
package recurring

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"go.uber.org/fx"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/clock"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

// Service implements the use cases.
type Service struct {
	charges      repo.RecurringRepo
	instruments  repo.InstrumentRepo
	transactions usecase.ListTransactions
	transaction  usecase.GetTransaction
	clock        clock.Clock
}

// New returns the use cases.
func New(charges repo.RecurringRepo, instruments repo.InstrumentRepo, transactions usecase.ListTransactions, transaction usecase.GetTransaction, clk clock.Clock) *Service {
	return &Service{charges: charges, instruments: instruments, transactions: transactions, transaction: transaction, clock: clk}
}

// Module provides the use cases to the Fx graph, all backed by one Service.
func Module() fx.Option {
	return fx.Provide(fx.Annotate(New,
		fx.As(new(usecase.SaveRecurringCharge)),
		fx.As(new(usecase.StopRecurringCharge)),
		fx.As(new(usecase.GetRecurringCharges)),
		fx.As(new(usecase.SettleRecurringCharge)),
	))
}

func (s *Service) today() time.Time { return model.DateOf(s.clock.Now()) }

// SaveRecurringCharge implements usecase.SaveRecurringCharge.
func (s *Service) SaveRecurringCharge(ctx context.Context, in usecase.SaveRecurringChargeInput) (usecase.RecurringCharge, error) {
	paidIn, err := s.instruments.Get(ctx, in.InstrumentID)
	if err != nil {
		return usecase.RecurringCharge{}, fmt.Errorf("instrument %s: %w", in.InstrumentID, err)
	}
	c, err := model.NewRecurringCharge(model.RecurringCharge{
		Name: in.Name, AccountID: in.AccountID, InstrumentID: in.InstrumentID, CategoryID: in.CategoryID, AreaID: in.AreaID,
		Amount: in.Amount, EveryMonths: in.EveryMonths, StartsOn: in.NextDue, EndsOn: in.LastDue,
	}, paidIn)
	if err != nil {
		return usecase.RecurringCharge{}, err
	}
	if c.EndsOn != nil && c.EndsOn.Before(c.StartsOn) {
		return usecase.RecurringCharge{}, model.ErrDateRangeReversed
	}
	if c.StartsOn.Before(s.today().AddDate(-1, 0, 0)) {
		return usecase.RecurringCharge{}, usecase.ErrFirstDueTooOld
	}
	all, err := s.charges.List(ctx)
	if err != nil {
		return usecase.RecurringCharge{}, err
	}
	c.ID = uuid.Must(uuid.NewV7())
	if i := slices.IndexFunc(all, func(o model.RecurringCharge) bool { return fold(o.Name) == fold(c.Name) }); i >= 0 {
		c.ID = all[i].ID
	}
	if err := s.charges.Save(ctx, c); err != nil {
		return usecase.RecurringCharge{}, fmt.Errorf("save the recurring charge %q: %w", c.Name, err)
	}
	return toCharge(c, s.today()), nil
}

// StopRecurringCharge implements usecase.StopRecurringCharge.
func (s *Service) StopRecurringCharge(ctx context.Context, id uuid.UUID) (usecase.RecurringCharge, error) {
	c, err := s.charge(ctx, id)
	if err != nil {
		return usecase.RecurringCharge{}, err
	}
	yesterday := s.today().AddDate(0, 0, -1)
	if c.EndsOn == nil || c.EndsOn.After(yesterday) {
		c.EndsOn = &yesterday
		if err := s.charges.Save(ctx, c); err != nil {
			return usecase.RecurringCharge{}, fmt.Errorf("stop the recurring charge %q: %w", c.Name, err)
		}
	}
	return toCharge(c, s.today()), nil
}

func (s *Service) charge(ctx context.Context, id uuid.UUID) (model.RecurringCharge, error) {
	all, err := s.charges.List(ctx)
	if err != nil {
		return model.RecurringCharge{}, err
	}
	i := slices.IndexFunc(all, func(c model.RecurringCharge) bool { return c.ID == id })
	if i < 0 {
		return model.RecurringCharge{}, fmt.Errorf("recurring charge %s: %w", id, model.ErrNotFound)
	}
	return all[i], nil
}

// SettleRecurringCharge implements usecase.SettleRecurringCharge.
func (s *Service) SettleRecurringCharge(ctx context.Context, in usecase.SettleRecurringChargeInput) error {
	c, err := s.charge(ctx, in.ChargeID)
	if err != nil {
		return err
	}
	due := model.DateOf(in.DueOn)
	if !slices.ContainsFunc(c.DueUpTo(s.today()), due.Equal) {
		return fmt.Errorf("%w: %s, %s", usecase.ErrChargeNotDue, c.Name, due.Format(time.DateOnly))
	}
	if in.TransactionID != nil {
		t, err := s.transaction.GetTransaction(ctx, *in.TransactionID)
		if err != nil {
			return err
		}
		if t.Kind != string(model.KindExpense) || t.Status == string(model.StatusVoid) {
			return fmt.Errorf("%w: transaction %s", usecase.ErrNotTheExpense, t.ID)
		}
	}
	err = s.charges.Settle(ctx, model.RecurringSettled{ChargeID: c.ID, DueOn: due, TransactionID: in.TransactionID})
	if errors.Is(err, model.ErrAlreadyExists) {
		return fmt.Errorf("%w: transaction %s", usecase.ErrNotTheExpense, in.TransactionID)
	}
	return err
}

// expense is an expense that no charge is yet. Its quantity is what it took of the account.
type expense struct {
	usecase.Transaction
	accountID  uuid.UUID
	instrument uuid.UUID
	quantity   decimal.Decimal
	taken      bool
}

func (e expense) isFor(category uuid.UUID) bool {
	return slices.ContainsFunc(e.Postings, func(p usecase.Posting) bool { return p.CategoryID != nil && *p.CategoryID == category })
}

// GetRecurringCharges implements usecase.GetRecurringCharges.
func (s *Service) GetRecurringCharges(ctx context.Context) (usecase.GetRecurringChargesOutput, error) {
	today := s.today()
	out := usecase.GetRecurringChargesOutput{Today: today}
	charges, err := s.charges.List(ctx)
	if err != nil {
		return usecase.GetRecurringChargesOutput{}, fmt.Errorf("list the recurring charges: %w", err)
	}
	settled, err := s.charges.Settled(ctx)
	if err != nil {
		return usecase.GetRecurringChargesOutput{}, fmt.Errorf("list the settled charges: %w", err)
	}

	open := make([][]usecase.DueCharge, len(charges)) // of each charge
	first := today
	for i, c := range charges {
		for _, day := range c.DueUpTo(today) {
			due := usecase.DueCharge{ChargeID: c.ID, DueOn: day}
			if j := slices.IndexFunc(settled, func(s model.RecurringSettled) bool { return s.ChargeID == c.ID && s.DueOn.Equal(day) }); j >= 0 {
				if !settled[j].Void {
					out.Recorded = append(out.Recorded, usecase.RecordedCharge{ChargeID: c.ID, DueOn: day, TransactionID: settled[j].TransactionID})
					continue
				}
				due.Voided = settled[j].TransactionID
			}
			open[i] = append(open[i], due)
			if day.Before(first) {
				first = day
			}
		}
	}
	if slices.ContainsFunc(open, func(d []usecase.DueCharge) bool { return len(d) > 0 }) {
		expenses, err := s.expenses(ctx, first.AddDate(0, 0, -usecase.MaybeDays), settled)
		if err != nil {
			return usecase.GetRecurringChargesOutput{}, err
		}
		// All that are sure go first, so that none of them is a maybe of another charge.
		for i, c := range charges {
			var recorded []usecase.RecordedCharge
			open[i], recorded = match(c, open[i], expenses)
			out.Recorded = append(out.Recorded, recorded...)
		}
		for i, c := range charges {
			for _, due := range open[i] {
				due.Maybe = maybe(c, due.DueOn, open[i], expenses)
				out.Due = append(out.Due, due)
			}
		}
	}
	slices.SortStableFunc(out.Due, func(a, b usecase.DueCharge) int { return a.DueOn.Compare(b.DueOn) })

	for _, c := range charges {
		charge := toCharge(c, today)
		out.Charges = append(out.Charges, charge)
		if month := c.PerMonth(); month != nil && charge.NextDue != nil {
			i := slices.IndexFunc(out.PerMonth, func(a usecase.InstrumentAmount) bool { return a.InstrumentID == c.InstrumentID })
			if i < 0 {
				i = len(out.PerMonth)
				out.PerMonth = append(out.PerMonth, usecase.InstrumentAmount{InstrumentID: c.InstrumentID})
			}
			out.PerMonth[i].Amount = out.PerMonth[i].Amount.Add(*month)
		}
	}
	for i := range out.PerMonth {
		out.PerMonth[i].Amount = out.PerMonth[i].Amount.Round(2)
	}
	slices.SortStableFunc(out.Charges, func(a, b usecase.RecurringCharge) int {
		ended := func(c usecase.RecurringCharge) int {
			if c.NextDue == nil {
				return 1
			}
			return 0
		}
		return cmp.Compare(ended(a), ended(b))
	})
	return out, nil
}

// expenses reads those from the day on, up to MaybeDays after today, that are no charge yet.
func (s *Service) expenses(ctx context.Context, from time.Time, settled []model.RecurringSettled) ([]expense, error) {
	known := make(map[uuid.UUID]bool, len(settled))
	for _, s := range settled {
		if s.TransactionID != nil {
			known[*s.TransactionID] = true
		}
	}
	to := s.today().AddDate(0, 0, usecase.MaybeDays)
	var out []expense
	for offset := 0; ; offset += usecase.MaxListLimit {
		page, err := s.transactions.ListTransactions(ctx, usecase.ListTransactionsInput{
			Kind: string(model.KindExpense), From: &from, To: &to, Limit: usecase.MaxListLimit, Offset: offset,
		})
		if err != nil {
			return nil, err
		}
		for _, t := range page.Transactions {
			if known[t.ID] || t.Status == string(model.StatusVoid) {
				continue
			}
			for _, p := range t.Postings {
				if p.AccountID != nil && p.Book == string(model.BookAccount) {
					out = append(out, expense{Transaction: t, accountID: *p.AccountID, instrument: p.InstrumentID, quantity: p.Quantity.Neg()})
					break
				}
			}
		}
		if !page.HasMore {
			return out, nil
		}
	}
}

// match takes the expenses that can be nothing but the charge, those of its name first, and
// returns what is still open and what is not.
func match(c model.RecurringCharge, open []usecase.DueCharge, expenses []expense) ([]usecase.DueCharge, []usecase.RecordedCharge) {
	var recorded []usecase.RecordedCharge
	for _, is := range []func(expense) bool{
		func(e expense) bool {
			return named(e, c) && (c.Amount == nil || model.AboutEqual(*c.Amount, e.quantity))
		},
		func(e expense) bool {
			return c.Amount != nil && e.quantity.Equal(*c.Amount) && e.accountID == c.AccountID && e.isFor(c.CategoryID)
		},
	} {
		// What is left of a movement is its day.
		var days, entries []model.Movement
		var indexes []int
		for _, due := range open {
			days = append(days, model.Movement{On: due.DueOn})
		}
		for i, e := range expenses {
			if !e.taken && e.instrument == c.InstrumentID && is(e) {
				entries, indexes = append(entries, model.Movement{On: e.OccurredOn}), append(indexes, i)
			}
		}
		var left []usecase.DueCharge
		for i, j := range model.MatchMovements(days, entries, usecase.MatchDays) {
			if j < 0 {
				left = append(left, open[i])
				continue
			}
			e := &expenses[indexes[j]]
			e.taken = true
			recorded = append(recorded, usecase.RecordedCharge{ChargeID: c.ID, DueOn: open[i].DueOn, TransactionID: &e.ID})
		}
		open = left
	}
	return open, recorded
}

// maybe returns the expenses that may be the charge of the day, each only of the nearest of
// the days that are open.
func maybe(c model.RecurringCharge, day time.Time, open []usecase.DueCharge, expenses []expense) []usecase.Transaction {
	var out []usecase.Transaction
	for _, e := range expenses {
		apart := model.DaysApart(day, e.OccurredOn)
		if e.taken || apart > usecase.MaybeDays ||
			slices.ContainsFunc(open, func(o usecase.DueCharge) bool { return model.DaysApart(o.DueOn, e.OccurredOn) < apart }) {
			continue
		}
		alike := e.accountID == c.AccountID && e.instrument == c.InstrumentID && e.isFor(c.CategoryID) &&
			(c.Amount == nil || model.AboutEqual(*c.Amount, e.quantity))
		if alike || named(e, c) {
			out = append(out, e.Transaction)
		}
	}
	return out
}

// named reports whether the first line of the description, or the merchant, is the name of
// the charge.
func named(e expense, c model.RecurringCharge) bool {
	first, _, _ := strings.Cut(e.Description, "\n")
	return fold(first) == fold(c.Name) || fold(e.Merchant) == fold(c.Name)
}

// fold is a name as it is compared: without spaces, in lower case.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

func toCharge(c model.RecurringCharge, today time.Time) usecase.RecurringCharge {
	out := usecase.RecurringCharge{
		ID: c.ID, Name: c.Name, AccountID: c.AccountID, InstrumentID: c.InstrumentID, CategoryID: c.CategoryID, AreaID: c.AreaID,
		Amount: c.Amount, EveryMonths: c.EveryMonths, EndsOn: c.EndsOn,
	}
	if next, ok := c.NextDueAfter(today); ok {
		out.NextDue = &next
	}
	return out
}
