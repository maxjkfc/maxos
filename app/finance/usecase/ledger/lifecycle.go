package ledger

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// ConfirmTransactions confirms the drafts in one database transaction, so that
// it is all or nothing. It checks all of them before it changes any, and when
// some cannot be confirmed the error carries one problem for each of them, so
// that the caller can put them all right at once.
//
// The origin of an instalment plan stands for the whole plan: it is confirmed
// with each of its periods, in the same call (see lockActed). A period given beside
// its origin is covered by it, and confirmed once, with the rest; the id of a
// period whose origin is not given is a problem, ErrPartOfPlan. The output has a
// transaction for each id given, once and in the order given, as it was confirmed:
// a period that was given is in it, and a period of a plan that was given by its
// origin alone is not.
func (s *Service) ConfirmTransactions(ctx context.Context, in usecase.ConfirmTransactionsInput) (usecase.ConfirmTransactionsOutput, error) {
	ids := uniqueIDs(in.IDs)
	if len(ids) == 0 {
		return usecase.ConfirmTransactionsOutput{}, model.ErrNoTransactions
	}

	var out usecase.ConfirmTransactionsOutput
	err := s.tx.WithinTx(ctx, func(ctx context.Context) error {
		acted, problems, err := s.lockActed(ctx, ids)
		if err != nil {
			return err
		}
		confirmed := make([]model.Transaction, 0, len(acted))
		for _, txn := range acted {
			next, err := txn.Confirm()
			if err != nil {
				problems = append(problems, err)
				continue
			}
			confirmed = append(confirmed, next)
		}
		if len(problems) > 0 {
			return errors.Join(problems...)
		}

		stored := make(map[uuid.UUID]model.Transaction, len(confirmed))
		for _, txn := range confirmed {
			next, err := s.transactions.SetStatus(ctx, txn.ID, txn.Status)
			if err != nil {
				return fmt.Errorf("confirm transaction %s: %w", txn.ID, err)
			}
			stored[txn.ID] = next
		}
		out.Transactions = make([]usecase.Transaction, 0, len(ids))
		for _, id := range ids {
			next, ok := stored[id]
			if !ok {
				// lockActed refuses what is not there once the locks are taken, so every id
				// that gets here was confirmed. A transaction that was not is not to be
				// answered with an empty one.
				return fmt.Errorf("transaction %s was not confirmed: %w", id, model.ErrNotFound)
			}
			out.Transactions = append(out.Transactions, toTransaction(next))
		}
		return s.dropPictures(ctx)
	})
	if err != nil {
		return usecase.ConfirmTransactionsOutput{}, err
	}
	return out, nil
}

// DiscardDraft deletes a draft with its postings. Only a draft: a confirmed
// transaction has counted, and a void one is kept as a record. The origin of an
// instalment plan is deleted with each of its periods, or none of them is; the
// periods go first, as they refer to the origin. It is given one id, so the id of
// a period, whose origin cannot be given with it, is ErrPartOfPlan.
func (s *Service) DiscardDraft(ctx context.Context, id uuid.UUID) error {
	return s.tx.WithinTx(ctx, func(ctx context.Context) error {
		acted, problems, err := s.lockActed(ctx, []uuid.UUID{id})
		if err != nil {
			return err
		}
		for _, txn := range acted {
			if err := txn.CheckDiscardable(); err != nil {
				problems = append(problems, err)
			}
		}
		if len(problems) > 0 {
			return errors.Join(problems...)
		}

		for _, periods := range []bool{true, false} {
			for _, txn := range acted {
				if txn.IsPlanPeriod() != periods {
					continue
				}
				if err := s.transactions.Delete(ctx, txn.ID); err != nil {
					return fmt.Errorf("discard transaction %s: %w", txn.ID, err)
				}
			}
		}
		return s.dropPictures(ctx)
	})
}

// dropPictures deletes the pictures whose drafts are all dealt with now.
func (s *Service) dropPictures(ctx context.Context) error {
	if err := s.transactions.DropPictures(ctx); err != nil {
		return fmt.Errorf("delete the pictures of the drafts: %w", err)
	}
	return nil
}

// VoidTransaction voids a confirmed transaction. The origin of an instalment plan
// voids the whole plan, the periods that have fallen due already too, and what is
// returned is the origin. It is given one id, so the id of a period, whose origin
// cannot be given with it, is ErrPartOfPlan.
func (s *Service) VoidTransaction(ctx context.Context, id uuid.UUID) (usecase.Transaction, error) {
	var out usecase.Transaction
	err := s.tx.WithinTx(ctx, func(ctx context.Context) error {
		acted, problems, err := s.lockActed(ctx, []uuid.UUID{id})
		if err != nil {
			return err
		}
		voided := make([]model.Transaction, 0, len(acted))
		for _, txn := range acted {
			next, err := txn.Void()
			if err != nil {
				problems = append(problems, err)
				continue
			}
			voided = append(voided, next)
		}
		if len(problems) > 0 {
			return errors.Join(problems...)
		}

		for _, txn := range voided {
			stored, err := s.transactions.SetStatus(ctx, txn.ID, txn.Status)
			if err != nil {
				return fmt.Errorf("void transaction %s: %w", txn.ID, err)
			}
			if stored.ID == id {
				out = toTransaction(stored)
			}
		}
		return nil
	})
	if err != nil {
		return usecase.Transaction{}, err
	}
	return out, nil
}

