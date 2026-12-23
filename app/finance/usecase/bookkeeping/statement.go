package bookkeeping

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

var (
	_ usecase.CompareStatement = (*Service)(nil)
	_ usecase.SetPostingDates  = (*Service)(nil)
)

// maxLateDays is how long before the statement a line may have happened without saying
// when it was posted: more is a day that was read wrong.
const maxLateDays = 60

// moved is what a transaction moves on the account in one instrument.
type moved struct {
	t          usecase.Transaction
	instrument uuid.UUID
	total      decimal.Decimal
	parts      []decimal.Decimal
	// matched is true when the total is a line; onLine says which of the parts are.
	matched bool
	onLine  []bool
}

// part names what a movement is of: a part of a moved, or the total when it is -1.
type part struct{ moved, part int }

// CompareStatement matches the lines in turns, the surest first: with transactions by the
// day of the purchase, then with the parts of those that move the account more than once,
// then both by the day the line was posted, which is the only near day for an instalment
// that the statement dates by its purchase, and last with those that the ledger was told
// are on another statement.
func (s *Service) CompareStatement(ctx context.Context, in usecase.CompareStatementInput) (usecase.StatementComparison, error) {
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.StatementComparison{}, err
	}
	var look lookUp
	accountID := look.optionalOfAny("account", in.Account, dir.accounts)
	if accountID == nil {
		accountID = new(look.id("account", in.Account, dir.accounts))
	}
	lines := make([]model.Movement, len(in.Lines))
	currencies := make(map[string]uuid.UUID) // so that a name that is wrong on every line is reported once
	for i, l := range in.Lines {
		id, known := currencies[l.Currency]
		if !known {
			id = look.id("currency", l.Currency, dir.instruments)
			currencies[l.Currency] = id
		}
		lines[i] = model.Movement{On: model.DateOf(l.OccurredOn), InstrumentID: id, Quantity: l.Amount}
	}
	if err := look.err(); err != nil {
		return usecase.StatementComparison{}, err
	}
	account := dir.accountList[slices.IndexFunc(dir.accountList, func(a usecase.Account) bool { return a.ID == *accountID })]
	from, to, err := daysOf(account, in)
	if err != nil {
		return usecase.StatementComparison{}, err
	}

	first := from
	for _, l := range lines {
		if l.On.Before(first) && !l.On.Before(from.AddDate(0, 0, -maxLateDays)) {
			first = l.On
		}
	}
	all, err := s.movedOn(ctx, account.ID, first.AddDate(0, 0, -usecase.MatchDays), to.AddDate(0, 0, usecase.MatchDays))
	if err != nil {
		return usecase.StatementComparison{}, err
	}

	within := func(day time.Time) bool { return !day.Before(from) && !day.After(to) }
	elsewhere := func(m moved) bool { return m.t.PostedOn != nil && !within(*m.t.PostedOn) }
	here := func(m moved) bool { return !elsewhere(m) }
	posted := slices.Clone(lines)
	for i, l := range in.Lines {
		if l.PostedOn != nil {
			posted[i].On = model.DateOf(*l.PostedOn)
		}
	}
	found := make([]part, len(lines))
	for i := range found {
		found[i] = part{-1, -1}
	}
	for _, turn := range []struct {
		lines []model.Movement
		parts bool
		of    func(moved) bool
	}{
		{lines, false, here}, {lines, true, here}, {posted, false, here}, {posted, true, here}, {lines, false, elsewhere},
	} {
		match(turn.lines, all, turn.parts, turn.of, found)
	}

	out := usecase.StatementComparison{Account: account.Name, From: from, To: to, Totals: totals(lines, dir)}
	card := account.Kind == string(model.AccountKindCard) && account.ClosingDay != nil
	for i, f := range found {
		if f.moved < 0 {
			missing := usecase.MissingLine{Line: i}
			for _, m := range all {
				if !m.matched && !slices.Contains(m.onLine, true) && isClose(lines[i], m) {
					missing.Close = append(missing.Close, dir.named(m.t))
				}
			}
			out.Missing = append(out.Missing, missing)
			continue
		}
		t := all[f.moved].t
		out.Matched++
		if t.Status == string(model.StatusDraft) {
			out.Drafts++
		}
		doubt := usecase.StatementMatch{Line: i, DaysApart: min(model.DaysApart(lines[i].On, t.OccurredOn), model.DaysApart(posted[i].On, t.OccurredOn))}
		if card && !within(statementDate(t)) {
			doubt.OtherStatement = true
			if on := in.Lines[i].PostedOn; on != nil && t.PlanID == nil && !posted[i].On.Before(t.OccurredOn) {
				doubt.PostedOn = &posted[i].On
			}
		}
		if doubt.DaysApart > 0 || doubt.OtherStatement {
			doubt.Transaction = dir.named(t)
			out.Doubtful = append(out.Doubtful, doubt)
		}
	}
	for _, m := range all {
		if m.matched || !within(statementDate(m.t)) {
			continue
		}
		rest := []decimal.Decimal{m.total}
		if slices.Contains(m.onLine, true) {
			rest = nil
			for i, q := range m.parts {
				if !m.onLine[i] {
					rest = append(rest, q)
				}
			}
		}
		for _, q := range rest {
			if q.IsZero() {
				continue
			}
			extra := usecase.ExtraTransaction{
				Transaction: dir.named(m.t), Amount: q, Currency: nameOf(m.instrument, dir.instruments),
				MayBeNext: m.t.PostedOn == nil && model.DaysApart(m.t.OccurredOn, to) < usecase.MatchDays,
			}
			if i := slices.IndexFunc(all, func(o moved) bool {
				return o.matched && o.instrument == m.instrument && o.total.Equal(q) && model.DaysApart(o.t.OccurredOn, m.t.OccurredOn) <= usecase.MatchDays
			}); i >= 0 {
				extra.SameAs = &all[i].t.ID
			}
			out.Extra = append(out.Extra, extra)
		}
	}
	return out, nil
}

