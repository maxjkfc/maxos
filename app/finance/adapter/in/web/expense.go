package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// The pages that write: on one an expense, an income or a transfer is noted as a draft,
// as the tools of the AI note one, and on another the drafts that were noted are
// confirmed or discarded. They are there only on pages that take forms
// (webserver.Site.Writes).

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

// fieldNext is the field of the buttons of a draft that says the draft to stop at, which
// is the one after it.
const fieldNext = "next"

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

// discardWait is how long the draft that a change takes the place of is given to go.
const discardWait = 10 * time.Second

// moveWait is how long an invoice is given to go with the draft its draft was changed into.
const moveWait = 5 * time.Second

// moveInvoice has the invoice that was noted as from, if there is one, noted as to. It
// is not what the change is for: one that is not moved is logged, and the page of the
// invoices tells it as one whose draft is gone.
func (h *handlers) moveInvoice(r *http.Request, from, to uuid.UUID) {
	if h.p.MoveInvoice == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), moveWait)
	defer cancel()
	if err := h.p.MoveInvoice.MoveInvoice(ctx, from, to); err != nil {
		slog.ErrorContext(r.Context(), "keep the invoice with the draft that its draft was changed into", "from", from, "to", to, "err", err)
	}
}

// draftsLooked is how many noted drafts are looked through for the one that a form is a
// change of, a page of them at a time.
const (
	draftsPage   = 100
	draftsLooked = 500
)

// refusal is a form that noted nothing for a reason the one who filled it can put right:
// the form is shown again, filled as it was, and says which.
type refusal string

func (r refusal) Error() string { return "the form was refused: " + string(r) }

// What the form says it was refused for, by the parameter refused.
var refusedMessages = map[refusal]string{
	"form":      "表單不完整，這次沒有記下來。請再送一次。",
	"amount":    "金額要是大於 0 的數字，例如 120、1,250 或 85.5。請用半形數字，小數點用句點。",
	"date":      "日期要是 YYYY-MM-DD，例如 2026-11-14。",
	"choose":    "帳戶、類別與幣別都要選。",
	"same":      "轉出與轉入要是兩個不同的帳戶。",
	"ambiguous": "有兩個名稱只差大小寫或空白的帳戶或類別，這裡分不出選的是哪一個。這筆請 AI 記。",
	"gone":      "選的帳戶、類別或幣別已經不能用了。請再選一次。",
	"text":      "說明裡有不能存的字元。",
	"rate":      "查不到這一天的匯率，這筆外幣的沒有記下來。請稍後再試，或請 AI 記並給它台幣金額。",
	"decimals":  "金額的小數位數比這個幣別能有的多。",
	"small":     "金額太小，記不下來。",
	"sent":      "這張表單已經送過了。到「確認草稿」頁看有沒有那一筆，沒有的話再送一次。",
	"archived":  "選的帳戶或類別已經封存了。請再選一次。",
	"changed":   "要修改的那筆草稿已經不在了：可能剛才已經改好（看「確認草稿」頁），或已經確認、丟掉，或這裡改不了。這次沒有再記一筆。要記成新的一筆的話，再送一次。",
	"place":     "原本那筆的領域或專案已經不能用了，這裡改不了它。這筆請 AI 改。",
}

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

// fieldThen is the field of the button that sent the form, and thenConfirm its value
// when what the form notes is to be confirmed at once and not left a draft.
const (
	fieldThen   = "then"
	thenConfirm = "confirm"
)

// confirmWait is how long what a form noted is given to be confirmed, the form having
// asked for it.
const confirmWait = 10 * time.Second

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
	// Gone says that the draft the form was to be a change of cannot be changed here.
	Gone string
	// EditingArea and EditingProject are the area and the project of the draft, which the
	// change keeps whatever the form says; empty for none.
	EditingArea, EditingProject string
	Currencies                  []choice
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
	// Also is what a rule noted with what was just noted.
	AsksForeign, Foreign bool
	Also                 string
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