// lockActed resolves the ids a call that confirms, discards, voids or reschedules
// was given to the transactions it acts on, and locks them until the database
// transaction ends. They are the transactions the ids name, except that the origin
// of an instalment plan stands for the whole plan: it is acted on with each of its
// periods, and a period that is given beside its origin is one of them, acted on
// once. They are returned as they stand once locked, so that what is checked of
// them is what is written over.
//
// The locks are taken in one order, the same for every call, so that two calls that
// have some of them in common cannot each hold what the other needs next: first
// those that are not periods, the origins of plans and the ordinary transactions,
// in the order of their ids; then, for each plan whose origin is locked, its
// periods, in the order of their ids. Every call on a plan takes the lock of its
// origin first, so the call that holds it is the only one that holds or waits for a
// period of the plan: the locks of the periods are never waited for, and cannot be
// part of a cycle. It is also why the periods are looked up only once their origin
// is locked: a plan can be rescheduled, which puts new periods in the place of the
// old ones, and what the periods are is settled by the lock of the origin; looked
// up before it, they could be gone by the time they are locked.
//
// To tell which of the ids are periods, each is read first without a lock. What
// that read tells cannot change: a transaction is never moved into a plan or out of
// one, nor a period into another plan. What can change is the status, and that a
// draft or a period is deleted; both are looked at again, in what the locks return.
//
// A problem of the request is not an error of the call, and the others are still
// looked at, so that all of them are reported together: an id that is not found,
// and the id of a period whose origin is not among the ids, which is ErrPartOfPlan
// and is not locked, nor acted on: a plan is acted on through its origin.
func (s *Service) lockActed(ctx context.Context, ids []uuid.UUID) (acted []model.Transaction, problems []error, err error) {
	asked := make([]model.Transaction, 0, len(ids))
	origins := make(map[uuid.UUID]bool, len(ids))
	covered := make(map[uuid.UUID][]uuid.UUID, len(ids))
	for _, id := range ids {
		txn, err := s.transactions.Get(ctx, id)
		if errors.Is(err, model.ErrNotFound) {
			problems = append(problems, fmt.Errorf("transaction %s: %w", id, err))
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("get transaction %s: %w", id, err)
		}
		asked = append(asked, txn)
		if txn.IsPlanOrigin() {
			origins[txn.ID] = true
		}
	}

	first := make([]uuid.UUID, 0, len(asked))
	for _, txn := range asked {
		if !txn.IsPlanPeriod() {
			first = append(first, txn.ID)
			continue
		}
		if origins[*txn.PlanID] {
			// Covered by its origin, which is among the ids: it is acted on with the
			// rest of the plan, once. It is covered only if the plan has it once the
			// origin is locked, which is looked at below.
			covered[*txn.PlanID] = append(covered[*txn.PlanID], txn.ID)
			continue
		}
		problems = append(problems, fmt.Errorf("%w: transaction %s is period %d of plan %s, whose origin is not among the ids: give the origin, which acts on all of the plan",
			model.ErrPartOfPlan, txn.ID, *txn.PlanSeq, *txn.PlanID))
	}

	// Every id is in first once: the caller removes the repeats of a request.
	slices.SortFunc(first, byID)
	var plans []uuid.UUID
	for _, id := range first {
		txn, err := s.transactions.GetForUpdate(ctx, id)
		if errors.Is(err, model.ErrNotFound) {
			problems = append(problems, fmt.Errorf("transaction %s: %w", id, err))
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("get transaction %s: %w", id, err)
		}
		acted = append(acted, txn)
		if txn.IsPlanOrigin() {
			plans = append(plans, txn.ID)
		}
	}

	for _, planID := range plans {
		plan, err := s.transactions.GetPlan(ctx, planID)
		if err != nil {
			return nil, nil, fmt.Errorf("get plan %s: %w", planID, err)
		}
		periods := make([]uuid.UUID, len(plan.Periods))
		for i, period := range plan.Periods {
			periods[i] = period.ID
		}
		slices.SortFunc(periods, byID)
		for _, id := range periods {
			txn, err := s.transactions.GetForUpdate(ctx, id)
			if errors.Is(err, model.ErrNotFound) {
				problems = append(problems, fmt.Errorf("transaction %s: %w", id, err))
				continue
			}
			if err != nil {
				return nil, nil, fmt.Errorf("get transaction %s: %w", id, err)
			}
			acted = append(acted, txn)
		}
		// A period that was asked for, as covered by its origin, has to be one of the
		// periods the plan has now that its origin is locked: a reschedule that
		// committed after the read that told it was one has put others in their place,
		// and what was asked for is not there, as it is not for an id that never was.
		for _, id := range covered[planID] {
			if !slices.Contains(periods, id) {
				problems = append(problems, fmt.Errorf("transaction %s: %w", id, model.ErrNotFound))
			}
		}
	}
	return acted, problems, nil
}

// byID orders ids as their bytes are ordered, which is how every call orders what
// it locks.
func byID(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) }

// uniqueIDs returns ids without the repeats, in the order of their first
// appearance.
func uniqueIDs(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]struct{}, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if _, repeat := seen[id]; repeat {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
