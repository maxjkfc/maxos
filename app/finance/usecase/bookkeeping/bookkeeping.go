// Package bookkeeping implements the ledger as a model works it for the owner: noting
// an expense by the names of things, with the owner's words kept in the inbox, and
// listing, confirming and discarding the drafts noted so. The rules of a transaction
// are the ledger's; this package turns names into ids and fills in exchange rates.
package bookkeeping

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	catalogusecase "github.com/maxjkfc/maxos/app/catalog/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	inboxusecase "github.com/maxjkfc/maxos/app/inbox/usecase/port/in/usecase"
)

// maxRateAge is how old a rate may be for the day it is used on. The longest holidays
// of the market are shorter.
const maxRateAge = 14 * 24 * time.Hour

// Service implements the use cases of the bookkeeping port.
type Service struct{ d Deps }

var (
	_ usecase.NoteExpense           = (*Service)(nil)
	_ usecase.ListNotedDrafts       = (*Service)(nil)
	_ usecase.ConfirmNotedDrafts    = (*Service)(nil)
	_ usecase.DiscardNotedDraft     = (*Service)(nil)
	_ usecase.GetBookkeepingContext = (*Service)(nil)
)

// NoteExpense keeps the words first, so that they are there whatever becomes of the
// expense. A key that has recorded a transaction is answered with it before anything
// else is looked at, so that a repeated call needs neither the names nor the rate.
func (s *Service) NoteExpense(ctx context.Context, in usecase.NoteExpenseInput) (usecase.NoteExpenseOutput, error) {
	key, err := model.NormalizeIdempotencyKey(in.IdempotencyKey)
	if err != nil {
		return usecase.NoteExpenseOutput{}, err
	}
	if err := checkTexts(in); err != nil {
		return usecase.NoteExpenseOutput{}, err
	}
	item, err := s.d.Capture.Capture(ctx, inboxusecase.CaptureInput{
		Source: in.Source, Actor: in.Actor, IdempotencyKey: key, Text: in.Words,
	})
	if err != nil {
		return usecase.NoteExpenseOutput{}, fmt.Errorf("keep the words in the inbox: %w", err)
	}
	if item.Text != strings.TrimSpace(in.Words) {
		return usecase.NoteExpenseOutput{}, model.ErrWordsDiffer
	}
	if in.Unreadable != nil {
		return usecase.NoteExpenseOutput{}, in.Unreadable
	}
	// Made from the item, so that it is the key of no other transaction, such as one of
	// an import, whatever key the caller chose.
	key = "inbox:" + item.ID.String()

	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.NoteExpenseOutput{}, err
	}
	recorded, err := s.d.Transactions.GetByIdempotencyKey(ctx, key)
	if err == nil {
		out, err := s.d.GetTransaction.GetTransaction(ctx, recorded.ID)
		if err != nil {
			return usecase.NoteExpenseOutput{}, err
		}
		return usecase.NoteExpenseOutput{Transaction: dir.named(out), Duplicate: true}, nil
	}
	if !errors.Is(err, model.ErrNotFound) {
		return usecase.NoteExpenseOutput{}, fmt.Errorf("look up the idempotency key: %w", err)
	}

	expense, err := dir.expense(in)
	if err != nil {
		return usecase.NoteExpenseOutput{}, err
	}
	expense.IdempotencyKey = key
	expense.InboxItemID = &item.ID
	used, err := s.fillBaseAmounts(ctx, dir, &expense)
	if err != nil {
		return usecase.NoteExpenseOutput{}, err
	}
	out, err := s.d.RecordExpense.RecordExpense(ctx, expense)
	if err != nil {
		return usecase.NoteExpenseOutput{}, err
	}
	if out.Duplicate {
		used = nil
	}
	return usecase.NoteExpenseOutput{Transaction: dir.named(out.Transaction), Duplicate: out.Duplicate, Rate: used}, nil
}

// checkTexts refuses what the inbox or the database would, with an error that says so.
func checkTexts(in usecase.NoteExpenseInput) error {
	switch n := utf8.RuneCountInString(strings.TrimSpace(in.Words)); {
	case n == 0:
		return model.ErrWordsEmpty
	case n > inboxusecase.MaxTextRunes:
		return fmt.Errorf("%w: %d characters, and %d are allowed", model.ErrWordsTooLong, n, inboxusecase.MaxTextRunes)
	}
	texts := []string{in.Words, in.Description, in.Merchant}
	for _, l := range in.Lines {
		texts = append(texts, l.Memo)
	}
	for _, sh := range in.Shares {
		texts = append(texts, sh.Memo)
	}
	if slices.ContainsFunc(texts, func(t string) bool { return strings.ContainsRune(t, 0) }) {
		return model.ErrTextHasNUL
	}
	return nil
}

