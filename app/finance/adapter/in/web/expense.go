package web

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// The one page that writes: an expense is noted as a draft, as the tools of the AI note
// one, and the drafts that were noted are confirmed or discarded. It is there only on
// pages that take forms (webserver.Site.Writes).

const (
	expenseHref = "/app/expenses/new"
	// webSource is where the inbox says the words of an expense noted here came from.
	webSource = "web"
	// formWords is what the inbox keeps as the words of an expense that a form noted.
	formWords = "（網頁表單）"
	// notedDrafts is how many of the noted drafts the page lists.
	notedDrafts = 20
)

// The fields of the form.
const (
	fieldKey         = "key"
	fieldAmount      = "amount"
	fieldCurrency    = "currency"
	fieldCategory    = "category"
	fieldAccount     = "account"
	fieldDate        = "date"
	fieldDescription = "description"
)

// What the page says was just done, by the parameter done.
var doneMessages = map[string]string{
	"noted":     "已記成草稿。確認之後才算進餘額與支出。",
	"already":   "這張表單先前已經送過，這次沒有再記一筆，也沒有改掉原本那筆。要改的話，丟掉下面那筆草稿再記一次。",
	"counted":   "這張表單先前已經送過，記下的那筆也已經處理過了（已確認或已作廢），這次沒有再記一筆。要改的話請 AI 處理。",
	"confirmed": "已確認。",
	"discarded": "已丟掉那筆草稿。",
}

type expenseView struct {
	// Key is the idempotency key of the form: sending it twice notes one expense.
	Key        string
	Today      string
	Done       string
	Currencies []choice
	Categories []choiceGroup
	Accounts   []choiceGroup
	Drafts     []notedDraftRow
	MoreDrafts bool
}

type notedDraftRow struct {
	ID, Href, Day, Kind, Title string
	// Categories are the categories it is of, each once.
	Categories []string
	// Lines are what it does to the accounts, and to what parties owe.
	Lines []notedDraftLine
}

type notedDraftLine struct {
	Account string
	Amount  amountView
}

// expenseAccountKinds are the kinds of account that an expense is paid from, in the order
// the form lists them.
var expenseAccountKinds = []model.AccountKind{
	model.AccountKindCard, model.AccountKindCash, model.AccountKindWallet, model.AccountKindBank,
	model.AccountKindBrokerage, model.AccountKindExchange,
}

func (h *handlers) expenseForm(r *http.Request) (webserver.Page, error) {
	ctx := r.Context()
	q, err := queryOf(r, fieldAccount, fieldCategory, fieldCurrency, "done")
	if err != nil {
		return webserver.Page{}, err
	}
	names, err := h.loadRefs(ctx, needAccounts|needCategories)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	drafts, err := h.p.ListNotedDrafts.ListNotedDrafts(ctx, usecase.ListNotedDraftsInput{Limit: notedDrafts})
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	key, err := uuid.NewV7()
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	v := expenseView{
		Key: key.String(), Today: h.today().Format(time.DateOnly), Done: doneMessages[q.Get("done")],
		Currencies: currencyChoices(names, q.Get(fieldCurrency)),
		Categories: categoryChoices(names, q.Get(fieldCategory)),
		Accounts:   accountChoices(names, q.Get(fieldAccount)),
		MoreDrafts: drafts.HasMore,
	}
	for _, t := range drafts.Drafts {
		v.Drafts = append(v.Drafts, notedDraft(names, t))
	}
	return webserver.Page{Name: "expense", Title: "記支出", Nav: navExpense, Data: v}, nil
}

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
	if !slices.ContainsFunc(out, func(c choice) bool { return c.Value == chosen }) {
		chosen = base
	}
	for i := range out {
		out[i].Selected = out[i].Value == chosen
	}
	return out
}

