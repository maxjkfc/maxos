package web

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// The pages that write: on one an expense, an income or a transfer is noted as a draft,
// as the tools of the AI note one, and on another the drafts that were noted are
// confirmed or discarded. They are there only on pages that take forms
// (webserver.Site.Writes). Here is the form; what it offers is in expense_choices.go, what
// is noted when it is sent in expense_note.go, and the page of the drafts in drafts.go.

const (
	expenseHref = "/app/expenses/new"
	// webSource is where the inbox says the words of an expense noted here came from.
	webSource = "web"
	// formWords is what the inbox keeps as the words of an expense that a form noted.
	formWords = "（網頁表單）"
	// notedCounted is how many of the noted drafts the form counts before it says only
	// that there are more: it lists none, and says how many wait on their own page.
	notedCounted = 20
	// notedHref is the page of the noted drafts, which a draft confirmed or discarded
	// comes back to: the next draft is where the last one was, with no form above it to
	// scroll past. notedListed is how many it lists.
	notedHref   = "/app/expenses/drafts"
	notedListed = 50
)

// The fields of the form.
const (
	fieldKey  = "key"
	fieldKind = "kind"
	// fieldReplaces is the draft that the form is a change of: once what the form says is
	// noted, that draft is discarded.
	fieldReplaces    = "replaces"
	fieldTo          = "to"
	fieldAmount      = "amount"
	fieldCurrency    = "currency"
	fieldCategory    = "category"
	fieldAccount     = "account"
	fieldDate        = "date"
	fieldDescription = "description"
	fieldArea        = "area"
)

// The kinds of transaction the form notes, by the field kind; an expense when it is not
// given.
const (
	entryExpense  = "expense"
	entryIncome   = "income"
	entryTransfer = "transfer"
)

var entryKinds = []string{entryExpense, entryIncome, entryTransfer}

// maxFieldLength is the longest a field that is filled may be, in bytes, for the form to
// be shown again with it: what was filled goes back in the address. It is more than the
// 200 characters the form takes for a description.
const maxFieldLength = 800

// sharedFields are the fields that every kind of the form has: the links to the other
// kinds keep them.
var sharedFields = []string{fieldAccount, fieldCurrency, fieldAmount, fieldDate, fieldDescription, fieldKey}

// maxDescription is how many characters the field of the description takes.
const maxDescription = 200

// What the page says was just done, by the parameter done.
var doneMessages = map[string]string{
	"noted":     "已記成草稿。確認之後才算進餘額。",
	"already":   "這張表單先前已經送過，這次沒有再記一筆，也沒有改掉先前記下的那筆。要改的話，在「確認草稿」頁按那筆草稿的「修改」。",
	"counted":   "這張表單先前已經送過，記下的那筆也已經處理過了（已確認或已作廢），這次沒有再記一筆。要改的話請 AI 處理。",
	"replaced":  "已改好：記成新的草稿，原本那筆丟掉了。確認之後才算進餘額。",
	"kept":      "已記成新的草稿，但原本那筆已經不是草稿了（可能已經確認），沒有動它。兩筆都在，請看要留哪一筆。",
	"doubled":   "已記成新的草稿。原本那筆剛剛已經不在了：要是在別處也改過，草稿會有兩筆，請丟掉一筆。",
	"leftover":  "已記成新的草稿，但丟掉原本那筆時出了錯，兩筆都在。請丟掉舊的那一筆。",
	"finished":  "這張表單先前已經送過：沒有再記一筆，也沒有照這次填的改。原本那筆現在丟掉了，留下的是先前送出的內容，請看對不對。",
	"settled":   "這張表單先前已經送過，記下的那筆也已經確認或作廢了，這次沒有再記一筆。原本那筆草稿沒有動：不需要就丟掉。",
	"stale":     "這張表單先前已經送過，這次沒有再記一筆，留下的是先前送出的內容。原本那筆已經不是草稿了（可能已經確認），沒有動它：兩筆都在，請看要留哪一筆。",
	"pending":   "這張表單先前已經送過，這次沒有再記一筆，留下的是先前送出的內容。丟掉原本那筆時又出了錯，兩筆都在：請丟掉舊的那一筆。",
	"confirmed": "已確認。",
	"discarded": "已丟掉那筆草稿。",
	// What the form says when it was asked to confirm what it notes at once.
	"recorded":    "已記帳並確認。",
	"unconfirmed": "已記成草稿，但確認沒有成功，還沒算進餘額。請到「確認草稿」頁確認。",
	"held":        "已記成草稿，沒有確認：照這個帳戶的規則該多記的回饋或手續費沒有記成。到「確認草稿」頁按那筆的「修改」再送一次會重新補記（國外交易要再勾一次）；或直接確認，缺的請 AI 補記。",
	"waiting":     "這張表單先前已經送過，這次沒有再記一筆，也沒有確認：先前記下的那筆還是草稿，內容可能和這次填的不同。請到「確認草稿」頁看過再確認。",
	"all":         "剛才列出的草稿都確認了。",
	"moved":       "清單已經變了（有草稿在別處被確認、丟掉或修改），所以這次按的沒有確認任何一筆。還沒確認的草稿都列在這一頁。",
}

