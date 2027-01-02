// Package bookkeeping implements the ledger as a model works it for the owner: noting
// transactions by the names of things, with the owner's words kept in the inbox, and
// listing, confirming, discarding and voiding those noted so. The rules of a transaction
// are the ledger's; this package turns names into ids and fills in exchange rates.
package bookkeeping

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	catalogusecase "github.com/maxjkfc/maxos/app/catalog/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// Service implements the use cases of the bookkeeping port.
type Service struct{ d Deps }

var (
	_ usecase.NoteExpense           = (*Service)(nil)
	_ usecase.NoteIncome            = (*Service)(nil)
	_ usecase.NoteTransfer          = (*Service)(nil)
	_ usecase.NoteExchange          = (*Service)(nil)
	_ usecase.NoteDealing           = (*Service)(nil)
	_ usecase.NoteReward            = (*Service)(nil)
	_ usecase.VoidNotedTransaction  = (*Service)(nil)
	_ usecase.FindTransactions      = (*Service)(nil)
	_ usecase.ListNotedDrafts       = (*Service)(nil)
	_ usecase.ConfirmNotedDrafts    = (*Service)(nil)
	_ usecase.DiscardNotedDraft     = (*Service)(nil)
	_ usecase.GetBookkeepingContext = (*Service)(nil)
)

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
	ids := make([]uuid.UUID, len(page.Transactions))
	for i, t := range page.Transactions {
		out.Drafts[i], ids[i] = dir.named(t), t.ID
	}
	links, err := s.d.Rules.FollowOns(ctx, ids)
	if err != nil {
		return usecase.ListNotedDraftsOutput{}, fmt.Errorf("look up what the rules noted: %w", err)
	}
	for _, l := range links {
		if i := slices.Index(ids, l.TransactionID); i >= 0 {
			out.Drafts[i].Follows, out.Drafts[i].FollowKind = &l.OriginID, string(l.What)
		}
	}
	return out, nil
}

// left is whether a transaction is one to leave alone: one that was not noted, while the
// import that recorded it is in use. Once the owner has retired the import nothing is.
// The ledger is asked only for one that was not noted.
func (s *Service) left(ctx context.Context, t usecase.Transaction) (bool, error) {
	if t.InboxItemID != nil {
		return false, nil
	}
	retired, err := s.d.GetImportRetirement.GetImportRetirement(ctx)
	return retired == nil, err
}