// categoryChoices are the expense categories in use: a group for each top-level one,
// which has itself first and then those under it. The value is the name as the note
// use cases take it.
func categoryChoices(r *refs, chosen string) []choiceGroup {
	var tops, subs []usecase.Category
	for _, c := range r.categories {
		if c.Direction != string(model.DirectionExpense) || c.ArchivedAt != nil || model.IsSystemCategory(c.ID) {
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
	var out []choiceGroup
	for _, top := range tops {
		g := choiceGroup{Label: top.Name, Choices: []choice{{Value: top.Name, Label: top.Name, Selected: top.Name == chosen}}}
		for _, sub := range subs {
			if *sub.ParentID == top.ID {
				name := top.Name + "/" + sub.Name
				g.Choices = append(g.Choices, choice{Value: name, Label: sub.Name, Selected: name == chosen})
			}
		}
		out = append(out, g)
	}
	return out
}

// accountChoices are the accounts in use that an expense is paid from, a group for each
// kind. The value is the name.
func accountChoices(r *refs, chosen string) []choiceGroup {
	var out []choiceGroup
	for _, kind := range expenseAccountKinds {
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

func notedDraft(r *refs, t usecase.NamedTransaction) notedDraftRow {
	row := notedDraftRow{
		ID: t.ID.String(), Href: "/app/transactions/" + t.ID.String(),
		Day: webserver.FormatDate(t.OccurredOn), Kind: kindLabel(t.Kind), Title: t.Description,
	}
	byCode := make(map[string]uuid.UUID, len(r.instruments))
	for id, i := range r.instruments {
		byCode[i.Code] = id
	}
	for _, p := range t.Postings {
		switch model.Book(p.Book) {
		case model.BookAccount:
			row.Lines = append(row.Lines, notedDraftLine{Account: p.Name, Amount: r.signed(byCode[p.Currency], p.Quantity)})
		case model.BookInstalment:
			// Not charged to the account yet, as the list of transactions says it.
			row.Lines = append(row.Lines, notedDraftLine{Account: p.Name + "・" + unbilledLabel, Amount: r.signed(byCode[p.Currency], p.Quantity)})
		case model.BookDealing:
			row.Lines = append(row.Lines, notedDraftLine{Account: dealingLabel + "：" + p.Name, Amount: r.signed(byCode[p.Currency], p.Quantity)})
		case model.BookExpense, model.BookIncome:
			if !slices.Contains(row.Categories, p.Name) {
				row.Categories = append(row.Categories, p.Name)
			}
		}
	}
	if row.Title == "" {
		row.Title = strings.Join(row.Categories, "、")
	}
	if row.Title == "" {
		row.Title = row.Kind
	}
	return row
}

// noteExpense notes the expense of the form as a draft.
func (h *handlers) noteExpense(r *http.Request) (string, error) {
	f := r.PostForm
	key, err := uuid.Parse(f.Get(fieldKey))
	if err != nil {
		return "", webserver.BadRequest("表單不完整。請回到上一頁重新整理，再送一次。")
	}
	amount, ok := amountOf(f.Get(fieldAmount))
	if !ok {
		return "", webserver.BadRequest("金額要是大於 0 的數字，例如 120、1,250 或 85.5。請用半形數字，小數點用句點。")
	}
	day := h.today()
	if value := f.Get(fieldDate); value != "" {
		day, err = time.Parse(time.DateOnly, value)
		if err != nil || day.Year() < firstYear || day.Year() > lastYear {
			return "", webserver.BadRequest("日期要是 YYYY-MM-DD，例如 2026-11-14。")
		}
	}
	account, category, currency := f.Get(fieldAccount), f.Get(fieldCategory), f.Get(fieldCurrency)
	if account == "" || category == "" || currency == "" {
		return "", webserver.BadRequest("帳戶、類別與幣別都要選。")
	}
	description := strings.TrimSpace(f.Get(fieldDescription))
	user, _ := webserver.UserFrom(r.Context())
	noted, err := h.p.NoteExpense.NoteExpense(r.Context(), usecase.NoteExpenseInput{
		NoteDetails: usecase.NoteDetails{
			Source: webSource, Actor: user.Name, IdempotencyKey: key.String(),
			// A form has no words of the owner, and the inbox refuses a key that comes
			// back with other words: these are the same for a form that was refused, put
			// right and sent again, which then notes its expense.
			Words:       formWords,
			OccurredOn:  day,
			Description: description,
		},
		Account: account, Currency: currency,
		Lines: []usecase.NoteLine{{Category: category, Amount: amount}},
	})
	if err != nil {
		return "", noteRefused(err)
	}
	// A key that noted an expense before notes nothing now, whatever the form says this
	// time: the page must not say that it did. What it noted may be a draft no more.
	done := "noted"
	switch {
	case noted.Duplicate && noted.Transaction.Status == string(model.StatusDraft):
		done = "already"
	case noted.Duplicate:
		done = "counted"
	}
	return link(expenseHref, url.Values{
		fieldAccount: {account}, fieldCategory: {category}, fieldCurrency: {currency}, "done": {done},
	}), nil
}

// amountPattern is an amount as a form may write it: digits, with commas between the
// thousands or none at all, and a point before the decimals. No sign and no exponent,
// and a comma is never a decimal point: 85,5 is refused, not read as 855, and so is
// 0,500, which no one writes for five hundred.
var amountPattern = regexp.MustCompile(`^([1-9]\d{0,2}(,\d{3})+|\d+)(\.\d+)?$`)

// maxAmountLength is the longest an amount may be written, as the tools take it.
const maxAmountLength = 40

func amountOf(text string) (decimal.Decimal, bool) {
	text = strings.TrimSpace(text)
	if len(text) > maxAmountLength || !amountPattern.MatchString(text) {
		return decimal.Decimal{}, false
	}
	amount, err := decimal.NewFromString(strings.ReplaceAll(text, ",", ""))
	return amount, err == nil && amount.IsPositive()
}

// noteRefused is the page for an expense that was not noted: what the one who filled
// the form can put right is said, anything else is a fault.
func noteRefused(err error) error {
	var name *usecase.UnknownNameError
	var rate *usecase.RateUnavailableError
	refused := func(message string) error {
		return &webserver.Error{Status: http.StatusBadRequest, Message: message, Err: err}
	}
	switch {
	case errors.As(err, &name) && name.Ambiguous:
		return refused("有兩個名稱只差大小寫或空白的帳戶或類別，這裡分不出選的是哪一個。這筆請 AI 記。")
	case errors.As(err, &name):
		return refused("選的帳戶、類別或幣別已經不能用了。請回到上一頁重新整理，再選一次。")
	case errors.Is(err, model.ErrTextHasNUL):
		return refused("說明裡有不能存的字元。")
	case errors.As(err, &rate):
		return refused("查不到這一天的匯率，這筆外幣支出沒有記下來。請稍後再試，或請 AI 記並給它台幣金額。")
	case errors.Is(err, model.ErrTooManyDecimals):
		return refused("金額的小數位數比這個幣別能有的多。")
	case errors.Is(err, model.ErrAmountNotPositive), errors.Is(err, usecase.ErrWorthTooLittle):
		return refused("金額太小，記不下來。")
	case errors.Is(err, model.ErrWordsDiffer), errors.Is(err, model.ErrDiscarded), errors.Is(err, model.ErrKindDiffers):
		return refused("這張表單已經送過了。請回到上一頁重新整理，再記一筆。")
	case errors.Is(err, model.ErrArchived):
		return refused("選的帳戶或類別已經封存了。請回到上一頁重新整理，再選一次。")
	}
	return fail(err)
}

// confirmNoted confirms the draft of the path.
func (h *handlers) confirmNoted(r *http.Request) (string, error) {
	id, err := pathID(r.PathValue("id"), "這筆草稿")
	if err != nil {
		return "", err
	}
	if _, err := h.p.ConfirmNotedDrafts.ConfirmNotedDrafts(r.Context(), []uuid.UUID{id}); err != nil {
		return "", draftRefused(err)
	}
	return link(expenseHref, url.Values{"done": {"confirmed"}}), nil
}

// discardNoted discards the draft of the path. One that is gone already was discarded.
func (h *handlers) discardNoted(r *http.Request) (string, error) {
	id, err := pathID(r.PathValue("id"), "這筆草稿")
	if err != nil {
		return "", err
	}
	if _, err := h.p.DiscardNotedDraft.DiscardNotedDraft(r.Context(), id); err != nil {
		return "", draftRefused(err)
	}
	return link(expenseHref, url.Values{"done": {"discarded"}}), nil
}

func draftRefused(err error) error {
	var notNoted *usecase.NotNotedError
	switch {
	case errors.As(err, &notNoted):
		return &webserver.Error{Status: http.StatusBadRequest, Message: "這筆不是在這裡或由 AI 記的，不能在這裡處理。", Err: err}
	case errors.Is(err, model.ErrNotDraft):
		return &webserver.Error{Status: http.StatusBadRequest, Message: "這筆已經不是草稿了。", Err: err}
	case errors.Is(err, model.ErrPartOfPlan):
		return &webserver.Error{Status: http.StatusBadRequest, Message: "這是分期計畫裡的一期，不能單獨處理。", Err: err}
	}
	return fail(err)
}
