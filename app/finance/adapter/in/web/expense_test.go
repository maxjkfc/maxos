package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/internal/webtest"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// notes stands in for the use cases of the page that notes an expense: it remembers what
// it was asked, and answers with what the test says.
type notes struct {
	noted     []usecase.NoteExpenseInput
	incomes   []usecase.NoteIncomeInput
	transfers []usecase.NoteTransferInput
	duplicate bool
	// status is that of the transaction that a note answers with; a draft when empty.
	status   string
	noteErr  error
	draftErr error
	// discarded are the drafts that were asked to be discarded, and gone says that they
	// were not there any more.
	discarded []uuid.UUID
	gone      bool
	// confirmed are the drafts that each call asked to be confirmed.
	confirmed [][]uuid.UUID
	// followErr is why what a rule gives with an expense was not noted.
	followErr error
	// notedAs is the transaction that a note answers with.
	notedAs uuid.UUID
	drafts  []usecase.NamedTransaction
	// moves are the invoices that were moved, each with how many drafts were discarded
	// before it, and moveErr what moving one answers.
	moves   []invoiceMove
	shares  []invoiceMove
	moveErr error
}

type invoiceMove struct {
	from, to  uuid.UUID
	discarded int
}

func (n *notes) MoveInvoice(_ context.Context, from, to uuid.UUID) error {
	n.moves = append(n.moves, invoiceMove{from: from, to: to, discarded: len(n.discarded)})
	return n.moveErr
}

// ShareScanPicture keeps what was asked of it with the moves of the invoices.
func (n *notes) ShareScanPicture(_ context.Context, from, to uuid.UUID) error {
	n.shares = append(n.shares, invoiceMove{from: from, to: to, discarded: len(n.discarded)})
	return nil
}

func (n *notes) NoteExpense(_ context.Context, in usecase.NoteExpenseInput) (usecase.NoteOutput, error) {
	n.noted = append(n.noted, in)
	return n.answer()
}

func (n *notes) NoteIncome(_ context.Context, in usecase.NoteIncomeInput) (usecase.NoteOutput, error) {
	n.incomes = append(n.incomes, in)
	return n.answer()
}

func (n *notes) NoteTransfer(_ context.Context, in usecase.NoteTransferInput) (usecase.NoteOutput, error) {
	n.transfers = append(n.transfers, in)
	return n.answer()
}

func (n *notes) answer() (usecase.NoteOutput, error) {
	status := n.status
	if status == "" {
		status = string(model.StatusDraft)
	}
	return usecase.NoteOutput{Duplicate: n.duplicate, Transaction: usecase.NamedTransaction{ID: n.notedAs, Status: status}, FollowErr: n.followErr}, n.noteErr
}

// refusedFor is the reason the form that was sent is shown again for; empty when the
// answer is anything else.
func refusedFor(res response) string {
	next, err := url.Parse(res.Header.Get("Location"))
	if res.Code != http.StatusSeeOther || err != nil || next.Path != expenseHref {
		return ""
	}
	return next.Query().Get("refused")
}

func (n *notes) ListNotedDrafts(_ context.Context, in usecase.ListNotedDraftsInput) (usecase.ListNotedDraftsOutput, error) {
	from, to := min(in.Offset, len(n.drafts)), min(in.Offset+in.Limit, len(n.drafts))
	return usecase.ListNotedDraftsOutput{Drafts: n.drafts[from:to], HasMore: to < len(n.drafts)}, nil
}

func (n *notes) ConfirmNotedDrafts(_ context.Context, ids []uuid.UUID) (usecase.ConfirmNotedDraftsOutput, error) {
	n.confirmed = append(n.confirmed, ids)
	return usecase.ConfirmNotedDraftsOutput{}, n.draftErr
}

func (n *notes) DiscardNotedDraft(_ context.Context, id uuid.UUID) (bool, error) {
	n.discarded = append(n.discarded, id)
	return n.draftErr == nil && !n.gone, n.draftErr
}

// writingSite is the pages of the fake on a site that takes forms, with n behind the
// page that notes an expense.
func (f *fake) writingSite(t *testing.T, n *notes, more ...func(*Ports)) *site {
	t.Helper()
	p := f.ports()
	p.NoteExpense, p.NoteIncome, p.NoteTransfer, p.ListNotedDrafts, p.ConfirmNotedDrafts, p.DiscardNotedDraft = n, n, n, n, n, n
	p.MoveInvoice, p.ShareScanPicture = n, n
	for _, add := range more {
		add(&p)
	}
	access := webtest.NewAccess(t)
	pages, err := webserver.NewRegistry(slog.New(slog.DiscardHandler), []webserver.Registrar{NewRegistrar(p)}).
		PagesThatWrite(userFromAccess, access.Verifier().Middleware, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatalf("build the pages: %v", err)
	}
	return &site{t: t, pages: pages, access: access}
}

// A site that confirms sends whoever asks for the drafts to the page that confirms them,
// and a draft in the list of the transactions has a link to itself there: only a draft,
// and only one that was noted, which is all that page confirms.
func TestADraftIsALinkAwayFromWhereItIsConfirmed(t *testing.T) {
	f := newFake()
	item := seqID(900)
	noted := lunchTransaction(1, date(2026, 11, 14), cash, "120")
	noted.Status, noted.InboxItemID = string(model.StatusDraft), &item
	imported := lunchTransaction(2, date(2026, 11, 13), cash, "80")
	imported.Status = string(model.StatusDraft)
	confirmed := lunchTransaction(3, date(2026, 11, 12), cash, "60")
	confirmed.InboxItemID = &item
	f.listed = []usecase.Transaction{noted, imported, confirmed}
	f.drafts = usecase.GetDraftSummaryOutput{Count: 2}

	writing := f.writingSite(t, &notes{})
	list := writing.page("/app/transactions?month=2026-11")
	wantIn(t, rowOf(list, noted), `href="/app/expenses/drafts#d-`+noted.ID.String()+`">去確認`)
	wantNotIn(t, rowOf(list, imported), "去確認")
	wantNotIn(t, rowOf(list, confirmed), "去確認")
	wantIn(t, writing.page("/app/"), `href="/app/expenses/drafts">查看草稿</a>`)

	// The page that confirms lists only what was noted, and says where the rest is: the
	// list of every draft, which is of no month, and leaves the periods of plans out.
	wantIn(t, writing.page(notedHref), `在<a href="/app/transactions?from=2000-01-01&amp;periods=none&amp;status=draft&amp;to=2099-12-31&amp;view=range">所有草稿的清單</a>裡`)
	every := writing.page(draftsListHref)
	// The days before those of the list begin before the years a page takes: no link
	// leads to a page that would refuse them, and the one after has its link.
	wantNotIn(t, every, `rel="prev"`)
	wantIn(t, every, `rel="next"`)
	if in := f.listedIn; in.Status != string(model.StatusDraft) || !in.ExcludePlanPeriods || in.From == nil || in.To == nil ||
		!in.From.Equal(date(2000, time.January, 1)) || !in.To.Equal(date(2099, time.December, 31)) {
		t.Errorf("the list of every draft asked %+v", in)
	}

	// A site that confirms nothing has no such page to send anyone to.
	wantNotIn(t, f.site(t).page("/app/transactions?month=2026-11"), "去確認", "/app/expenses/drafts")
}

var tokenOfForm = regexp.MustCompile(`name="token" value="([^"]+)"`)

