package web

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// pageSize is how many transactions a page of the list has. A month with more is on
// more than one page: the list asks the use case for one page at a time, so that
// the cost of a page does not grow with the month.
const pageSize = 100

// transactionsView is the list of the transactions of a period.
type transactionsView struct {
	Nav     periodNav
	Filters filterView
	Rows    []txRow
	// Page is the number of this page, from 1; PrevPage and NextPage are the links
	// to the ones around it, empty where there is none.
	Page     int
	PrevPage string
	NextPage string
	// Filtered is whether any filter is set, which is what an empty list says.
	Filtered bool
}

// filterView is the form that narrows the list: a choice for each filter, with the
// period it keeps.
type filterView struct {
	Period     []param
	Accounts   []choice
	Categories []choiceGroup
	// Instruments are those that are no currency; there is no filter when there are none.
	Instruments []choice
	Statuses    []choice
	Kinds       []choice
	Reset       string
	// WithoutPeriods is whether the list leaves the periods of instalment plans out,
	// which the form keeps, and WithPeriods is the link to the same list with them.
	WithoutPeriods bool
	WithPeriods    string
}

// choice is an option of a select.
type choice struct {
	Value    string
	Label    string
	Selected bool
}

// choiceGroup is choices of a select under a heading. Where the group is drawn, as the
// categories of the form that notes are, Icon is the drawing that stands for it and Tone
// which of the colours of the page it has.
type choiceGroup struct {
	Label   string
	Choices []choice
	Icon    string
	Tone    int
}

// txRow is a transaction as a row of a list: the day, what it was, what it moved and
// what it belongs to.
type txRow struct {
	Href string
	Date string
	// Time is when on the day it happened, as the clock of the user read it, and empty when
	// that is not known.
	Time string
	// Posted is the posting date, when it tells something: the transaction has one
	// and it is not the day it happened.
	Posted string
	// Title is what the row is called: the description, or what a transaction that
	// was given none is of (see rowTitle).
	Title string
	// Details are what the row says under its title, only when there is something to
	// say: the shop, the kind when the categories do not say it, and where it is in an
	// instalment plan. What the title already is, is left out.
	Details []string
	// Categories are what it was spent on or earned from, each after the one it is under; a
	// transaction that has none has its kind there.
	Categories []string
	Accounts   []string

	Status    string
	StatusKey string
	// ConfirmHref is where a draft that was noted is confirmed, on a site that confirms;
	// empty for every other row.
	ConfirmHref string
	Class       string
	Movements   []movement
	Area        string
	Project     string
}

// movement is what a transaction moved on one account, or in one party's dealing,
// or in the principal of an instalment plan that is not yet due.
type movement struct {
	// Where is the account, or says what else the amount is of, when it is not one.
	Where string
	// Indirect is true when the amount is not a posting to an account (the principal
	// of an instalment that is not yet due, a dealing with a party): a row always
	// says what it is then, because it is not what the account holds.
	Indirect bool
	Amount   amountView
}

