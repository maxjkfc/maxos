package cmd_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.uber.org/fx"

	financerate "github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/cmd"
)

// recordPages are the pages of `view tailnet --record` over the ledger of b.
func recordPages(t *testing.T, b *books) http.Handler {
	t.Helper()
	handler, _ := pagesHandler(t, b.pool, fx.Options(
		cmd.TailnetRecordModule(tailnetOwner),
		fx.Provide(func() financerate.Source { return b.rates }),
	))
	return handler
}

func served(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

// sentForm is a form of the owner as the browser of the phone sends it through
// `tailscale serve`.
func sentForm(path string, form url.Values) *http.Request {
	r := servedRequest("POST", path)
	r.Body = http.NoBody
	if form != nil {
		r = httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		r.Host, r.RemoteAddr = tailnetHost, "127.0.0.1:5000"
		r.Header.Set(loginHeader, ownerLogin)
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Origin", "https://"+tailnetHost)
	return r
}

var (
	formToken = regexp.MustCompile(`name="token" value="([^"]+)"`)
	formKey   = regexp.MustCompile(`name="key" value="([^"]+)"`)
	draftForm = regexp.MustCompile(`action="/app/expenses/([0-9a-f-]{36})/confirm"`)
)

func TestAnExpenseIsNotedFromThePhoneAndConfirmedThere(t *testing.T) {
	b := newBooks(t)
	pages := recordPages(t, b)

	page := served(pages, servedRequest("GET", "/app/expenses/new"))
	if page.Code != http.StatusOK {
		t.Fatalf("the form: %d %s", page.Code, page.Body)
	}
	html := page.Body.String()
	for _, want := range []string{`<option value="飲食/午餐"`, `<option value="國泰Cube 信用卡"`, `<option value="TWD" selected`, `value="2026-11-14"`, `href="/app/expenses/new"`} {
		if !strings.Contains(html, want) {
			t.Errorf("the form lacks %s", want)
		}
	}
	token, key := formToken.FindStringSubmatch(html), formKey.FindStringSubmatch(html)
	if token == nil || key == nil {
		t.Fatalf("the form has no token or no key:\n%s", html)
	}
	filled := url.Values{
		"token": {token[1]}, "key": {key[1]}, "amount": {"1,250.5"}, "currency": {"TWD"},
		"category": {"飲食/午餐"}, "account": {"國泰Cube 信用卡"}, "date": {"2026-11-13"}, "description": {"便當 <b>"},
	}

	// What does not come from the page writes nothing.
	crossSite := sentForm("/app/expenses", filled)
	crossSite.Header.Set("Sec-Fetch-Site", "cross-site")
	noToken := url.Values{}
	for name, values := range filled {
		if name != "token" {
			noToken[name] = values
		}
	}
	other := sentForm("/app/expenses", filled)
	other.Header.Set(loginHeader, otherLogin)
	for name, r := range map[string]*http.Request{"from another site": crossSite, "without the token": sentForm("/app/expenses", noToken), "of another account": other} {
		if rec := served(pages, r); rec.Code != http.StatusForbidden {
			t.Errorf("a form %s: %d, want 403", name, rec.Code)
		}
	}
	for field, value := range map[string]string{"amount": "0", "date": "tomorrow", "account": "", "key": "x"} {
		bad := url.Values{}
		for name, values := range filled {
			bad[name] = values
		}
		bad.Set(field, value)
		if rec := served(pages, sentForm("/app/expenses", bad)); rec.Code != http.StatusBadRequest {
			t.Errorf("an expense whose %s is %q: %d, want 400", field, value, rec.Code)
		}
	}
	gone := url.Values{}
	for name, values := range filled {
		gone[name] = values
	}
	gone.Set("account", "沒有這個帳戶")
	if rec := served(pages, sentForm("/app/expenses", gone)); rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "沒有這個帳戶") {
		t.Errorf("an expense of an account that is not there: %d", rec.Code)
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != 0 {
		t.Fatalf("%d transactions were written by forms that were refused", n)
	}

	// The form of the page notes a draft, once however often it is sent.
	for range 2 {
		rec := served(pages, sentForm("/app/expenses", filled))
		if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/app/expenses/new?") {
			t.Fatalf("the expense: %d to %q\n%s", rec.Code, rec.Header().Get("Location"), rec.Body)
		}
		next, err := url.Parse(rec.Header().Get("Location"))
		if err != nil || next.Query().Get("account") != "國泰Cube 信用卡" || next.Query().Get("category") != "飲食/午餐" || next.Query().Get("done") != "noted" {
			t.Errorf("after the expense the form is %q, want it to keep the account and the category", rec.Header().Get("Location"))
		}
	}
	var status, source, actor, description string
	var quantity string
	if err := b.pool.QueryRow(t.Context(), `SELECT t.status, i.source, i.actor, t.description, trim_scale(p.quantity)::text
		FROM fin_transaction t JOIN inbox_item i ON i.id = t.inbox_item_id
		JOIN fin_posting p ON p.transaction_id = t.id AND p.book = 'account'
		WHERE t.occurred_on = '2026-11-13'`).Scan(&status, &source, &actor, &description, &quantity); err != nil {
		t.Fatalf("the draft of the expense: %v", err)
	}
	if status != "draft" || source != "web" || actor != ownerLogin || description != "便當 <b>" || quantity != "-1250.5" {
		t.Errorf("the draft is %s from %s by %s, %q, %s", status, source, actor, description, quantity)
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != 1 {
		t.Fatalf("%d transactions after the form was sent twice, want one", n)
	}

	// The page lists it, with what was chosen kept, and confirms it.
	listed := served(pages, servedRequest("GET", "/app/expenses/new?account="+url.QueryEscape("國泰Cube 信用卡")+"&category="+url.QueryEscape("飲食/午餐")+"&done=noted")).Body.String()
	id := draftForm.FindStringSubmatch(listed)
	for _, want := range []string{"已記成草稿", "便當 &lt;b&gt;", "1,250.50", `<option value="飲食/午餐" selected`, `<option value="國泰Cube 信用卡" selected`} {
		if !strings.Contains(listed, want) {
			t.Errorf("the page after the expense lacks %s", want)
		}
	}
	if id == nil {
		t.Fatalf("the page does not offer to confirm the draft:\n%s", listed)
	}
	again := formToken.FindStringSubmatch(listed)[1]
	if rec := served(pages, sentForm("/app/expenses/"+id[1]+"/confirm", url.Values{"token": {again}})); rec.Code != http.StatusSeeOther {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	if got := b.balances(); !slices.Equal(got, []string{"國泰Cube 信用卡 -1250.5 TWD"}) {
		t.Errorf("after it is confirmed the accounts hold %v", got)
	}
	// What is confirmed is no draft to discard, and another draft is discarded.
	if rec := served(pages, sentForm("/app/expenses/"+id[1]+"/discard", url.Values{"token": {again}})); rec.Code != http.StatusBadRequest {
		t.Errorf("discarding what is confirmed: %d, want 400", rec.Code)
	}
	b.ok("record_expense", expense(map[string]any{"lines": []map[string]any{{"category": "午餐", "amount": "70"}}}), &recorded{})
	listed = served(pages, servedRequest("GET", "/app/expenses/new")).Body.String()
	id = draftForm.FindStringSubmatch(listed)
	if id == nil {
		t.Fatalf("the page does not list the draft that a tool noted:\n%s", listed)
	}
	if rec := served(pages, sentForm("/app/expenses/"+id[1]+"/discard", url.Values{"token": {again}})); rec.Code != http.StatusSeeOther {
		t.Fatalf("discard: %d %s", rec.Code, rec.Body)
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction WHERE status = 'draft'`); n != 0 {
		t.Errorf("%d drafts are left, want none", n)
	}
	if rec := served(pages, sentForm("/app/expenses/not-an-id/confirm", url.Values{"token": {again}})); rec.Code != http.StatusNotFound {
		t.Errorf("confirming what is no id: %d, want 404", rec.Code)
	}
}

// TestOnlyTheRecordPagesWrite: the pages of view and of view tailnet have no form, and
// take none.
func TestOnlyTheRecordPagesWrite(t *testing.T) {
	b := newBooks(t)
	tailnet, _ := pagesHandler(t, b.pool, cmd.TailnetViewModule(tailnetOwner))
	if rec := served(tailnet, servedRequest("GET", "/app/expenses/new")); rec.Code != http.StatusNotFound {
		t.Errorf("the form on the pages that only read: %d, want 404", rec.Code)
	}
	if home := served(tailnet, servedRequest("GET", "/app/")).Body.String(); strings.Contains(home, "/app/expenses") || strings.Contains(home, `name="token"`) {
		t.Error("the pages that only read link to the form or carry a token")
	}
	form := url.Values{"amount": {"100"}, "currency": {"TWD"}, "category": {"飲食/午餐"}, "account": {"國泰Cube 信用卡"}, "key": {"0195d2a4-7c7e-7000-8000-000000000001"}}
	for _, path := range []string{"/app/expenses", "/app/expenses/0195d2a4-7c7e-7000-8000-000000000001/confirm"} {
		if rec := served(tailnet, sentForm(path, form)); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("a form to %s of the pages that only read: %d, want 405", path, rec.Code)
		}
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != 0 {
		t.Errorf("%d transactions were written through pages that only read", n)
	}
}