type expenseView struct {
	// Key is the idempotency key of the form: sending it twice notes one expense.
	Key string
	// Kind is what the form notes, and Kinds are the links to the form of each.
	Kind  string
	Kinds []spanLink
	// Day, Amount and Description are what the form is filled with.
	Day, Amount, Description string
	Done                     string
	// Refused is why the form that was sent noted nothing.
	Refused string
	// Replaces is the draft that the form is a change of, and Editing what it is called;
	// both are empty for a form that notes something new.
	Replaces, Editing string
	// Picture is the picture that the draft was read off, and empty for none.
	Picture string
	// Gone says that the draft the form was to be a change of cannot be changed here.
	Gone string
	// EditingArea and EditingProject are the area and the project of the draft, which the
	// change keeps whatever the form says; empty for none. An expense has a field for its
	// area.
	EditingArea, EditingProject string
	// Areas are the areas that an expense can be given, and AreaGone the one that the form
	// was to be filled with and that is in use no more.
	Areas      []choice
	AreaGone   string
	Currencies []choice
	// Categories are those of the kind; a transfer has none.
	Categories []choiceGroup
	// Accounts are the accounts that pay or are paid into, and ToAccounts those a
	// transfer goes to.
	Accounts, ToAccounts accountRow
	// CurrencyGone says that the currency the form came back with is not offered any more:
	// nothing is chosen then, so that the browser does not choose the first that is offered
	// in its place. A category or an account that is gone needs no such word: none of what
	// is pressed is chosen.
	CurrencyGone bool
	// Waiting is how many noted drafts wait to be confirmed, as the link to their page
	// says it; empty when none does.
	Waiting string
	// AsksForeign says that the rule of some account has a fee for a purchase abroad, and
	// has it on: the form of an expense asks whether it is one then, and Foreign is its
	// answer.
	AsksForeign, Foreign bool
	// Also is what a rule noted with what was just noted.
	Also string
}

// What the page says a rule noted with what was just noted and confirmed with it.
var alsoRecorded = map[string]string{
	"reward": "照這個帳戶的規則，也記了一筆回饋，一起確認了。",
	"fee":    "照這個帳戶的規則，也記了一筆國外交易手續費，一起確認了。",
	"both":   "照這個帳戶的規則，也記了回饋和國外交易手續費各一筆，一起確認了。",
	"failed": "照這個帳戶的規則該多記的回饋或手續費沒有記成，缺的請自己補記。",
}

// What the page says a rule noted with what was just noted, by the parameter also.
var alsoMessages = map[string]string{
	"reward": "照這個帳戶的規則，也記了一筆回饋的草稿，會跟著這筆一起確認或丟掉。",
	"fee":    "照這個帳戶的規則，也記了一筆國外交易手續費的草稿，會跟著這筆一起確認或丟掉。",
	"both":   "照這個帳戶的規則，也記了回饋和國外交易手續費各一筆草稿，會跟著這筆一起確認或丟掉。",
	"failed": "照這個帳戶的規則該多記的回饋或手續費沒有記成。請在「確認草稿」頁看那筆草稿，缺的請自己補記。",
}

// entryKind is the kind a form or a page is of: an expense unless it says another.
func entryKind(value string) (string, bool) {
	if value == "" {
		return entryExpense, true
	}
	return value, slices.Contains(entryKinds, value)
}

