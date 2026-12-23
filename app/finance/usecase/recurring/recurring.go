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

func (s *Service) yearAgo() time.Time { return s.today().AddDate(-1, 0, 0) }

// SaveRecurringCharge implements usecase.SaveRecurringCharge.
func (s *Service) SaveRecurringCharge(ctx context.Context, in usecase.SaveRecurringChargeInput) (usecase.RecurringCharge, error) {
	paidIn, err := s.instruments.Get(ctx, in.InstrumentID)
	if err != nil {
		return usecase.RecurringCharge{}, fmt.Errorf("instrument %s: %w", in.InstrumentID, err)
	}
	c, err := model.NewRecurringCharge(model.RecurringCharge{
		Name: in.Name, AccountID: in.AccountID, InstrumentID: in.InstrumentID, CategoryID: in.CategoryID, AreaID: in.AreaID,
		Amount: in.Amount, EveryMonths: in.EveryMonths, StartsOn: in.FirstDue, EndsOn: in.LastDue,
	}, paidIn)
	if err != nil {
		return usecase.RecurringCharge{}, err
	}
	if c.EndsOn != nil && c.EndsOn.Before(c.StartsOn) {
		return usecase.RecurringCharge{}, model.ErrDateRangeReversed
	}
	all, err := s.charges.List(ctx)
	if err != nil {
		return usecase.RecurringCharge{}, err
	}
	c.ID = uuid.Must(uuid.NewV7())
	started := false
	if i := slices.IndexFunc(all, func(o model.RecurringCharge) bool { return fold(o.Name) == fold(c.Name) }); i >= 0 {
		c.ID, started = all[i].ID, all[i].StartsOn.Equal(c.StartsOn)
		if err := s.prepareChange(ctx, c); err != nil {
			return usecase.RecurringCharge{}, err
		}
	}
	if !started && c.StartsOn.Before(s.yearAgo()) {
		return usecase.RecurringCharge{}, usecase.ErrFirstDueTooOld
	}
	if err := s.charges.Save(ctx, c); err != nil {
		return usecase.RecurringCharge{}, fmt.Errorf("save the recurring charge %q: %w", c.Name, err)
	}
	return toCharge(c, s.today()), nil
}

// prepareChange refuses a change to c that would leave out a day that is due. It settles the
// days that are recorded, which were only worked out so far, with the charge as it was: with
// another amount or account they would not be found again. That is so whatever becomes of the
// change.
func (s *Service) prepareChange(ctx context.Context, c model.RecurringCharge) error {
	now, err := s.GetRecurringCharges(ctx)
	if err != nil {
		return err
	}
	days := c.DueUpTo(now.Today)
	var dropped []string
	for _, d := range now.Due {
		if d.ChargeID == c.ID && !slices.ContainsFunc(days, d.DueOn.Equal) {
			dropped = append(dropped, d.DueOn.Format(time.DateOnly))
		}
	}
	if len(dropped) > 0 {
		return fmt.Errorf("%w: %s", usecase.ErrDueDaysDropped, strings.Join(dropped, ", "))
	}
	for _, r := range now.Recorded {
		if r.ChargeID != c.ID || r.TransactionID == nil {
			continue
		}
		if _, err := s.SettleRecurringCharge(ctx, usecase.SettleRecurringChargeInput{ChargeID: c.ID, DueOn: r.DueOn, TransactionID: r.TransactionID}); err != nil {
			return fmt.Errorf("settle %s of the recurring charge %q: %w", r.DueOn.Format(time.DateOnly), c.Name, err)
		}
	}
	return nil
}

