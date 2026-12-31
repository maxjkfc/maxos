package web

import (
	"cmp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// entryAccountKinds are the kinds of account that the form of a kind offers, in the order
// it lists them: what pays an expense, what an income arrives at, and for a transfer every
// kind, a card and a loan too, which a transfer pays off.
var entryAccountKinds = map[string][]model.AccountKind{
	entryExpense: {
		model.AccountKindCard, model.AccountKindCash, model.AccountKindWallet, model.AccountKindBank,
		model.AccountKindBrokerage, model.AccountKindExchange,
	},
	entryIncome: {
		model.AccountKindBank, model.AccountKindCash, model.AccountKindWallet,
		model.AccountKindBrokerage, model.AccountKindExchange, model.AccountKindCard,
	},
	entryTransfer: {
		model.AccountKindBank, model.AccountKindCash, model.AccountKindWallet, model.AccountKindCard,
		model.AccountKindBrokerage, model.AccountKindExchange, model.AccountKindLoan,
	},
}

// accountCard is an account as the form that notes offers it: a card in a row that is
// pushed sideways, with the kind of the account under its name.
type accountCard struct {
	Value, Label, Kind string
	// Currency is what the account is used in the most, which a form that leaves the
	// currency to the account notes in.
	Currency string
	Selected bool
}

// currencyAuto is the currency of a form that leaves it to the account: the one the
// account was used in the most of late, or the base currency. No currency has this code,
// which are in capitals.
const currencyAuto = "auto"

// fieldUsual is, once for each account of the form, the currency its card says and its
// name after a bar: a form that leaves the currency to the account is noted in what the
// page said, and not in what the account is used in the most by the time it is sent.
const fieldUsual = "usual"

// usualCurrencies is the currency each account is used in the most, by the name of the
// account and for those used of late only. Only the currencies that are offered count: an
// account that moved coins or shares the most is in the currency it was used in the most.
func usualCurrencies(r *refs, use usecase.GetUseOutput) map[string]string {
	offered := func(id uuid.UUID) bool {
		i, ok := r.instruments[id]
		return ok && i.IsCurrency && i.ArchivedAt == nil
	}
	out := make(map[string]string, len(use.In))
	for id := range use.In {
		if instrument, ok := model.Use(use).Usual(id, offered); ok {
			out[r.accountName(id)] = r.code(instrument)
		}
	}
	return out
}

// usualCurrency is the currency a form that leaves it to the account is noted in.
func usualCurrency(r *refs, usual map[string]string, account string) string {
	if code := usual[account]; code != "" {
		return code
	}
	return r.code(model.BaseCurrencyID)
}

// accountRow is the accounts a field of the form chooses among: the cards that are
// seen, and the others, which are a press away.
type accountRow struct {
	// Field is the name of the field.
	Field string
	Cards []accountCard
	// More are the accounts that the kind of the form did not use of late.
	More []accountCard
}

// accountSet is some of the cards of a row as the page writes them.
type accountSet struct {
	Field string
	// Required says that one of the field has to be chosen: said on the cards that are
	// seen, so that a browser which finds none chosen points at one of those.
	Required bool
	Cards    []accountCard
}

// Seen are the cards that are seen, and Others those a press away.
func (r accountRow) Seen() accountSet {
	return accountSet{Field: r.Field, Required: true, Cards: r.Cards}
}

func (r accountRow) Others() accountSet { return accountSet{Field: r.Field, Cards: r.More} }

// accountRowOf is the row of a field: the cards of the accounts used of late and of the
// one that is chosen, and the others apart. When none was used of late, all are cards.
func accountRowOf(field string, cards []accountCard, used map[string]int) accountRow {
	row := accountRow{Field: field}
	for _, c := range cards {
		if c.Selected || used[c.Value] > 0 {
			row.Cards = append(row.Cards, c)
		} else {
			row.More = append(row.More, c)
		}
	}
	if !slices.ContainsFunc(cards, func(c accountCard) bool { return used[c.Value] > 0 }) {
		row.Cards, row.More = cards, nil
	}
	return row
}

// accountCards are the accounts of the groups as one row: the chosen one first so that it
// is seen without pushing the row, then those used the most times (used is by name), and
// those used as much in the order of the groups. With first, the first is chosen when none
// is.
func accountCards(groups []choiceGroup, used map[string]int, first bool) []accountCard {
	var out []accountCard
	for _, g := range groups {
		for _, c := range g.Choices {
			out = append(out, accountCard{Value: c.Value, Label: c.Label, Kind: g.Label, Selected: c.Selected})
		}
	}
	slices.SortStableFunc(out, func(a, b accountCard) int {
		if a.Selected != b.Selected {
			if a.Selected {
				return -1
			}
			return 1
		}
		return cmp.Compare(used[b.Value], used[a.Value])
	})
	if first && len(out) > 0 && !out[0].Selected {
		out[0].Selected = true
	}
	return out
}

// categoryIcons are the drawings of the top-level categories that have one of their own,
// by name (the layout has them as i-<name>); another category has the plain one.
var categoryIcons = map[string]string{
	"飲食": "food", "交通": "car", "購物": "bag", "娛樂": "film", "醫療": "cross", "家居": "sofa",
	"家庭": "people", "學習": "book", "生活": "sun", "個人": "user", "手續費": "coins",
	"利息支出": "percent", "利息": "percent", "薪水": "wallet", "獎金": "gift", "投資": "trend",
	"退款": "undo", "政府補助": "bank",
}

// categoryTones is how many colours the drawings of the categories take turns at.
const categoryTones = 8

// currencyChoices are the currencies in use, the base currency first and chosen unless
// another is.
func currencyChoices(r *refs, chosen string) []choice {
	var out []choice
	for _, i := range r.instruments {
		if i.IsCurrency && i.ArchivedAt == nil {
			out = append(out, choice{Value: i.Code, Label: i.Code})
		}
	}
	base := r.code(model.BaseCurrencyID)
	slices.SortFunc(out, func(a, b choice) int {
		if (a.Value == base) != (b.Value == base) {
			if a.Value == base {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Value, b.Value)
	})
	// One that was chosen and is not offered any more is not replaced by the base currency.
	if chosen == "" {
		chosen = base
	}
	for i := range out {
		out[i].Selected = out[i].Value == chosen
	}
	return out
}

// categoryChoices are the categories of a direction in use: a group for each top-level
// one, which has itself first and then those under it. The value is the name as the note
// use cases take it. Those used the most times come first, a top-level one counting what
// is under it too, and those used as much are by name. The colour of a group is that of
// its place by name, so that it stays the same whatever is used.
func categoryChoices(r *refs, direction model.Direction, chosen string, used map[uuid.UUID]int) []choiceGroup {
	var tops, subs []usecase.Category
	for _, c := range r.categories {
		if c.Direction != string(direction) || c.ArchivedAt != nil || model.IsSystemCategory(c.ID) {
			continue
		}
		if c.ParentID == nil {
			tops = append(tops, c)
		} else {
			subs = append(subs, c)
		}
	}
	byName := func(a, b usecase.Category) int { return strings.Compare(a.Name, b.Name) }
	slices.SortFunc(tops, byName)
	slices.SortFunc(subs, byName)
	slices.SortStableFunc(subs, func(a, b usecase.Category) int { return cmp.Compare(used[b.ID], used[a.ID]) })
	var out []choiceGroup
	times := make(map[string]int, len(tops))
	for _, top := range tops {
		g := choiceGroup{
			Label: top.Name, Choices: []choice{{Value: top.Name, Label: top.Name, Selected: top.Name == chosen}},
			Icon: cmp.Or(categoryIcons[top.Name], "dots"), Tone: len(out)%categoryTones + 1,
		}
		times[top.Name] = used[top.ID]
		for _, sub := range subs {
			if *sub.ParentID == top.ID {
				name := top.Name + "/" + sub.Name
				g.Choices = append(g.Choices, choice{Value: name, Label: sub.Name, Selected: name == chosen})
				times[top.Name] += used[sub.ID]
			}
		}
		out = append(out, g)
	}
	slices.SortStableFunc(out, func(a, b choiceGroup) int { return cmp.Compare(times[b.Label], times[a.Label]) })
	return out
}

// accountChoices are the accounts in use of the kinds, a group for each kind. The value
// is the name.
func accountChoices(r *refs, kinds []model.AccountKind, chosen string) []choiceGroup {
	var out []choiceGroup
	for _, kind := range kinds {
		g := choiceGroup{Label: accountKindLabel(string(kind))}
		for _, a := range r.accounts {
			if a.Kind == string(kind) && a.ArchivedAt == nil {
				g.Choices = append(g.Choices, choice{Value: a.Name, Label: a.Name, Selected: a.Name == chosen})
			}
		}
		if len(g.Choices) > 0 {
			out = append(out, g)
		}
	}
	return out
}