// expense turns the names into ids. It reports every name that is no good at once.
func (dir *directory) expense(in usecase.NoteExpenseInput) (usecase.RecordExpenseInput, error) {
	var problems []error
	lookUp := func(what, name string, entries []entry) uuid.UUID {
		id, err := find(what, name, entries)
		if err != nil {
			problems = append(problems, err)
		}
		return id
	}
	optional := func(what, name string, entries []entry) *uuid.UUID {
		if strings.TrimSpace(name) == "" {
			return nil
		}
		return new(lookUp(what, name, entries))
	}

	out := usecase.RecordExpenseInput{
		RecordDetails: usecase.RecordDetails{
			OccurredOn:  in.OccurredOn,
			Description: in.Description,
			Merchant:    in.Merchant,
			ProjectID:   optional("project", in.Project, dir.projects),
			NoProject:   in.NoProject,
			AreaID:      optional("area", in.Area, dir.areas),
		},
		AccountID:     optional("account", in.Account, dir.accounts),
		PaidByPartyID: optional("party", in.PaidBy, dir.parties),
		InstrumentID:  lookUp("currency", in.Currency, dir.instruments),
	}
	for _, tag := range in.Tags {
		out.TagIDs = append(out.TagIDs, lookUp("tag", tag, dir.tags))
	}
	for _, l := range in.Lines {
		out.Lines = append(out.Lines, usecase.CategoryLine{
			CategoryID: lookUp("expense category", l.Category, dir.expenseCategories),
			Amount:     l.Amount,
			BaseAmount: l.BaseAmount,
			Discount:   l.Discount,
			Memo:       l.Memo,
		})
	}
	for _, sh := range in.Shares {
		out.Shares = append(out.Shares, usecase.Share{
			PartyID: lookUp("party", sh.Party, dir.parties), Amount: sh.Amount, Memo: sh.Memo,
		})
	}
	return out, errors.Join(problems...)
}

// fillBaseAmounts works out the amounts in the base currency that the lines lack, from
// the rate of the day of the expense, or of today for one that is still to come. It
// returns the rate, nil when none was needed.
func (s *Service) fillBaseAmounts(ctx context.Context, dir *directory, in *usecase.RecordExpenseInput) (*usecase.UsedRate, error) {
	lacks := func(l usecase.CategoryLine) bool { return l.BaseAmount == nil }
	if in.InstrumentID == model.BaseCurrencyID || in.OccurredOn.IsZero() || !slices.ContainsFunc(in.Lines, lacks) {
		return nil, nil
	}
	day := model.DateOf(in.OccurredOn)
	if today := model.DateOf(s.d.Clock.Now()); day.After(today) {
		day = today
	}
	paidIn := nameOf(in.InstrumentID, dir.instruments)
	currency := paidIn // whose rate it takes
	if currency == "USDT" {
		// The central bank has no rate of it, and the import takes it for a dollar too.
		currency = "USD"
	}
	r, err := s.d.Rates.Rate(ctx, currency, day)
	if err == nil && day.Sub(r.On) > maxRateAge {
		err = fmt.Errorf("the last one is of %s", r.On.Format(time.DateOnly))
	}
	if err != nil {
		return nil, &usecase.RateUnavailableError{Currency: currency, Day: day, Err: err}
	}

	decimals := dir.decimals(model.BaseCurrencyID)
	for i, l := range in.Lines {
		if !lacks(l) {
			continue
		}
		base := l.Amount.Mul(r.Value).Round(decimals)
		if l.Amount.IsPositive() && base.IsZero() {
			return nil, fmt.Errorf("line %d: %w: %s %s is worth less than the ledger can hold", i+1, model.ErrBaseAmountNotPositive, l.Amount, paidIn)
		}
		in.Lines[i].BaseAmount = &base
	}
	return &usecase.UsedRate{Currency: currency, Value: r.Value, On: r.On}, nil
}

// decimals returns how many decimal places the instrument has.
func (dir *directory) decimals(id uuid.UUID) int32 {
	for _, i := range dir.instrumentList {
		if i.ID == id {
			return int32(i.Decimals)
		}
	}
	return 0
}

// ListNotedDrafts lists the drafts that have an inbox item.
func (s *Service) ListNotedDrafts(ctx context.Context, in usecase.ListNotedDraftsInput) (usecase.ListNotedDraftsOutput, error) {
	page, err := s.d.ListTransactions.ListTransactions(ctx, usecase.ListTransactionsInput{
		Status: string(model.StatusDraft), FromInbox: true, ExcludePlanPeriods: true, Limit: in.Limit, Offset: in.Offset,
	})
	if err != nil {
		return usecase.ListNotedDraftsOutput{}, err
	}
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.ListNotedDraftsOutput{}, err
	}
	out := usecase.ListNotedDraftsOutput{HasMore: page.HasMore, Drafts: make([]usecase.NamedTransaction, len(page.Transactions))}
	for i, t := range page.Transactions {
		out.Drafts[i] = dir.named(t)
	}
	return out, nil
}

