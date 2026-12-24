package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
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
	duplicate bool
	// status is that of the transaction that a note answers with; a draft when empty.
	status   string
	noteErr  error
	draftErr error
	drafts   []usecase.NamedTransaction
}

func (n *notes) NoteExpense(_ context.Context, in usecase.NoteExpenseInput) (usecase.NoteOutput, error) {
	n.noted = append(n.noted, in)
	status := n.status
	if status == "" {
		status = string(model.StatusDraft)
	}
	return usecase.NoteOutput{Duplicate: n.duplicate, Transaction: usecase.NamedTransaction{Status: status}}, n.noteErr
}

func (n *notes) ListNotedDrafts(context.Context, usecase.ListNotedDraftsInput) (usecase.ListNotedDraftsOutput, error) {
	return usecase.ListNotedDraftsOutput{Drafts: n.drafts}, nil
}

func (n *notes) ConfirmNotedDrafts(context.Context, []uuid.UUID) (usecase.ConfirmNotedDraftsOutput, error) {
	return usecase.ConfirmNotedDraftsOutput{}, n.draftErr
}

func (n *notes) DiscardNotedDraft(context.Context, uuid.UUID) (bool, error) {
	return n.draftErr == nil, n.draftErr
}

// writingSite is the pages of the fake on a site that takes forms, with n behind the
// page that notes an expense.
func (f *fake) writingSite(t *testing.T, n *notes) *site {
	t.Helper()
	p := f.ports()
	p.NoteExpense, p.ListNotedDrafts, p.ConfirmNotedDrafts, p.DiscardNotedDraft = n, n, n, n
	access := webtest.NewAccess(t)
	pages, err := webserver.NewRegistry(slog.New(slog.DiscardHandler), []webserver.Registrar{NewRegistrar(p)}).
		PagesThatWrite(userFromAccess, access.Verifier().Middleware, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatalf("build the pages: %v", err)
	}
	return &site{t: t, pages: pages, access: access}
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

	// The page, in the words of the glossary: the form, and a draft with its category and
	// what a party owes of it.
	page := s.page(expenseHref)
	wantIn(t, page, `action="/app/expenses"`, `name="amount"`, "晚餐", "類別：飲食", "往來：Joyce", "富邦卡・未到期分期", "&#43;300.00", "−900.00",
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
		res := s.send("/app/expenses", anExpense(fieldAmount, amount))
		if res.Code != http.StatusBadRequest {
			t.Errorf("amount %q: %d, want 400", amount, res.Code)
		}
		wantNoAvoidedWords(t, "the refusal of amount "+amount, res.Body)
	}
	for _, bad := range [][2]string{{fieldDate, "13/11/2026"}, {fieldDate, "0001-01-01"}, {fieldKey, ""}, {fieldCategory, ""}, {fieldCurrency, ""}} {
		if res := s.send("/app/expenses", anExpense(bad[0], bad[1])); res.Code != http.StatusBadRequest {
			t.Errorf("%s %q: %d, want 400", bad[0], bad[1], res.Code)
		}
	}
	if len(n.noted) != before {
		t.Errorf("%d forms that do not read reached the use case", len(n.noted)-before)
	}
	// No date is today.
	s.send("/app/expenses", anExpense(fieldDate, ""))
	if last := n.noted[len(n.noted)-1]; !last.OccurredOn.Equal(date(2026, time.November, 21)) {
		t.Errorf("an expense with no date is of %s, want today", last.OccurredOn)
	}

	// What the ledger refuses and the owner can put right is said, in words of the glossary;
	// what is a fault is a 500 that says nothing of it.
	for _, tt := range []struct {
		err  error
		want int
		says string
	}{
		{&usecase.UnknownNameError{What: "account", Name: "錢包"}, 400, "不能用了"},
		{&usecase.UnknownNameError{What: "account", Name: "錢包", Ambiguous: true}, 400, "分不出"},
		{&usecase.RateUnavailableError{Currency: "USD"}, 400, "匯率"},
		{model.ErrTooManyDecimals, 400, "小數位數"},
		{model.ErrAmountNotPositive, 400, "太小"},
		{usecase.ErrWorthTooLittle, 400, "太小"},
		{model.ErrWordsDiffer, 400, "已經送過"},
		{model.ErrDiscarded, 400, "已經送過"},
		{model.ErrArchived, 400, "封存"},
		{model.ErrTextHasNUL, 400, "字元"},
		{errors.New("connection to db-secret-host refused"), 500, "伺服器發生錯誤"},
	} {
		n.noteErr = tt.err
		res := s.send("/app/expenses", anExpense())
		if res.Code != tt.want || !strings.Contains(res.Body, tt.says) || strings.Contains(res.Body, "db-secret-host") {
			t.Errorf("an expense refused with %v: %d, want %d saying %q:\n%s", tt.err, res.Code, tt.want, tt.says, res.Body)
		}
		wantNoAvoidedWords(t, "the refusal of an expense", res.Body)
	}
	n.noteErr = nil

	// The drafts.
	for _, action := range []string{"confirm", "discard"} {
		path := "/app/expenses/" + seqID(5).String() + "/" + action
		if res := s.send(path, url.Values{}); res.Code != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), expenseHref+"?done=") {
			t.Errorf("%s: %d to %q", action, res.Code, res.Header.Get("Location"))
		}
		for _, tt := range []struct {
			err  error
			want int
		}{{&usecase.NotNotedError{ID: seqID(5)}, 400}, {model.ErrNotDraft, 400}, {model.ErrPartOfPlan, 400}, {model.ErrNotFound, 404}, {errors.New("boom"), 500}} {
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

// TestThePagesOfServeHaveNoForm: serve gives the pages the use cases that note, and its
// pages only read all the same.
func TestThePagesOfServeHaveNoForm(t *testing.T) {
	f := populated()
	n := &notes{}
	p := f.ports()
	p.NoteExpense, p.ListNotedDrafts, p.ConfirmNotedDrafts, p.DiscardNotedDraft = n, n, n, n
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
