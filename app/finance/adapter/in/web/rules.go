package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// The page of the rules of the accounts: what is noted with an expense on an account, a
// reward by what the account has spent in the month and the fee of a purchase abroad. It
// is there only on pages that take forms.

const rulesHref = "/app/rules"

// The fields of the form of a rule. A tier has two, numbered from one.
const (
	fieldReward      = "reward"
	fieldFee         = "fee"
	fieldFeeCategory = "fee_category"
	fieldFeeOff      = "fee_off"
	fieldAbove       = "above"
	fieldRate        = "rate"
	// fieldForeign is the field of the form of an expense that says it was bought abroad.
	fieldForeign = "foreign"
)

// What the page says was just done, and what it refused a form for.
var (
	rulesDone = map[string]string{
		"set":     "規則存好了。之後在這個帳戶記的支出會照它多記。",
		"removed": "規則移除了。已經照它記下的草稿和交易不會動。",
		"fee_off": "手續費關掉了，設定還留著。之後記的支出不會加手續費；已經記下的不會動。",
		"fee_on":  "手續費打開了。之後勾了「國外交易」的支出會加手續費。",
	}
	rulesRefused = map[refusal]string{
		"form":    "表單不完整，這次沒有存。請再送一次。",
		"account": "要選一個帳戶。",
		"number":  "數字要是 0 以上的半形數字，例如 2000、3 或 1.5，小數點用句點。一級的兩格要一起填或一起留空。",
		"tiers":   "有回饋就要選回饋的幣別，並填一到三級，每一級的起點不能一樣；沒有回饋就幣別和各級都留空。",
		"range":   "每一級的起點要是 0 以上，回饋要在 0 到 100 % 之間，而且至少有一級大於 0。",
		"fee":     "手續費要大於 0、最多 100 %，並選一個類別；沒有手續費就兩格都留空。",
		"empty":   "回饋和手續費至少要填一種。要拿掉規則的話，按上面那條規則的「移除」。",
		"gone":    "選的帳戶、幣別或類別已經不能用了。請再選一次。",
		"switch":  "這個帳戶的規則已經不在了，或沒有手續費，所以沒有東西可以開關。",
	}
)

type rulesView struct {
	Done, Refused string
	Rules         []ruleRow
	// What the form is filled with: the rule of the account it was asked for, or what
	// came back with a form that was refused.
	Accounts   []choiceGroup
	Currencies []choice
	Tiers      []tierField
	Fee        string
	FeeOff     bool
	Categories []choiceGroup
}

// ruleRow is a rule as it is told: what it gives back, a line for each tier, and its fee.
type ruleRow struct {
	Account  string
	Reward   []string
	Fee      string
	FeeOff   bool
	EditHref string
	Remove   string
	Switch   string
}

// tierField is a tier of the form: the names of its two fields and what they hold.
type tierField struct {
	N                   int
	AboveName, RateName string
	Above, Rate         string
}

