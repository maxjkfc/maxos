package cmd_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/fx"

	financeadvisor "github.com/maxjkfc/maxos/app/finance/usecase/port/out/advisor"
	financerate "github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/cmd"
)

// fakeModel answers every question with the same words, and keeps what it was asked. With
// a gate it answers only once the gate is closed.
type fakeModel struct {
	mu    sync.Mutex
	asked []financeadvisor.Question
	gate  chan struct{}
	// read is what it answers a question that comes with a picture.
	read string
	// chosen is what it answers a question that comes with a form and no picture.
	chosen string
}

func (m *fakeModel) Ask(ctx context.Context, q financeadvisor.Question) (financeadvisor.Answer, error) {
	m.mu.Lock()
	m.asked = append(m.asked, q)
	m.mu.Unlock()
	if m.gate != nil {
		select {
		case <-m.gate:
		case <-ctx.Done():
			return financeadvisor.Answer{}, ctx.Err()
		}
	}
	if q.Picture != nil {
		return financeadvisor.Answer{Text: m.read, Model: "claude-test", InputTokens: 1500, OutputTokens: 120}, nil
	}
	if len(q.Schema) > 0 {
		return financeadvisor.Answer{Text: m.chosen, Model: "claude-test", InputTokens: 700, OutputTokens: 30}, nil
	}
	return financeadvisor.Answer{Text: "## 結論\n這個月只花了一筆。\n\n- 飲食 135", Model: "claude-test", InputTokens: 900, OutputTokens: 40}, nil
}

func (m *fakeModel) questions() []financeadvisor.Question {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]financeadvisor.Question(nil), m.asked...)
}

var analysisPath = regexp.MustCompile(`^/app/analyses/[0-9a-f-]{36}$`)

// Forms that come at the same moment, as a button that is pressed twice or a program that
// means to spend what the key may, ask the model once: the others are led to the one that
// is waited for.
func TestFormsAtTheSameMomentAskTheModelOnce(t *testing.T) {
	b := newBooks(t)
	model := &fakeModel{gate: make(chan struct{})}
	pages, _ := pagesHandler(t, b.pool, fx.Options(
		cmd.TailnetRecordModule(tailnetOwner),
		fx.Provide(func() financerate.Source { return b.rates }),
		cmd.ModelModuleWith(model),
	))
	token := formToken.FindStringSubmatch(served(pages, servedRequest("GET", "/app/analyses")).Body.String())
	if token == nil {
		t.Fatal("the page has no token")
	}

	const forms = 12
	next := make([]string, forms)
	var sent sync.WaitGroup
	for i := range forms {
		sent.Go(func() {
			rec := served(pages, sentForm("/app/analyses", url.Values{"token": {token[1]}, "month": {"2026-11"}}))
			next[i] = rec.Header().Get("Location")
		})
	}
	sent.Wait()

	if n := b.count(`SELECT count(*) FROM fin_analysis`); n != 1 {
		t.Errorf("%d analyses were begun by %d forms at the same moment, want 1", n, forms)
	}
	first, waiting := 0, 0
	for _, to := range next {
		switch {
		case analysisPath.MatchString(to):
			first++
		case strings.HasSuffix(to, "?waiting=1"):
			waiting++
		}
	}
	if first != 1 || waiting != forms-1 {
		t.Errorf("%d forms went on to an analysis of their own and %d to the one that is waited for, want 1 and %d: %q", first, waiting, forms-1, next)
	}
	close(model.gate)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline) && b.count(`SELECT count(*) FROM fin_analysis WHERE status = 'done'`) != 1; time.Sleep(20 * time.Millisecond) {
	}
	if asked := len(model.questions()); asked != 1 {
		t.Errorf("the model was asked %d times, want once", asked)
	}
}