// send sends a form of the page that notes an expense, with the token of that page.
func (s *site) send(path string, form url.Values) response {
	s.t.Helper()
	token := tokenOfForm.FindStringSubmatch(s.get(expenseHref).Body)
	if token == nil {
		s.t.Fatal("the page has no token")
	}
	form.Set(webserver.TokenField, token[1])
	req, err := http.NewRequestWithContext(s.t.Context(), http.MethodPost, path, strings.NewReader(form.Encode()))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set(webtest.Header, s.access.Token(s.t, "max@example.com"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	return s.do(req)
}

func anExpense(changes ...string) url.Values {
	form := url.Values{
		fieldKey: {seqID(77).String()}, fieldAmount: {"120"}, fieldCurrency: {"TWD"},
		fieldCategory: {"飲食"}, fieldAccount: {"錢包"}, fieldDate: {"2026-11-13"}, fieldDescription: {" 便當 "},
	}
	for i := 0; i+1 < len(changes); i += 2 {
		form.Set(changes[i], changes[i+1])
	}
	return form
}

func TestTheAccountsOfTheFormAreOneRowWithTheChosenOneFirst(t *testing.T) {
	groups := func(chosen string) []choiceGroup {
		return []choiceGroup{
			{Label: "信用卡", Choices: []choice{{Value: "甲卡", Label: "甲卡", Selected: chosen == "甲卡"}, {Value: "乙卡", Label: "乙卡", Selected: chosen == "乙卡"}}},
			{Label: "現金", Choices: []choice{{Value: "錢包", Label: "錢包", Selected: chosen == "錢包"}}},
		}
	}
	said := func(cards []accountCard) string {
		var out []string
		for _, c := range cards {
			text := c.Label + "/" + c.Kind
			if c.Selected {
				text += "*"
			}
			out = append(out, text)
		}
		return strings.Join(out, " ")
	}
	used := map[string]int{"乙卡": 2, "錢包": 7}
	for _, tt := range []struct {
		name, chosen string
		used         map[string]int
		first        bool
		want         string
	}{
		{"the one that is chosen is first, with its kind", "錢包", nil, true, "錢包/現金* 甲卡/信用卡 乙卡/信用卡"},
		{"with none chosen the first is, where the form has it so", "", nil, true, "甲卡/信用卡* 乙卡/信用卡 錢包/現金"},
		{"and none is where the form asks", "", nil, false, "甲卡/信用卡 乙卡/信用卡 錢包/現金"},
		{"the one used the most times is first, and is the one chosen", "", used, true, "錢包/現金* 乙卡/信用卡 甲卡/信用卡"},
		{"but after the one that is chosen", "甲卡", used, true, "甲卡/信用卡* 錢包/現金 乙卡/信用卡"},
	} {
		if got := said(accountCards(groups(tt.chosen), tt.used, tt.first)); got != tt.want {
			t.Errorf("%s:\n got %s\nwant %s", tt.name, got, tt.want)
		}
	}
	if got := accountCards(nil, nil, true); len(got) != 0 {
		t.Errorf("no accounts are %d cards", len(got))
	}
}

func TestTheFormOffersFirstWhatWasUsedTheMostTimes(t *testing.T) {
	order := func(page string, values ...string) []string {
		t.Helper()
		slices.SortFunc(values, func(a, b string) int {
			at := func(v string) int {
				i := strings.Index(page, `value="`+v+`"`)
				if i < 0 {
					t.Fatalf("the page lacks %s", v)
				}
				return i
			}
			return at(a) - at(b)
		})
		return values
	}
	tone := func(page, name string) string {
		return regexp.MustCompile(`<label class="cat (tone-\d+)"><input type="radio" name="category" value="` + name + `"`).FindStringSubmatch(page)[1]
	}
	f := populated()
	f.categories = append(f.categories, usecase.Category{ID: seqID(90), Direction: "expense", ParentID: &food, Name: "便當"})
	plain := f.writingSite(t, &notes{}).page(expenseHref)
	if got, want := order(plain, "飲食", "房租", "手續費", "利息"), []string{"利息", "房租", "手續費", "飲食"}; !slices.Equal(got, want) {
		t.Errorf("with nothing used the categories are %q, want them by name: %q", got, want)
	}
	if got, want := order(plain, "飲食/午餐", "飲食/便當"), []string{"飲食/便當", "飲食/午餐"}; !slices.Equal(got, want) {
		t.Errorf("with nothing used those under a category are %q, want them by name: %q", got, want)
	}

	// Rent itself three times; food once and lunch, which is under it, four times.
	f.use = usecase.GetUseOutput{
		Categories: map[uuid.UUID]int{rent: 3, food: 1, lunch: 4},
		Spending:   map[uuid.UUID]int{cash: 6, spareCard: 2, oldSaving: 9},
		Earning:    map[uuid.UUID]int{checking: 2},
		From:       map[uuid.UUID]int{cash: 3},
		To:         map[uuid.UUID]int{checking: 5},
		// Cash is used in dollars the most; the spare card as often in each.
		In: map[uuid.UUID]map[uuid.UUID]int{cash: {usd: 4, twd: 2}, spareCard: {usd: 1, twd: 1}},
	}
	page := f.writingSite(t, &notes{}).page(expenseHref)
	if got, want := order(page, "飲食", "房租", "手續費", "利息"), []string{"飲食", "房租", "利息", "手續費"}; !slices.Equal(got, want) {
		t.Errorf("the categories are %q, want %q", got, want)
	}
	if got, want := order(page, "飲食/午餐", "飲食/便當"), []string{"飲食/午餐", "飲食/便當"}; !slices.Equal(got, want) {
		t.Errorf("those under a category are %q, want %q", got, want)
	}
	for _, name := range []string{"飲食", "房租", "手續費", "利息"} {
		if before, after := tone(plain, name), tone(page, name); before != after {
			t.Errorf("%s was %s and is %s: its colour moved with its place", name, before, after)
		}
	}
	// The accounts too, and the one used the most times is the one chosen; one that is
	// archived is not offered however much it was used.
	if got, want := order(page, "現金", "備用卡", "信用卡"), []string{"現金", "備用卡", "信用卡"}; !slices.Equal(got, want) {
		t.Errorf("the accounts are %q, want %q", got, want)
	}
	wantIn(t, page, `name="account" value="現金" required checked>`)
	if strings.Contains(page, "舊存摺") {
		t.Error("an archived account is offered")
	}
	// The currency is left to the account, and each card says which that is: the one it
	// is used in the most, the base currency when it is used as often in another or not
	// used at all.
	wantIn(t, page, `<option value="auto" selected>照帳戶</option>`)
	if n := strings.Count(page, " selected>"); n != 1 {
		t.Errorf("%d currencies are chosen, want the one", n)
	}
	in := func(name string) string {
		m := regexp.MustCompile(`<span class="acct-name">` + name + `</span><span class="acct-kind">[^<]*・([A-Z]+)</span>`).FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("the card of %s says no currency", name)
		}
		return m[1]
	}
	for name, want := range map[string]string{"現金": "USD", "備用卡": "TWD", "信用卡": "TWD"} {
		if got := in(name); got != want {
			t.Errorf("the card of %s is in %s, want %s", name, got, want)
		}
	}
	// Sent so, it is noted in the currency of the account that was chosen, and the next
	// form leaves the currency to the account again, as it does after one that named it.
	n := &notes{}
	s := f.writingSite(t, n)
	for _, tt := range []struct{ account, currency, want string }{{"現金", "auto", "USD"}, {"信用卡", "auto", "TWD"}, {"現金", "TWD", "TWD"}} {
		res := s.send("/app/expenses", anExpense(fieldAccount, tt.account, fieldCurrency, tt.currency, fieldKey, seqID(len(n.noted)+60).String()))
		if next := res.Header.Get("Location"); !strings.Contains(next, "done=noted") || strings.Contains(next, "currency=") {
			t.Errorf("%s in %s goes to %q", tt.account, tt.currency, next)
		}
		if got := n.noted[len(n.noted)-1]; got.Account != tt.account || got.Currency != tt.want {
			t.Errorf("%s in %s is noted as %s in %s, want %s", tt.account, tt.currency, got.Account, got.Currency, tt.want)
		}
	}
	// The page says with each card what it said the currency is, and that is what is
	// noted: not what the account is used in the most by the time the form is sent.
	wantIn(t, page, `<input type="hidden" name="usual" value="USD|現金">`, `<input type="hidden" name="usual" value="TWD|信用卡">`)
	said := anExpense(fieldAccount, "現金", fieldCurrency, "auto", fieldKey, seqID(70).String())
	said[fieldUsual] = []string{"TWD|信用卡", "TWD|現金"}
	s.send("/app/expenses", said)
	if got := n.noted[len(n.noted)-1]; got.Currency != "TWD" {
		t.Errorf("a form whose card said TWD is noted in %s", got.Currency)
	}
	// A transfer is in the currency of the account it takes from.
	s.send("/app/expenses", url.Values{
		fieldKind: {"transfer"}, fieldKey: {seqID(71).String()}, fieldAmount: {"5"}, fieldCurrency: {"auto"},
		fieldAccount: {"現金"}, fieldTo: {"活期戶頭"}, fieldDate: {"2026-11-13"},
	})
	if len(n.transfers) != 1 || n.transfers[0].Instrument != "USD" {
		t.Errorf("a transfer from cash is noted as %+v, want it in USD", n.transfers)
	}
	// A form that is refused comes back leaving the currency to the account still.
	res := s.send("/app/expenses", anExpense(fieldAmount, "x", fieldCurrency, "auto"))
	if next := res.Header.Get("Location"); refusedFor(res) != "amount" || !strings.Contains(next, "currency=auto") || strings.Contains(next, "usual=") {
		t.Errorf("a refused form that left the currency to the account goes to %q", next)
	}
	// An account that moved something that is no currency the most is in the currency it
	// was used in the most.
	f.instruments = append(f.instruments, usecase.Instrument{ID: seqID(91), Code: "BTC", Name: "比特幣", Kind: "crypto", Decimals: 8})
	f.use.In[cash] = map[uuid.UUID]int{seqID(91): 9, usd: 2, twd: 1}
	page = f.writingSite(t, &notes{}).page(expenseHref)
	if got := in("現金"); got != "USD" {
		t.Errorf("an account that moved coins the most is in %s, want USD", got)
	}

	// An account is first for what the form does with it: what pays the most is not where
	// an income goes, nor what a transfer takes from.
	income := f.writingSite(t, &notes{}).page(expenseHref + "?kind=income")
	wantIn(t, income, `name="account" value="活期戶頭" required checked>`)
	if got, want := order(income, "活期戶頭", "空帳戶", "現金", "備用卡"), []string{"活期戶頭", "空帳戶", "現金", "備用卡"}; !slices.Equal(got, want) {
		t.Errorf("the accounts of an income are %q, want %q", got, want)
	}
	transfer := f.writingSite(t, &notes{}).page(expenseHref + "?kind=transfer")
	wantIn(t, transfer, `name="account" value="現金" required checked>`)
	to := transfer[strings.Index(transfer, `name="to"`):]
	if got, want := order(to, "活期戶頭", "現金"), []string{"活期戶頭", "現金"}; !slices.Equal(got, want) {
		t.Errorf("where a transfer goes to: %q, want %q", got, want)
	}
	if strings.Contains(to, "checked") {
		t.Error("where a transfer goes to is chosen for the reader")
	}
}

func TestACategoryOfTheFormHasADrawingAndThoseUnderIt(t *testing.T) {
	f := populated()
	page := f.writingSite(t, &notes{}).page(expenseHref + "?category=" + url.QueryEscape("飲食/午餐"))
	food := between(page, `name="category" value="飲食" required>`, `<div class="cat-group">`)
	wantIn(t, food, `<use href="#i-food"/>`, `aria-label="飲食底下的類別"`, `<label class="cat-sub"><input type="radio" name="category" value="飲食/午餐" checked><span>午餐</span></label>`)
	// Every category has a drawing that the layout (which the page is in) has, and a colour
	// of those there are.
	layout := page
	for _, m := range regexp.MustCompile(`<label class="cat tone-(\d+)">.*?<use href="#(i-[a-z]+)"/>`).FindAllStringSubmatch(page, -1) {
		if tone, _ := strconv.Atoi(m[1]); tone < 1 || tone > categoryTones {
			t.Errorf("a category has the colour %s, of %d", m[1], categoryTones)
		}
		if !strings.Contains(layout, `<symbol id="`+m[2]+`"`) {
			t.Errorf("a category has the drawing %s, which the layout lacks", m[2])
		}
	}
	for name, icon := range categoryIcons {
		if !strings.Contains(layout, `<symbol id="i-`+icon+`"`) {
			t.Errorf("the drawing of %s is %s, which the layout lacks", name, icon)
		}
	}
	if !strings.Contains(layout, `<symbol id="i-dots"`) {
		t.Error("the layout lacks the drawing of a category that has none of its own")
	}
}

func TestThePageThatNotesAnExpense(t *testing.T) {
	f := populated()
	draft := usecase.NamedTransaction{
		ID: seqID(5), Kind: string(model.KindExpense), Status: string(model.StatusDraft), Noted: true, OccurredOn: date(2026, time.November, 13), Description: "晚餐",
		Postings: []usecase.NamedPosting{
			{Book: string(model.BookAccount), Name: "錢包", Currency: "TWD", Quantity: decimal.NewFromInt(-900)},
			{Book: string(model.BookExpense), Name: "飲食", Currency: "TWD", Quantity: decimal.NewFromInt(600)},
			{Book: string(model.BookDealing), Name: "Joyce", Currency: "TWD", Quantity: decimal.NewFromInt(300)},
			{Book: string(model.BookInstalment), Name: "富邦卡", Currency: "TWD", Quantity: decimal.NewFromInt(-12000)},
		},
	}
	n := &notes{drafts: []usecase.NamedTransaction{draft}}
	s := f.writingSite(t, n)

	// The page, in the words of the glossary: the form, and how many drafts wait on their
	// own page, where a draft is with its category and what a party owes of it.
	page := s.page(expenseHref)
	wantIn(t, page, `action="/app/expenses"`, `name="amount"`, `<a class="button" href="/app/expenses/drafts">有 1 筆草稿等著確認</a>`)
	wantNotIn(t, page, "晚餐", `/confirm"`, `/discard"`)
	wantIn(t, s.page(notedHref), "晚餐", "類別：飲食", "往來：Joyce", "富邦卡・未到期分期", "&#43;300.00", "−900.00",
		`action="/app/expenses/`+seqID(5).String()+`/confirm"`, `action="/app/expenses/`+seqID(5).String()+`/discard"`)
	for _, done := range []string{"noted", "already", "counted", "confirmed", "discarded"} {
		if said := s.page(expenseHref + "?done=" + done); !strings.Contains(said, `role="status"`) {
			t.Errorf("done=%s says nothing", done)
		}
	}
	if strings.Contains(s.page(expenseHref+"?done=other"), `role="status"`) {
		t.Error("a done that is none says something")
	}

	// What is noted is what the form says.
	res := s.send("/app/expenses", anExpense(fieldAmount, " 1,250.50 "))
	if res.Code != http.StatusSeeOther || !strings.Contains(res.Header.Get("Location"), "done=noted") {
		t.Fatalf("the expense: %d to %q", res.Code, res.Header.Get("Location"))
	}
	got := n.noted[0]
	if got.Source != "web" || got.Actor != "max@example.com" || got.IdempotencyKey != seqID(77).String() || !got.OccurredOn.Equal(date(2026, time.November, 13)) ||
		got.Description != "便當" || got.Account != "錢包" || got.Currency != "TWD" || len(got.Lines) != 1 || got.Lines[0].Category != "飲食" || !got.Lines[0].Amount.Equal(dec("1250.5")) {
		t.Errorf("noted %+v", got)
	}
	// A key that noted before notes nothing, and the page says so.
	n.duplicate = true
	if res := s.send("/app/expenses", anExpense(fieldAmount, "999")); res.Code != http.StatusSeeOther || !strings.Contains(res.Header.Get("Location"), "done=already") {
		t.Errorf("a form sent again with another amount: %d to %q, want it to say that nothing was noted", res.Code, res.Header.Get("Location"))
	}
	// What it noted may be confirmed since: there is no draft to speak of then.
	n.status = string(model.StatusConfirmed)
	if res := s.send("/app/expenses", anExpense()); !strings.Contains(res.Header.Get("Location"), "done=counted") {
		t.Errorf("a form sent again after its expense was confirmed goes to %q, want done=counted", res.Header.Get("Location"))
	}
	n.duplicate, n.status = false, ""

	for amount, want := range map[string]string{"1,000,000.50": "1000000.5", "0.5": "0.5", "007": "7"} {
		s.send("/app/expenses", anExpense(fieldAmount, amount))
		if last := n.noted[len(n.noted)-1].Lines[0].Amount; !last.Equal(dec(want)) {
			t.Errorf("amount %q was noted as %s, want %s", amount, last, want)
		}
	}
	// An amount is digits, commas between thousands and a point; nothing else reaches the ledger.
	before := len(n.noted)
	for _, amount := range []string{"", "0", "-5", "+5", "1e3", "1E3", "85,5", "1,5", "1,2345", ",100", "0,500", "000,123", "1.", ".5", "abc", "0x10", "１２０", strings.Repeat("9", 41)} {
		if why := refusedFor(s.send("/app/expenses", anExpense(fieldAmount, amount))); why != "amount" {
			t.Errorf("amount %q: refused for %q, want the amount", amount, why)
		}
	}
	for _, bad := range [][3]string{
		{fieldDate, "13/11/2026", "date"}, {fieldDate, "0001-01-01", "date"}, {fieldKey, "", "form"}, {fieldKind, "trade", "form"},
		{fieldCategory, "", "choose"}, {fieldCurrency, "", "choose"}, {fieldAccount, "", "choose"},
	} {
		if why := refusedFor(s.send("/app/expenses", anExpense(bad[0], bad[1]))); why != bad[2] {
			t.Errorf("%s %q: refused for %q, want %s", bad[0], bad[1], why, bad[2])
		}
	}
	if len(n.noted) != before {
		t.Errorf("%d forms that do not read reached the use case", len(n.noted)-before)
	}
	// A form that was refused comes back filled as it was, and says why in the words of
	// the glossary; a field too long to go back in the address comes back empty.
	back := s.send("/app/expenses", anExpense(fieldAmount, "85,5", fieldDate, "2026-11-02", fieldDescription, `"><b>便當`, fieldAccount, "信用卡"))
	again := s.page(back.Header.Get("Location"))
	wantIn(t, again, `role="alert"`, "金額要是大於 0 的數字", `name="amount" value="85,5"`, `name="date" value="2026-11-02"`,
		`value="&#34;&gt;&lt;b&gt;便當"`, `name="account" value="信用卡" required checked`, `name="category" value="飲食" required checked`)
	// All that the form takes for a description comes back; what is longer than a form
	// sends does not.
	whole := strings.Repeat("字", 200)
	if long := s.send("/app/expenses", anExpense(fieldAmount, "x", fieldDescription, whole)); !strings.Contains(s.page(long.Header.Get("Location")), `value="`+whole+`"`) {
		t.Error("a description of 200 characters did not come back with the form")
	}
	if long := s.send("/app/expenses", anExpense(fieldAmount, "x", fieldDescription, strings.Repeat("字", 300))); strings.Contains(long.Header.Get("Location"), "description=") {
		t.Errorf("a description of 900 bytes went back in the address: %q", long.Header.Get("Location"))
	}
	// The form comes back with its key, so that a key which noted before notes nothing
	// more once the form is put right; a key that is none is not kept.
	wantIn(t, again, `name="key" value="`+seqID(77).String()+`"`)
	if res := s.send("/app/expenses", anExpense(fieldKey, "x")); strings.Contains(res.Header.Get("Location"), "key=") {
		t.Errorf("a key that is none went back: %q", res.Header.Get("Location"))
	}
	// What the form came back with and is not offered any more is not replaced by the
	// first that is: nothing is chosen.
	gone := s.page(expenseHref + "?refused=gone&account=" + url.QueryEscape("舊存摺") + "&category=" + url.QueryEscape("沒有的") + "&currency=XXX")
	if n := strings.Count(gone, `<option value="" selected>請選擇</option>`); n != 1 || strings.Count(gone, " selected>") != 1 || strings.Contains(gone, " checked>") {
		t.Errorf("of the three fields that are not offered any more, the currency has nothing chosen %d times of 1, %d options are chosen in all, and a category or an account is: %t",
			n, strings.Count(gone, " selected>"), strings.Contains(gone, " checked>"))
	}
	// A form that is new has its currency and the account that pays chosen, and asks what
	// it was for: no category is chosen for the user.
	fresh := s.page(expenseHref)
	if strings.Contains(fresh, `<option value="" selected>`) || strings.Count(fresh, ` name="account" value="信用卡" required checked>`) != 1 || strings.Count(fresh, " checked>") != 1 {
		t.Errorf("a form that is new has other than its currency and its first account chosen:\n%s", fresh)
	}
	for why := range refusedMessages {
		said := s.page(expenseHref + "?refused=" + string(why))
		wantIn(t, said, `role="alert"`)
		wantNoAvoidedWords(t, "the form refused for "+string(why), said)
	}
	if strings.Contains(s.page(expenseHref+"?refused=other"), `role="alert"`) {
		t.Error("a refused that is none says something")
	}

	// An income and a transfer are noted by the same form, of their kind.
	wantIn(t, s.page(expenseHref+"?kind=income"), `name="kind" value="income"`, `name="category" value="薪水"`, `aria-current="true">收入<`)
	transferPage := s.page(expenseHref + "?kind=transfer")
	wantIn(t, transferPage, `name="kind" value="transfer"`, `name="to"`, "轉出帳戶", "轉入帳戶")
	if strings.Contains(transferPage, `name="category"`) {
		t.Error("the form of a transfer asks for a category")
	}
	// A transfer goes to no account until one is chosen, and the links to the other kinds
	// keep what every kind has.
	if strings.Count(transferPage, " checked>") != 1 || strings.Count(between(transferPage, "轉出帳戶", "轉入帳戶"), " checked>") != 1 {
		t.Errorf("a new transfer has an account chosen to go to:\n%s", transferPage)
	}
	wantIn(t, s.page(expenseHref+"?kind=transfer&amount=500&to="+url.QueryEscape("信用卡")+"&refused=same"),
		`href="/app/expenses/new?amount=500&amp;kind=income"`, `name="to" value="信用卡" required checked`, `name="amount" value="500"`)
	wantIn(t, s.page(expenseHref+"?kind=transfer&key="+seqID(9).String()), `href="/app/expenses/new?key=`+seqID(9).String()+`&amp;kind=income"`)
	if res := s.get(expenseHref + "?kind=trade"); res.Code != http.StatusBadRequest {
		t.Errorf("the form of a kind that is none: %d, want 400", res.Code)
	}
	res = s.send("/app/expenses", anExpense(fieldKind, "income", fieldCategory, "薪水", fieldAccount, "活期戶頭", fieldAmount, "50,000"))
	if next, _ := url.Parse(res.Header.Get("Location")); res.Code != http.StatusSeeOther || next.Query().Get("done") != "noted" || next.Query().Get(fieldKind) != "income" {
		t.Fatalf("the income: %d to %q", res.Code, res.Header.Get("Location"))
	}
	if len(n.incomes) != 1 || n.incomes[0].Account != "活期戶頭" || n.incomes[0].Currency != "TWD" || n.incomes[0].Lines[0].Category != "薪水" ||
		!n.incomes[0].Lines[0].Amount.Equal(dec("50000")) || n.incomes[0].Source != "web" || n.incomes[0].Description != "便當" {
		t.Errorf("the income was noted as %+v", n.incomes)
	}
	res = s.send("/app/expenses", anExpense(fieldKind, "transfer", fieldCategory, "", fieldAccount, "活期戶頭", fieldTo, "信用卡", fieldAmount, "3,000"))
	if next, _ := url.Parse(res.Header.Get("Location")); res.Code != http.StatusSeeOther || next.Query().Get("done") != "noted" || next.Query().Get(fieldTo) != "信用卡" {
		t.Fatalf("the transfer: %d to %q", res.Code, res.Header.Get("Location"))
	}
	if len(n.transfers) != 1 || n.transfers[0].FromAccount != "活期戶頭" || n.transfers[0].ToAccount != "信用卡" || n.transfers[0].Instrument != "TWD" ||
		!n.transfers[0].Amount.Equal(dec("3000")) || n.transfers[0].IdempotencyKey != seqID(77).String() {
		t.Errorf("the transfer was noted as %+v", n.transfers)
	}
	for _, tt := range [][3]string{{fieldTo, "", "choose"}, {fieldTo, "活期戶頭", "same"}} {
		if why := refusedFor(s.send("/app/expenses", anExpense(fieldKind, "transfer", fieldAccount, "活期戶頭", tt[0], tt[1]))); why != tt[2] {
			t.Errorf("a transfer to %q: refused for %q, want %s", tt[1], why, tt[2])
		}
	}
	if len(n.transfers) != 1 || len(n.noted) != before {
		t.Errorf("a transfer that does not read reached a use case")
	}
	// No date is today.
	s.send("/app/expenses", anExpense(fieldDate, ""))
	if last := n.noted[len(n.noted)-1]; !last.OccurredOn.Equal(date(2026, time.November, 21)) {
		t.Errorf("an expense with no date is of %s, want today", last.OccurredOn)
	}

	// What the ledger refuses and the owner can put right brings the form back, which says
	// it; what is a fault is a 500 that says nothing of it.
	for _, tt := range []struct {
		err  error
		says string
	}{
		{&usecase.UnknownNameError{What: "account", Name: "錢包"}, "不能用了"},
		{&usecase.UnknownNameError{What: "account", Name: "錢包", Ambiguous: true}, "分不出"},
		{&usecase.RateUnavailableError{Currency: "USD"}, "匯率"},
		{model.ErrTooManyDecimals, "小數位數"},
		{model.ErrAmountNotPositive, "太小"},
		{usecase.ErrWorthTooLittle, "太小"},
		{model.ErrWordsDiffer, "已經送過"},
		{model.ErrDiscarded, "已經送過"},
		{model.ErrKindDiffers, "已經送過"},
		{model.ErrArchived, "封存"},
		{model.ErrTextHasNUL, "字元"},
		{model.ErrSameAccount, "兩個不同的帳戶"},
	} {
		n.noteErr = tt.err
		res := s.send("/app/expenses", anExpense())
		if why := refusedFor(res); why == "" || !strings.Contains(s.page(res.Header.Get("Location")), tt.says) {
			t.Errorf("an expense refused with %v: %d to %q, want the form saying %q", tt.err, res.Code, res.Header.Get("Location"), tt.says)
		}
		// A key that the ledger has done with does not come back: it would be refused again.
		if sent := refusedFor(res) == "sent"; sent == strings.Contains(res.Header.Get("Location"), "key=") {
			t.Errorf("an expense refused with %v goes to %q: the key comes back unless it is what was refused", tt.err, res.Header.Get("Location"))
		}
	}
	n.noteErr = errors.New("connection to db-secret-host refused")
	if res := s.send("/app/expenses", anExpense()); res.Code != http.StatusInternalServerError || strings.Contains(res.Body, "db-secret-host") {
		t.Errorf("a fault: %d\n%s", res.Code, res.Body)
	}
	n.noteErr = nil

	// The drafts.
	for _, action := range []string{"confirm", "discard"} {
		path := "/app/expenses/" + seqID(5).String() + "/" + action
		if res := s.send(path, url.Values{}); res.Code != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), notedHref+"?done=") {
			t.Errorf("%s: %d to %q", action, res.Code, res.Header.Get("Location"))
		}
		for _, tt := range []struct {
			err  error
			want int
		}{{&usecase.NotNotedError{ID: seqID(5)}, 400}, {&usecase.NotRecordableError{ID: seqID(5), What: "an opening balance"}, 400}, {model.ErrNotDraft, 400}, {model.ErrPartOfPlan, 400}, {model.ErrNotFound, 404}, {errors.New("boom"), 500}} {
			n.draftErr = tt.err
			res := s.send(path, url.Values{})
			if res.Code != tt.want {
				t.Errorf("%s refused with %v: %d, want %d", action, tt.err, res.Code, tt.want)
			}
			wantNoAvoidedWords(t, "the refusal of a draft", res.Body)
		}
		n.draftErr = nil
	}
}

