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
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	inboxusecase "github.com/maxjkfc/maxos/app/inbox/usecase/port/in/usecase"
)

// maxRateAge is how old a rate may be for the day it is used on. The longest holidays
// of the market are shorter.
const maxRateAge = 14 * 24 * time.Hour

// maxPriceDays is how old a price of the crypto market may be, which has one every day: it lacks
// the last days only when it cannot be reached. An exchange closes as the market of rates does.
const maxPriceDays = 2

// recorder records a transaction with the ledger.
type recorder func(ctx context.Context, d usecase.RecordDetails) (usecase.RecordOutput, error)

// note is what the Note use cases have in common. prepare turns the names of the request
// into ids, with look, and gives what records it; the amounts in the base currency that
// it lacks are worked out with conv.
//
// The words are kept first, so that they are there whatever becomes of the transaction.
// A key that has recorded one is answered with it before the request is looked at, so
// that a repeated call needs neither the names nor a rate.
func (s *Service) note(
	ctx context.Context,
	kind model.Kind,
	d usecase.NoteDetails,
	memos []string,
	prepare func(ctx context.Context, dir *directory, look *lookUp, conv *converter) (recorder, error),
) (usecase.NoteOutput, error) {
	key, err := model.NormalizeIdempotencyKey(d.IdempotencyKey)
	if err != nil {
		return usecase.NoteOutput{}, err
	}
	if err := checkTexts(d, memos); err != nil {
		return usecase.NoteOutput{}, err
	}
	item, err := s.d.Capture.Capture(ctx, inboxusecase.CaptureInput{
		Source: d.Source, Actor: d.Actor, IdempotencyKey: key, Text: d.Words,
	})
	if err != nil {
		return usecase.NoteOutput{}, fmt.Errorf("keep the words in the inbox: %w", err)
	}
	if item.Text != strings.TrimSpace(d.Words) {
		return usecase.NoteOutput{}, model.ErrWordsDiffer
	}
	// Made from the item, so that it is the key of no other transaction, such as one of
	// an import, whatever key the caller chose.
	key = "inbox:" + item.ID.String()

	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.NoteOutput{}, err
	}
	recorded, err := s.d.Transactions.GetByIdempotencyKey(ctx, key)
	if err == nil {
		out, err := s.d.GetTransaction.GetTransaction(ctx, recorded.ID)
		if err != nil {
			return usecase.NoteOutput{}, err
		}
		return duplicate(dir, kind, out)
	}
	if !errors.Is(err, model.ErrNotFound) {
		return usecase.NoteOutput{}, fmt.Errorf("look up the idempotency key: %w", err)
	}
	if kind != model.KindReconciliation {
		// A reconciliation that came to nothing has the key too, and no transaction.
		switch _, err := s.d.Transactions.GetMatchedBalance(ctx, key); {
		case err == nil:
			return usecase.NoteOutput{}, fmt.Errorf("%w: a reconciliation that had no difference", model.ErrKindDiffers)
		case !errors.Is(err, model.ErrNotFound):
			return usecase.NoteOutput{}, fmt.Errorf("look up the balance of the idempotency key: %w", err)
		}
	}
	if d.Unreadable != nil {
		return usecase.NoteOutput{}, d.Unreadable
	}

	var look lookUp
	details := usecase.RecordDetails{
		IdempotencyKey: key,
		InboxItemID:    &item.ID,
		OccurredOn:     d.OccurredOn,
		Description:    d.Description,
		Merchant:       d.Merchant,
		ProjectID:      look.optional("project", d.Project, dir.projects),
		NoProject:      d.NoProject,
		AreaID:         look.optional("area", d.Area, dir.areas),
		Follows:        d.Follows,
	}
	for _, tag := range d.Tags {
		details.TagIDs = append(details.TagIDs, look.id("tag", tag, dir.tags))
	}
	conv := &converter{s: s, dir: dir, day: d.OccurredOn}
	record, err := prepare(ctx, dir, &look, conv)
	if err != nil {
		return usecase.NoteOutput{}, err
	}
	out, err := record(ctx, details)
	if err != nil {
		return usecase.NoteOutput{}, err
	}
	// A reconciliation can have come to nothing the first time too.
	if out.Duplicate && out.Transaction.ID != uuid.Nil {
		return duplicate(dir, kind, out.Transaction)
	}
	return usecase.NoteOutput{Transaction: dir.named(out.Transaction), Duplicate: out.Duplicate, Rates: conv.used}, nil
}

