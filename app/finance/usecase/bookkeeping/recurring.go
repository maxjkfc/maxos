package bookkeeping

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

var (
	_ usecase.SetNamedCharge    = (*Service)(nil)
	_ usecase.StopNamedCharge   = (*Service)(nil)
	_ usecase.GetNamedCharges   = (*Service)(nil)
	_ usecase.RecordCharge      = (*Service)(nil)
	_ usecase.SettleNamedCharge = (*Service)(nil)
)

// SetNamedCharge looks the names up and saves the charge.
func (s *Service) SetNamedCharge(ctx context.Context, in usecase.SetNamedChargeInput) (usecase.NamedCharge, error) {
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.NamedCharge{}, err
	}
	var look lookUp
	charge := usecase.SaveRecurringChargeInput{
		Name:         in.Name,
		AccountID:    look.id("account", in.Account, dir.accounts),
		InstrumentID: look.id("currency", in.Currency, dir.currencies),
		CategoryID:   look.id("expense category", in.Category, dir.expenseCategories),
		AreaID:       look.optional("area", in.Area, dir.areas),
		Amount:       in.Amount, EveryMonths: in.EveryMonths, FirstDue: in.FirstDue, LastDue: in.LastDue,
	}
	if err := look.err(); err != nil {
		return usecase.NamedCharge{}, err
	}
	saved, err := s.d.SaveRecurringCharge.SaveRecurringCharge(ctx, charge)
	if err != nil {
		return usecase.NamedCharge{}, err
	}
	return dir.charge(saved), nil
}

// StopNamedCharge finds the charge and stops it.
func (s *Service) StopNamedCharge(ctx context.Context, name string) (usecase.NamedCharge, error) {
	all, err := s.d.GetRecurringCharges.GetRecurringCharges(ctx)
	if err != nil {
		return usecase.NamedCharge{}, err
	}
	c, err := chargeOf(name, all.Charges)
	if err != nil {
		return usecase.NamedCharge{}, err
	}
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.NamedCharge{}, err
	}
	stopped, err := s.d.StopRecurringCharge.StopRecurringCharge(ctx, c.ID)
	if err != nil {
		return usecase.NamedCharge{}, err
	}
	return dir.charge(stopped), nil
}

// GetNamedCharges puts names to the charges.
func (s *Service) GetNamedCharges(ctx context.Context) (usecase.NamedCharges, error) {
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.NamedCharges{}, err
	}
	return s.namedCharges(ctx, dir)
}

func (s *Service) namedCharges(ctx context.Context, dir *directory) (usecase.NamedCharges, error) {
	all, err := s.d.GetRecurringCharges.GetRecurringCharges(ctx)
	if err != nil {
		return usecase.NamedCharges{}, err
	}
	var out usecase.NamedCharges
	byID := make(map[uuid.UUID]usecase.NamedCharge, len(all.Charges))
	for _, c := range all.Charges {
		byID[c.ID] = dir.charge(c)
		out.Charges = append(out.Charges, byID[c.ID])
	}
	for _, d := range all.Due {
		c := byID[d.ChargeID]
		due := usecase.NamedDue{Name: c.Name, DueOn: d.DueOn, Currency: c.Currency, Amount: c.Amount}
		for _, t := range d.Maybe {
			due.Maybe = append(due.Maybe, dir.named(t))
		}
		out.Due = append(out.Due, due)
	}
	for _, a := range all.PerMonth {
		out.PerMonth = append(out.PerMonth, usecase.NamedAmount{Currency: nameOf(a.InstrumentID, dir.instruments), Amount: a.Amount})
	}
	return out, nil
}

// maxAttempts is how often a charge of one day can be recorded, voided or discarded, and
// recorded again.
const maxAttempts = 20