func (h *handlers) expenseForm(r *http.Request) (webserver.Page, error) {
	ctx := r.Context()
	q, err := queryOf(r, fieldKind, fieldKey, fieldReplaces, fieldAccount, fieldTo, fieldCategory, fieldCurrency, fieldAmount, fieldDate, fieldDescription, fieldArea, fieldForeign, "done", "also", "refused")
	if err != nil {
		return webserver.Page{}, err
	}
	names, err := h.loadRefs(ctx, needAccounts|needCategories|needAreas)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	rows, more, err := h.rowsOfDrafts(ctx, names, notedCounted)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	waiting := ""
	switch {
	case more || len(rows) > notedCounted:
		waiting = fmt.Sprintf("%d 筆以上的", notedCounted)
	case len(rows) > 0:
		waiting = fmt.Sprintf("%d 筆", len(rows))
	}
	// The form is a change of a draft: it is filled with the draft, unless it comes back
	// with what was filled since. A draft that is gone, or that the form cannot say all
	// of, is not changed here.
	var editing, editingArea, editingProject string
	gone := false
	if replaces := q.Get(fieldReplaces); replaces != "" {
		old, filled, err := h.changeable(ctx, names, replaces)
		switch {
		case err != nil:
			return webserver.Page{}, fail(err)
		case old == nil:
			gone = true
			q.Del(fieldReplaces)
		default:
			editing, editingArea, editingProject = notedDraft(names, *old).Title, old.Area, old.Project
			if q.Get("refused") == "" && q.Get(fieldAmount) == "" {
				for name, values := range filled {
					q[name] = values
				}
			}
			// A change keeps the kind of the draft: the form of another kind has other fields.
			q.Set(fieldKind, filled.Get(fieldKind))
		}
	}
	kind, ok := entryKind(q.Get(fieldKind))
	if !ok {
		return webserver.Page{}, webserver.BadRequest("kind 必須是 expense、income 或 transfer。")
	}
	// A form that was refused comes back with its key: had the key noted something before
	// (the form sent, the answer lost, and then sent again changed), putting the form right
	// notes nothing more and says so.
	key, err := uuid.Parse(q.Get(fieldKey))
	if err != nil {
		if key, err = uuid.NewV7(); err != nil {
			return webserver.Page{}, fail(err)
		}
	}
	// The day that was filled, when the form comes back; today otherwise.
	day := h.today().Format(time.DateOnly)
	if _, err := time.Parse(time.DateOnly, q.Get(fieldDate)); err == nil {
		day = q.Get(fieldDate)
	}
	v := expenseView{
		Key: key.String(), Kind: kind, Day: day, Amount: q.Get(fieldAmount), Description: q.Get(fieldDescription),
		Done: doneMessages[q.Get("done")], Refused: refusedMessages[refusal(q.Get("refused"))], Also: alsoMessages[q.Get("also")],
		Replaces: q.Get(fieldReplaces), Editing: editing, EditingArea: editingArea, EditingProject: editingProject,
		Foreign:    q.Get(fieldForeign) != "",
		Currencies: currencyChoices(names, q.Get(fieldCurrency)),
		Waiting:    waiting,
	}
	if v.Replaces != "" {
		pictures, err := h.pictures(ctx)
		if err != nil {
			return webserver.Page{}, fail(err)
		}
		v.Picture = pictures[v.Replaces]
	}
	if q.Get("done") == "recorded" {
		v.Also = alsoRecorded[q.Get("also")]
	}
	// What was used most of late is offered first: the accounts by what the kind of the form
	// used them for, since the card that pays the most is not where a salary goes.
	use, err := h.p.GetUse.GetUse(ctx)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	byName := func(times map[uuid.UUID]int) map[string]int {
		out := make(map[string]int, len(times))
		for id, n := range times {
			out[names.accountName(id)] = n
		}
		return out
	}
	used := map[string]map[uuid.UUID]int{entryExpense: use.Spending, entryIncome: use.Earning, entryTransfer: use.From}[kind]
	// The currency is left to the account unless the form came back with one. Each card
	// says which that is, since the page cannot change the list when a card is pressed.
	asked := q.Get(fieldCurrency)
	if asked == "" || asked == currencyAuto {
		for i := range v.Currencies {
			v.Currencies[i].Selected = false
		}
	}
	v.Currencies = append([]choice{{Value: currencyAuto, Label: "照帳戶", Selected: asked == "" || asked == currencyAuto}}, v.Currencies...)
	usual := usualCurrencies(names, use)
	// The account that pays is the first one offered unless the form came back with one,
	// as a list of options would have it; where a transfer goes to is always asked.
	paying := accountCards(accountChoices(names, entryAccountKinds[kind], q.Get(fieldAccount)), byName(used), q.Get(fieldAccount) == "")
	for i := range paying {
		paying[i].Currency = usualCurrency(names, usual, paying[i].Value)
	}
	v.Accounts = accountRowOf(fieldAccount, paying, byName(used))
	switch kind {
	case entryTransfer:
		v.ToAccounts = accountRowOf(fieldTo, accountCards(accountChoices(names, entryAccountKinds[kind], q.Get(fieldTo)), byName(use.To), false), byName(use.To))
	case entryIncome:
		v.Categories = categoryChoices(names, model.DirectionIncome, q.Get(fieldCategory), use.Categories)
	default:
		v.Categories = categoryChoices(names, model.DirectionExpense, q.Get(fieldCategory), use.Categories)
	}
	v.CurrencyGone = asked != "" && !slices.ContainsFunc(v.Currencies, func(c choice) bool { return c.Value == asked })
	for _, k := range entryKinds {
		keep := url.Values{fieldKind: {k}}
		for _, name := range sharedFields {
			keep.Set(name, q.Get(name))
		}
		v.Kinds = append(v.Kinds, spanLink{Label: kindLabel(k), Href: link(expenseHref, keep), Selected: k == kind})
	}
	if gone {
		v.Gone = "要修改的那筆草稿已經不在了，或這裡改不了。這張表單會記成新的一筆。"
	}
	if kind == entryExpense {
		asked := q.Get(fieldArea)
		for _, area := range names.areas {
			v.Areas = append(v.Areas, choice{Value: area, Label: area, Selected: area == asked})
		}
		if asked != "" && !slices.Contains(names.areas, asked) {
			v.AreaGone = asked
		}
	}
	if kind == entryExpense && h.p.GetAccountRules != nil {
		rules, err := h.p.GetAccountRules.GetAccountRules(ctx)
		if err != nil {
			return webserver.Page{}, fail(err)
		}
		for _, rule := range rules {
			v.AsksForeign = v.AsksForeign || (rule.FeePct != nil && !rule.FeeOff)
		}
	}
	return webserver.Page{Name: "expense", Title: "記帳", Nav: navExpense, Data: v}, nil
}