// duplicate answers a key with what it recorded, when that is what is asked for now.
func duplicate(dir *directory, kind model.Kind, t usecase.Transaction) (usecase.NoteOutput, error) {
	if t.Kind != string(kind) {
		return usecase.NoteOutput{}, fmt.Errorf("%w: transaction %s, of kind %s", model.ErrKindDiffers, t.ID, t.Kind)
	}
	return usecase.NoteOutput{Transaction: dir.named(t), Duplicate: true}, nil
}

// checkTexts refuses what the inbox or the database would, with an error that says so.
func checkTexts(d usecase.NoteDetails, memos []string) error {
	switch n := utf8.RuneCountInString(strings.TrimSpace(d.Words)); {
	case n == 0:
		return model.ErrWordsEmpty
	case n > inboxusecase.MaxTextRunes:
		return fmt.Errorf("%w: %d characters, and %d are allowed", model.ErrWordsTooLong, n, inboxusecase.MaxTextRunes)
	}
	hasNUL := func(t string) bool { return strings.ContainsRune(t, 0) }
	if hasNUL(d.Words) || hasNUL(d.Description) || hasNUL(d.Merchant) || slices.ContainsFunc(memos, hasNUL) {
		return model.ErrTextHasNUL
	}
	return nil
}

// lookUp turns names into ids, and keeps every name that is no good, so that they are
// all reported at once.
type lookUp struct{ problems []error }

func (l *lookUp) id(what, name string, entries []entry) uuid.UUID {
	id, err := find(what, name, entries)
	if err != nil {
		l.problems = append(l.problems, err)
	}
	return id
}

// optional is id for a name that may be left out, which gives nil.
func (l *lookUp) optional(what, name string, entries []entry) *uuid.UUID {
	if strings.TrimSpace(name) == "" {
		return nil
	}
	return new(l.id(what, name, entries))
}

// optionalOfAny is optional for reading: an entry that is not in use can be named too,
// when none that is in use has the name.
func (l *lookUp) optionalOfAny(what, name string, entries []entry) *uuid.UUID {
	if id, err := find(what, name, entries); err == nil {
		return &id
	}
	return l.optional(what, name, anyOf(entries))
}

// anyOf returns the entries with those that are not in use as if they were.
func anyOf(entries []entry) []entry {
	all := slices.Clone(entries)
	for i := range all {
		all[i].inUse = true
	}
	return all
}

func (l *lookUp) err() error { return errors.Join(l.problems...) }

// converter works out amounts in the base currency, from the rates of the day of the
// transaction, or of today for one that is still to come. It asks for each rate once,
// and keeps those it used.
type converter struct {
	s    *Service
	dir  *directory
	day  time.Time
	used []usecase.UsedRate
}

// base returns given when there is one, nil for an amount that is in the base currency
// already, and otherwise the amount at the rate of the day. what names the amount in
// the error.
func (c *converter) base(ctx context.Context, what string, instrument uuid.UUID, amount decimal.Decimal, given *decimal.Decimal) (*decimal.Decimal, error) {
	// With no day the ledger refuses the transaction, whatever the amounts are.
	if given != nil || instrument == model.BaseCurrencyID || c.day.IsZero() {
		return given, nil
	}
	code, ask := nameOf(instrument, c.dir.instruments), c.rate
	if !c.dir.isCurrency(instrument) {
		ask = c.price
	}
	value, err := ask(ctx, code)
	if err != nil {
		return nil, err
	}
	base := amount.Mul(value).Round(c.dir.decimals(model.BaseCurrencyID))
	if amount.IsPositive() && base.IsZero() {
		return nil, fmt.Errorf("%s: %s %s %w", what, amount, code, usecase.ErrWorthTooLittle)
	}
	return &base, nil
}

func (c *converter) rate(ctx context.Context, code string) (decimal.Decimal, error) {
	currency := code
	if currency == "USDT" {
		// The central bank has no rate of it, and the import takes it for a dollar too.
		currency = "USD"
	}
	for _, u := range c.used {
		if u.Currency == currency {
			return u.Value, nil
		}
	}
	day := c.rateDay()
	r, err := c.s.d.Rates.Rate(ctx, currency, day)
	if err == nil && day.Sub(r.On) > maxRateAge {
		err = fmt.Errorf("the last one is of %s", r.On.Format(time.DateOnly))
	}
	if err != nil {
		return decimal.Zero, &usecase.RateUnavailableError{Currency: currency, Day: day, Err: err}
	}
	c.used = append(c.used, usecase.UsedRate{Currency: currency, Value: r.Value, On: r.On})
	return r.Value, nil
}

