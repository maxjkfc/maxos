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

// maxLateDays is how long after a purchase the bank may post it: a line that is older and
// does not say when it was posted has a day that was read wrong.
const maxLateDays = 60

// moved is what a transaction moves on the account in one instrument.
type moved struct {
	t          usecase.Transaction
	instrument uuid.UUID
	total      decimal.Decimal
	parts      []decimal.Decimal
	// base is what the transaction is worth in the base currency, with the sign of total,
	// and zero when it does not say.
	base decimal.Decimal
	// matched is true when the total is a line; onLine says which of the parts are.
	matched bool
	onLine  []bool
}

// part names what a movement is of: a part of a moved, or the total when it is -1.
type part struct{ moved, part int }

// CompareStatement matches the lines in turns, the surest first: a line that a transaction
// of its own day can be is not left to one of another day, and what the ledger has on this
// statement goes before what it does not. A transaction that is not on this statement is a
// line only when it happened on the very day of the line; otherwise it is named beside the
// line that is missing, because it may as well be another of the same amount.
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
	// bought are the lines by the day of the purchase, and billed by the day they were
	// posted, which is the same when the statement does not say.
	bought := make([]model.Movement, len(in.Lines))
	currencies := make(map[string]uuid.UUID) // so that a name that is wrong on every line is reported once
	for i, l := range in.Lines {
		id, known := currencies[l.Currency]
		if !known {
			id = look.id("currency", l.Currency, dir.instruments)
			currencies[l.Currency] = id
		}
		bought[i] = model.Movement{On: model.DateOf(l.OccurredOn), InstrumentID: id, Quantity: l.Amount}
	}
	if err := look.err(); err != nil {
		return usecase.StatementComparison{}, err
	}
	account := dir.accountList[slices.IndexFunc(dir.accountList, func(a usecase.Account) bool { return a.ID == *accountID })]
	from, to, err := daysOf(account, in)
	if err != nil {
		return usecase.StatementComparison{}, err
	}
	billed := slices.Clone(bought)
	first := from.AddDate(0, 0, -maxLateDays)
	for i, l := range in.Lines {
		if l.PostedOn != nil {
			billed[i].On = model.DateOf(*l.PostedOn)
		}
		if bought[i].On.Before(first) {
			first = bought[i].On
		}
	}
	all, err := s.movedOn(ctx, account.ID, first.AddDate(0, 0, -usecase.MatchDays), to.AddDate(0, 0, usecase.MatchDays))
	if err != nil {
		return usecase.StatementComparison{}, err
	}

	within := func(day time.Time) bool { return !day.Before(from) && !day.After(to) }
	here := func(m moved) bool { return within(statementDate(m.t)) }
	period := func(m moved) bool { return here(m) && m.t.PlanID != nil }
	purchase := func(m moved) bool { return here(m) && m.t.PlanID == nil }
	// The bank posted it later than the ledger knows.
	before := func(m moved) bool { return !here(m) && m.t.PostedOn == nil && m.t.PlanID == nil }
	happened := func(t usecase.Transaction) time.Time { return t.OccurredOn }

	found := make([]part, len(bought))
	for i := range found {
		found[i] = part{-1, -1}
	}
	// A statement dates an instalment by its purchase, long before it was posted.
	old := func(i int) bool { return model.DaysApart(bought[i].On, billed[i].On) > usecase.MatchDays }
	every := func(int) bool { return true }
	for _, turn := range []struct {
		lines []model.Movement
		of    func(line int) bool
		day   func(usecase.Transaction) time.Time
		apart int
		among func(moved) bool
	}{
		{bought, every, happened, 0, here},
		{billed, old, happened, usecase.MatchDays, period},
		{bought, every, happened, 0, before},
		{billed, every, statementDate, 0, purchase},
		{bought, every, happened, usecase.MatchDays, purchase},
		{billed, every, statementDate, usecase.MatchDays, here},
		{bought, every, happened, usecase.MatchDays, period},
	} {
		match(turn.lines, turn.of, all, false, turn.day, turn.apart, turn.among, found)
		match(turn.lines, turn.of, all, true, turn.day, turn.apart, turn.among, found)
	}

	// otherStatement reports whether the ledger has the transaction on another statement of
	// the card than the line. A line of before the statement that does not say when it was
	// posted is on it all the same.
	otherStatement := func(t usecase.Transaction, day time.Time) bool {
		if account.ClosingDay == nil {
			return false
		}
		if !within(day) {
			day = to
		}
		return model.StatementContaining(*account.ClosingDay, statementDate(t)) != model.StatementContaining(*account.ClosingDay, day)
	}
	// postingDate returns the posting date that puts the transaction where the line is: nil
	// when the line does not tell it, or the transaction cannot have it.
	postingDate := func(t usecase.Transaction, day time.Time) *time.Time {
		if !within(day) || t.PlanID != nil || day.Before(t.OccurredOn) {
			return nil
		}
		return &day
	}

	out := usecase.StatementComparison{Account: account.Name, From: from, To: to, Totals: totals(bought, dir)}
	for i, f := range found {
		if f.moved < 0 {
			missing := usecase.MissingLine{Line: i}
			inBase := nameOf(bought[i].InstrumentID, dir.instruments) == model.BaseCurrencyCode
			for _, m := range all {
				if !maybe(bought[i], billed[i], m, here(m), inBase) {
					continue
				}
				candidate := usecase.MaybeRecorded{Transaction: dir.named(m.t)}
				if m.t.PostedOn == nil && m.moves(bought[i]) && otherStatement(m.t, billed[i].On) {
					candidate.PostedOn = postingDate(m.t, billed[i].On)
				}
				missing.Maybe = append(missing.Maybe, candidate)
			}
			for j, other := range found {
				if other.moved >= 0 && bought[j].InstrumentID == bought[i].InstrumentID && bought[j].Quantity.Equal(bought[i].Quantity) &&
					(model.DaysApart(bought[j].On, bought[i].On) <= usecase.MatchDays || model.DaysApart(billed[j].On, billed[i].On) <= usecase.MatchDays) {
					missing.Equal = append(missing.Equal, usecase.EqualLine{Line: j, Transaction: dir.named(all[other.moved].t)})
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
		doubt := usecase.StatementMatch{Line: i, DaysApart: daysApart(bought[i], billed[i], t), OtherStatement: otherStatement(t, billed[i].On)}
		if doubt.OtherStatement {
			doubt.PostedOn = postingDate(t, billed[i].On)
		}
		if doubt.DaysApart > 0 || doubt.OtherStatement {
			doubt.Transaction = dir.named(t)
			out.Doubtful = append(out.Doubtful, doubt)
		}
	}
	for _, m := range all {
		if !here(m) {
			continue
		}
		for _, q := range m.rest() {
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

// rest returns what no line has: the total, or the parts that are left when some are lines.
func (m moved) rest() []decimal.Decimal {
	switch {
	case m.matched:
		return nil
	case !slices.Contains(m.onLine, true):
		if m.total.IsZero() {
			return nil
		}
		return []decimal.Decimal{m.total}
	}
	var rest []decimal.Decimal
	for i, q := range m.parts {
		if !m.onLine[i] {
			rest = append(rest, q)
		}
	}
	return rest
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
		period := model.StatementContaining(*account.ClosingDay, to)
		if !period.ClosingOn.Equal(to) {
			return unusable("%s closes on %s and %s, not on %s: give the closing date, or the first day too", account.Name,
				period.From.AddDate(0, 0, -1).Format(time.DateOnly), period.ClosingOn.Format(time.DateOnly), to.Format(time.DateOnly))
		}
		from = period.From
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
			var base decimal.Decimal
			for _, p := range t.Postings {
				if p.BaseAmount != nil {
					base = base.Sub(*p.BaseAmount)
				}
			}
			for _, p := range t.Postings {
				if p.Book != string(model.BookAccount) || p.AccountID == nil || *p.AccountID != accountID {
					continue
				}
				i := slices.IndexFunc(out[start:], func(m moved) bool { return m.instrument == p.InstrumentID })
				if i < 0 {
					i = len(out) - start
					out = append(out, moved{t: t, instrument: p.InstrumentID, base: base})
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

// match gives the lines that are open and have none yet what they are, among what no line is
// yet. The day of a transaction is what day says.
func match(lines []model.Movement, open func(line int) bool, all []moved, parts bool, day func(usecase.Transaction) time.Time, apart int, among func(moved) bool, found []part) {
	var (
		indexes []int
		left    []model.Movement
		entries []model.Movement
		names   []part
	)
	for i, f := range found {
		if f.moved < 0 && open(i) {
			indexes, left = append(indexes, i), append(left, lines[i])
		}
	}
	add := func(i, p int, q decimal.Decimal) {
		names = append(names, part{i, p})
		entries = append(entries, model.Movement{On: day(all[i].t), InstrumentID: all[i].instrument, Quantity: q})
	}
	for i, m := range all {
		switch {
		case m.matched || !among(m):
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
	for l, e := range model.MatchMovements(left, entries, apart) {
		if e < 0 {
			continue
		}
		name := names[e]
		found[indexes[l]] = name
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

// moves reports whether the total or a part of it is the amount of the line.
func (m moved) moves(l model.Movement) bool {
	return l.InstrumentID == m.instrument && (m.total.Equal(l.Quantity) || slices.ContainsFunc(m.parts, l.Quantity.Equal))
}

// daysApart is how many days the line and its transaction are apart: by the day of the
// purchase, but by the day it was posted when that is nearer, for a transaction with a
// posting date and for an instalment that the statement dates by its purchase of long ago.
func daysApart(bought, billed model.Movement, t usecase.Transaction) int {
	apart := model.DaysApart(bought.On, t.OccurredOn)
	if t.PostedOn != nil || t.PlanID != nil && model.DaysApart(bought.On, billed.On) > usecase.MatchDays {
		apart = min(apart, model.DaysApart(billed.On, statementDate(t)))
	}
	return apart
}

// maybe reports whether a line that is missing may be what was moved all the same: about
// the same day, with an amount at most a tenth apart, or worth that in the base currency
// when it was paid in another. here is whether the ledger has it on this statement. An
// instalment of this statement may be dated by its purchase, so its day does not count,
// and one of another only when it was billed about the same day.
func maybe(bought, billed model.Movement, m moved, here, inBase bool) bool {
	near := func(day time.Time) bool {
		return model.DaysApart(day, m.t.OccurredOn) <= usecase.MatchDays || model.DaysApart(day, statementDate(m.t)) <= usecase.MatchDays
	}
	dated := near(billed.On)
	if m.t.PlanID == nil {
		dated = dated || near(bought.On)
	} else {
		dated = dated || here
	}
	switch {
	case m.matched, !dated:
		return false
	case bought.InstrumentID != m.instrument:
		return inBase && about(bought.Quantity, m.base)
	case !slices.Contains(m.onLine, true) && about(bought.Quantity, m.total):
		return true
	}
	for i, q := range m.parts {
		if !m.onLine[i] && about(bought.Quantity, q) {
			return true
		}
	}
	return false
}

// about reports whether two amounts have the same sign and are at most a tenth apart.
func about(a, b decimal.Decimal) bool {
	return a.Sign() == b.Sign() && a.Sub(b).Abs().Mul(decimal.NewFromInt(10)).LessThanOrEqual(decimal.Max(a.Abs(), b.Abs()))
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