// ConfirmNotedDrafts looks at every transaction before it confirms any. One that
// another call confirms in between makes the ledger refuse them all, and asking again
// finds it confirmed.
func (s *Service) ConfirmNotedDrafts(ctx context.Context, ids []uuid.UUID) (usecase.ConfirmNotedDraftsOutput, error) {
	if len(ids) == 0 {
		return usecase.ConfirmNotedDraftsOutput{}, model.ErrNoTransactions
	}
	var (
		order    []uuid.UUID
		drafts   []uuid.UUID
		problems []error
		byID     = make(map[uuid.UUID]usecase.Transaction, len(ids))
		out      usecase.ConfirmNotedDraftsOutput
	)
	for _, id := range ids {
		if slices.Contains(order, id) {
			continue
		}
		order = append(order, id)
		t, err := s.d.GetTransaction.GetTransaction(ctx, id)
		switch {
		case err != nil:
			problems = append(problems, err)
		case t.InboxItemID == nil:
			problems = append(problems, &usecase.NotNotedError{ID: id})
		case t.Status == string(model.StatusConfirmed):
			byID[id] = t
			out.AlreadyConfirmed++
		default:
			drafts = append(drafts, id)
		}
	}
	if len(problems) > 0 {
		return usecase.ConfirmNotedDraftsOutput{}, errors.Join(problems...)
	}
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.ConfirmNotedDraftsOutput{}, err
	}
	if len(drafts) > 0 {
		confirmed, err := s.d.Confirm.ConfirmTransactions(ctx, usecase.ConfirmTransactionsInput{IDs: drafts})
		if err != nil {
			return usecase.ConfirmNotedDraftsOutput{}, err
		}
		for _, t := range confirmed.Transactions {
			byID[t.ID] = t
		}
	}
	for _, id := range order {
		out.Transactions = append(out.Transactions, dir.named(byID[id]))
	}
	return out, nil
}

// DiscardNotedDraft deletes the draft. The ledger refuses one that is confirmed.
func (s *Service) DiscardNotedDraft(ctx context.Context, id uuid.UUID) (bool, error) {
	t, err := s.d.GetTransaction.GetTransaction(ctx, id)
	if errors.Is(err, model.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if t.InboxItemID == nil {
		return false, &usecase.NotNotedError{ID: id}
	}
	err = s.d.Discard.DiscardDraft(ctx, id)
	if errors.Is(err, model.ErrNotFound) {
		return false, nil // another call discarded it in between
	}
	return err == nil, err
}

// GetBookkeepingContext lists the names. The currencies of an account are those it has
// a confirmed balance in, a balance of zero included.
func (s *Service) GetBookkeepingContext(ctx context.Context) (usecase.BookkeepingContext, error) {
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.BookkeepingContext{}, err
	}
	balances, err := s.d.GetBalances.GetBalances(ctx, usecase.GetBalancesInput{})
	if err != nil {
		return usecase.BookkeepingContext{}, err
	}
	currencies := make(map[uuid.UUID][]string)
	for _, b := range balances.Balances {
		currencies[b.AccountID] = append(currencies[b.AccountID], nameOf(b.InstrumentID, dir.instruments))
	}

	out := usecase.BookkeepingContext{
		Today:             model.DateOf(s.d.Clock.Now()),
		ExpenseCategories: inUse(dir.expenseCategories),
		Currencies:        inUse(dir.instruments),
		Areas:             inUse(dir.areas),
		Parties:           inUse(dir.parties),
		Tags:              inUse(dir.tags),
	}
	slices.Sort(out.ExpenseCategories)
	for _, a := range dir.accountList {
		if a.ArchivedAt == nil {
			out.Accounts = append(out.Accounts, usecase.BookkeepingAccount{Name: a.Name, Kind: a.Kind, Currencies: currencies[a.ID]})
		}
	}
	for _, p := range dir.projectList {
		if p.ArchivedAt == nil {
			out.Projects = append(out.Projects, usecase.BookkeepingProject{Name: p.Name, ActiveToday: activeOn(p.ActivePeriod, out.Today)})
		}
	}
	return out, nil
}

// activeOn reports whether the day is in the period, both ends included.
func activeOn(p *catalogusecase.Period, day time.Time) bool {
	return p != nil && !day.Before(model.DateOf(p.From)) && !day.After(model.DateOf(p.To))
}