// The page of the drafts: a draft confirmed or discarded there comes back to it, at
// the draft after the one that went, which says what was done.
func TestTheDraftsAreGoneThroughOnTheirOwnPage(t *testing.T) {
	draft := func(n int, words string) usecase.NamedTransaction {
		return usecase.NamedTransaction{
			ID: seqID(n), Kind: string(model.KindExpense), Status: string(model.StatusDraft), Noted: true, OccurredOn: date(2026, time.November, 13), Description: words,
			Postings: []usecase.NamedPosting{
				{Book: string(model.BookAccount), Name: "錢包", Currency: "TWD", Quantity: decimal.NewFromInt(-120)},
				{Book: string(model.BookExpense), Name: "飲食", Currency: "TWD", Quantity: decimal.NewFromInt(120)},
			},
		}
	}
	first, second, last := seqID(1).String(), seqID(2).String(), seqID(3).String()
	n := &notes{drafts: []usecase.NamedTransaction{draft(1, "早餐"), draft(2, "午餐"), draft(3, "晚餐")}}
	s := populated().writingSite(t, n)

	page := s.page(notedHref)
	wantIn(t, page, `id="d-`+first+`"`, "早餐", "類別：飲食", "−120.00")
	wantNotIn(t, page, `name="amount"`, `role="status"`)
	// Each draft names the one to stop at when it goes: the one after it, and for the
	// last the one before.
	rows := strings.Split(page, `<li class="card"`)[1:]
	for i, next := range []string{second, last, second} {
		if !strings.Contains(rows[i], `name="next" value="`+next+`"`) {
			t.Errorf("draft %d does not go on to %s:\n%s", i+1, next, rows[i])
		}
	}
	for _, action := range []string{"confirm", "discard"} {
		path := "/app/expenses/" + first + "/" + action
		res := s.send(path, url.Values{fieldNext: {second}})
		to, err := url.Parse(res.Header.Get("Location"))
		if res.Code != http.StatusSeeOther || err != nil || to.Path != notedHref || to.Query().Get("at") != second || to.Query().Get("done") == "" || to.Fragment != "d-"+second {
			t.Errorf("%s goes to %q", action, res.Header.Get("Location"))
		}
		// A next that is no draft is no place to stop at.
		res = s.send(path, url.Values{fieldNext: {`x"#y`}})
		if got := res.Header.Get("Location"); got != notedHref+"?done="+action+"ed" {
			t.Errorf("%s with a next that is none goes to %q", action, got)
		}
	}
	// The draft that the page stops at says what was done, once.
	page = s.page(notedHref + "?done=confirmed&at=" + second)
	rows = strings.Split(page, `<li class="card"`)
	if strings.Count(page, `role="status"`) != 1 || !strings.Contains(rows[2], "剛才那筆已確認。") {
		t.Errorf("what was done is not said at the draft:\n%s", page)
	}
	// It is said above the list when the draft to stop at is not listed.
	page = s.page(notedHref + "?done=discarded&at=" + seqID(9).String())
	if rows = strings.Split(page, `<li class="card"`); strings.Count(page, `role="status"`) != 1 || !strings.Contains(rows[0], "已丟掉那筆草稿。") {
		t.Errorf("what was done is not said above the list:\n%s", page)
	}
	// The only draft has none to go on to: the page comes back with no place to stop at.
	n.drafts = n.drafts[:1]
	wantIn(t, s.page(notedHref), `name="next" value=""`)
	if got := s.send("/app/expenses/"+first+"/confirm", url.Values{fieldNext: {""}}).Header.Get("Location"); got != notedHref+"?done=confirmed" {
		t.Errorf("the only draft goes to %q", got)
	}
	// More than the page lists: the last one listed goes on to the first that is not.
	n.drafts = nil
	for i := range notedListed + 1 {
		n.drafts = append(n.drafts, draft(i+1, "便當"))
	}
	page = s.page(notedHref)
	rows = strings.Split(page, `<li class="card"`)[1:]
	if len(rows) != notedListed || !strings.Contains(rows[notedListed-1], `name="next" value="`+seqID(notedListed+1).String()+`"`) || !strings.Contains(page, "還有更多") {
		t.Errorf("%d drafts listed of %d, or the last goes on to none beyond", len(rows), len(n.drafts))
	}
	n.drafts = nil
	wantIn(t, s.page(notedHref), "沒有等著確認的草稿。")
	wantNotIn(t, s.page(expenseHref), "等著確認")
	// More than the form counts: it says so, and not a number that is too small.
	for i := range notedCounted {
		n.drafts = append(n.drafts, draft(i+1, "便當"))
	}
	wantIn(t, s.page(expenseHref), "有 20 筆草稿等著確認")
	n.drafts = append(n.drafts, draft(notedCounted+1, "便當"))
	wantIn(t, s.page(expenseHref), "有 20 筆以上的草稿等著確認")
}