// The words that a draft which a rule noted is told with.
var followLabels = map[string]string{
	string(model.FollowReward): "照規則的回饋",
	string(model.FollowFee):    "照規則的手續費",
}

// notedFollower is a draft that a rule noted with another, told under that one.
type notedFollower struct {
	// ID is the draft, which a link to it finds under the one it follows.
	ID    string
	Label string
	Lines []notedDraftLine
}

type notedDraftRow struct {
	ID, Href, Day, Kind, Title string
	// EditHref is the form filled with it, and empty for a draft that the form cannot say
	// all of.
	EditHref string
	// Next is the draft the page of the drafts stops at once this one is gone: the
	// one after it, or the one before the last. Said is what was just done, on the draft
	// the page stopped at.
	Next, Said string
	// With are the drafts that a rule noted with it, which go where it goes.
	With []notedFollower
	// Categories are the categories it is of, each once.
	Categories []string
	// Lines are what it does to the accounts, and to what parties owe.
	Lines []notedDraftLine
}

type notedDraftLine struct {
	Account string
	Amount  amountView
}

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

// entryKind is the kind a form or a page is of: an expense unless it says another.
func entryKind(value string) (string, bool) {
	if value == "" {
		return entryExpense, true
	}
	return value, slices.Contains(entryKinds, value)
}

