package web

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/internal/webtest"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// asks are the use cases of the analyses, answering from what a test puts in them.
type asks struct {
	listed  usecase.ListAnalysesOutput
	byID    map[uuid.UUID]usecase.Analysis
	refuses error
	// already makes RequestAnalysis answer that one was pending before.
	already bool
	// asked is what RequestAnalysis was asked, and next the id it answers with.
	asked []usecase.RequestAnalysisInput
	next  uuid.UUID
}

func (a *asks) RequestAnalysis(_ context.Context, in usecase.RequestAnalysisInput) (usecase.RequestAnalysisOutput, error) {
	a.asked = append(a.asked, in)
	return usecase.RequestAnalysisOutput{ID: a.next, Already: a.already}, a.refuses
}

func (a *asks) GetAnalysis(_ context.Context, id uuid.UUID) (usecase.Analysis, error) {
	if got, ok := a.byID[id]; ok {
		return got, nil
	}
	return usecase.Analysis{}, model.ErrNotFound
}

func (a *asks) ListAnalyses(context.Context) (usecase.ListAnalysesOutput, error) {
	return a.listed, nil
}

// askingSite is the site of a fake that takes forms and has the use cases of the analyses.
func (f *fake) askingSite(t *testing.T, a *asks) *site {
	t.Helper()
	p := f.ports()
	p.RequestAnalysis, p.GetAnalysis, p.ListAnalyses = a, a, a
	access := webtest.NewAccess(t)
	pages, err := webserver.NewRegistry(slog.New(slog.DiscardHandler), []webserver.Registrar{NewRegistrar(p)}).
		PagesThatWrite(userFromAccess, access.Verifier().Middleware, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatalf("build the pages: %v", err)
	}
	return &site{t: t, pages: pages, access: access}
}