// What a rule noted with an expense is told under the expense, and is no row of its own;
// one whose expense is not listed is a row that says what it is, and is not changed here.
func TestWhatARuleNotedIsToldWithItsExpense(t *testing.T) {
	draft := func(n int, kind model.Kind, words string, amount int64) usecase.NamedTransaction {
		t := usecase.NamedTransaction{
			ID: seqID(n), Kind: string(kind), Status: string(model.StatusDraft), Noted: true, OccurredOn: date(2026, time.November, 13), Description: words,
			Postings: []usecase.NamedPosting{{Book: string(model.BookAccount), Name: "錢包", Currency: "TWD", Quantity: decimal.NewFromInt(amount)}},
		}
		if kind == model.KindExpense {
			t.Postings = append(t.Postings, usecase.NamedPosting{Book: string(model.BookExpense), Name: "飲食", Currency: "TWD", Quantity: decimal.NewFromInt(-amount)})
		}
		return t
	}
	follows := func(t usecase.NamedTransaction, origin int, what model.FollowKind) usecase.NamedTransaction {
		t.Follows, t.FollowKind = new(seqID(origin)), string(what)
		return t
	}
	// Newest first: the fee and the reward of the expense 1, and a reward whose expense
	// is not listed.
	n := &notes{drafts: []usecase.NamedTransaction{
		follows(draft(4, model.KindReward, "舊的", 9), 8, model.FollowReward),
		follows(draft(3, model.KindExpense, "國外交易手續費 訂房", -15), 1, model.FollowFee),
		follows(draft(2, model.KindReward, "訂房", 30), 1, model.FollowReward),
		draft(1, model.KindExpense, "訂房", -1000),
	}}
	s := populated().writingSite(t, n)
	// What came with an expense is not counted with the drafts that wait.
	wantIn(t, s.page(expenseHref), "有 2 筆草稿等著確認")
	page := s.page(notedHref)
	rows := strings.Split(page, `<li class="card"`)[1:]
	if len(rows) != 2 {
		t.Fatalf("%d drafts listed, want the expense and the reward that is alone:\n%s", len(rows), page)
	}
	wantIn(t, rows[0], "舊的", "回饋・照規則的回饋", "&#43;9.00")
	wantNotIn(t, rows[0], "replaces=")
	wantIn(t, rows[1], "訂房", "−1,000.00", "照規則的回饋・錢包", "&#43;30.00", "照規則的手續費・錢包", "−15.00", "replaces="+seqID(1).String())
	if strings.Index(rows[1], "照規則的回饋・錢包") > strings.Index(rows[1], "照規則的手續費・錢包") {
		t.Error("the fee is told before the reward")
	}
	// A link to a draft that is told under another finds it there.
	wantIn(t, rows[1], `<div id="d-`+seqID(2).String()+`">`, `<div id="d-`+seqID(3).String()+`">`)
	// A change comes back at the draft it noted, which says what was done and what the
	// rule noted with it; when that draft is not listed, the page says them above.
	top, changed := "", ""
	if at := strings.SplitN(s.page(notedHref+"?done=replaced&also=failed&at="+seqID(1).String()), `<li class="card"`, 3); len(at) == 3 {
		top, changed = at[0]+at[1], at[2]
	}
	wantIn(t, changed, doneMessages["replaced"], alsoMessages["failed"])
	wantNotIn(t, top, `role="status"`)
	wantIn(t, strings.SplitN(s.page(notedHref+"?done=settled&also=failed&at="+seqID(99).String()), `<li class="card"`, 2)[0], doneMessages["settled"], alsoMessages["failed"])
	// More than the page lists, each with what came with it: the rows are whole, and the
	// last one listed goes on to the next expense, not to what came with one.
	n.drafts = nil
	for i := notedListed + 1; i >= 1; i-- {
		n.drafts = append(n.drafts, follows(draft(1000+i, model.KindReward, "便當", 3), i, model.FollowReward), draft(i, model.KindExpense, "便當", -100))
	}
	page = s.page(notedHref)
	rows = strings.Split(page, `<li class="card"`)[1:]
	if len(rows) != notedListed || strings.Count(page, "照規則的回饋・錢包") != notedListed || !strings.Contains(rows[notedListed-1], `name="next" value="`+seqID(1).String()+`"`) || !strings.Contains(page, "還有更多") {
		t.Errorf("%d rows of %d expenses with a reward each, or the last goes on to what is no expense", len(rows), notedListed+1)
	}
	n.drafts = n.drafts[len(n.drafts)-2:]
	// What the rule noted with what was just noted is said, by the word for it.
	for _, word := range []string{"reward", "fee", "both", "failed"} {
		if said := s.page(expenseHref + "?done=noted&also=" + word); strings.Count(said, `role="status"`) != 2 {
			t.Errorf("also=%s is not said", word)
		}
	}
	if said := s.page(expenseHref + "?done=noted&also=other"); strings.Count(said, `role="status"`) != 1 {
		t.Error("an also that is none says something")
	}
	// The form of an expense on a site with no rules does not ask where it was bought.
	wantNotIn(t, s.page(expenseHref), `name="foreign"`)
}

