package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/internal/webtest"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// bills are the use cases of the invoices, answering from what a test puts in them.
type bills struct {
	got     usecase.Invoices
	refuses error
	// lastFails makes reading the last fetch fail.
	lastFails error
	// asked is who asked for a fetch.
	asked []string
}

func (b *bills) FetchInvoices(_ context.Context, in usecase.FetchInvoicesInput) (usecase.FetchInvoicesOutput, error) {
	b.asked = append(b.asked, in.Actor)
	return usecase.FetchInvoicesOutput{ID: seqID(7)}, b.refuses
}

func (b *bills) GetInvoices(context.Context) (usecase.Invoices, error) { return b.got, nil }

func (b *bills) GetInvoiceFetch(context.Context) (*usecase.InvoiceFetch, error) {
	return b.got.Last, b.lastFails
}

// fetchingSite is the site of a fake that takes forms and has the use cases of the invoices.
func (f *fake) fetchingSite(t *testing.T, b *bills) *site {
	t.Helper()
	ports := f.ports()
	ports.FetchInvoices, ports.GetInvoices, ports.GetInvoiceFetch = b, b, b
	access := webtest.NewAccess(t)
	pages, err := webserver.NewRegistry(slog.New(slog.DiscardHandler), []webserver.Registrar{NewRegistrar(ports)}).
		PagesThatWrite(userFromAccess, access.Verifier().Middleware, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatalf("build the pages: %v", err)
	}
	return &site{t: t, pages: pages, access: access}
}