// price is rate for what is not a currency: what one unit was worth on the market.
func (c *converter) price(ctx context.Context, code string) (decimal.Decimal, error) {
	for _, u := range c.used {
		if u.Currency == code {
			return u.Value, nil
		}
	}
	day := c.rateDay()
	i := slices.IndexFunc(c.dir.instrumentList, func(i usecase.Instrument) bool { return i.Code == code })
	if i < 0 {
		return decimal.Zero, &usecase.RateUnavailableError{Currency: code, Day: day, Err: rate.ErrNoSource}
	}
	kind, oldest := c.dir.instrumentList[i].Kind, day.AddDate(0, 0, -maxPriceDays)
	if kind != string(model.InstrumentKindCrypto) {
		oldest = day.Add(-maxRateAge)
	}
	prices, err := c.s.d.Prices.Prices(ctx, rate.Instrument{Code: code, Kind: kind}, oldest, day)
	if err == nil && len(prices) == 0 {
		err = rate.ErrNotFound
	}
	if err != nil {
		return decimal.Zero, &usecase.RateUnavailableError{Currency: code, Day: day, Err: err}
	}
	last := prices[len(prices)-1]
	c.used = append(c.used, usecase.UsedRate{Currency: code, Value: last.Value, On: last.On, Market: true})
	return last.Value, nil
}

// rateDay is the day whose rate counts: that of the transaction, or today when it is still to
// come.
func (c *converter) rateDay() time.Time {
	day := model.DateOf(c.day)
	if today := model.DateOf(c.s.d.Clock.Now()); day.After(today) {
		return today
	}
	return day
}

// lines looks up the categories of the lines, which are of an expense or an income.
func (l *lookUp) lines(what string, lines []usecase.NoteLine, categories []entry) []usecase.CategoryLine {
	out := make([]usecase.CategoryLine, len(lines))
	for i, line := range lines {
		out[i] = usecase.CategoryLine{
			CategoryID: l.id(what, line.Category, categories),
			Amount:     line.Amount,
			BaseAmount: line.BaseAmount,
			Discount:   line.Discount,
			Memo:       line.Memo,
		}
	}
	return out
}

// lines fills in the amounts in the base currency that the lines lack.
func (c *converter) lines(ctx context.Context, instrument uuid.UUID, lines []usecase.CategoryLine) error {
	for i, line := range lines {
		base, err := c.base(ctx, fmt.Sprintf("line %d", i+1), instrument, line.Amount, line.BaseAmount)
		if err != nil {
			return err
		}
		lines[i].BaseAmount = base
	}
	return nil
}

// fees looks up what the fees name.
func (l *lookUp) fees(dir *directory, fees []usecase.NoteFee) []usecase.Fee {
	out := make([]usecase.Fee, len(fees))
	for i, fee := range fees {
		out[i] = usecase.Fee{
			AccountID:    l.id("account", fee.Account, dir.accounts),
			InstrumentID: l.id("instrument", fee.Instrument, dir.instruments),
			CategoryID:   l.id("expense category", fee.Category, dir.expenseCategories),
			Amount:       fee.Amount,
			BaseAmount:   fee.BaseAmount,
			Memo:         fee.Memo,
		}
	}
	return out
}

// fees fills in the amounts in the base currency that the fees lack.
func (c *converter) fees(ctx context.Context, fees []usecase.Fee) error {
	for i, fee := range fees {
		base, err := c.base(ctx, fmt.Sprintf("fee %d", i+1), fee.InstrumentID, fee.Amount, fee.BaseAmount)
		if err != nil {
			return err
		}
		fees[i].BaseAmount = base
	}
	return nil
}

func lineMemos(lines []usecase.NoteLine) []string {
	memos := make([]string, len(lines))
	for i, line := range lines {
		memos[i] = line.Memo
	}
	return memos
}

func feeMemos(fees []usecase.NoteFee) []string {
	memos := make([]string, len(fees))
	for i, fee := range fees {
		memos[i] = fee.Memo
	}
	return memos
}