func TestADraftIsChangedByNotingItAgain(t *testing.T) {
	f := populated()
	posting := func(book model.Book, name, quantity string) usecase.NamedPosting {
		return usecase.NamedPosting{Book: string(book), Name: name, Currency: "TWD", Quantity: dec(quantity)}
	}
	draft := func(n int, kind model.Kind, postings ...usecase.NamedPosting) usecase.NamedTransaction {
		return usecase.NamedTransaction{ID: seqID(n), Kind: string(kind), Status: string(model.StatusDraft), Noted: true, OccurredOn: date(2026, time.November, 13), Description: "原本的", Postings: postings}
	}
	lunch := draft(1, model.KindExpense, posting(model.BookAccount, "信用卡", "-120"), posting(model.BookExpense, "飲食/午餐", "120"))
	pay := draft(2, model.KindIncome, posting(model.BookAccount, "活期戶頭", "50000"), posting(model.BookIncome, "薪水", "-50000"))
	moved := draft(3, model.KindTransfer, posting(model.BookAccount, "信用卡", "3000"), posting(model.BookAccount, "活期戶頭", "-3000"))
	// What the form has no field for is not changed here.
	shared := draft(4, model.KindExpense, posting(model.BookAccount, "信用卡", "-900"), posting(model.BookExpense, "飲食", "600"), posting(model.BookDealing, "Joyce", "300"))
	twoLines := draft(5, model.KindExpense, posting(model.BookAccount, "信用卡", "-200"), posting(model.BookExpense, "飲食", "150"), posting(model.BookExpense, "房租", "50"))
	tagged := lunch
	tagged.ID, tagged.Tags = seqID(6), []string{"出差"}
	withMemo := draft(7, model.KindExpense, posting(model.BookAccount, "信用卡", "-120"), usecase.NamedPosting{Book: string(model.BookExpense), Name: "飲食", Currency: "TWD", Quantity: dec("120"), Memo: "x"})
	// A transfer of what is no currency, and a description that the field does not hold.
	coins := draft(8, model.KindTransfer, usecase.NamedPosting{Book: string(model.BookAccount), Name: "信用卡", Currency: "BTC", Quantity: dec("0.5")},
		usecase.NamedPosting{Book: string(model.BookAccount), Name: "活期戶頭", Currency: "BTC", Quantity: dec("-0.5")})
	twoRows := lunch
	twoRows.ID, twoRows.Description = seqID(9), "第一行\n第二行"
	long := lunch
	long.ID, long.Description = seqID(10), strings.Repeat("字", 201)
	// One that has an area and a project, which the form has no field for and carries over.
	placed := lunch
	placed.ID, placed.Description, placed.Area, placed.Project = seqID(11), "有領域的", "家庭", "東京行"
	n := &notes{drafts: []usecase.NamedTransaction{lunch, pay, moved, shared, twoLines, tagged, withMemo, coins, twoRows, long, placed}}
	s := f.writingSite(t, n)

	page := s.page(notedHref)
	for i, can := range []bool{true, true, true, false, false, false, false, false, false, false, true} {
		if has := strings.Contains(page, `href="/app/expenses/new?replaces=`+seqID(i+1).String()+`"`); has != can {
			t.Errorf("draft %d can be changed here: %t, want %t", i+1, has, can)
		}
	}
	// Each link says which draft it changes.
	wantIn(t, page, `aria-label="修改 原本的"`, `aria-label="修改 有領域的"`)
	// A change keeps the kind of its draft: there is no other kind to go to, and a kind that
	// the address says is not taken.
	changing := s.page(expenseHref + "?replaces=" + seqID(1).String() + "&kind=income")
	wantIn(t, changing, `name="kind" value="expense"`, `name="category" value="飲食/午餐" checked`)
	wantNotIn(t, changing, "切換要記的種類")
	// The form is filled with the draft, of its kind, and says what it is a change of.
	wantIn(t, s.page(expenseHref+"?replaces="+seqID(1).String()), "正在修改「原本的」", `name="replaces" value="`+seqID(1).String()+`"`, `name="kind" value="expense"`,
		`name="amount" value="120"`, `name="category" value="飲食/午餐" checked`, `name="account" value="信用卡" required checked`, `name="date" value="2026-11-13"`, `name="description" value="原本的"`, "改好了，記成草稿")
	wantIn(t, s.page(expenseHref+"?replaces="+seqID(2).String()), `name="kind" value="income"`, `name="amount" value="50000"`, `name="category" value="薪水" required checked`, `name="account" value="活期戶頭" required checked`)
	transfer := s.page(expenseHref + "?replaces=" + seqID(3).String())
	wantIn(t, transfer, `name="kind" value="transfer"`, `name="amount" value="3000"`, `name="account" value="活期戶頭" required checked`, `name="to" value="信用卡" required checked`)
	if n := strings.Count(transfer, " checked>"); n != 2 {
		t.Errorf("the transfer has %d accounts chosen, want the one it is from and the one it is to", n)
	}
	// One that is gone, or that the form cannot say all of, is not: the form notes a new one.
	for _, id := range []string{seqID(4).String(), seqID(99).String(), "x"} {
		gone := s.page(expenseHref + "?replaces=" + id)
		if strings.Contains(gone, `name="replaces"`) || !strings.Contains(gone, "已經不在了") {
			t.Errorf("the form of a draft that cannot be changed (%s) is a change of it", id)
		}
	}

	// Sent, what it says is noted and then the draft is discarded.
	res := s.send("/app/expenses", anExpense(fieldReplaces, seqID(1).String(), fieldAmount, "135"))
	if next, _ := url.Parse(res.Header.Get("Location")); res.Code != http.StatusSeeOther || next.Query().Get("done") != "replaced" || next.Query().Get(fieldReplaces) != "" {
		t.Fatalf("the change: %d to %q", res.Code, res.Header.Get("Location"))
	}
	if len(n.noted) != 1 || !n.noted[0].Lines[0].Amount.Equal(dec("135")) || len(n.discarded) != 1 || n.discarded[0] != seqID(1) {
		t.Errorf("noted %d and discarded %v, want the form noted and draft 1 discarded", len(n.noted), n.discarded)
	}
	// A form that is refused discards nothing, and comes back as a change of the draft still.
	n.discarded = nil
	res = s.send("/app/expenses", anExpense(fieldReplaces, seqID(1).String(), fieldAmount, "85,5"))
	if refusedFor(res) != "amount" || len(n.discarded) != 0 || !strings.Contains(res.Header.Get("Location"), "replaces="+seqID(1).String()) {
		t.Errorf("a change that was refused: to %q, discarded %v", res.Header.Get("Location"), n.discarded)
	}
	wantIn(t, s.page(res.Header.Get("Location")), `name="amount" value="85,5"`, `name="replaces" value="`+seqID(1).String()+`"`, "正在修改")
	n.noteErr = model.ErrTooManyDecimals
	if res := s.send("/app/expenses", anExpense(fieldReplaces, seqID(1).String())); refusedFor(res) == "" || len(n.discarded) != 0 {
		t.Errorf("a change that the ledger refused discarded %v", n.discarded)
	}
	n.noteErr = nil
	// What the draft has and the form has not goes with the change: its area and its
	// project, or that it has no project.
	before := len(n.noted)
	s.send("/app/expenses", anExpense(fieldReplaces, seqID(11).String()))
	s.send("/app/expenses", anExpense(fieldReplaces, seqID(1).String()))
	if a, b := n.noted[before], n.noted[before+1]; a.Area != "家庭" || a.Project != "東京行" || a.NoProject || b.Area != "" || b.Project != "" || !b.NoProject {
		t.Errorf("carried over: %q %q %t, and %q %q %t", a.Area, a.Project, a.NoProject, b.Area, b.Project, b.NoProject)
	}
	// A draft that is not there any more when the form is sent is no change: nothing is
	// noted, and the form comes back as one that notes something new. It keeps its key, so
	// that a form which changed the draft a moment ago notes nothing when it is sent again.
	before, n.discarded = len(n.noted), nil
	for _, id := range []string{seqID(99).String(), seqID(4).String()} {
		res := s.send("/app/expenses", anExpense(fieldReplaces, id))
		if refusedFor(res) != "changed" || strings.Contains(res.Header.Get("Location"), "replaces=") || !strings.Contains(res.Header.Get("Location"), "key="+seqID(77).String()) {
			t.Errorf("a change of a draft that cannot be changed (%s) goes to %q", id, res.Header.Get("Location"))
		}
	}
	// Nor is a form of another kind than the draft.
	if res := s.send("/app/expenses", anExpense(fieldReplaces, seqID(2).String())); refusedFor(res) != "changed" {
		t.Errorf("an expense sent as a change of an income goes to %q", res.Header.Get("Location"))
	}
	if len(n.noted) != before || len(n.discarded) != 0 {
		t.Errorf("a change of what is not there noted %d and discarded %v", len(n.noted)-before, n.discarded)
	}
	// The invoice of the old draft goes with the new one, before the old one is discarded.
	there, back := invoiceMove{from: seqID(1), to: uuid.Nil}, invoiceMove{from: uuid.Nil, to: seqID(1), discarded: 1}
	change := func() string {
		t.Helper()
		n.discarded, n.moves = nil, nil
		next, err := url.Parse(s.send("/app/expenses", anExpense(fieldReplaces, seqID(1).String())).Header.Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		return next.Query().Get("done")
	}
	// An invoice that cannot be moved does not keep the draft from being changed.
	n.moveErr = errors.New("boom")
	if done := change(); done != "replaced" || len(n.discarded) != 1 || !slices.Equal(n.moves, []invoiceMove{there}) {
		t.Errorf("a change whose invoice cannot be moved: %s, discarded %v, moved %v", done, n.discarded, n.moves)
	}
	n.moveErr = nil
	// The draft is confirmed meanwhile: it is left, and the page says that both are there.
	// The invoice stays with it: it is moved back.
	n.draftErr, n.shares = model.ErrNotDraft, nil
	if done := change(); done != "kept" || !slices.Equal(n.moves, []invoiceMove{there, back}) {
		t.Errorf("a change of a draft that was confirmed meanwhile: %s, moved %v, want kept, there and back", done, n.moves)
	}
	// The picture is of both, and is not taken back from the new one, which waits.
	if !slices.Equal(n.shares, []invoiceMove{there}) {
		t.Errorf("the picture is shared %v, want with the new draft and not back", n.shares)
	}
	// It went between being found and being discarded: there may be two now, and that is said.
	n.draftErr, n.gone = nil, true
	if done := change(); done != "doubled" || !slices.Equal(n.moves, []invoiceMove{there}) {
		t.Errorf("a change of a draft that went meanwhile: %s, moved %v, want doubled", done, n.moves)
	}
	// A fault while it is discarded: what the form says is noted, and the page says that
	// the old one is still there, which a 500 would not. The owner is told to discard the
	// old one, so the invoice stays with the new.
	n.gone, n.draftErr = false, errors.New("boom")
	if done := change(); done != "leftover" || !slices.Equal(n.moves, []invoiceMove{there}) {
		t.Errorf("a fault while the draft is discarded: %s, moved %v, want leftover", done, n.moves)
	}
	// Sent again, the key notes nothing more: the draft is discarded now, and the page
	// does not say that what the form says this time was noted.
	n.draftErr, n.duplicate = nil, true
	if done := change(); done != "finished" || len(n.discarded) != 1 || !slices.Equal(n.moves, []invoiceMove{there}) {
		t.Errorf("a change sent again: %s, discarded %v, moved %v", done, n.discarded, n.moves)
	}
	// Sent again, when the draft cannot be discarded either way: nothing was noted now,
	// and neither outcome says that something was.
	n.draftErr = model.ErrNotDraft
	if done := change(); done != "stale" {
		t.Errorf("a change sent again, of a draft that was confirmed: %s, want stale", done)
	}
	n.draftErr = errors.New("boom")
	if done := change(); done != "pending" {
		t.Errorf("a change sent again, with a fault while the draft is discarded: %s, want pending", done)
	}
	n.draftErr = nil
	for _, done := range []string{"stale", "pending", "finished", "settled", "already", "counted"} {
		if strings.Contains(doneMessages[done], "已記成新的草稿") || strings.Contains(doneMessages[done], "已記成草稿") {
			t.Errorf("done=%s says that something was noted: %s", done, doneMessages[done])
		}
	}
	// A key that noted the very draft it names discards nothing.
	n.notedAs = seqID(1)
	if done := change(); done != "already" || len(n.discarded) != 0 || len(n.moves) != 0 {
		t.Errorf("a key that noted the draft it is a change of: %s, discarded %v, moved %v", done, n.discarded, n.moves)
	}
	// What the key noted is counted already: the draft is left alone, and that is said.
	n.notedAs, n.status = uuid.Nil, string(model.StatusConfirmed)
	if done := change(); done != "settled" || len(n.discarded) != 0 || len(n.moves) != 0 {
		t.Errorf("a change whose expense was confirmed: %s, discarded %v, moved %v", done, n.discarded, n.moves)
	}
	for done := range doneMessages {
		said := s.page(expenseHref + "?done=" + done)
		wantIn(t, said, `role="status"`)
		wantNoAvoidedWords(t, "done="+done, said)
	}
	// The form says what the change keeps and the form does not show.
	wantIn(t, s.page(expenseHref+"?replaces="+seqID(11).String()), `<option value="家庭" selected>`, "專案「東京行」", "改了日期也不會跟著換")
	wantIn(t, s.page(expenseHref+"?replaces="+seqID(1).String()), "沒有專案", `<option value="">不指定</option>`)
	// The area of an expense is what the form says: another, or none; a form without the
	// field keeps that of the draft. What the form has no such field for keeps it too.
	n.duplicate, n.status = false, ""
	for _, c := range []struct {
		form url.Values
		want string
	}{
		{anExpense(fieldReplaces, seqID(11).String(), fieldArea, "工作"), "工作"},
		{anExpense(fieldReplaces, seqID(11).String(), fieldArea, ""), ""},
		{anExpense(fieldReplaces, seqID(11).String()), "家庭"},
		{anExpense(fieldArea, "工作"), "工作"},
	} {
		n.noted = nil
		if s.send("/app/expenses", c.form); len(n.noted) != 1 || n.noted[0].Area != c.want {
			t.Errorf("the form %v noted %+v, want the area %q", c.form, n.noted, c.want)
		}
	}
	wantIn(t, s.page(notedHref), "類別：飲食/午餐・領域：家庭")
	wantNotIn(t, s.page(expenseHref+"?kind=income"), `name="area"`)
	wantIn(t, s.page(expenseHref+"?area=舊的"), "不指定（「舊的」已經不能用了）")
	n.noteErr = &usecase.UnknownNameError{What: "area", Name: "舊的"}
	if res := s.send("/app/expenses", anExpense(fieldArea, "舊的")); refusedFor(res) != "gone" || !strings.Contains(res.Header.Get("Location"), "area=") {
		t.Errorf("an area that is in use no more goes to %q", res.Header.Get("Location"))
	}
	n.noteErr = &usecase.UnknownNameError{What: "area", Name: "work", Ambiguous: true}
	if res := s.send("/app/expenses", anExpense(fieldArea, "work")); refusedFor(res) != "ambiguous" {
		t.Errorf("an area whose name is that of two goes to %q", res.Header.Get("Location"))
	}
	n.noteErr = nil
	// Of a draft that has a project, none is the one of the project.
	wantIn(t, s.page(expenseHref+"?replaces="+seqID(11).String()), `<option value="">照專案的預設領域</option>`)
	n.drafts[10].Area = "舊的"
	wantIn(t, s.page(expenseHref+"?replaces="+seqID(11).String()), `<option value="">照專案的預設領域（「舊的」已經不能用了）</option>`)
	n.drafts[10].Area = "家庭"
	// An income keeps its area, which its form says and has no field for; a transfer says
	// its area where it is confirmed, though it has no category.
	n.drafts[1].Area, n.drafts[2].Area = "工作", "家庭"
	wantIn(t, s.page(expenseHref+"?replaces="+seqID(2).String()), "領域「工作」、沒有專案")
	wantIn(t, s.page(notedHref), `<div class="muted small">領域：家庭</div>`)
	n.incomes = nil
	s.send("/app/expenses", anExpense(fieldReplaces, seqID(2).String(), fieldKind, "income", fieldCategory, "薪水", fieldAccount, "活期戶頭", fieldArea, "家庭"))
	if len(n.incomes) != 1 || n.incomes[0].Area != "工作" {
		t.Errorf("the change of an income noted %+v, want its area kept", n.incomes)
	}
	// An area or a project of the draft that is in use no more is not something to choose again.
	n.duplicate, n.status, n.noteErr = false, "", &usecase.UnknownNameError{What: "project", Name: "東京行"}
	if res := s.send("/app/expenses", anExpense(fieldReplaces, seqID(11).String())); refusedFor(res) != "place" {
		t.Errorf("a change whose project is in use no more goes to %q", res.Header.Get("Location"))
	}
	n.noteErr = nil
	// A draft beyond those that the page lists, and beyond the first that are looked through, is found.
	for i := 20; i < 130; i++ {
		more := lunch
		more.ID, more.Description = seqID(100+i), "第 "+strconv.Itoa(i)+" 筆"
		n.drafts = append(n.drafts, more)
	}
	wantIn(t, s.page(expenseHref+"?replaces="+seqID(100+125).String()), "正在修改「第 125 筆」")
	// A draft that cannot be changed and a form that was refused are both said.
	both := s.page(expenseHref + "?replaces=" + seqID(99).String() + "&refused=amount&amount=x")
	wantIn(t, both, "已經不在了", "金額要是大於 0 的數字")
}

// TestThePagesOfServeHaveNoForm: serve gives the pages the use cases that note, and its
// pages only read all the same.
func TestThePagesOfServeHaveNoForm(t *testing.T) {
	f := populated()
	n := &notes{}
	p := f.ports()
	p.NoteExpense, p.NoteIncome, p.NoteTransfer, p.ListNotedDrafts, p.ConfirmNotedDrafts, p.DiscardNotedDraft = n, n, n, n, n, n
	access := webtest.NewAccess(t)
	pages, err := webserver.NewRegistry(slog.New(slog.DiscardHandler), []webserver.Registrar{NewRegistrar(p)}).Pages(userFromAccess, access.Verifier().Middleware)
	if err != nil {
		t.Fatalf("build the pages: %v", err)
	}
	s := &site{t: t, pages: pages, access: access}
	if res := s.get(expenseHref); res.Code != http.StatusNotFound {
		t.Errorf("GET %s = %d, want 404", expenseHref, res.Code)
	}
	if strings.Contains(s.page("/app/"), expenseHref) {
		t.Error("the navigation goes to the form")
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "/app/expenses", strings.NewReader(anExpense().Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(webtest.Header, access.Token(t, "max@example.com"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if res := s.do(req); res.Code != http.StatusMethodNotAllowed || len(n.noted) != 0 {
		t.Errorf("a form to the pages of serve: %d, noted %d", res.Code, len(n.noted))
	}
}