// kept is a *NotRecordableError for a transaction of an import that nothing could record
// again once it is gone: one of an instalment plan, which goes whole through its origin,
// and an opening balance. The tools record neither.
func kept(t usecase.Transaction) error {
	switch {
	case t.InboxItemID != nil:
		return nil
	case t.PlanID != nil:
		return &usecase.NotRecordableError{ID: t.ID, What: "part of an instalment plan"}
	case t.Kind == string(model.KindOpening):
		return &usecase.NotRecordableError{ID: t.ID, What: "an opening balance"}
	}
	return nil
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
		left := false
		if err == nil {
			left, err = s.left(ctx, t)
		}
		switch {
		case err != nil:
			problems = append(problems, err)
		case left:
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
	// What a rule noted with a draft is confirmed with it, while it is a draft still.
	with, err := s.followers(ctx, drafts)
	if err != nil {
		return usecase.ConfirmNotedDraftsOutput{}, err
	}
	var also []uuid.UUID
	for _, id := range with {
		t, err := s.d.GetTransaction.GetTransaction(ctx, id)
		if err != nil {
			return usecase.ConfirmNotedDraftsOutput{}, err
		}
		if t.Status == string(model.StatusDraft) {
			drafts, also = append(drafts, id), append(also, id)
		}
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
	for _, id := range also {
		out.With = append(out.With, dir.named(byID[id]))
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
	if left, err := s.left(ctx, t); err != nil || left {
		if err == nil {
			err = &usecase.NotNotedError{ID: id}
		}
		return false, err
	}
	if err := kept(t); err != nil {
		return false, err
	}
	// What a rule noted with it goes first, so that none is left without it; one that
	// was confirmed since stays. A transaction that is no draft is left to the ledger to
	// refuse, with what came with it untouched.
	if t.Status == string(model.StatusDraft) {
		with, err := s.followers(ctx, []uuid.UUID{id})
		if err != nil {
			return false, err
		}
		for _, f := range with {
			if err := s.d.Discard.DiscardDraft(ctx, f); err != nil && !errors.Is(err, model.ErrNotFound) && !errors.Is(err, model.ErrNotDraft) {
				return false, err
			}
		}
	}
	err = s.d.Discard.DiscardDraft(ctx, id)
	if errors.Is(err, model.ErrNotFound) {
		return false, nil // another call discarded it in between
	}
	return err == nil, err
}

// VoidNotedTransaction voids the transaction. The ledger refuses one that is a draft.
func (s *Service) VoidNotedTransaction(ctx context.Context, id uuid.UUID) (usecase.VoidNotedTransactionOutput, error) {
	t, err := s.d.GetTransaction.GetTransaction(ctx, id)
	if err != nil {
		return usecase.VoidNotedTransactionOutput{}, err
	}
	if left, err := s.left(ctx, t); err != nil || left {
		if err == nil {
			err = &usecase.NotNotedError{ID: id}
		}
		return usecase.VoidNotedTransactionOutput{}, err
	}
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.VoidNotedTransactionOutput{}, err
	}
	if t.Status != string(model.StatusVoid) {
		if err := kept(t); err != nil {
			return usecase.VoidNotedTransactionOutput{}, err
		}
	}
	if t.Status == string(model.StatusVoid) {
		return usecase.VoidNotedTransactionOutput{Transaction: dir.named(t), AlreadyVoid: true}, nil
	}
	voided, err := s.d.Void.VoidTransaction(ctx, id)
	if errors.Is(err, model.ErrNotConfirmed) {
		// It is a draft, or another call voided it in between.
		if t, getErr := s.d.GetTransaction.GetTransaction(ctx, id); getErr == nil && t.Status == string(model.StatusVoid) {
			return usecase.VoidNotedTransactionOutput{Transaction: dir.named(t), AlreadyVoid: true}, nil
		}
	}
	if err != nil {
		return usecase.VoidNotedTransactionOutput{}, err
	}
	return usecase.VoidNotedTransactionOutput{Transaction: dir.named(voided)}, nil
}

// FindTransactions turns the names into ids and lists what the ledger finds.
func (s *Service) FindTransactions(ctx context.Context, in usecase.FindTransactionsInput) (usecase.FindTransactionsOutput, error) {
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.FindTransactionsOutput{}, err
	}
	var look lookUp
	filter := usecase.ListTransactionsInput{
		Status:    in.Status,
		Kind:      in.Kind,
		From:      in.From,
		To:        in.To,
		AccountID: look.optionalOfAny("account", in.Account, dir.accounts),
		PartyID:   look.optionalOfAny("party", in.Party, dir.parties),
		ProjectID: look.optionalOfAny("project", in.Project, dir.projects),
		AreaID:    look.optionalOfAny("area", in.Area, dir.areas),

		CategoryID: look.optionalOfAny("expense category", in.Category, dir.expenseCategories),
		Limit:      in.Limit,
		Offset:     in.Offset,
	}
	if err := look.err(); err != nil {
		return usecase.FindTransactionsOutput{}, err
	}
	page, err := s.d.ListTransactions.ListTransactions(ctx, filter)
	if err != nil {
		return usecase.FindTransactionsOutput{}, err
	}
	out := usecase.FindTransactionsOutput{HasMore: page.HasMore, Transactions: make([]usecase.NamedTransaction, len(page.Transactions))}
	for i, t := range page.Transactions {
		out.Transactions[i] = dir.named(t)
	}
	return out, nil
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
	charges, err := s.namedCharges(ctx, dir)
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
		IncomeCategories:  inUse(dir.incomeCategories),
		Currencies:        inUse(dir.currencies),
		OtherInstruments:  []string{},
		Areas:             inUse(dir.areas),
		Parties:           inUse(dir.parties),
		Tags:              inUse(dir.tags),
		ChargesDue:        charges.Due,
	}
	slices.Sort(out.ExpenseCategories)
	slices.Sort(out.IncomeCategories)
	for _, i := range dir.instrumentList {
		if i.ArchivedAt == nil && !i.IsCurrency {
			out.OtherInstruments = append(out.OtherInstruments, i.Code)
		}
	}
	for _, a := range dir.accountList {
		if a.ArchivedAt == nil {
			out.Accounts = append(out.Accounts, usecase.BookkeepingAccount{Name: a.Name, Kind: a.Kind, Currencies: currencies[a.ID]})
		}
	}
	for _, p := range dir.projectList {
		if p.ArchivedAt == nil {
			project := usecase.BookkeepingProject{Name: p.Name, ActiveToday: activeOn(p.ActivePeriod, out.Today)}
			if p.ActivePeriod != nil {
				project.ActiveFrom, project.ActiveTo = &p.ActivePeriod.From, &p.ActivePeriod.To
			}
			if p.DefaultAreaID != nil {
				if area := nameOf(*p.DefaultAreaID, dir.areas); slices.Contains(out.Areas, area) {
					project.DefaultArea = area
				}
			}
			out.Projects = append(out.Projects, project)
		}
	}
	return out, nil
}

// activeOn reports whether the day is in the period, both ends included.
func activeOn(p *catalogusecase.Period, day time.Time) bool {
	return p != nil && !day.Before(model.DateOf(p.From)) && !day.After(model.DateOf(p.To))
}