// RecordCharge notes the expense and settles the charge with it. The key of the note is made
// of the charge and the day, so that a call that is repeated, or that comes between the two,
// makes no second draft; the key of one that was voided or discarded is followed by another.
func (s *Service) RecordCharge(ctx context.Context, in usecase.RecordChargeInput) (usecase.NoteOutput, error) {
	all, err := s.d.GetRecurringCharges.GetRecurringCharges(ctx)
	if err != nil {
		return usecase.NoteOutput{}, err
	}
	c, err := chargeOf(in.Name, all.Charges)
	if err != nil {
		return usecase.NoteOutput{}, err
	}
	day := model.DateOf(in.DueOn)
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.NoteOutput{}, err
	}
	if i := slices.IndexFunc(all.Recorded, func(r usecase.RecordedCharge) bool { return r.ChargeID == c.ID && r.DueOn.Equal(day) }); i >= 0 {
		id := all.Recorded[i].TransactionID
		if id == nil {
			return usecase.NoteOutput{}, usecase.ErrChargeSettled
		}
		t, err := s.d.GetTransaction.GetTransaction(ctx, *id)
		if err != nil {
			return usecase.NoteOutput{}, err
		}
		return usecase.NoteOutput{Transaction: dir.named(t), Duplicate: true}, nil
	}
	i := slices.IndexFunc(all.Due, func(d usecase.DueCharge) bool { return d.ChargeID == c.ID && d.DueOn.Equal(day) })
	if i < 0 {
		return usecase.NoteOutput{}, usecase.ErrChargeNotDue
	}
	due := all.Due[i]
	if i := slices.IndexFunc(due.Maybe, func(t usecase.Transaction) bool { return !slices.Contains(in.Seen, t.ID) }); i >= 0 && !in.NotRecorded {
		return usecase.NoteOutput{}, fmt.Errorf("%w, as transaction %s of %s", usecase.ErrChargeMaybeRecorded,
			due.Maybe[i].ID, due.Maybe[i].OccurredOn.Format(time.DateOnly))
	}
	amount := in.Amount
	if amount == nil {
		amount = c.Amount
	}
	if amount == nil {
		return usecase.NoteOutput{}, usecase.ErrChargeAmountNeeded
	}
	on := in.ChargedOn
	if on.IsZero() {
		on = day
	}
	named := dir.charge(c)
	note := usecase.NoteExpenseInput{
		NoteDetails: usecase.NoteDetails{
			Source: in.Source, Actor: in.Actor,
			// They have to be the same for the same key, and the name may be written another way
			// by the next call.
			Words:      fmt.Sprintf("固定扣款：%s %s", fold(c.Name), day.Format(time.DateOnly)),
			OccurredOn: on, Description: c.Name, NoProject: true, Area: named.Area,
		},
		Account: named.Account, Currency: named.Currency, Foreign: in.Foreign,
		Lines: []usecase.NoteLine{{Category: named.Category, Amount: *amount, BaseAmount: in.BaseAmount}},
	}
	key := "recurring:" + c.ID.String() + ":" + day.Format(time.DateOnly)
	var out usecase.NoteOutput
	for n := range maxAttempts {
		note.IdempotencyKey = fmt.Sprintf("%s:%d", key, n+1)
		out, err = s.NoteExpense(ctx, note)
		if !errors.Is(err, model.ErrDiscarded) && (err != nil || out.Transaction.Status != string(model.StatusVoid)) {
			break
		}
	}
	var gone *usecase.UnknownNameError
	if errors.As(err, &gone) {
		return usecase.NoteOutput{}, fmt.Errorf("%w: %v", usecase.ErrChargeOutdated, err)
	}
	if err != nil {
		return usecase.NoteOutput{}, err
	}
	_, err = s.d.SettleRecurringCharge.SettleRecurringCharge(ctx, usecase.SettleRecurringChargeInput{ChargeID: c.ID, DueOn: day, TransactionID: &out.Transaction.ID})
	if err != nil {
		return usecase.NoteOutput{}, err
	}
	return out, nil
}

// SettleNamedCharge finds the charge and settles it.
func (s *Service) SettleNamedCharge(ctx context.Context, name string, dueOn time.Time, transactionID *uuid.UUID) (*usecase.NamedTransaction, error) {
	all, err := s.d.GetRecurringCharges.GetRecurringCharges(ctx)
	if err != nil {
		return nil, err
	}
	c, err := chargeOf(name, all.Charges)
	if err != nil {
		return nil, err
	}
	dir, err := s.directory(ctx)
	if err != nil {
		return nil, err
	}
	before, err := s.d.SettleRecurringCharge.SettleRecurringCharge(ctx, usecase.SettleRecurringChargeInput{ChargeID: c.ID, DueOn: dueOn, TransactionID: transactionID})
	if err != nil || before == nil {
		return nil, err
	}
	return new(dir.named(*before)), nil
}

func chargeOf(name string, charges []usecase.RecurringCharge) (usecase.RecurringCharge, error) {
	i := slices.IndexFunc(charges, func(c usecase.RecurringCharge) bool { return fold(c.Name) == fold(name) })
	if i < 0 {
		return usecase.RecurringCharge{}, fmt.Errorf("%w: %q", usecase.ErrUnknownCharge, name)
	}
	return charges[i], nil
}

func (dir *directory) charge(c usecase.RecurringCharge) usecase.NamedCharge {
	out := usecase.NamedCharge{
		Name: c.Name, Account: nameOf(c.AccountID, dir.accounts), Currency: nameOf(c.InstrumentID, dir.instruments),
		Category: nameOf(c.CategoryID, dir.expenseCategories),
		Amount:   c.Amount, EveryMonths: c.EveryMonths, FirstDue: c.FirstDue, NextDue: c.NextDue, EndsOn: c.EndsOn,
	}
	if c.AreaID != nil {
		out.Area = nameOf(*c.AreaID, dir.areas)
	}
	return out
}