// daysOf returns the first and the last day of the statement, once the lines can be on it.
func daysOf(account usecase.Account, in usecase.CompareStatementInput) (from, to time.Time, err error) {
	unusable := func(format string, args ...any) (time.Time, time.Time, error) {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: %s", usecase.ErrStatementUnusable, fmt.Sprintf(format, args...))
	}
	to = model.DateOf(in.To)
	switch {
	case in.From != nil:
		from = model.DateOf(*in.From)
	case account.ClosingDay != nil:
		from = model.StatementContaining(*account.ClosingDay, to).From
	default:
		return unusable("%s has no closing day, so its first day has to be given", account.Name)
	}
	switch {
	case to.Before(from):
		return time.Time{}, time.Time{}, model.ErrDateRangeReversed
	case model.DaysApart(from, to) >= usecase.MaxComparedDays:
		return unusable("it is longer than %d days", usecase.MaxComparedDays)
	case len(in.Lines) == 0:
		return unusable("it has no lines")
	case len(in.Lines) > usecase.MaxComparedLines:
		return unusable("it has %d lines, and %d is the most", len(in.Lines), usecase.MaxComparedLines)
	}
	for i, l := range in.Lines {
		on := model.DateOf(l.OccurredOn)
		switch {
		case l.Amount.IsZero():
			return unusable("the amount of line %d is zero", i+1)
		case on.After(to):
			return unusable("line %d is of %s, after the last day", i+1, on.Format(time.DateOnly))
		case l.PostedOn != nil && (model.DateOf(*l.PostedOn).Before(from) || model.DateOf(*l.PostedOn).After(to)):
			return unusable("line %d was posted on %s, which is not from %s to %s", i+1,
				l.PostedOn.Format(time.DateOnly), from.Format(time.DateOnly), to.Format(time.DateOnly))
		case l.PostedOn == nil && on.Before(from.AddDate(0, 0, -maxLateDays)):
			return unusable("line %d is of %s, long before the first day, and does not say when it was posted", i+1, on.Format(time.DateOnly))
		}
	}
	return from, to, nil
}