// transactions lists the transactions of a period, with the filters of the query. It
// asks for one page, and reads the lists that name the rows once.
func (h *handlers) transactions(r *http.Request) (webserver.Page, error) {
	ctx := r.Context()
	q, err := queryOf(r, append([]string{"account", "category", "instrument", "status", "kind", "periods", "page"}, periodParams...)...)
	if err != nil {
		return webserver.Page{}, err
	}
	today := h.today()
	p, err := periodParam(q, today)
	if err != nil {
		return webserver.Page{}, err
	}
	account, withoutAccount, err := accountParam(q)
	if err != nil {
		return webserver.Page{}, err
	}
	category, err := idParam(q, "category")
	if err != nil {
		return webserver.Page{}, err
	}
	instrument, err := idParam(q, "instrument")
	if err != nil {
		return webserver.Page{}, err
	}
	withoutPeriods, err := periodsParam(q)
	if err != nil {
		return webserver.Page{}, err
	}
	page, err := pageParam(q)
	if err != nil {
		return webserver.Page{}, err
	}
	f := listFilter{
		Period: p, Account: account, WithoutAccount: withoutAccount, Category: category, Instrument: instrument,
		WithoutPeriods: withoutPeriods, Status: q.Get("status"), Kind: q.Get("kind"),
	}
	out, err := h.p.ListTransactions.ListTransactions(ctx, usecase.ListTransactionsInput{
		Status:             f.Status,
		Kind:               f.Kind,
		From:               &p.Days.From,
		To:                 &p.Days.To,
		CategoryID:         category,
		InstrumentID:       instrument,
		AccountID:          account,
		WithoutAccount:     withoutAccount,
		ExcludePlanPeriods: withoutPeriods,
		Limit:              pageSize,
		Offset:             (page - 1) * pageSize,
	})
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	names, err := h.loadRefs(ctx, needAccounts|needCategories|needAreas|needProjects|needParties)
	if err != nil {
		return webserver.Page{}, fail(err)
	}

	v := transactionsView{
		Nav:      p.nav(transactionsHref, f.others(), today),
		Filters:  f.form(names),
		Page:     page,
		Filtered: f.Account != nil || f.WithoutAccount || f.Category != nil || f.Instrument != nil || f.WithoutPeriods || f.Status != "" || f.Kind != "",
	}
	if page > 1 {
		v.PrevPage = f.link(page - 1)
	}
	if out.HasMore {
		v.NextPage = f.link(page + 1)
	}
	for _, t := range out.Transactions {
		v.Rows = append(v.Rows, buildRow(names, t, h.location()))
	}
	return webserver.Page{Name: "transactions", Title: "交易", Nav: navTransactions, Data: v}, nil
}

// listFilter is what narrows the list.
type listFilter struct {
	Period  period
	Account *uuid.UUID
	// Category lists the transactions of the category and of those under it.
	Category *uuid.UUID
	// Instrument lists the transactions that move it, and its dividends.
	Instrument *uuid.UUID
	// WithoutAccount lists the transactions that are of no account, which an account
	// cannot be chosen for.
	WithoutAccount bool
	// WithoutPeriods lists an instalment plan by its origin and leaves its periods
	// out, as the drafts are counted.
	WithoutPeriods bool
	Status         string
	Kind           string
}

// noAccount is what the account parameter says to list the transactions that are of
// no account.
const noAccount = "none"

// accountParam reads the account to list the transactions of: an id, or noAccount.
func accountParam(q url.Values) (account *uuid.UUID, without bool, err error) {
	if q.Get("account") == noAccount {
		return nil, true, nil
	}
	account, err = idParam(q, "account")
	return account, false, err
}

// others are the parameters of the filters, which the links to other periods keep.
func (f listFilter) others() url.Values {
	q := url.Values{"status": {f.Status}, "kind": {f.Kind}}
	switch {
	case f.Account != nil:
		q.Set("account", f.Account.String())
	case f.WithoutAccount:
		q.Set("account", noAccount)
	}
	if f.Category != nil {
		q.Set("category", f.Category.String())
	}
	if f.Instrument != nil {
		q.Set("instrument", f.Instrument.String())
	}
	if f.WithoutPeriods {
		q.Set("periods", noPeriods)
	}
	return q
}

// link is a page of the list, with the filters kept.
func (f listFilter) link(page int) string {
	q := f.others()
	if page > 1 {
		q.Set("page", strconv.Itoa(page))
	}
	return f.Period.link(transactionsHref, q)
}