// The pages of `view tailnet --record` ask a model about a month when the app has one, with
// the figures of the ledger, and show what it said; without one there is no such page.
func TestTheSpendingOfAMonthIsAskedOfAModelFromThePages(t *testing.T) {
	b := newBooks(t)
	if rec := served(recordPages(t, b), servedRequest("GET", "/app/analyses")); rec.Code != http.StatusNotFound {
		t.Fatalf("the page without a model: %d, want 404", rec.Code)
	}

	model := &fakeModel{}
	pages, _ := pagesHandler(t, b.pool, fx.Options(
		cmd.TailnetRecordModule(tailnetOwner),
		fx.Provide(func() financerate.Source { return b.rates }),
		cmd.ModelModuleWith(model),
	))

	// An expense that is noted and confirmed is among the figures.
	form := served(pages, servedRequest("GET", "/app/expenses/new")).Body.String()
	token, key := formToken.FindStringSubmatch(form), formKey.FindStringSubmatch(form)
	if token == nil || key == nil {
		t.Fatalf("the form has no token or no key:\n%s", form)
	}
	if rec := served(pages, sentForm("/app/expenses", url.Values{
		"token": {token[1]}, "key": {key[1]}, "kind": {"expense"}, "amount": {"135"}, "currency": {"TWD"},
		"category": {"飲食/午餐"}, "account": {"國泰Cube 信用卡"}, "date": {"2026-11-13"}, "description": {"便當"},
	})); rec.Code != http.StatusSeeOther || strings.Contains(rec.Header().Get("Location"), "refused") {
		t.Fatalf("note the expense: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	id := draftForm.FindStringSubmatch(served(pages, servedRequest("GET", "/app/expenses/drafts")).Body.String())
	if id == nil {
		t.Fatal("the draft is not listed")
	}
	if rec := served(pages, sentForm("/app/expenses/"+id[1]+"/confirm", url.Values{"token": {token[1]}})); rec.Code != http.StatusSeeOther {
		t.Fatalf("confirm: %d", rec.Code)
	}

	page := served(pages, servedRequest("GET", "/app/analyses"))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `<option value="2026-11" selected>`) {
		t.Fatalf("the page that asks: %d\n%s", page.Code, page.Body)
	}
	// A form that does not come from the page asks nothing.
	if rec := served(pages, sentForm("/app/analyses", url.Values{"month": {"2026-11"}})); rec.Code != http.StatusForbidden {
		t.Errorf("a form without the token: %d, want 403", rec.Code)
	}
	rec := served(pages, sentForm("/app/analyses", url.Values{"token": {token[1]}, "month": {"2026-11"}, "question": {"便當算多嗎"}}))
	next := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || !analysisPath.MatchString(next) {
		t.Fatalf("the form: %d to %q", rec.Code, next)
	}

	// The answer comes apart from the request: the page waits for it.
	var answered string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if body := served(pages, servedRequest("GET", next)).Body.String(); !strings.Contains(body, `http-equiv="refresh"`) {
			answered = body
			break
		}
	}
	for _, want := range []string{"<h2>結論</h2>", "<p>這個月只花了一筆。</p>", "<li>飲食 135</li>", "這是 AI（claude-test）寫的", "900 個輸入 token、40 個輸出 token", "另外問：便當算多嗎"} {
		if !strings.Contains(answered, want) {
			t.Errorf("the page of the analysis lacks %q:\n%s", want, answered)
		}
	}
	asked := model.questions()
	if len(asked) != 1 {
		t.Fatalf("the model was asked %d times", len(asked))
	}
	for _, want := range []string{
		"月份：2026-11（還沒過完，數字算到 2026-11-14）",
		"- 這個月：收入 0.00，回饋 0.00，支出 135.00，存下來（收入加回饋減支出）-135.00\n",
		"- 飲食：這個月 135.00，上個月 0.00，去年同月 0.00\n  - 其中 午餐：135.00\n",
		"- 2026-11：135.00（只算到 2026-11-14，其他月份是整個月）\n",
		"- 2026-11-13 午餐 135.00：便當\n",
		"## 使用者另外想問\n便當算多嗎\n",
	} {
		if !strings.Contains(asked[0].Prompt, want) {
			t.Errorf("the model is not told %q:\n%s", want, asked[0].Prompt)
		}
	}
	// What the model is not to know: where the money is, and who asks.
	for _, not := range []string{"國泰", ownerLogin} {
		if strings.Contains(asked[0].Prompt, not) {
			t.Errorf("the model is told %q:\n%s", not, asked[0].Prompt)
		}
	}
	if n := b.count(`SELECT count(*) FROM fin_analysis WHERE status = 'done' AND actor = $1`, ownerLogin); n != 1 {
		t.Errorf("%d analyses are stored as done for the owner, want 1", n)
	}
	if listed := served(pages, servedRequest("GET", "/app/analyses")).Body.String(); !strings.Contains(listed, "有回答了") || !strings.Contains(listed, "今天還可以問 9 次") {
		t.Errorf("the list after the answer:\n%s", listed)
	}
}