// movedOn reads what the transactions of the days move on the account, oldest first. An
// instalment plan counts by its periods: its origin moves nothing on the account.
func (s *Service) movedOn(ctx context.Context, accountID uuid.UUID, from, to time.Time) ([]moved, error) {
	var out []moved
	for offset := 0; ; offset += usecase.MaxListLimit {
		page, err := s.d.ListTransactions.ListTransactions(ctx, usecase.ListTransactionsInput{
			AccountID: &accountID, From: &from, To: &to, Limit: usecase.MaxListLimit, Offset: offset,
		})
		if err != nil {
			return nil, err
		}
		for _, t := range page.Transactions {
			if t.Status == string(model.StatusVoid) {
				continue
			}
			start := len(out)
			for _, p := range t.Postings {
				if p.Book != string(model.BookAccount) || p.AccountID == nil || *p.AccountID != accountID {
					continue
				}
				i := slices.IndexFunc(out[start:], func(m moved) bool { return m.instrument == p.InstrumentID })
				if i < 0 {
					i = len(out) - start
					out = append(out, moved{t: t, instrument: p.InstrumentID})
				}
				m := &out[start+i]
				m.total, m.parts, m.onLine = m.total.Add(p.Quantity), append(m.parts, p.Quantity), append(m.onLine, false)
			}
		}
		if !page.HasMore {
			break
		}
	}
	slices.SortStableFunc(out, func(a, b moved) int { return a.t.OccurredOn.Compare(b.t.OccurredOn) })
	return out, nil
}

// match gives the lines that have none yet what they are, among what no line is yet.
func match(lines []model.Movement, all []moved, parts bool, of func(moved) bool, found []part) {
	var (
		open    []int
		left    []model.Movement
		entries []model.Movement
		names   []part
	)
	for i, f := range found {
		if f.moved < 0 {
			open, left = append(open, i), append(left, lines[i])
		}
	}
	add := func(i, p int, q decimal.Decimal) {
		names = append(names, part{i, p})
		entries = append(entries, model.Movement{On: all[i].t.OccurredOn, InstrumentID: all[i].instrument, Quantity: q})
	}
	for i, m := range all {
		switch {
		case m.matched || !of(m):
		case !parts && !slices.Contains(m.onLine, true):
			add(i, -1, m.total)
		case parts && len(m.parts) > 1:
			for p, q := range m.parts {
				if !m.onLine[p] {
					add(i, p, q)
				}
			}
		}
	}
	for l, e := range model.MatchMovements(left, entries, usecase.MatchDays) {
		if e < 0 {
			continue
		}
		name := names[e]
		found[open[l]] = name
		if name.part < 0 {
			all[name.moved].matched = true
		} else {
			all[name.moved].onLine[name.part] = true
		}
	}
}

// statementDate is the day that says which statement the transaction is on.
func statementDate(t usecase.Transaction) time.Time {
	if t.PostedOn != nil {
		return *t.PostedOn
	}
	return t.OccurredOn
}

// isClose reports whether the line may be what was moved, with another amount.
func isClose(l model.Movement, m moved) bool {
	return l.InstrumentID == m.instrument && l.Quantity.Sign() == m.total.Sign() &&
		model.DaysApart(l.On, m.t.OccurredOn) <= usecase.MatchDays &&
		l.Quantity.Sub(m.total).Abs().Mul(decimal.NewFromInt(10)).LessThanOrEqual(decimal.Max(l.Quantity.Abs(), m.total.Abs()))
}

// totals adds up the lines, by currency.
func totals(lines []model.Movement, dir *directory) []usecase.StatementTotal {
	sums := make(map[uuid.UUID]*usecase.StatementTotal)
	for _, l := range lines {
		sum := sums[l.InstrumentID]
		if sum == nil {
			sum = &usecase.StatementTotal{Currency: nameOf(l.InstrumentID, dir.instruments)}
			sums[l.InstrumentID] = sum
		}
		if l.Quantity.IsNegative() {
			sum.Charges = sum.Charges.Sub(l.Quantity)
		} else {
			sum.Credits = sum.Credits.Add(l.Quantity)
		}
	}
	out := make([]usecase.StatementTotal, 0, len(sums))
	for _, sum := range sums {
		out = append(out, *sum)
	}
	slices.SortFunc(out, func(a, b usecase.StatementTotal) int { return cmp.Compare(a.Currency, b.Currency) })
	return out
}

// SetPostingDates sets them one after another.
func (s *Service) SetPostingDates(ctx context.Context, in []usecase.SetPostingDateInput) (int, error) {
	if len(in) == 0 {
		return 0, model.ErrNoTransactions
	}
	for i, one := range in {
		if _, err := s.d.SetPostingDate.SetPostingDate(ctx, one); err != nil {
			return i, err
		}
	}
	return len(in), nil
}