// form is the form of the filters, with the choices that are set marked.
func (f listFilter) form(r *refs) filterView {
	v := filterView{
		Period:         params(f.Period.values()),
		Reset:          f.Period.link(transactionsHref, nil),
		WithoutPeriods: f.WithoutPeriods,
	}
	if f.WithoutPeriods {
		withPeriods := f
		withPeriods.WithoutPeriods = false
		v.WithPeriods = withPeriods.link(1)
	}
	v.Accounts = append(v.Accounts,
		choice{Value: "", Label: "全部帳戶", Selected: f.Account == nil && !f.WithoutAccount},
		choice{Value: noAccount, Label: "沒有帳戶的交易", Selected: f.WithoutAccount},
	)
	for _, a := range r.accounts {
		label := a.Name
		if a.ArchivedAt != nil {
			label += "（已封存）"
		}
		v.Accounts = append(v.Accounts, choice{Value: a.ID.String(), Label: label, Selected: f.Account != nil && *f.Account == a.ID})
	}
	// A name is that of one category of a direction, and may be that of another of the other.
	for _, group := range []option{{string(model.DirectionExpense), "支出"}, {string(model.DirectionIncome), "收入"}} {
		g := choiceGroup{Label: group.Label}
		for _, c := range r.categories {
			if c.Direction != group.Value {
				continue
			}
			label := r.categoryPath(c.ID)
			if c.ArchivedAt != nil {
				label += "（已封存）"
			}
			g.Choices = append(g.Choices, choice{Value: c.ID.String(), Label: label, Selected: f.Category != nil && *f.Category == c.ID})
		}
		// By the label a subcategory comes after the one it is under.
		slices.SortFunc(g.Choices, func(a, b choice) int {
			return cmp.Or(strings.Compare(a.Label, b.Label), strings.Compare(a.Value, b.Value))
		})
		if len(g.Choices) > 0 {
			v.Categories = append(v.Categories, g)
		}
	}
	for _, i := range r.instruments {
		if !i.IsCurrency {
			v.Instruments = append(v.Instruments, choice{Value: i.ID.String(), Label: r.instrumentName(i.ID), Selected: f.Instrument != nil && *f.Instrument == i.ID})
		}
	}
	if len(v.Instruments) > 0 {
		slices.SortFunc(v.Instruments, func(a, b choice) int { return strings.Compare(a.Label, b.Label) })
		v.Instruments = slices.Insert(v.Instruments, 0, choice{Value: "", Label: "全部標的", Selected: f.Instrument == nil})
	}
	v.Statuses = choices(statusOptions, "全部狀態", f.Status)
	v.Kinds = choices(kindOptions, "全部種類", f.Kind)
	return v
}

func choices(options []option, all, selected string) []choice {
	out := []choice{{Value: "", Label: all, Selected: selected == ""}}
	for _, o := range options {
		out = append(out, choice{Value: o.Value, Label: o.Label, Selected: o.Value == selected})
	}
	return out
}

// buildRow lays a transaction out as a row of a list.
func buildRow(r *refs, t usecase.Transaction, loc *time.Location) txRow {
	kind := kindLabel(t.Kind)
	title := rowTitle(t, joinNames(categoryNames(r, t)), kind)
	row := txRow{
		Href:      transactionLink(t.ID),
		Date:      webserver.FormatDate(t.OccurredOn),
		Title:     title,
		Status:    statusLabel(t.Status),
		StatusKey: statusKey(t.Status),
		Class:     statusKey(t.Status),
		Movements: movementsOf(r, t),
		Area:      r.optionalName(t.AreaID),
		Project:   r.optionalName(t.ProjectID),
		Accounts:  accountNames(r, t),
	}
	if r.notedAt != "" && t.InboxItemID != nil && t.Status == string(model.StatusDraft) {
		row.ConfirmHref = r.notedAt + "#d-" + t.ID.String()
	}
	if t.OccurredAt != nil {
		row.Time = webserver.FormatTime(*t.OccurredAt, loc)
	}
	if t.PostedOn != nil {
		if posted := webserver.FormatDate(*t.PostedOn); posted != row.Date {
			row.Posted = posted
		}
	}
	for _, id := range categoryIDs(t) {
		row.Categories = append(row.Categories, r.categoryPath(id))
	}
	details := []string{strings.TrimSpace(t.Merchant)}
	switch {
	case len(row.Categories) == 0:
		row.Categories = []string{kind}
	case t.Kind != string(model.KindExpense) && t.Kind != string(model.KindIncome):
		// The fee of a transfer has a category, which does not say that it is a transfer.
		details = append(details, kind)
	}
	if t.DividendOf != nil {
		details = append(details, r.instrumentName(*t.DividendOf)+" 的股利")
	}
	if t.PlanSeq != nil {
		details = append(details, planLabel(*t.PlanSeq))
	}
	for _, d := range details {
		if d != "" && d != title {
			row.Details = append(row.Details, d)
		}
	}
	return row
}