// fetch sends the form of the page of the invoices, with the token of that page.
func (s *site) fetch() response {
	s.t.Helper()
	token := tokenOfForm.FindStringSubmatch(s.get(invoicesHref).Body)
	if token == nil {
		s.t.Fatal("the page has no token")
	}
	req, err := http.NewRequestWithContext(s.t.Context(), http.MethodPost, invoicesHref+"/fetch", strings.NewReader(webserver.TokenField+"="+token[1]))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set(webtest.Header, s.access.Token(s.t, "max@example.com"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	return s.do(req)
}

func asked(status, failure string) *usecase.InvoiceFetch {
	return &usecase.InvoiceFetch{
		ID: seqID(1), Status: status, Failure: failure, Found: 3, Unread: 2, Model: "claude-test", InputTokens: 1234, OutputTokens: 56,
		RequestedAt: time.Date(2026, 11, 21, 1, 59, 0, 0, time.UTC),
	}
}

func TestThePageOfTheInvoicesIsOnlyWhereTheyCanBeFetched(t *testing.T) {
	f := newFake()
	for name, s := range map[string]*site{"a site that only reads": f.site(t), "a site that writes, without the invoices": f.writingSite(t, &notes{})} {
		if res := s.get(invoicesHref); res.Code != http.StatusNotFound {
			t.Errorf("%s: GET %s = %d, want 404", name, invoicesHref, res.Code)
		}
		if strings.Contains(s.page("/app/budgets"), invoicesHref) {
			t.Errorf("%s: the navigation leads to the invoices", name)
		}
	}
	if page := f.fetchingSite(t, &bills{}).page("/app/budgets"); !strings.Contains(page, `<a href="/app/invoices"><svg class="nav-icon" aria-hidden="true" focusable="false"><use href="#i-receipt"/></svg>發票</a>`) {
		t.Error("the navigation of a site with the invoices does not lead to them")
	}
}

func TestThePageOfTheInvoicesSaysWhatIsSentAndWhatCameOfEach(t *testing.T) {
	f := newFake()
	draft := seqID(4)
	b := &bills{got: usecase.Invoices{
		Account: "聯邦 <卡>", Since: date(2026, 11, 1), Last: asked("done", ""),
		Entries: []usecase.InvoiceEntry{
			{Number: "BB00000002", TransactionID: &draft, Day: date(2026, 11, 20), Amount: dec("99"), Currency: "TWD", Category: "個人/服務訂閱", Description: "Google <b>YouTube</b>"},
			{Number: "BB00000001", Skipped: "twice", Day: date(2026, 11, 3), Amount: dec("135"), Currency: "TWD", Description: "池上便當 便當"},
			{Number: "BB00000003", Skipped: "somehow", Day: date(2026, 11, 2), Amount: dec("14"), Currency: "USD"},
			// It was noted, and the draft was discarded or changed since.
			{Number: "BB00000004", Day: date(2026, 11, 1), Amount: dec("60"), Currency: "TWD", Category: "飲食", Description: "咖啡店"},
			// The same, with an expense of its day and amount in the ledger.
			{Number: "BB00000006", Day: date(2026, 11, 1), Amount: dec("75"), Currency: "TWD", Category: "飲食", Description: "早餐店", Booked: true},
			{Number: "BB00000005", Skipped: "waiting", Day: date(2026, 11, 1), Amount: dec("15"), Currency: "USD", Category: "個人/服務訂閱", Description: "Amazon Prime"},
		},
	}}
	s := f.fetchingSite(t, b)
	page := s.page(invoicesHref)
	wantIn(t, page,
		`<a href="/app/invoices" aria-current="page"><svg class="nav-icon" aria-hidden="true" focusable="false"><use href="#i-receipt"/></svg>發票</a>`,
		`<form class="entry" method="post" action="/app/invoices/fetch" aria-labelledby="fetch-title">`,
		"上一次是 2026-11-21 09:59 抓的，找到 3 張新發票。另有 2 張發票存摺給的資料讀不出來，沒有處理", "只抓 2026-11-01 以後的發票", "認不出付過哪一家的，填「聯邦 &lt;卡&gt;」", "發票上看不出是用哪個帳戶付的",
		// What is sent is said.
		"它的店家、買的東西、金額與幣別，連同支出類別的名稱，會送到 Anthropic 的 Claude API", "已經有同日同額的支出而不記的不會送", "發票號碼、開立時間、帳戶與其他交易不會送",
		"用了 1,234 個輸入 token、56 個輸出 token（claude-test）",
		"<h2>記成草稿的（1 張）</h2>", `<a href="/app/transactions/`+draft.String()+`">看這一筆</a>`, "Google &lt;b&gt;YouTube&lt;/b&gt;", "2026-11-20・個人/服務訂閱・發票 BB00000002",
		"<h2>沒有記的（5 張）</h2>", "同一天、同金額的支出已經有一筆了", invoiceSkippedOther, "14 USD", "（沒有店家與品項）",
		// Only the one that nothing in the ledger is like is for the owner to look at.
		`<div class="small neg">`+invoiceGone+`</div>`, `<div class="small muted">`+invoiceBooked+`</div>`,
		"下次抓的時候再試",
	)
	wantNotIn(t, page, "<b>YouTube</b>", `http-equiv="refresh"`, "notice-refused")
	wantNoAvoidedWords(t, invoicesHref, page)

	// While a fetch is at it the page waits, and has no form to begin another with.
	b.got.Last = asked("pending", "")
	page = s.page(invoicesHref)
	wantIn(t, page, `<meta http-equiv="refresh" content="5; url=/app/invoices">`, "正在抓發票")
	wantNotIn(t, page, "<form")

	// Why one failed is said, in the words of the invoices where they have some.
	for failure, want := range map[string]string{
		"invoice-key": "發票存摺不收這把金鑰", "invoices": "發票存摺那邊讀不到發票", "account": "設定要記的帳戶（MAXOS_INVOS_ACCOUNT）",
		"unread": "問了模型，但它對每一張的回答都讀不出來", "refused": "問了模型，但它每一張都拒絕判斷", "interrupted": "抓到一半程式停了", "credit": "API 的額度用完了", "what": "這次沒有抓成",
	} {
		b.got.Last = asked("failed", failure)
		page = s.page(invoicesHref)
		wantIn(t, page, `<p class="notice notice-refused" role="alert">`+want, "<form")
		wantNoAvoidedWords(t, invoicesHref+" failed as "+failure, page)
	}

	b.got = usecase.Invoices{Account: "聯邦卡", Since: date(2026, 11, 1)}
	wantIn(t, s.page(invoicesHref), "還沒有抓過。", `<p class="empty">沒有。</p>`)
}

func TestTheFormFetchesTheInvoicesAndGoesBackToThePage(t *testing.T) {
	f := newFake()
	b := &bills{got: usecase.Invoices{Since: date(2026, 11, 1)}}
	s := f.fetchingSite(t, b)
	if res := s.fetch(); res.Code != http.StatusSeeOther || res.Header.Get("Location") != invoicesHref || len(b.asked) != 1 || b.asked[0] != "max@example.com" {
		t.Errorf("the form: %d to %q, asked by %v", res.Code, res.Header.Get("Location"), b.asked)
	}
	b.refuses = model.ErrInvoiceFetchLimit
	res := s.fetch()
	if res.Code != http.StatusSeeOther || res.Header.Get("Location") != invoicesHref+"?refused=limit" {
		t.Fatalf("one more than a day may have: %d to %q", res.Code, res.Header.Get("Location"))
	}
	wantIn(t, s.page(res.Header.Get("Location")), "今天抓的次數已經到上限了")
}

// The overview says that the invoices are no longer fetched when only the owner can do
// something about it, and nothing when a fetch failed for what passes by itself.
func TestTheOverviewSaysWhenTheInvoicesNeedTheOwner(t *testing.T) {
	f := populated()
	b := &bills{got: usecase.Invoices{Last: asked("failed", "invoice-key")}}
	s := f.fetchingSite(t, b)
	page := s.page("/app/")
	wantIn(t, page, `<h2 class="card-title">發票</h2><a class="card-link" href="/app/invoices">看發票</a>`, "發票抓不下來了：發票存摺不收這把金鑰")
	wantNoAvoidedWords(t, "/app/", page)
	for _, last := range []*usecase.InvoiceFetch{asked("failed", "busy"), asked("failed", "invoices"), asked("done", ""), asked("pending", ""), nil} {
		b.got.Last = last
		wantNotIn(t, s.page("/app/"), "發票抓不下來了")
	}
	// What cannot be read is a failure of the page, as of any other of its figures.
	b.lastFails = errors.New("connection refused")
	if res := s.get("/app/"); res.Code != http.StatusInternalServerError {
		t.Errorf("the overview when the last fetch cannot be read: %d, want 500", res.Code)
	}
}