// ask sends the form of the page of the analyses, with the token of that page.
func (s *site) ask(form url.Values) response {
	s.t.Helper()
	token := tokenOfForm.FindStringSubmatch(s.get(analysesHref).Body)
	if token == nil {
		s.t.Fatal("the page has no token")
	}
	form.Set(webserver.TokenField, token[1])
	req, err := http.NewRequestWithContext(s.t.Context(), http.MethodPost, analysesHref, strings.NewReader(form.Encode()))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set(webtest.Header, s.access.Token(s.t, "max@example.com"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	return s.do(req)
}

// The pages are there only where forms are taken and the use cases are given.
func TestThePagesOfTheAnalysesAreOnlyWhereAModelCanBeAsked(t *testing.T) {
	f := newFake()
	for name, s := range map[string]*site{"a site that only reads": f.site(t), "a site that writes, without a model": f.writingSite(t, &notes{})} {
		if res := s.get(analysesHref); res.Code != http.StatusNotFound {
			t.Errorf("%s: GET %s = %d, want 404", name, analysesHref, res.Code)
		}
		if strings.Contains(s.get("/app/budgets").Body, analysesHref) {
			t.Errorf("%s: the navigation leads to the analyses", name)
		}
	}
	if page := f.askingSite(t, &asks{}).page("/app/budgets"); !strings.Contains(page, `<a href="/app/analyses"><svg class="nav-icon" aria-hidden="true" focusable="false"><use href="#i-spark"/></svg>分析</a>`) {
		t.Error("the navigation of a site with a model does not lead to the analyses")
	}
}

func TestThePageThatAsksSaysWhatIsSentAndListsWhatWasAsked(t *testing.T) {
	f := newFake()
	done, failed, pending := seqID(1), seqID(2), seqID(3)
	a := &asks{listed: usecase.ListAnalysesOutput{Left: 7, Analyses: []usecase.Analysis{
		{ID: pending, Month: date(2026, 11, 1), Status: "pending", RequestedAt: time.Date(2026, 11, 21, 1, 59, 0, 0, time.UTC)},
		{ID: failed, Month: date(2026, 10, 1), Status: "failed", Failure: "busy", RequestedAt: time.Date(2026, 11, 20, 3, 0, 0, 0, time.UTC)},
		{ID: done, Month: date(2026, 10, 1), Question: "為什麼 <b>購物</b> 多", Status: "done", RequestedAt: time.Date(2026, 11, 19, 16, 30, 0, 0, time.UTC)},
	}}}
	page := f.askingSite(t, a).page(analysesHref)
	wantIn(t, page,
		`<form class="entry" method="post" action="/app/analyses" aria-labelledby="ask-title">`,
		// The last twelve months, this one first and chosen.
		`<option value="2026-11" selected>2026-11</option>`, `<option value="2026-10">2026-10</option>`, `<option value="2025-12">2025-12</option>`,
		`<textarea name="question" rows="3" maxlength="500" autocomplete="off"></textarea>`,
		// What is sent is said before it is sent, all of it.
		"送到 Anthropic 的 Claude API", "拿來比的那段期間的收入、回饋與支出合計", "這個月每天的支出", "金額最大的 40 筆支出的日期、類別、金額、商家與說明", "你另外問的", "今天還可以問 7 次",
	)
	wantNotIn(t, page, `value="2025-11"`, "<b>購物</b>")
	if got, want := strings.Count(page, "<option "), 12; got != want {
		t.Errorf("%d months to choose, want %d", got, want)
	}
	rows := strings.Split(page, `<li class="card">`)[1:]
	if len(rows) != 3 {
		t.Fatalf("%d analyses listed, want 3", len(rows))
	}
	for i, want := range []string{
		"2026-11 的支出 2026-11-21 09:59 還在等回答",
		"2026-10 的支出 2026-11-20 11:00 沒有問成",
		"2026-10 的支出 2026-11-20 00:30 另外問：為什麼 <b>購物</b> 多 有回答了",
	} {
		row, _, _ := strings.Cut(rows[i], "</li>")
		if got := textOf(row); got != want {
			t.Errorf("row %d reads %q, want %q", i, got, want)
		}
	}
	wantIn(t, rows[2], `<a href="/app/analyses/`+done.String()+`">`)
	wantIn(t, rows[1], `class="small neg"`)

	if page := f.askingSite(t, &asks{}).page(analysesHref); !strings.Contains(page, "還沒有問過。") {
		t.Error("a page with nothing asked does not say so")
	}
}

func TestTheFormAsksForAnAnalysisAndGoesOnToIt(t *testing.T) {
	f := newFake()
	a := &asks{next: seqID(9)}
	s := f.askingSite(t, a)
	res := s.ask(url.Values{fieldMonth: {"2026-10"}, fieldQuestion: {"為什麼購物多"}})
	if res.Code != http.StatusSeeOther || res.Header.Get("Location") != "/app/analyses/"+seqID(9).String() {
		t.Fatalf("the form: %d to %q", res.Code, res.Header.Get("Location"))
	}
	want := usecase.RequestAnalysisInput{Month: date(2026, 10, 1), Question: "為什麼購物多", Actor: "max@example.com"}
	if len(a.asked) != 1 || !reflect.DeepEqual(a.asked[0], want) {
		t.Errorf("asked for %+v, want %+v", a.asked, want)
	}

	// What is refused comes back to the form, which says why and keeps what was filled.
	for name, tt := range map[string]struct {
		month   string
		refuses error
		why     string
		says    string
		reaches bool
	}{
		"no month":                         {"", nil, "month", "月份要是這裡列出的其中一個。", false},
		"a month that is not listed":       {"2025-11", nil, "month", "月份要是這裡列出的其中一個。", false},
		"a month to come":                  {"2026-11", model.ErrAnalysisMonthToCome, "month", "月份要是這裡列出的其中一個。", true},
		"a long question":                  {"2026-10", model.ErrAnalysisQuestionTooLong, "long", "最多 500 字", true},
		"a question that cannot be stored": {"2026-10", model.ErrTextHasNUL, "text", "不能存的字元", true},
		"too many today":                   {"2026-10", model.ErrAnalysisLimit, "limit", "明天再問", true},
	} {
		a := &asks{next: seqID(9), refuses: tt.refuses}
		s := f.askingSite(t, a)
		res := s.ask(url.Values{fieldMonth: {tt.month}, fieldQuestion: {"問 <i>這個</i>"}})
		next, err := url.Parse(res.Header.Get("Location"))
		if res.Code != http.StatusSeeOther || err != nil || next.Path != analysesHref || next.Query().Get("refused") != tt.why {
			t.Errorf("%s: %d to %q, want the form again, refused for %s", name, res.Code, res.Header.Get("Location"), tt.why)
			continue
		}
		if (len(a.asked) == 1) != tt.reaches {
			t.Errorf("%s: the use case was asked %d times", name, len(a.asked))
		}
		page := s.page(next.String())
		wantIn(t, page, `role="alert"`, tt.says, `autocomplete="off">問 &lt;i&gt;這個&lt;/i&gt;</textarea>`)
		if tt.month == "2026-10" && !strings.Contains(page, `<option value="2026-10" selected>`) {
			t.Errorf("%s: the form lost the month", name)
		}
	}

	// While one is waited for, the form asks nothing new, and the page it leads to says so.
	waited := seqID(9)
	a = &asks{next: waited, already: true, byID: map[uuid.UUID]usecase.Analysis{waited: {ID: waited, Month: date(2026, 9, 1), Status: "pending", RequestedAt: f.now}}}
	s = f.askingSite(t, a)
	res = s.ask(url.Values{fieldMonth: {"2026-10"}})
	if res.Code != http.StatusSeeOther || res.Header.Get("Location") != "/app/analyses/"+waited.String()+"?waiting=1" {
		t.Fatalf("a form while one is waited for: %d to %q", res.Code, res.Header.Get("Location"))
	}
	// It says so once: the page then loads itself again without it.
	wantIn(t, s.page(res.Header.Get("Location")), `role="alert"`, "剛才那張表單沒有再問一次", "2026-09 的支出分析", `content="5; url=/app/analyses/`+waited.String()+`">`)
	wantNotIn(t, s.page("/app/analyses/"+waited.String()), "剛才那張表單沒有再問一次")
}

func TestThePageOfAnAnalysisWaitsShowsTheAnswerOrSaysWhyThereIsNone(t *testing.T) {
	f := newFake()
	pending, done, failed, odd := seqID(1), seqID(2), seqID(3), seqID(4)
	asked := time.Date(2026, 11, 21, 1, 59, 0, 0, time.UTC)
	a := &asks{byID: map[uuid.UUID]usecase.Analysis{
		pending: {ID: pending, Month: date(2026, 10, 1), Question: "為什麼購物多", Status: "pending", RequestedAt: asked},
		done: {
			ID: done, Month: date(2026, 10, 1), Status: "done", RequestedAt: asked, Model: "claude-sonnet-5-6", InputTokens: 2100, OutputTokens: 180,
			Answer: "這個月花得比上個月少。\n原因有兩個。\n\n## 主要 **原因**\n- 購物少了 <script>alert(1)</script>\n* 飲食多了\n\n### 建議\n最後一段。",
		},
		failed: {ID: failed, Month: date(2026, 10, 1), Status: "failed", Failure: "credit", RequestedAt: asked},
		odd:    {ID: odd, Month: date(2026, 10, 1), Status: "failed", Failure: "something new", RequestedAt: asked},
	}}
	s := f.askingSite(t, a)

	// While it waits the page loads itself again, and says so.
	page := s.page(analysesHref + "/" + pending.String())
	wantIn(t, page, "<title>2026-10 的支出分析・maxos</title>", `<meta http-equiv="refresh" content="5; url=/app/analyses/`+pending.String()+`">`, `role="status"`, "每 5 秒會自己再載入一次",
		`<a href="/app/analyses/`+pending.String()+`">現在就再載入</a>`, "2026-11-21 09:59 問的。", "另外問：為什麼購物多")
	wantNotIn(t, page, `class="card answer"`)

	// The answer is text: its headings, lists and paragraphs are shown, and nothing of it is HTML.
	page = s.page(analysesHref + "/" + done.String())
	wantNotIn(t, page, `http-equiv="refresh"`, "<script>", "**", "另外問", "被截斷")
	_, answer, _ := strings.Cut(page, `<article class="card answer">`)
	answer, _, _ = strings.Cut(answer, "</article>")
	if got, want := strings.Join(strings.Fields(answer), " "), "<p>這個月花得比上個月少。 原因有兩個。</p> <h2>主要 原因</h2> <ul> <li>購物少了 &lt;script&gt;alert(1)&lt;/script&gt;</li> <li>飲食多了</li> </ul> <h2>建議</h2> <p>最後一段。</p>"; got != want {
		t.Errorf("the answer is shown as\n%s\nwant\n%s", got, want)
	}
	wantIn(t, page, "這是 AI（claude-sonnet-5-6）寫的，數字可能有錯", `<a href="/app/dashboard?month=2026-10">儀表板</a>`, `<a href="/app/spending?month=2026-10">支出</a>`,
		"2,100 個輸入 token、180 個輸出 token", `<a href="/app/analyses">回到分析</a>`)

	// An answer that was cut short says so under it.
	cut := a.byID[done]
	cut.Truncated = true
	a.byID[done] = cut
	wantIn(t, s.page(analysesHref+"/"+done.String()), "回答到這裡被截斷了", `<p>最後一段。</p>`)

	page = s.page(analysesHref + "/" + failed.String())
	wantIn(t, page, `role="alert"`, "API 的額度用完了")
	wantNotIn(t, page, `http-equiv="refresh"`, `class="card answer"`)
	if page := s.page(analysesHref + "/" + odd.String()); !strings.Contains(page, "這次沒有問成，原因在伺服器的 log 裡。") {
		t.Error("a failure without a sentence of its own is not said")
	}

	for _, missing := range []string{seqID(99).String(), "not-an-id"} {
		if res := s.get(analysesHref + "/" + missing); res.Code != http.StatusNotFound || !strings.Contains(res.Body, "找不到這次分析。") {
			t.Errorf("GET of %s = %d", missing, res.Code)
		}
	}
}