// rowTitle is what a row is called: the description; when there is none, the first
// memo of its postings; then what it is of (the categories), and last the kind,
// which every transaction has.
func rowTitle(t usecase.Transaction, categories, kind string) string {
	for _, title := range []string{t.Description, firstMemo(t), categories} {
		if title = strings.TrimSpace(title); title != "" {
			return title
		}
	}
	return kind
}

// transactionLink is the page of a transaction.
func transactionLink(id uuid.UUID) string {
	return "/app/transactions/" + id.String()
}

// statusKey is the status when it is one of the three, which a class of the style
// may be named after, and nothing otherwise.
func statusKey(status string) string {
	switch status {
	case string(model.StatusDraft), string(model.StatusConfirmed), string(model.StatusVoid):
		return status
	default:
		return ""
	}
}

// planLabel says where a transaction is in an instalment plan.
func planLabel(seq int) string {
	if seq == 0 {
		return "分期起點"
	}
	return "分期第 " + strconv.Itoa(seq) + " 期"
}

// categoryIDs are the categories of the expense and income postings of a
// transaction, each once, in the order of the postings.
func categoryIDs(t usecase.Transaction) []uuid.UUID {
	var ids []uuid.UUID
	for _, p := range t.Postings {
		if p.CategoryID != nil && !slices.Contains(ids, *p.CategoryID) {
			ids = append(ids, *p.CategoryID)
		}
	}
	return ids
}

// categoryNames are the names of categoryIDs.
func categoryNames(r *refs, t usecase.Transaction) []string {
	var names []string
	for _, id := range categoryIDs(t) {
		names = append(names, r.categoryName(id))
	}
	return names
}

// accountNames are the accounts the postings of a transaction are to, each once.
func accountNames(r *refs, t usecase.Transaction) []string {
	var names []string
	seen := make(map[uuid.UUID]bool)
	for _, p := range t.Postings {
		if p.AccountID == nil || seen[*p.AccountID] {
			continue
		}
		seen[*p.AccountID] = true
		names = append(names, r.accountName(*p.AccountID))
	}
	return names
}

// firstMemo is the first memo a posting of the transaction has, which is what to
// call a transaction that was given no description.
func firstMemo(t usecase.Transaction) string {
	for _, p := range t.Postings {
		if p.Memo != "" {
			return p.Memo
		}
	}
	return ""
}

// movementsOf is what a transaction moved, as a reader asks it: what each account
// gained or lost. A transaction that moved no account, such as the origin of an
// instalment plan, which only makes principal owed that is not yet due, or an
// expense that a party paid for me, shows what it did instead, and each of those
// amounts is marked as not being an account's (Indirect), so that it is told what it
// is.
func movementsOf(r *refs, t usecase.Transaction) []movement {
	for _, book := range []model.Book{model.BookAccount, model.BookInstalment, model.BookDealing} {
		var moves []movement
		for _, p := range t.Postings {
			if p.Book != string(book) {
				continue
			}
			where := targetOf(r, p)
			switch book {
			case model.BookInstalment:
				where += "・" + unbilledLabel
			case model.BookDealing:
				where = dealingLabel + "・" + where
			}
			moves = append(moves, movement{Where: where, Indirect: book != model.BookAccount, Amount: r.signed(p.InstrumentID, p.Quantity)})
		}
		if len(moves) > 0 {
			return moves
		}
	}
	return nil
}

// joinNames puts names in one cell, as a list.
func joinNames(names []string) string {
	return strings.Join(names, "、")
}