func (h *handlers) rules(r *http.Request) (webserver.Page, error) {
	ctx := r.Context()
	names := []string{fieldAccount, fieldReward, fieldFee, fieldFeeCategory, fieldFeeOff, "done", "refused"}
	for n := 1; n <= model.MaxRewardTiers; n++ {
		names = append(names, fmt.Sprint(fieldAbove, n), fmt.Sprint(fieldRate, n))
	}
	q, err := queryOf(r, names...)
	if err != nil {
		return webserver.Page{}, err
	}
	rules, err := h.p.GetAccountRules.GetAccountRules(ctx)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	refs, err := h.loadRefs(ctx, needAccounts|needCategories)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	v := rulesView{Done: rulesDone[q.Get("done")], Refused: rulesRefused[refusal(q.Get("refused"))]}
	for _, rule := range rules {
		row := ruleRow{
			Account: rule.Account, EditHref: link(rulesHref, url.Values{fieldAccount: {rule.Account}}),
			Remove: rulesHref + "/" + rule.AccountID.String() + "/remove",
			Switch: rulesHref + "/" + rule.AccountID.String() + "/fee", FeeOff: rule.FeeOff,
		}
		for i, t := range rule.Tiers {
			part := "當月累計超過 " + t.Above.String() + " " + rule.RewardCurrency + " 的部分"
			if i == 0 && t.Above.IsZero() {
				part = "當月的消費"
			}
			row.Reward = append(row.Reward, part+"回饋 "+t.RatePct.String()+" %")
		}
		if rule.FeePct != nil {
			row.Fee = rule.FeePct.String() + " %，記到「" + rule.FeeCategory + "」"
			if rule.FeeOff {
				row.Fee += "（關著，不會加）"
			}
		}
		v.Rules = append(v.Rules, row)
		// The form is asked for this account and comes with nothing filled: it is filled
		// with the rule, to be changed.
		if q.Get(fieldAccount) == rule.Account && q.Get("refused") == "" {
			q.Set(fieldReward, rule.RewardCurrency)
			for i, t := range rule.Tiers {
				q.Set(fmt.Sprint(fieldAbove, i+1), t.Above.String())
				q.Set(fmt.Sprint(fieldRate, i+1), t.RatePct.String())
			}
			if rule.FeePct != nil {
				q.Set(fieldFee, rule.FeePct.String())
				q.Set(fieldFeeCategory, rule.FeeCategory)
			}
			if rule.FeeOff {
				q.Set(fieldFeeOff, "1")
			}
		}
	}
	v.Accounts = accountChoices(refs, entryAccountKinds[entryExpense], q.Get(fieldAccount))
	v.Currencies = currencyChoices(refs, q.Get(fieldReward))
	if q.Get(fieldReward) == "" {
		// currencyChoices chooses the base currency when none is: no reward is none.
		for i := range v.Currencies {
			v.Currencies[i].Selected = false
		}
	}
	v.Categories = categoryChoices(refs, model.DirectionExpense, q.Get(fieldFeeCategory))
	v.Fee, v.FeeOff = q.Get(fieldFee), q.Get(fieldFeeOff) != ""
	for n := 1; n <= model.MaxRewardTiers; n++ {
		t := tierField{N: n, AboveName: fmt.Sprint(fieldAbove, n), RateName: fmt.Sprint(fieldRate, n)}
		t.Above, t.Rate = q.Get(t.AboveName), q.Get(t.RateName)
		v.Tiers = append(v.Tiers, t)
	}
	return webserver.Page{Name: "rules", Title: "回饋與手續費規則", Nav: navRules, Data: v}, nil
}

// setRule stores the rule that the form says. A form that the one who filled it can put
// right is shown again, filled as it was, and says what to put right.
func (h *handlers) setRule(r *http.Request) (string, error) {
	f := r.PostForm
	err := h.storeRule(r)
	var why refusal
	if !errors.As(err, &why) {
		return link(rulesHref, url.Values{"done": {"set"}}), err
	}
	back := url.Values{"refused": {string(why)}}
	names := []string{fieldAccount, fieldReward, fieldFee, fieldFeeCategory, fieldFeeOff}
	for n := 1; n <= model.MaxRewardTiers; n++ {
		names = append(names, fmt.Sprint(fieldAbove, n), fmt.Sprint(fieldRate, n))
	}
	for _, name := range names {
		if value := f.Get(name); len(value) <= maxFieldLength {
			back.Set(name, value)
		}
	}
	return link(rulesHref, back), nil
}

