package moze

import (
	"context"
	"errors"

	"github.com/maxjkfc/maxos/app/importer/usecase/port/in/usecase"
)

// Void voids what the other use cases tell the user to void, and nothing else, and only
// when Confirmed says so; without it, it says what it would void. Each transaction is
// voided on its own, so a call that stops half way is taken up by the next one: what is
// void is not in the way any more, and is not listed again.
func (a *Importer) Void(ctx context.Context, in usecase.VoidInput) (usecase.VoidOutput, error) {
	var out usecase.VoidOutput
	ld, err := a.inputs.load(ctx, in.Files)
	if err != nil {
		return out, err
	}
	plan := ld.plan
	out.Warnings = plan.Warnings
	st, err := a.openState(ctx, plan)
	var later *usecase.LaterStartError
	switch {
	case errors.As(err, &later) && in.BeforeExport:
		// What the export says of the rest is only known once these are gone.
		out.Before = later.Before
		return out, a.takeBack(ctx, st, in, out.Before, &out)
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

// takeBack voids the confirmed ones of the transactions and discards the drafts, when the
// user has said so. One that is in the list twice, as it is for two units that are made of
// its rows, is taken back once.
func (a *Importer) takeBack(ctx context.Context, st *state, in usecase.VoidInput, ts []usecase.Orphan, out *usecase.VoidOutput) error {
	seen := map[string]bool{}
	for _, o := range ts {
		if seen[o.Key] {
			continue
		}
		seen[o.Key] = true
		out.Found++
		if !in.Confirmed {
			continue
		}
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