func (h *handlers) expenseForm(r *http.Request) (webserver.Page, error) {
	ctx := r.Context()
	q, err := queryOf(r, fieldKind, fieldKey, fieldReplaces, fieldAccount, fieldTo, fieldCategory, fieldCurrency, fieldAmount, fieldDate, fieldDescription, fieldForeign, "done", "also", "refused")
	if err != nil {
		return webserver.Page{}, err
	}
	names, err := h.loadRefs(ctx, needAccounts|needCategories)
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

// rowsOfDrafts are the newest noted drafts as a list tells them (notedRows): at least one
// row more than most, when there are so many, and whether there are drafts beyond those
// that were read. What a rule noted with a draft is no row of its own, and at most two
// come with one: three times as many drafts are read as rows are wanted, so that the
// rows are cut where a draft and what came with it are whole.
func (h *handlers) rowsOfDrafts(ctx context.Context, r *refs, most int) ([]notedDraftRow, bool, error) {
	page, err := h.p.ListNotedDrafts.ListNotedDrafts(ctx, usecase.ListNotedDraftsInput{Limit: 3 * (most + 1)})
	if err != nil {
		return nil, false, err
	}
	return notedRows(r, page.Drafts), page.HasMore, nil
}

// notedRows are the drafts as a list tells them. One that a rule noted with another that
// is listed is told under that one, and is no row of its own: it goes where that one
// goes. One whose expense is not listed is a row, and says what it is.
func notedRows(r *refs, drafts []usecase.NamedTransaction) []notedDraftRow {
	at := make(map[uuid.UUID]int, len(drafts))
	listed := func(id uuid.UUID) bool {
		return slices.ContainsFunc(drafts, func(t usecase.NamedTransaction) bool { return t.ID == id })
	}
	var rows []notedDraftRow
	for _, t := range drafts {
		if t.Follows != nil && listed(*t.Follows) {
			continue
		}
		row := notedDraft(r, t)
		if t.Follows != nil {
			row.Kind += "・" + followLabels[t.FollowKind]
		} else if _, can := formOf(r, t); can {
			row.EditHref = link(expenseHref, url.Values{fieldReplaces: {row.ID}})
		}
		at[t.ID] = len(rows)
		rows = append(rows, row)
	}
	// The newest is first, and the reward is noted before the fee: backwards, they are
	// told in that order.
	for _, t := range slices.Backward(drafts) {
		if t.Follows == nil {
			continue
		}
		if i, ok := at[*t.Follows]; ok {
			rows[i].With = append(rows[i].With, notedFollower{ID: t.ID.String(), Label: followLabels[t.FollowKind], Lines: notedDraft(r, t).Lines})
		}
	}
	return rows
}

// saidAtNext is what the draft that the page stops at says was done to the one that went.
// Whatever else was done is of the draft the page stops at, and is said as it is.
var saidAtNext = map[string]string{
	"confirmed": "剛才那筆已確認。",
	"discarded": "剛才那筆已丟掉。",
}

// notedView is the page of the noted drafts.
type notedView struct {
	// Done is what was just done, and Also what a rule noted with it, when the page
	// stopped at no draft that could say them.
	Done, Also string
	Drafts     []notedDraftRow
	MoreDrafts bool
	// Count is how many drafts are listed, which is what confirming all of them confirms.
	Count int
	// All is the list of every draft, the ones that are not confirmed here among them.
	All string
}

func (h *handlers) noted(r *http.Request) (webserver.Page, error) {
	ctx := r.Context()
	q, err := queryOf(r, "done", "also", "at")
	if err != nil {
		return webserver.Page{}, err
	}
	names, err := h.loadRefs(ctx, needAccounts|needCategories)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	// One row more than is listed: the last that is listed goes on to it.
	listed, more, err := h.rowsOfDrafts(ctx, names, notedListed)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	beyond := ""
	if len(listed) > notedListed {
		listed, beyond = listed[:notedListed], listed[notedListed].ID
	}
	v := notedView{Done: doneMessages[q.Get("done")], Also: alsoMessages[q.Get("also")], MoreDrafts: more || beyond != "", All: draftsListHref}
	for _, row := range listed {
		// Said on a draft, a draft confirmed or discarded is the one before it and must
		// say so; a change is that draft.
		if row.ID == q.Get("at") && v.Done != "" {
			row.Said = saidAtNext[q.Get("done")]
			if row.Said == "" {
				row.Said = v.Done + v.Also
			}
			v.Done, v.Also = "", ""
		}
		v.Drafts = append(v.Drafts, row)
	}
	for i := range v.Drafts {
		switch {
		case i+1 < len(v.Drafts):
			v.Drafts[i].Next = v.Drafts[i+1].ID
		case beyond != "":
			v.Drafts[i].Next = beyond
		case i > 0:
			v.Drafts[i].Next = v.Drafts[i-1].ID
		}
	}
	v.Count = len(v.Drafts)
	return webserver.Page{Name: "noted", Title: "確認草稿", Nav: navNoted, Data: v}, nil
}

// afterDraft is the page that a draft confirmed or discarded goes back to: that of the
// drafts, at the draft after it.
func afterDraft(r *http.Request, done string) string {
	next, err := uuid.Parse(r.PostForm.Get(fieldNext))
	if err != nil {
		return link(notedHref, url.Values{"done": {done}})
	}
	return link(notedHref, url.Values{"done": {done}, "at": {next.String()}}) + "#d-" + next.String()
}

// changeable is the noted draft of the id and the form filled with it, or nil when there
// is none or the form cannot say all of it. It looks further than the drafts that the page
// lists: a draft of an earlier day is still one that can be changed.
func (h *handlers) changeable(ctx context.Context, r *refs, id string) (*usecase.NamedTransaction, url.Values, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, nil, nil
	}
	// The fee that a rule noted with it is newer, and so comes before it: the form is
	// then one of a purchase abroad.
	foreign := false
	for offset := 0; offset < draftsLooked; offset += draftsPage {
		page, err := h.p.ListNotedDrafts.ListNotedDrafts(ctx, usecase.ListNotedDraftsInput{Limit: draftsPage, Offset: offset})
		if err != nil {
			return nil, nil, err
		}
		for _, t := range page.Drafts {
			if t.Follows != nil && t.Follows.String() == id && t.FollowKind == string(model.FollowFee) {
				foreign = true
			}
			if t.ID.String() != id {
				continue
			}
			filled, can := formOf(r, t)
			if !can {
				return nil, nil, nil
			}
			if foreign {
				filled.Set(fieldForeign, "1")
			}
			return &t, filled, nil
		}
		if !page.HasMore {
			break
		}
	}
	return nil, nil, nil
}