// NoteExpense notes an expense, and with it what the rule of its account gives. A key
// that noted before has that looked at again while its expense is a draft, so that what
// could not be noted the first time is.
func (s *Service) NoteExpense(ctx context.Context, in usecase.NoteExpenseInput) (usecase.NoteOutput, error) {
	out, err := s.noteExpense(ctx, in)
	if err != nil || out.Transaction.Status != string(model.StatusDraft) {
		return out, err
	}
	// The expense is noted: the one who asked going away does not leave it without
	// what comes with it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), followWait)
	defer cancel()
	out.FollowOns, out.FollowErr = s.followOns(ctx, in, out.Transaction)
	return out, nil
}

// followWait is how long what the rule of an account gives with an expense is given to
// be noted.
const followWait = 15 * time.Second

// noteExpense notes an expense and nothing with it.
func (s *Service) noteExpense(ctx context.Context, in usecase.NoteExpenseInput) (usecase.NoteOutput, error) {
	memos := lineMemos(in.Lines)
	for _, share := range in.Shares {
		memos = append(memos, share.Memo)
	}
	return s.note(ctx, model.KindExpense, in.NoteDetails, memos, func(ctx context.Context, dir *directory, look *lookUp, conv *converter) (recorder, error) {
		expense := usecase.RecordExpenseInput{
			AccountID:     look.optional("account", in.Account, dir.accounts),
			PaidByPartyID: look.optional("party", in.PaidBy, dir.parties),
			InstrumentID:  look.id("currency", in.Currency, dir.currencies),
			Lines:         look.lines("expense category", in.Lines, dir.expenseCategories),
		}
		for _, share := range in.Shares {
			expense.Shares = append(expense.Shares, usecase.Share{
				PartyID: look.id("party", share.Party, dir.parties), Amount: share.Amount, Memo: share.Memo,
			})
		}
		if err := look.err(); err != nil {
			return nil, err
		}
		if err := conv.lines(ctx, expense.InstrumentID, expense.Lines); err != nil {
			return nil, err
		}
		return func(ctx context.Context, d usecase.RecordDetails) (usecase.RecordOutput, error) {
			expense.RecordDetails = d
			return s.d.RecordExpense.RecordExpense(ctx, expense)
		}, nil
	})
}

// NoteIncome notes an income.
func (s *Service) NoteIncome(ctx context.Context, in usecase.NoteIncomeInput) (usecase.NoteOutput, error) {
	memos := append(lineMemos(in.Lines), feeMemos(in.Fees)...)
	return s.note(ctx, model.KindIncome, in.NoteDetails, memos, func(ctx context.Context, dir *directory, look *lookUp, conv *converter) (recorder, error) {
		income := usecase.RecordIncomeInput{
			AccountID:    look.id("account", in.Account, dir.accounts),
			InstrumentID: look.id("currency", in.Currency, dir.currencies),
			Lines:        look.lines("income category", in.Lines, dir.incomeCategories),
			Fees:         look.fees(dir, in.Fees),
		}
		if in.DividendOf != "" {
			income.DividendOf = new(look.id("instrument", in.DividendOf, dir.instruments))
		}
		if err := look.err(); err != nil {
			return nil, err
		}
		if err := conv.lines(ctx, income.InstrumentID, income.Lines); err != nil {
			return nil, err
		}
		if err := conv.fees(ctx, income.Fees); err != nil {
			return nil, err
		}
		return func(ctx context.Context, d usecase.RecordDetails) (usecase.RecordOutput, error) {
			income.RecordDetails = d
			return s.d.RecordIncome.RecordIncome(ctx, income)
		}, nil
	})
}

// NoteTransfer notes a transfer.
func (s *Service) NoteTransfer(ctx context.Context, in usecase.NoteTransferInput) (usecase.NoteOutput, error) {
	return s.note(ctx, model.KindTransfer, in.NoteDetails, feeMemos(in.Fees), func(ctx context.Context, dir *directory, look *lookUp, conv *converter) (recorder, error) {
		transfer := usecase.RecordTransferInput{
			FromAccountID: look.id("account", in.FromAccount, dir.accounts),
			ToAccountID:   look.id("account", in.ToAccount, dir.accounts),
			InstrumentID:  look.id("instrument", in.Instrument, dir.instruments),
			Amount:        in.Amount,
			Fees:          look.fees(dir, in.Fees),
		}
		if err := look.err(); err != nil {
			return nil, err
		}
		if err := conv.fees(ctx, transfer.Fees); err != nil {
			return nil, err
		}
		return func(ctx context.Context, d usecase.RecordDetails) (usecase.RecordOutput, error) {
			transfer.RecordDetails = d
			return s.d.RecordTransfer.RecordTransfer(ctx, transfer)
		}, nil
	})
}

