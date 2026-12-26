package bookkeeping

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

var (
	_ usecase.SetAccountRule    = (*Service)(nil)
	_ usecase.GetAccountRules   = (*Service)(nil)
	_ usecase.RemoveAccountRule = (*Service)(nil)
)

// feeWords is what the fee that a rule notes is described as, before what was bought.
const feeWords = "國外交易手續費"

// SetAccountRule turns the names into ids and stores the rule.
func (s *Service) SetAccountRule(ctx context.Context, in usecase.SetAccountRuleInput) (usecase.NamedAccountRule, error) {
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.NamedAccountRule{}, err
	}
	var look lookUp
	rule := model.AccountRule{AccountID: look.id("account", in.Account, dir.accounts)}
	if strings.TrimSpace(in.RewardCurrency) != "" {
		rule.RewardInstrumentID = new(look.id("currency", in.RewardCurrency, dir.currencies))
	}
	for _, t := range in.Tiers {
		rule.Tiers = append(rule.Tiers, model.RewardTier{Above: t.Above, RatePct: t.RatePct})
	}
	if in.FeePct != nil {
		rule.FeePct = in.FeePct
		rule.FeeCategoryID = new(look.id("expense category", in.FeeCategory, dir.expenseCategories))
	}
	if err := look.err(); err != nil {
		return usecase.NamedAccountRule{}, err
	}
	if rule, err = model.NewAccountRule(rule); err != nil {
		return usecase.NamedAccountRule{}, err
	}
	if err := s.d.Tx.WithinTx(ctx, func(ctx context.Context) error { return s.d.Rules.Set(ctx, rule) }); err != nil {
		return usecase.NamedAccountRule{}, fmt.Errorf("store the rule: %w", err)
	}
	return dir.namedRule(rule), nil
}

// GetAccountRules lists the rules with their names.
func (s *Service) GetAccountRules(ctx context.Context) ([]usecase.NamedAccountRule, error) {
	rules, err := s.d.Rules.List(ctx)
	if err != nil || len(rules) == 0 {
		return nil, err
	}
	dir, err := s.directory(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]usecase.NamedAccountRule, len(rules))
	for i, r := range rules {
		out[i] = dir.namedRule(r)
	}
	slices.SortFunc(out, func(a, b usecase.NamedAccountRule) int { return cmp.Compare(a.Account, b.Account) })
	return out, nil
}

// RemoveAccountRule removes the rule of the account.
func (s *Service) RemoveAccountRule(ctx context.Context, accountID uuid.UUID) (bool, error) {
	err := s.d.Rules.Delete(ctx, accountID)
	if errors.Is(err, model.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (dir *directory) namedRule(r model.AccountRule) usecase.NamedAccountRule {
	out := usecase.NamedAccountRule{AccountID: r.AccountID, Account: nameOf(r.AccountID, dir.accounts), FeePct: r.FeePct}
	if r.RewardInstrumentID != nil {
		out.RewardCurrency = nameOf(*r.RewardInstrumentID, dir.instruments)
	}
	for _, t := range r.Tiers {
		out.Tiers = append(out.Tiers, usecase.RewardTier{Above: t.Above, RatePct: t.RatePct})
	}
	if r.FeeCategoryID != nil {
		out.FeeCategory = nameOf(*r.FeeCategoryID, dir.expenseCategories)
	}
	return out
}

// followOns notes what the rule of the account gives with the expense t, which in noted:
// the reward of what the account paid, by what it had spent in the month of the expense
// up to its day, and the fee of a purchase abroad. Each is a draft of its own, whose key
// is made from the expense, so that noting the expense again notes none twice; one that
// the owner discarded is not noted again. What could not be noted is returned beside
// those that were: the expense stands either way.
func (s *Service) followOns(ctx context.Context, in usecase.NoteExpenseInput, t usecase.NamedTransaction) ([]usecase.FollowOn, error) {
	rules, err := s.d.Rules.List(ctx)
	if err != nil || len(rules) == 0 {
		return nil, err
	}
	dir, err := s.directory(ctx)
	if err != nil {
		return nil, err
	}
	accountID, err := find("account", in.Account, dir.accounts)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(rules, func(r model.AccountRule) bool { return r.AccountID == accountID })
	if i < 0 {
		return nil, nil
	}
	rule := rules[i]
	instrumentID, err := find("currency", in.Currency, dir.currencies)
	if err != nil {
		return nil, err
	}
	var paid decimal.Decimal
	for _, p := range t.Postings {
		if p.Book == string(model.BookAccount) {
			paid = paid.Sub(p.Quantity)
		}
	}
	if !paid.IsPositive() {
		return nil, nil
	}

	// A card of the base currency bills and gives back whole units of it, whatever
	// places the ledger keeps: 1.5 hundredths of 99 is a fee of 1.
	var (
		noted    []usecase.FollowOn
		problems []error
		places   = dir.decimals(instrumentID)
	)
	if instrumentID == model.BaseCurrencyID {
		places = 0
	}
	follow := func(what model.FollowKind, description string, note func(d usecase.NoteDetails) (usecase.NoteOutput, error)) {
		d := in.NoteDetails
		d.IdempotencyKey, d.Description, d.Unreadable = t.ID.String()+":"+string(what), description, nil
		out, err := note(d)
		if errors.Is(err, model.ErrDiscarded) {
			return
		}
		if err == nil {
			err = s.d.Rules.Follow(ctx, model.FollowOn{TransactionID: out.Transaction.ID, OriginID: t.ID, What: what})
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("the %s of the rule: %w", what, err))
			return
		}
		noted = append(noted, usecase.FollowOn{What: string(what), Transaction: out.Transaction})
	}

	if rule.RewardInstrumentID != nil && *rule.RewardInstrumentID == instrumentID {
		day := model.DateOf(in.OccurredOn)
		first := time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, day.Location())
		spent, err := s.d.Rules.Spent(ctx, accountID, instrumentID, first, day, t.ID)
		switch reward := rule.Reward(spent, paid).Round(places); {
		case err != nil:
			problems = append(problems, fmt.Errorf("what the account spent in the month: %w", err))
		case reward.IsPositive():
			follow(model.FollowReward, in.Description, func(d usecase.NoteDetails) (usecase.NoteOutput, error) {
				return s.NoteReward(ctx, usecase.NoteRewardInput{NoteDetails: d, Account: in.Account, Instrument: in.Currency, Amount: reward})
			})
		}
	}
	if fee := rule.Fee(paid).Round(places); in.Foreign && fee.IsPositive() {
		follow(model.FollowFee, strings.TrimSpace(feeWords+" "+in.Description), func(d usecase.NoteDetails) (usecase.NoteOutput, error) {
			return s.noteExpense(ctx, usecase.NoteExpenseInput{
				NoteDetails: d, Account: in.Account, Currency: in.Currency,
				Lines: []usecase.NoteLine{{Category: nameOf(*rule.FeeCategoryID, dir.expenseCategories), Amount: fee}},
			})
		})
	}
	return noted, errors.Join(problems...)
}

// followers are the drafts that a rule noted with any of the transactions.
func (s *Service) followers(ctx context.Context, origins []uuid.UUID) ([]uuid.UUID, error) {
	links, err := s.d.Rules.FollowOns(ctx, origins)
	if err != nil {
		return nil, fmt.Errorf("look up what the rules noted: %w", err)
	}
	var out []uuid.UUID
	for _, l := range links {
		if slices.Contains(origins, l.OriginID) && !slices.Contains(origins, l.TransactionID) && !slices.Contains(out, l.TransactionID) {
			out = append(out, l.TransactionID)
		}
	}
	return out, nil
}
