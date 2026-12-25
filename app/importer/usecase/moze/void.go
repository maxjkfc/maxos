package moze

import (
	"context"
	"errors"
	"slices"

	finance "github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/importer/domain/model"
	"github.com/maxjkfc/maxos/app/importer/usecase/port/in/usecase"
)

// Void voids what the other use cases tell the user to void, and nothing else, and only
// when Expected says so; without it, it says what it would void. Each transaction is
// voided on its own, so a call that stops half way is taken up by the next one: what is
// void is not in the way any more, and is not listed again.
func (a *Importer) Void(ctx context.Context, in usecase.VoidInput) (usecase.VoidOutput, error) {
	var out usecase.VoidOutput
	if err := a.inUse(ctx); err != nil {
		return out, err
	}
	ld, err := a.inputs.load(ctx, in.Files)
	if err != nil {
		return out, err
	}
	plan := ld.plan
	out.Warnings = plan.Warnings
	out.Export = in.Export
	out.First, out.Last = plan.Days()
	st, err := a.openState(ctx, plan)
	var later *usecase.LaterStartError
	if err == nil || errors.As(err, &later) {
		// Before anything else: of what an old export does not have, it does not say
		// whether it is wrong or came later.
		if after := st.after(plan); len(after) > 0 {
			if in.AfterExport {
				if err := errors.Join(st.readAccounts(ctx, a), st.readInstruments(ctx, a)); err != nil {
					return out, err
				}
				out.After = st.viewsOf(after)
				return out, a.takeBack(ctx, st, in, slices.Clone(out.After), &out)
			}
			return out, &usecase.OlderExportError{Last: out.Last, LedgerLast: after[len(after)-1].OccurredOn, Count: len(after)}
		}
	}
	switch {
	case errors.As(err, &later) && in.BeforeExport:
		// What the export says of the rest is only known once these are gone.
		out.Before = later.Before
		return out, a.takeBack(ctx, st, in, slices.Clone(out.Before), &out)
	case err != nil:
		return out, err
	}
	// A guess that the user has not looked at says nothing of what is wrong in the ledger.
	if plan.Blocked() || ld.mapping.Guessed > 0 {
		return out, &usecase.BlockedError{Plan: plan, Guessed: ld.mapping.Guessed}
	}
	plan, err = st.complete(ctx, a, plan)
	if err != nil {
		return out, err
	}

	var all []usecase.Orphan
	for _, month := range plan.Months() {
		out.Stale = append(out.Stale, st.staleUnits(plan, month)...)
	}
	for _, s := range out.Stale {
		all = append(all, s.Confirmed...)
	}
	for _, o := range st.orphanViews() {
		if o.Confirmed() {
			out.Orphans = append(out.Orphans, o)
		}
	}
	return out, a.takeBack(ctx, st, in, append(all, out.Orphans...), &out)
}

// after are the transactions of the import, not void, of days after the last row of the
// export, the oldest first. An opening balance is dated from another row, so its day says
// nothing.
func (st *state) after(plan model.Plan) []finance.Transaction {
	_, last := plan.Days()
	var out []finance.Transaction
	for _, t := range st.byKey {
		if t.Status != "void" && t.Kind != openingKind && t.OccurredOn.After(last) {
			out = append(out, t)
		}
	}
	oldestFirst(out)
	return out
}

// takeBack voids the confirmed ones of the transactions and discards the drafts, when the
// user has said how many they are. One that is in the list twice, as it is for two units
// that are made of its rows, is taken back once.
func (a *Importer) takeBack(ctx context.Context, st *state, in usecase.VoidInput, ts []usecase.Orphan, out *usecase.VoidOutput) error {
	seen := map[string]bool{}
	ts = slices.DeleteFunc(ts, func(o usecase.Orphan) bool {
		again := seen[o.Key]
		seen[o.Key] = true
		return again
	})
	out.Found = len(ts)
	if in.Expected == 0 {
		return nil
	}
	if in.Expected != out.Found {
		return &usecase.VoidCountError{Expected: in.Expected, Found: out.Found}
	}
	for _, o := range ts {
		id := st.byKey[o.Key].ID
		if !o.Confirmed() {
			if err := a.ledger.DiscardDraft.DiscardDraft(ctx, id); err != nil {
				return usecase.StepFailure(usecase.VerbDiscard, usecase.ThingTransaction, o.Key, err)
			}
			out.Discarded++
			continue
		}
		if _, err := a.ledger.VoidTransaction.VoidTransaction(ctx, id); err != nil {
			return usecase.StepFailure(usecase.VerbVoid, usecase.ThingTransaction, o.Key, err)
		}
		out.Voided++
	}
	return nil
}