// NoteExchange notes an exchange.
func (s *Service) NoteExchange(ctx context.Context, in usecase.NoteExchangeInput) (usecase.NoteOutput, error) {
	return s.note(ctx, model.KindExchange, in.NoteDetails, feeMemos(in.Fees), func(ctx context.Context, dir *directory, look *lookUp, conv *converter) (recorder, error) {
		exchange := usecase.RecordExchangeInput{
			FromAccountID:    look.id("account", in.FromAccount, dir.accounts),
			ToAccountID:      look.id("account", in.ToAccount, dir.accounts),
			FromInstrumentID: look.id("currency", in.FromCurrency, dir.currencies),
			ToInstrumentID:   look.id("currency", in.ToCurrency, dir.currencies),
			FromAmount:       in.FromAmount,
			ToAmount:         in.ToAmount,
			Fees:             look.fees(dir, in.Fees),
		}
		if err := look.err(); err != nil {
			return nil, err
		}
		if err := conv.fees(ctx, exchange.Fees); err != nil {
			return nil, err
		}
		return func(ctx context.Context, d usecase.RecordDetails) (usecase.RecordOutput, error) {
			exchange.RecordDetails = d
			return s.d.RecordExchange.RecordExchange(ctx, exchange)
		}, nil
	})
}

// NoteDealing notes a dealing.
func (s *Service) NoteDealing(ctx context.Context, in usecase.NoteDealingInput) (usecase.NoteOutput, error) {
	return s.note(ctx, model.KindDealing, in.NoteDetails, feeMemos(in.Fees), func(ctx context.Context, dir *directory, look *lookUp, conv *converter) (recorder, error) {
		dealing := usecase.RecordDealingInput{
			AccountID:    look.id("account", in.Account, dir.accounts),
			PartyID:      look.id("party", in.Party, dir.parties),
			InstrumentID: look.id("currency", in.Currency, dir.currencies),
			Amount:       in.Amount,
			Direction:    in.Direction,
			Fees:         look.fees(dir, in.Fees),
		}
		if err := look.err(); err != nil {
			return nil, err
		}
		if err := conv.fees(ctx, dealing.Fees); err != nil {
			return nil, err
		}
		return func(ctx context.Context, d usecase.RecordDetails) (usecase.RecordOutput, error) {
			dealing.RecordDetails = d
			return s.d.RecordDealing.RecordDealing(ctx, dealing)
		}, nil
	})
}

// NoteReward notes a reward.
func (s *Service) NoteReward(ctx context.Context, in usecase.NoteRewardInput) (usecase.NoteOutput, error) {
	return s.note(ctx, model.KindReward, in.NoteDetails, feeMemos(in.Fees), func(ctx context.Context, dir *directory, look *lookUp, conv *converter) (recorder, error) {
		reward := usecase.RecordRewardInput{
			AccountID:    look.id("account", in.Account, dir.accounts),
			InstrumentID: look.id("instrument", in.Instrument, dir.instruments),
			Amount:       in.Amount,
			Fees:         look.fees(dir, in.Fees),
		}
		if err := look.err(); err != nil {
			return nil, err
		}
		var err error
		if reward.BaseAmount, err = conv.base(ctx, "the reward", reward.InstrumentID, in.Amount, in.BaseAmount); err != nil {
			return nil, err
		}
		if err := conv.fees(ctx, reward.Fees); err != nil {
			return nil, err
		}
		return func(ctx context.Context, d usecase.RecordDetails) (usecase.RecordOutput, error) {
			reward.RecordDetails = d
			return s.d.RecordReward.RecordReward(ctx, reward)
		}, nil
	})
}

// isCurrency reports whether the instrument is a currency.
func (dir *directory) isCurrency(id uuid.UUID) bool {
	return slices.ContainsFunc(dir.instrumentList, func(i usecase.Instrument) bool { return i.ID == id && i.IsCurrency })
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