// StopRecurringCharge implements usecase.StopRecurringCharge.
func (s *Service) StopRecurringCharge(ctx context.Context, id uuid.UUID) (usecase.RecurringCharge, error) {
	c, err := s.charge(ctx, id)
	if err != nil {
		return usecase.RecurringCharge{}, err
	}
	end := s.today()
	if !slices.ContainsFunc(c.DueUpTo(end), end.Equal) {
		end = end.AddDate(0, 0, -1)
	}
	if c.EndsOn == nil || c.EndsOn.After(end) {
		c.EndsOn = &end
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
	return chargeOf(id, all)
}

func chargeOf(id uuid.UUID, all []model.RecurringCharge) (model.RecurringCharge, error) {
	i := slices.IndexFunc(all, func(c model.RecurringCharge) bool { return c.ID == id })
	if i < 0 {
		return model.RecurringCharge{}, fmt.Errorf("recurring charge %s: %w", id, model.ErrNotFound)
	}
	return all[i], nil
}

// fallsDue reports whether the day that was settled is still one of its charge.
func fallsDue(all []model.RecurringCharge, s model.RecurringSettled, today time.Time) bool {
	c, err := chargeOf(s.ChargeID, all)
	return err == nil && slices.ContainsFunc(c.DueUpTo(today), s.DueOn.Equal)
}

// SettleRecurringCharge implements usecase.SettleRecurringCharge.
func (s *Service) SettleRecurringCharge(ctx context.Context, in usecase.SettleRecurringChargeInput) (*usecase.Transaction, error) {
	all, err := s.charges.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the recurring charges: %w", err)
	}
	c, err := chargeOf(in.ChargeID, all)
	if err != nil {
		return nil, err
	}
	due, days := model.DateOf(in.DueOn), c.DueUpTo(s.today())
	if !slices.ContainsFunc(days, due.Equal) {
		return nil, fmt.Errorf("%w: %s, %s", usecase.ErrChargeNotDue, c.Name, due.Format(time.DateOnly))
	}
	if in.TransactionID != nil {
		t, err := s.transaction.GetTransaction(ctx, *in.TransactionID)
		if err != nil {
			return nil, err
		}
		if t.Kind != string(model.KindExpense) || t.Status == string(model.StatusVoid) {
			return nil, fmt.Errorf("%w: transaction %s", usecase.ErrNotTheExpense, t.ID)
		}
	}
	settled, err := s.charges.Settled(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the settled charges: %w", err)
	}
	var before *usecase.Transaction
	for _, was := range settled {
		switch {
		case was.TransactionID == nil:
		case was.ChargeID == c.ID && was.DueOn.Equal(due) && !was.Void && (in.TransactionID == nil || *in.TransactionID != *was.TransactionID):
			t, err := s.transaction.GetTransaction(ctx, *was.TransactionID)
			if err != nil {
				return nil, err
			}
			before = &t
		case in.TransactionID != nil && *in.TransactionID == *was.TransactionID && !fallsDue(all, was, s.today()):
			// It was of a day that is none any more, since that charge was changed or stopped.
			if err := s.charges.Unsettle(ctx, was.ChargeID, was.DueOn); err != nil {
				return nil, err
			}
		}
	}
	err = s.charges.Settle(ctx, model.RecurringSettled{ChargeID: c.ID, DueOn: due, TransactionID: in.TransactionID})
	if errors.Is(err, model.ErrAlreadyExists) {
		return nil, fmt.Errorf("%w: transaction %s", usecase.ErrNotTheExpense, in.TransactionID)
	}
	if err != nil {
		return nil, err
	}
	return before, nil
}