// formOf is the form filled with a draft, when the form can say all of the draft and no
// rule noted it with another: an
// expense or an income of one category from one account, or a transfer between two, in a
// currency that the form offers, with a description that fits its field and nothing that
// the form has no field for (a merchant, tags, a discount, a memo, a share of a party, a
// fee, an instalment plan, a dividend, a posting date). Its area and its project are not
// in the form: the change carries them over (note). What it is worth in TWD is worked
// out anew.
func formOf(r *refs, t usecase.NamedTransaction) (url.Values, bool) {
	if !t.Noted || t.Follows != nil || t.Status != string(model.StatusDraft) || t.Merchant != "" || len(t.Tags) > 0 || t.DividendOf != "" || t.PostedOn != nil ||
		strings.ContainsAny(t.Description, "\r\n") || utf8.RuneCountInString(t.Description) > maxDescription {
		return nil, false
	}
	offered := func(currency string) bool {
		return slices.ContainsFunc(currencyChoices(r, ""), func(c choice) bool { return c.Value == currency })
	}
	var accounts, categories []usecase.NamedPosting
	for _, p := range t.Postings {
		if p.Discount != nil || p.Memo != "" {
			return nil, false
		}
		switch model.Book(p.Book) {
		case model.BookAccount:
			accounts = append(accounts, p)
		case model.BookExpense, model.BookIncome:
			categories = append(categories, p)
		default:
			return nil, false
		}
	}
	filled := url.Values{fieldDate: {t.OccurredOn.Format(time.DateOnly)}, fieldDescription: {t.Description}}
	one := len(accounts) == 1 && len(categories) == 1 && accounts[0].Currency == categories[0].Currency &&
		accounts[0].Quantity.Neg().Equal(categories[0].Quantity)
	switch {
	case one && t.Kind == string(model.KindExpense) && categories[0].Book == string(model.BookExpense) && categories[0].Quantity.IsPositive():
		filled.Set(fieldKind, entryExpense)
	case one && t.Kind == string(model.KindIncome) && categories[0].Book == string(model.BookIncome) && categories[0].Quantity.IsNegative():
		filled.Set(fieldKind, entryIncome)
	case t.Kind == string(model.KindTransfer) && len(accounts) == 2 && len(categories) == 0 && accounts[0].Currency == accounts[1].Currency &&
		accounts[0].Quantity.Neg().Equal(accounts[1].Quantity) && !accounts[0].Quantity.IsZero() && offered(accounts[0].Currency):
		from, to := accounts[0], accounts[1]
		if from.Quantity.IsPositive() {
			from, to = to, from
		}
		filled.Set(fieldKind, entryTransfer)
		filled.Set(fieldAccount, from.Name)
		filled.Set(fieldTo, to.Name)
		filled.Set(fieldCurrency, from.Currency)
		filled.Set(fieldAmount, to.Quantity.String())
		return filled, true
	default:
		return nil, false
	}
	if !offered(accounts[0].Currency) {
		return nil, false
	}
	filled.Set(fieldAccount, accounts[0].Name)
	filled.Set(fieldCategory, categories[0].Name)
	filled.Set(fieldCurrency, accounts[0].Currency)
	filled.Set(fieldAmount, accounts[0].Quantity.Abs().String())
	return filled, true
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

// noteEntry notes what the form says as a draft. A form that the one who filled it can
// put right is shown again, filled as it was, and says what to put right.
func (h *handlers) noteEntry(r *http.Request) (string, error) {
	f := r.PostForm
	kind, known := entryKind(f.Get(fieldKind))
	if !known {
		kind = entryExpense
	}
	next, err := h.note(r, kind, known)
	var why refusal
	if !errors.As(err, &why) {
		return next, err
	}
	back := url.Values{fieldKind: {kind}, "refused": {string(why)}}
	// The key goes back too, unless it is what was refused: a key that noted before then
	// notes nothing more when the form is put right.
	if _, err := uuid.Parse(f.Get(fieldKey)); err == nil && why != "form" && why != "sent" {
		back.Set(fieldKey, f.Get(fieldKey))
	}
	// A form that was a change of a draft comes back as one, unless the draft is why it
	// was refused: then it comes back as a form that notes something new. It keeps its
	// key: when the draft is gone because this very form changed it a moment ago, sending
	// it once more notes nothing.
	if _, err := uuid.Parse(f.Get(fieldReplaces)); err == nil && why != "changed" {
		back.Set(fieldReplaces, f.Get(fieldReplaces))
	}
	for _, name := range []string{fieldAccount, fieldTo, fieldCategory, fieldCurrency, fieldAmount, fieldDate, fieldDescription, fieldForeign} {
		if value := f.Get(name); len(value) <= maxFieldLength {
			back.Set(name, value)
		}
	}
	return link(expenseHref, back), nil
}

func (h *handlers) note(r *http.Request, kind string, known bool) (string, error) {
	f := r.PostForm
	key, err := uuid.Parse(f.Get(fieldKey))
	if err != nil || !known {
		return "", refusal("form")
	}
	amount, ok := amountOf(f.Get(fieldAmount))
	if !ok {
		return "", refusal("amount")
	}
	day := h.today()
	if value := f.Get(fieldDate); value != "" {
		day, err = time.Parse(time.DateOnly, value)
		if err != nil || day.Year() < firstYear || day.Year() > lastYear {
			return "", refusal("date")
		}
	}
	account, to, category, currency := f.Get(fieldAccount), f.Get(fieldTo), f.Get(fieldCategory), f.Get(fieldCurrency)
	switch {
	case account == "" || currency == "", kind == entryTransfer && to == "", kind != entryTransfer && category == "":
		return "", refusal("choose")
	case kind == entryTransfer && account == to:
		return "", refusal("same")
	}
	// Left to the account, the currency is the one its card said: of a transfer, that of
	// the account it takes from. A form that says none of it (it was not made by the page)
	// is noted in what the account is used in the most now.
	if currency == currencyAuto {
		currency = ""
		for _, said := range f[fieldUsual] {
			if code, name, ok := strings.Cut(said, "|"); ok && name == account {
				currency = code
			}
		}
	}
	if currency == "" {
		names, err := h.loadRefs(r.Context(), needAccounts)
		if err != nil {
			return "", fail(err)
		}
		use, err := h.p.GetUse.GetUse(r.Context())
		if err != nil {
			return "", fail(err)
		}
		currency = usualCurrency(names, usualCurrencies(names, use), account)
	}
	user, _ := webserver.UserFrom(r.Context())
	details := usecase.NoteDetails{
		Source: webSource, Actor: user.Name, IdempotencyKey: key.String(),
		// A form has no words of the owner, and the inbox refuses a key that comes back
		// with other words: these are the same for a form that was refused, put right and
		// sent again, which then notes what it says.
		Words:       formWords,
		OccurredOn:  day,
		Description: strings.TrimSpace(f.Get(fieldDescription)),
	}
	// The form is a change of a draft, which has to be there still and of the kind of the
	// form. What the draft has and the form does not is carried over: its area, and its
	// project or that it has none.
	var old *usecase.NamedTransaction
	if raw := f.Get(fieldReplaces); raw != "" {
		names, err := h.loadRefs(r.Context(), needAccounts|needCategories)
		if err != nil {
			return "", fail(err)
		}
		found, filled, err := h.changeable(r.Context(), names, raw)
		if err != nil {
			return "", fail(err)
		}
		if found == nil || filled.Get(fieldKind) != kind {
			return "", refusal("changed")
		}
		old = found
		details.Area, details.Project, details.NoProject = old.Area, old.Project, old.Project == ""
	}
	lines := []usecase.NoteLine{{Category: category, Amount: amount}}
	var noted usecase.NoteOutput
	switch kind {
	case entryIncome:
		noted, err = h.p.NoteIncome.NoteIncome(r.Context(), usecase.NoteIncomeInput{NoteDetails: details, Account: account, Currency: currency, Lines: lines})
	case entryTransfer:
		noted, err = h.p.NoteTransfer.NoteTransfer(r.Context(), usecase.NoteTransferInput{NoteDetails: details, FromAccount: account, ToAccount: to, Instrument: currency, Amount: amount})
	default:
		in := usecase.NoteExpenseInput{NoteDetails: details, Account: account, Currency: currency, Lines: lines, Foreign: f.Get(fieldForeign) != ""}
		if old != nil {
			// The draft it takes the place of is not what the account spent besides it.
			in.Replaces = &old.ID
		}
		noted, err = h.p.NoteExpense.NoteExpense(r.Context(), in)
	}
	if err != nil {
		return "", noteRefused(err)
	}
	// What the rule of the account noted with it, or that it could not.
	also := ""
	for _, with := range noted.FollowOns {
		switch {
		case also == "":
			also = with.What
		case also != with.What:
			also = "both"
		}
	}
	if noted.FollowErr != nil {
		slog.ErrorContext(r.Context(), "note what the rule of the account gives with an expense", "expense", noted.Transaction.ID, "err", noted.FollowErr)
		also = "failed"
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
	// The form was a change of a draft: now that what it says is noted, that draft goes.
	// It is discarded after, so that a form that is refused loses nothing. Whatever comes
	// of it, the page says how many drafts there are now: none of this is one step.
	switch {
	case old == nil, old.ID == noted.Transaction.ID:
		// Nothing to discard: the form noted something new, or its key noted the very
		// draft it names.
	case done == "counted":
		done = "settled"
	default:
		// again is whether the key noted before: nothing was noted now, and no outcome
		// may say that it was.
		again := done == "already"
		// An invoice that was noted as the old draft is noted as the new one from now
		// on, before the old one goes and takes that with it.
		h.moveInvoice(r, old.ID, noted.Transaction.ID)
		// The new draft is there already: the one who sent the form going away does not
		// leave the old one beside it.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), discardWait)
		discarded, err := h.p.DiscardNotedDraft.DiscardNotedDraft(ctx, old.ID)
		cancel()
		var notNoted *usecase.NotNotedError
		refused := errors.As(err, &notNoted) || errors.Is(err, model.ErrNotDraft) || errors.Is(err, model.ErrPartOfPlan)
		if refused {
			// The old one stays, as what the invoice was noted as: it may be confirmed,
			// and the new draft is the one the owner is told to look at.
			h.moveInvoice(r, noted.Transaction.ID, old.ID)
		}
		switch {
		case err == nil && discarded && again:
			// The draft was left when the key noted: the change is finished now, with
			// what was sent then and not with what the form says this time.
			done = "finished"
		case err == nil && discarded:
			done = "replaced"
		case err == nil && !again:
			done = "doubled"
		case err == nil:
		case refused && again:
			done = "stale"
		case refused:
			done = "kept"
		default:
			slog.ErrorContext(r.Context(), "discard the draft that a form was a change of", "draft", old.ID, "err", err)
			done = "leftover"
			if again {
				done = "pending"
			}
		}
	}
	// A change came from the page of the drafts and goes back to it, at what it noted.
	if old != nil {
		at := noted.Transaction.ID.String()
		return link(notedHref, url.Values{"done": {done}, "also": {also}, "at": {at}}) + "#d-" + at, nil
	}
	// The form asked for what it notes to be confirmed at once. Only what was noted just
	// now is: what a key noted before may not be what the form says this time. The draft
	// is there already, so the one who sent the form going away does not leave it half
	// done; one that is not confirmed stays a draft, and the page says so.
	// What the rule of the account should have noted with it and could not is noted when
	// the key comes back, as long as the expense is a draft: so that one is left a draft
	// too. And of a key that noted a draft before, the page says that the draft waits.
	switch asked := f.Get(fieldThen) == thenConfirm; {
	case !asked:
	case done == "already":
		done = "waiting"
	case done != "noted":
	case noted.FollowErr != nil:
		done, also = "held", ""
	default:
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), confirmWait)
		_, err := h.p.ConfirmNotedDrafts.ConfirmNotedDrafts(ctx, []uuid.UUID{noted.Transaction.ID})
		cancel()
		done = "recorded"
		if err != nil {
			slog.ErrorContext(r.Context(), "confirm what a form noted", "transaction", noted.Transaction.ID, "err", err)
			done = "unconfirmed"
		}
	}
	// The next form leaves the currency to the account again: one that was named for this
	// expense is not that of the next, which may be paid by another account.
	return link(expenseHref, url.Values{
		fieldKind: {kind}, fieldAccount: {account}, fieldTo: {to}, fieldCategory: {category}, "done": {done}, "also": {also},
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

// noteRefused is what the ledger refused of a form: a refusal when the one who filled
// the form can put it right, anything else is a fault.
func noteRefused(err error) error {
	var name *usecase.UnknownNameError
	var rate *usecase.RateUnavailableError
	switch {
	case errors.As(err, &name) && (name.What == "area" || name.What == "project"):
		// Only a change carries these, from its draft: the form has no field to choose
		// another in.
		return refusal("place")
	case errors.As(err, &name) && name.Ambiguous:
		return refusal("ambiguous")
	case errors.As(err, &name):
		return refusal("gone")
	case errors.Is(err, model.ErrSameAccount):
		return refusal("same")
	case errors.Is(err, model.ErrTextHasNUL):
		return refusal("text")
	case errors.As(err, &rate):
		return refusal("rate")
	case errors.Is(err, model.ErrTooManyDecimals):
		return refusal("decimals")
	case errors.Is(err, model.ErrAmountNotPositive), errors.Is(err, usecase.ErrWorthTooLittle):
		return refusal("small")
	case errors.Is(err, model.ErrWordsDiffer), errors.Is(err, model.ErrDiscarded), errors.Is(err, model.ErrKindDiffers):
		return refusal("sent")
	case errors.Is(err, model.ErrArchived):
		return refusal("archived")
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
	return afterDraft(r, "confirmed"), nil
}

// confirmListed confirms the drafts that the page listed when the form was sent, all or
// none: not whatever is a draft by now, which the one who pressed has not seen.
func (h *handlers) confirmListed(r *http.Request) (string, error) {
	raw := r.PostForm["id"]
	if len(raw) == 0 || len(raw) > notedListed {
		return "", webserver.BadRequest("沒有要確認的草稿，或一次太多筆。")
	}
	ids := make([]uuid.UUID, 0, len(raw))
	for _, value := range raw {
		id, err := pathID(value, "這筆草稿")
		if err != nil {
			return "", err
		}
		ids = append(ids, id)
	}
	if _, err := h.p.ConfirmNotedDrafts.ConfirmNotedDrafts(r.Context(), ids); err != nil {
		// One of them is gone or is no draft any more: it was dealt with elsewhere since
		// the page listed it. None was confirmed, and the page lists what is there now.
		if errors.Is(err, model.ErrNotFound) || errors.Is(err, model.ErrNotDraft) {
			return link(notedHref, url.Values{"done": {"moved"}}), nil
		}
		return "", draftRefused(err)
	}
	return link(notedHref, url.Values{"done": {"all"}}), nil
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
	return afterDraft(r, "discarded"), nil
}

func draftRefused(err error) error {
	var notNoted *usecase.NotNotedError
	var notAgain *usecase.NotRecordableError
	switch {
	case errors.As(err, &notAgain):
		return &webserver.Error{Status: http.StatusBadRequest, Message: "這是匯入的分期計畫或期初餘額，捨棄之後記不回來，不能在這裡處理。", Err: err}
	case errors.As(err, &notNoted):
		return &webserver.Error{Status: http.StatusBadRequest, Message: "這筆不是在這裡或由 AI 記的，不能在這裡處理。", Err: err}
	case errors.Is(err, model.ErrNotDraft):
		return &webserver.Error{Status: http.StatusBadRequest, Message: "這筆已經不是草稿了。", Err: err}
	case errors.Is(err, model.ErrPartOfPlan):
		return &webserver.Error{Status: http.StatusBadRequest, Message: "這是分期計畫裡的一期，不能單獨處理。", Err: err}
	}
	return fail(err)
}
