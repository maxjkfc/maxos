package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// fieldNext is the field of the buttons of a draft that says the draft to stop at, which
// is the one after it.
const fieldNext = "next"

// draftsLooked is how many noted drafts are looked through for the one that a form is a
// change of, a page of them at a time.
const (
	draftsPage   = 100
	draftsLooked = 500
)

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
	// Area is the area it has, and empty for none.
	Area string
	// Lines are what it does to the accounts, and to what parties owe.
	Lines []notedDraftLine
	// Twice is the expense that it may be once more; nil when it is like none.
	Twice *twiceView
	// Picture is the picture it was read off, and empty for none.
	Picture string
}

type notedDraftLine struct {
	Account string
	Amount  amountView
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
	// Twice is how many of them may be there already.
	Twice int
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
	twice, err := h.likelyTwice(ctx)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	pictures, err := h.pictures(ctx)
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
		row.Picture = pictures[row.ID]
		if row.Twice = twice[row.ID]; row.Twice != nil {
			v.Twice++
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
// fee, an instalment plan, a dividend, a posting date). Its project is not in the form, nor
// is the area of what is no expense: the change carries them over (note). What it is worth in TWD is worked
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
	filled.Set(fieldArea, t.Area)
	filled.Set(fieldAccount, accounts[0].Name)
	filled.Set(fieldCategory, categories[0].Name)
	filled.Set(fieldCurrency, accounts[0].Currency)
	filled.Set(fieldAmount, accounts[0].Quantity.Abs().String())
	return filled, true
}

func notedDraft(r *refs, t usecase.NamedTransaction) notedDraftRow {
	row := notedDraftRow{
		ID: t.ID.String(), Href: "/app/transactions/" + t.ID.String(),
		Day: webserver.FormatDate(t.OccurredOn), Kind: kindLabel(t.Kind), Title: t.Description, Area: t.Area,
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