// expense is an expense that no charge is, on a day that is due. Its quantity is what it took
// of the account. was is the charge that it was settled for on a day that is none any more:
// it is surely no other one, though it may be.
type expense struct {
	usecase.Transaction
	accountID  uuid.UUID
	instrument uuid.UUID
	quantity   decimal.Decimal
	taken      bool
	was        *uuid.UUID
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
			if j := slices.IndexFunc(settled, func(s model.RecurringSettled) bool { return s.ChargeID == c.ID && s.DueOn.Equal(day) }); j >= 0 && !settled[j].Void {
				out.Recorded = append(out.Recorded, usecase.RecordedCharge{ChargeID: c.ID, DueOn: day, TransactionID: settled[j].TransactionID})
				continue
			}
			if day.Before(s.yearAgo()) {
				continue
			}
			open[i] = append(open[i], usecase.DueCharge{ChargeID: c.ID, DueOn: day})
			if day.Before(first) {
				first = day
			}
		}
	}
	if slices.ContainsFunc(open, func(d []usecase.DueCharge) bool { return len(d) > 0 }) {
		expenses, err := s.expenses(ctx, first.AddDate(0, 0, -usecase.MaybeDays), charges, settled)
		if err != nil {
			return usecase.GetRecurringChargesOutput{}, err
		}
		// All expenses that have the name of a charge go before any that does not, and all that
		// are sure before any that may be.
		for _, is := range []func(expense, model.RecurringCharge) bool{
			func(e expense, c model.RecurringCharge) bool {
				return named(e, c) && (c.Amount == nil || model.AboutEqual(*c.Amount, e.quantity))
			},
			func(e expense, c model.RecurringCharge) bool {
				return c.Amount != nil && e.quantity.Equal(*c.Amount) && e.accountID == c.AccountID && e.isFor(c.CategoryID) &&
					!slices.ContainsFunc(charges, func(o model.RecurringCharge) bool { return o.ID != c.ID && named(e, o) })
			},
		} {
			for i, c := range charges {
				var recorded []usecase.RecordedCharge
				open[i], recorded = match(c, open[i], expenses, is)
				out.Recorded = append(out.Recorded, recorded...)
			}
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
func (s *Service) expenses(ctx context.Context, from time.Time, charges []model.RecurringCharge, settled []model.RecurringSettled) ([]expense, error) {
	known := make(map[uuid.UUID]model.RecurringSettled, len(settled))
	for _, r := range settled {
		if r.TransactionID != nil {
			known[*r.TransactionID] = r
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
			if t.Status == string(model.StatusVoid) {
				continue
			}
			var was *uuid.UUID
			if r, ok := known[t.ID]; ok {
				if fallsDue(charges, r, s.today()) {
					continue
				}
				was = &r.ChargeID
			}
			for _, p := range t.Postings {
				if p.AccountID != nil && p.Book == string(model.BookAccount) {
					out = append(out, expense{Transaction: t, accountID: *p.AccountID, instrument: p.InstrumentID, quantity: p.Quantity.Neg(), was: was})
					break
				}
			}
		}
		if !page.HasMore {
			return out, nil
		}
	}
}

// match takes the expenses that are the charge, and returns what is still open and what is not.
func match(c model.RecurringCharge, open []usecase.DueCharge, expenses []expense, is func(expense, model.RecurringCharge) bool) ([]usecase.DueCharge, []usecase.RecordedCharge) {
	// What is left of a movement is its day.
	var days, entries []model.Movement
	var indexes []int
	for _, due := range open {
		days = append(days, model.Movement{On: due.DueOn})
	}
	for i, e := range expenses {
		if !e.taken && (e.was == nil || *e.was == c.ID) && e.instrument == c.InstrumentID && is(e, c) {
			entries, indexes = append(entries, model.Movement{On: e.OccurredOn}), append(indexes, i)
		}
	}
	var left []usecase.DueCharge
	var recorded []usecase.RecordedCharge
	for i, j := range model.MatchMovements(days, entries, usecase.MatchDays) {
		if j < 0 {
			left = append(left, open[i])
			continue
		}
		e := &expenses[indexes[j]]
		e.taken = true
		recorded = append(recorded, usecase.RecordedCharge{ChargeID: c.ID, DueOn: open[i].DueOn, TransactionID: &e.ID})
	}
	return left, recorded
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
		Amount: c.Amount, EveryMonths: c.EveryMonths, FirstDue: c.StartsOn, EndsOn: c.EndsOn,
	}
	if next, ok := c.NextDueAfter(today); ok {
		out.NextDue = &next
	}
	return out
}