func (h *handlers) storeRule(r *http.Request) error {
	f := r.PostForm
	in := usecase.SetAccountRuleInput{
		Account: f.Get(fieldAccount), RewardCurrency: f.Get(fieldReward), FeeCategory: f.Get(fieldFeeCategory), FeeOff: f.Get(fieldFeeOff) != "",
	}
	if in.Account == "" {
		return refusal("account")
	}
	for n := 1; n <= model.MaxRewardTiers; n++ {
		above, rate := strings.TrimSpace(f.Get(fmt.Sprint(fieldAbove, n))), strings.TrimSpace(f.Get(fmt.Sprint(fieldRate, n)))
		if above == "" && rate == "" {
			continue
		}
		a, okA := ruleNumber(above)
		p, okP := ruleNumber(rate)
		if !okA || !okP {
			return refusal("number")
		}
		in.Tiers = append(in.Tiers, usecase.RewardTier{Above: a, RatePct: p})
	}
	if fee := strings.TrimSpace(f.Get(fieldFee)); fee != "" {
		pct, ok := ruleNumber(fee)
		if !ok {
			return refusal("number")
		}
		if in.FeeCategory == "" {
			return refusal("fee")
		}
		in.FeePct = &pct
	} else if in.FeeCategory != "" {
		return refusal("fee")
	}
	_, err := h.p.SetAccountRule.SetAccountRule(r.Context(), in)
	var name *usecase.UnknownNameError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &name), errors.Is(err, model.ErrArchived):
		return refusal("gone")
	case errors.Is(err, model.ErrRuleEmpty):
		return refusal("empty")
	case errors.Is(err, model.ErrRuleTiers):
		return refusal("tiers")
	case errors.Is(err, model.ErrRuleTierOutOfRange):
		return refusal("range")
	case errors.Is(err, model.ErrRuleFeeOutOfRange):
		return refusal("fee")
	}
	return fail(err)
}

// removeRule removes the rule of the account of the path. One that is gone already was
// removed.
func (h *handlers) removeRule(r *http.Request) (string, error) {
	id, err := pathID(r.PathValue("account"), "這個帳戶")
	if err != nil {
		return "", err
	}
	if _, err := h.p.RemoveAccountRule.RemoveAccountRule(r.Context(), id); err != nil {
		return "", fail(err)
	}
	return link(rulesHref, url.Values{"done": {"removed"}}), nil
}

// switchFee switches the fee of the rule of the account of the path off, when the form
// says so, or on: the rule is stored again as it is, but for that. A rule that is gone,
// or has no fee, has nothing to switch.
func (h *handlers) switchFee(r *http.Request) (string, error) {
	id, err := pathID(r.PathValue("account"), "這個帳戶")
	if err != nil {
		return "", err
	}
	rules, err := h.p.GetAccountRules.GetAccountRules(r.Context())
	if err != nil {
		return "", fail(err)
	}
	off := r.PostForm.Get(fieldFeeOff) != ""
	for _, rule := range rules {
		if rule.AccountID != id || rule.FeePct == nil {
			continue
		}
		in := usecase.SetAccountRuleInput{
			Account: rule.Account, RewardCurrency: rule.RewardCurrency, Tiers: rule.Tiers,
			FeePct: rule.FeePct, FeeCategory: rule.FeeCategory, FeeOff: off,
		}
		_, err := h.p.SetAccountRule.SetAccountRule(r.Context(), in)
		var name *usecase.UnknownNameError
		switch {
		case errors.As(err, &name), errors.Is(err, model.ErrArchived):
			return link(rulesHref, url.Values{"refused": {"gone"}}), nil
		case err != nil:
			return "", fail(err)
		case off:
			return link(rulesHref, url.Values{"done": {"fee_off"}}), nil
		}
		return link(rulesHref, url.Values{"done": {"fee_on"}}), nil
	}
	return link(rulesHref, url.Values{"refused": {"switch"}}), nil
}

// ruleNumber is a number of the form of a rule: an amount as amountOf reads it, which may
// be nothing.
func ruleNumber(text string) (decimal.Decimal, bool) {
	text = strings.TrimSpace(text)
	if len(text) > maxAmountLength || !amountPattern.MatchString(text) {
		return decimal.Decimal{}, false
	}
	n, err := decimal.NewFromString(strings.ReplaceAll(text, ",", ""))
	return n, err == nil
}
