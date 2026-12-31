package cmd_test

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.uber.org/fx"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	financerate "github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/cmd"
	"github.com/maxjkfc/maxos/pkg/config"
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
	for _, want := range []string{`name="category" value="飲食/午餐"`, `name="account" value="國泰Cube 信用卡"`, `<option value="auto" selected>照帳戶</option>`, `<option value="TWD">`, `value="2026-11-14"`, `href="/app/expenses/new"`} {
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
	// A form that does not read notes nothing and comes back, filled as it was, saying why.
	for field, tt := range map[string][2]string{"amount": {"0", "amount"}, "date": {"tomorrow", "date"}, "account": {"", "choose"}, "key": {"x", "form"}, "category": {"沒有這個類別", "gone"}} {
		bad := url.Values{}
		for name, values := range filled {
			bad[name] = values
		}
		bad.Set(field, tt[0])
		rec := served(pages, sentForm("/app/expenses", bad))
		next, err := url.Parse(rec.Header().Get("Location"))
		if rec.Code != http.StatusSeeOther || err != nil || next.Path != "/app/expenses/new" || next.Query().Get("refused") != tt[1] || next.Query().Get("description") != "便當 <b>" {
			t.Errorf("an expense whose %s is %q: %d to %q, want the form again, refused for %s", field, tt[0], rec.Code, rec.Header().Get("Location"), tt[1])
			continue
		}
		again := served(pages, servedRequest("GET", next.String())).Body.String()
		if !strings.Contains(again, `role="alert"`) || !strings.Contains(again, `value="便當 &lt;b&gt;"`) {
			t.Errorf("the form that comes back for %s does not say why, or lost what was filled", field)
		}
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != 0 {
		t.Fatalf("%d transactions were written by forms that were refused", n)
	}

	// The form of the page notes a draft, once however often it is sent.
	// Sent again, with another amount too, it notes nothing and says so.
	for _, tt := range []struct{ amount, done string }{{"1,250.5", "noted"}, {"1,250.5", "already"}, {"9999", "already"}} {
		filled.Set("amount", tt.amount)
		rec := served(pages, sentForm("/app/expenses", filled))
		if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/app/expenses/new?") {
			t.Fatalf("the expense: %d to %q\n%s", rec.Code, rec.Header().Get("Location"), rec.Body)
		}
		next, err := url.Parse(rec.Header().Get("Location"))
		if err != nil || next.Query().Get("account") != "國泰Cube 信用卡" || next.Query().Get("category") != "飲食/午餐" || next.Query().Get("done") != tt.done {
			t.Errorf("after the expense of %s the form is %q, want it to keep the account and the category and say %s", tt.amount, rec.Header().Get("Location"), tt.done)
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
	// Sent again with an amount that does not read, the form comes back with its key, and
	// put right it still notes nothing more.
	filled.Set("amount", "85,5")
	refused := served(pages, sentForm("/app/expenses", filled))
	back, err := url.Parse(refused.Header().Get("Location"))
	if err != nil || back.Query().Get("refused") != "amount" || back.Query().Get("key") != key[1] {
		t.Fatalf("the form sent again with an amount that does not read goes to %q, want it refused with its key", refused.Header().Get("Location"))
	}
	if again := formKey.FindStringSubmatch(served(pages, servedRequest("GET", back.String())).Body.String()); again == nil || again[1] != key[1] {
		t.Errorf("the form that comes back has the key %v, want that of the form that was sent", again)
	}
	filled.Set("amount", "85.5")
	if rec := served(pages, sentForm("/app/expenses", filled)); !strings.Contains(rec.Header().Get("Location"), "done=already") {
		t.Errorf("the form put right goes to %q, want it to say that nothing more was noted", rec.Header().Get("Location"))
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != 1 {
		t.Fatalf("%d transactions after the form was sent four times, want one", n)
	}

	// The form comes back with what was chosen kept and says that a draft waits; the page
	// of the drafts lists it, and confirms it.
	form := served(pages, servedRequest("GET", "/app/expenses/new?account="+url.QueryEscape("國泰Cube 信用卡")+"&category="+url.QueryEscape("飲食/午餐")+"&done=noted")).Body.String()
	for _, want := range []string{"已記成草稿", "有 1 筆草稿等著確認", `name="category" value="飲食/午餐" checked`, `name="account" value="國泰Cube 信用卡" required checked`} {
		if !strings.Contains(form, want) {
			t.Errorf("the form after the expense lacks %s", want)
		}
	}
	if strings.Contains(form, "1,250.50") {
		t.Error("the form lists the draft")
	}
	listed := served(pages, servedRequest("GET", "/app/expenses/drafts")).Body.String()
	id := draftForm.FindStringSubmatch(listed)
	for _, want := range []string{"便當 &lt;b&gt;", "1,250.50"} {
		if !strings.Contains(listed, want) {
			t.Errorf("the page of the drafts lacks %s", want)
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
	// The form of before, sent once more, notes nothing and does not speak of a draft.
	filled.Set("token", again)
	if rec := served(pages, sentForm("/app/expenses", filled)); rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "done=counted") {
		t.Errorf("the form sent again after its expense was confirmed: %d to %q, want done=counted", rec.Code, rec.Header().Get("Location"))
	}
	// What is confirmed is no draft to discard, and another draft is discarded.
	if rec := served(pages, sentForm("/app/expenses/"+id[1]+"/discard", url.Values{"token": {again}})); rec.Code != http.StatusBadRequest {
		t.Errorf("discarding what is confirmed: %d, want 400", rec.Code)
	}
	b.ok("record_expense", expense(map[string]any{"lines": []map[string]any{{"category": "午餐", "amount": "70"}}}), &recorded{})
	listed = served(pages, servedRequest("GET", "/app/expenses/drafts")).Body.String()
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

// TestAnIncomeAndATransferAreNotedFromThePhone: the same form notes the two other kinds
// that are routine, through the real use cases, and they count once confirmed.
func TestAnIncomeAndATransferAreNotedFromThePhone(t *testing.T) {
	b := newBooks(t)
	if _, err := b.ledger.CreateAccount.CreateAccount(t.Context(), usecase.CreateAccountInput{Name: "玉山銀行", Kind: "bank"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.CreateCategory.CreateCategory(t.Context(), usecase.CreateCategoryInput{Direction: "income", Name: "薪資"}); err != nil {
		t.Fatal(err)
	}
	pages := recordPages(t, b)

	income := served(pages, servedRequest("GET", "/app/expenses/new?kind=income")).Body.String()
	transfer := served(pages, servedRequest("GET", "/app/expenses/new?kind=transfer")).Body.String()
	for _, want := range []string{`name="kind" value="income"`, `name="category" value="薪資"`, `name="account" value="玉山銀行"`} {
		if !strings.Contains(income, want) {
			t.Errorf("the form of an income lacks %s", want)
		}
	}
	if strings.Contains(income, `value="飲食/午餐"`) {
		t.Error("the form of an income offers a category of expenses")
	}
	for _, want := range []string{`name="kind" value="transfer"`, `name="to" value="國泰Cube 信用卡"`} {
		if !strings.Contains(transfer, want) {
			t.Errorf("the form of a transfer lacks %s", want)
		}
	}
	send := func(page string, form url.Values) string {
		t.Helper()
		form.Set("token", formToken.FindStringSubmatch(page)[1])
		form.Set("key", formKey.FindStringSubmatch(page)[1])
		rec := served(pages, sentForm("/app/expenses", form))
		next, err := url.Parse(rec.Header().Get("Location"))
		if rec.Code != http.StatusSeeOther || err != nil || next.Query().Get("done") != "noted" {
			t.Fatalf("%s: %d to %q\n%s", form.Get("kind"), rec.Code, rec.Header().Get("Location"), rec.Body)
		}
		return next.String()
	}
	send(income, url.Values{"kind": {"income"}, "amount": {"50,000"}, "currency": {"TWD"}, "category": {"薪資"}, "account": {"玉山銀行"}, "date": {"2026-11-05"}})
	after := send(transfer, url.Values{"kind": {"transfer"}, "amount": {"3,000"}, "currency": {"TWD"}, "account": {"玉山銀行"}, "to": {"國泰Cube 信用卡"}, "date": {"2026-11-06"}, "description": {"繳卡費"}})
	if next, _ := url.Parse(after); next.Query().Get("kind") != "transfer" || next.Query().Get("to") != "國泰Cube 信用卡" {
		t.Errorf("after the transfer the form is %q, want it to keep the kind and the two accounts", after)
	}
	// A transfer to the account it is from is refused, and notes nothing.
	same := url.Values{"kind": {"transfer"}, "amount": {"1"}, "currency": {"TWD"}, "account": {"玉山銀行"}, "to": {"玉山銀行"},
		"token": {formToken.FindStringSubmatch(transfer)[1]}, "key": {"0198f1a0-0000-7000-8000-00000000abcd"}}
	if rec := served(pages, sentForm("/app/expenses", same)); !strings.Contains(rec.Header().Get("Location"), "refused=same") {
		t.Errorf("a transfer to the same account: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := b.balances(); len(got) != 0 {
		t.Errorf("drafts are counted before they are confirmed: %v", got)
	}

	listed := served(pages, servedRequest("GET", "/app/expenses/drafts")).Body.String()
	ids := draftForm.FindAllStringSubmatch(listed, -1)
	if len(ids) != 2 {
		t.Fatalf("the page lists %d drafts, want the income and the transfer:\n%s", len(ids), listed)
	}
	for _, id := range ids {
		if rec := served(pages, sentForm("/app/expenses/"+id[1]+"/confirm", url.Values{"token": {formToken.FindStringSubmatch(listed)[1]}})); rec.Code != http.StatusSeeOther {
			t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
		}
	}
	if got, want := b.balances(), []string{"國泰Cube 信用卡 3000 TWD", "玉山銀行 47000 TWD"}; !slices.Equal(got, want) {
		t.Errorf("the accounts hold %v, want %v", got, want)
	}
	var kinds string
	if err := b.pool.QueryRow(t.Context(), `SELECT string_agg(kind, ',' ORDER BY occurred_on) FROM fin_transaction WHERE status = 'confirmed'`).Scan(&kinds); err != nil || kinds != "income,transfer" {
		t.Errorf("the transactions are of kinds %q (%v), want an income and a transfer", kinds, err)
	}
}

// TestADraftIsChangedFromThePhone: the form filled with a draft notes it again as it is
// changed and discards the draft, through the real use cases.
func TestADraftIsChangedFromThePhone(t *testing.T) {
	b := newBooks(t)
	pages := recordPages(t, b)
	form := served(pages, servedRequest("GET", "/app/expenses/new")).Body.String()
	first := url.Values{
		"token": {formToken.FindStringSubmatch(form)[1]}, "key": {formKey.FindStringSubmatch(form)[1]}, "amount": {"120"}, "currency": {"TWD"},
		"category": {"飲食/午餐"}, "account": {"國泰Cube 信用卡"}, "date": {"2026-11-13"}, "description": {"便當"},
	}
	if rec := served(pages, sentForm("/app/expenses", first)); !strings.Contains(rec.Header().Get("Location"), "done=noted") {
		t.Fatalf("the expense: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	listed := served(pages, servedRequest("GET", "/app/expenses/drafts")).Body.String()
	edit := regexp.MustCompile(`href="(/app/expenses/new\?replaces=([0-9a-f-]{36}))"`).FindStringSubmatch(listed)
	if edit == nil {
		t.Fatalf("the page does not offer to change the draft:\n%s", listed)
	}
	// The form is the draft: what was noted comes back as it was written.
	filled := served(pages, servedRequest("GET", edit[1])).Body.String()
	for _, want := range []string{`name="replaces" value="` + edit[2] + `"`, `name="amount" value="120"`, `name="category" value="飲食/午餐" checked`, `name="account" value="國泰Cube 信用卡" required checked`, `name="date" value="2026-11-13"`, `name="description" value="便當"`} {
		if !strings.Contains(filled, want) {
			t.Errorf("the form of the draft lacks %s", want)
		}
	}
	changed := url.Values{
		"token": {formToken.FindStringSubmatch(filled)[1]}, "key": {formKey.FindStringSubmatch(filled)[1]}, "replaces": {edit[2]}, "amount": {"135"}, "currency": {"TWD"},
		"category": {"娛樂"}, "account": {"國泰Cube 信用卡"}, "date": {"2026-11-12"}, "description": {"電影"},
	}
	// Refused, the draft stays as it is.
	bad := url.Values{}
	for name, values := range changed {
		bad[name] = values
	}
	bad.Set("amount", "0")
	if rec := served(pages, sentForm("/app/expenses", bad)); !strings.Contains(rec.Header().Get("Location"), "refused=amount") || !strings.Contains(rec.Header().Get("Location"), "replaces="+edit[2]) {
		t.Errorf("a change that does not read goes to %q", rec.Header().Get("Location"))
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction WHERE description = '便當' AND status = 'draft'`); n != 1 {
		t.Fatalf("after a change that was refused there are %d drafts of the first, want it as it was", n)
	}
	// Sent, there is one draft, and it is what the form says; sent again, the draft it
	// was a change of is gone, so nothing more is noted, and the form says so.
	for _, want := range []string{"done=replaced", "refused=changed"} {
		rec := served(pages, sentForm("/app/expenses", changed))
		to := rec.Header().Get("Location")
		if !strings.Contains(to, want) {
			t.Fatalf("the change: %d to %q, want %s", rec.Code, to, want)
		}
		if want != "done=replaced" {
			continue
		}
		// A change goes back to the page of the drafts, at the draft it noted, which
		// says what was done.
		at := regexp.MustCompile(`^/app/expenses/drafts\?.*#d-([0-9a-f-]{36})$`).FindStringSubmatch(to)
		if at == nil {
			t.Fatalf("the change goes to %q, want the page of the drafts at the new draft", to)
		}
		back := served(pages, servedRequest("GET", strings.SplitN(to, "#", 2)[0])).Body.String()
		if row := strings.SplitN(back, `id="d-`+at[1]+`"`, 2); len(row) != 2 || !strings.Contains(strings.SplitN(row[1], "</li>", 2)[0], "已改好") {
			t.Errorf("the draft that the change noted does not say that it was changed:\n%s", back)
		}
	}
	var description, day, quantity string
	if err := b.pool.QueryRow(t.Context(), `SELECT t.description, t.occurred_on::text, trim_scale(p.quantity)::text
		FROM fin_transaction t JOIN fin_posting p ON p.transaction_id = t.id AND p.book = 'account'`).Scan(&description, &day, &quantity); err != nil {
		t.Fatalf("the one draft that is left: %v", err)
	}
	if description != "電影" || day != "2026-11-12" || quantity != "-135" || b.count(`SELECT count(*) FROM fin_transaction`) != 1 {
		t.Errorf("the draft is %q of %s, %s, among %d transactions", description, day, quantity, b.count(`SELECT count(*) FROM fin_transaction`))
	}
	// A draft that was confirmed is no longer changed: the form notes nothing.
	id := draftForm.FindStringSubmatch(served(pages, servedRequest("GET", "/app/expenses/drafts")).Body.String())
	if rec := served(pages, sentForm("/app/expenses/"+id[1]+"/confirm", url.Values{"token": changed["token"]})); rec.Code != http.StatusSeeOther {
		t.Fatalf("confirm: %d", rec.Code)
	}
	late := url.Values{}
	for name, values := range changed {
		late[name] = values
	}
	late.Set("key", "0198f1a0-0000-7000-8000-00000000beef")
	late.Set("replaces", id[1])
	if rec := served(pages, sentForm("/app/expenses", late)); !strings.Contains(rec.Header().Get("Location"), "refused=changed") {
		t.Errorf("a change of what was confirmed goes to %q, want it refused", rec.Header().Get("Location"))
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != 1 {
		t.Errorf("%d transactions after a change of what was confirmed, want the one", n)
	}
	if got := b.balances(); !slices.Equal(got, []string{"國泰Cube 信用卡 -135 TWD"}) {
		t.Errorf("the accounts hold %v, want what was confirmed alone", got)
	}
}

// TestTheRecordCommandListensOnThisMachineAndWrites runs the app of the command, and
// notes an expense over a real connection.
func TestTheRecordCommandListensOnThisMachineAndWrites(t *testing.T) {
	b := newBooks(t)
	port := freePort(t)
	var (
		out bytes.Buffer
		cfg config.Config
	)
	app := cmd.TailnetRecordApp(config.Config{DatabaseURL: databaseURL(t, b.pool), Timezone: time.UTC}, tailnetOwner, port, &out, fx.Populate(&cfg))
	if err := app.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
	if cfg.HTTPAddr != addr || cfg.ReadOnly {
		t.Errorf("listens on %q, read-only %v; want %q and a connection that writes", cfg.HTTPAddr, cfg.ReadOnly, addr)
	}
	wantOnlyLoopback(t, port)
	if !strings.Contains(out.String(), "these pages write") {
		t.Errorf("said %q, want it to say that the pages write", out.String())
	}
	client := &http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	ask := func(method, path string, form url.Values, login string) (int, string) {
		t.Helper()
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		req, err := http.NewRequestWithContext(t.Context(), method, "http://"+addr+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = tailnetHost
		req.Header.Set(loginHeader, login)
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Sec-Fetch-Site", "same-origin")
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		page, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(page)
	}
	if code, _ := ask("GET", "/app/expenses/new", nil, otherLogin); code != http.StatusForbidden {
		t.Errorf("the form for another account: %d, want 403", code)
	}
	code, page := ask("GET", "/app/expenses/new", nil, ownerLogin)
	token, key := formToken.FindStringSubmatch(page), formKey.FindStringSubmatch(page)
	if code != http.StatusOK || token == nil || key == nil {
		t.Fatalf("the form: %d\n%s", code, page)
	}
	filled := url.Values{"token": {token[1]}, "key": {key[1]}, "amount": {"80"}, "currency": {"TWD"}, "category": {"飲食/午餐"}, "account": {"國泰Cube 信用卡"}}
	if code, _ := ask("POST", "/app/expenses", filled, otherLogin); code != http.StatusForbidden {
		t.Errorf("an expense of another account: %d, want 403", code)
	}
	if code, page := ask("POST", "/app/expenses", filled, ownerLogin); code != http.StatusSeeOther {
		t.Fatalf("the expense: %d\n%s", code, page)
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction t JOIN inbox_item i ON i.id = t.inbox_item_id WHERE t.status = 'draft' AND i.source = 'web'`); n != 1 {
		t.Errorf("%d drafts were noted over the connection, want one", n)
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
