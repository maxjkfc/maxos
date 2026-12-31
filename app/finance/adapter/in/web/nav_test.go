package web

import (
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/maxjkfc/maxos/internal/webtest"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

var (
	navEntry = regexp.MustCompile(`<li title="[^"]*"><a href="[^"]*"(?: aria-current="page")?>(?:<svg[^>]*><use href="#i-[a-z]+"/></svg>)?([^<]+)</a></li>`)
	iconUsed = regexp.MustCompile(`<use href="#i-([a-z]+)"/>`)
)

// tabsOf are the names of the entries of the menu that a phone shows as tabs: those before
// the button that opens the rest.
func tabsOf(page string) []string {
	menu := between(page, `<nav class="site-nav"`, `</nav>`)
	menu, _, _ = strings.Cut(menu, `<li class="nav-more">`)
	var names []string
	for _, m := range navEntry.FindAllStringSubmatch(menu, -1) {
		names = append(names, m[1])
	}
	return names
}

// The tabs of a phone are the first five entries of the menu. With the pages that write
// they are the five that the user asked for, in that order, and the page of the drafts is
// a tab of its own; pages that only read have the first five of what they have.
func TestTheTabsOfAPhoneAreTheFiveThatWereAskedFor(t *testing.T) {
	f := newFake()
	ports := f.ports()
	n, p, b, a := &notes{}, &pics{}, &bills{}, &asks{}
	ports.NoteExpense, ports.NoteIncome, ports.NoteTransfer, ports.ListNotedDrafts, ports.ConfirmNotedDrafts, ports.DiscardNotedDraft = n, n, n, n, n, n
	ports.RequestScan, ports.GetScan = p, p
	ports.FetchInvoices, ports.GetInvoices, ports.GetInvoiceFetch = b, b, b
	ports.RequestAnalysis, ports.GetAnalysis, ports.ListAnalyses = a, a, a
	access := webtest.NewAccess(t)
	pages, err := webserver.NewRegistry(slog.New(slog.DiscardHandler), []webserver.Registrar{NewRegistrar(ports)}).
		PagesThatWrite(userFromAccess, access.Verifier().Middleware, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatalf("build the pages: %v", err)
	}
	writing := &site{t: t, pages: pages, access: access}

	page := writing.page(notedHref)
	if got, want := tabsOf(page), []string{"記帳", "圖片記帳", "確認草稿", "總覽", "交易"}; !slices.Equal(got, want) {
		t.Errorf("the tabs of the pages that write are %q, want %q", got, want)
	}
	wantIn(t, page, `<a href="/app/expenses/drafts" aria-current="page"><svg class="nav-icon" aria-hidden="true" focusable="false"><use href="#i-check"/></svg>確認草稿</a>`)
	wantNotIn(t, page, `<a href="/app/expenses/new" aria-current="page">`)
	if got, want := tabsOf(f.site(t).page("/app/budgets")), []string{"總覽", "交易", "儀表板", "月回顧", "支出"}; !slices.Equal(got, want) {
		t.Errorf("the tabs of the pages that only read are %q, want %q", got, want)
	}

	// The rest is under four headings, each page under the one it is looked at for.
	var got []string
	for _, group := range strings.Split(between(page, `<div class="nav-more-list"`, `</nav>`), `<div class="nav-group"`)[1:] {
		names := []string{between(group, `<p class="nav-group-name" id="`, `</p>`)}
		for _, m := range navEntry.FindAllStringSubmatch(group, -1) {
			names = append(names, m[1])
		}
		got = append(got, strings.Join(names, " "))
	}
	if want := []string{
		`nav-group-0">報表 儀表板 月回顧 支出 分析`,
		`nav-group-1">帳戶與投資 帳戶 淨資產 現金流 投資`,
		`nav-group-2">帳單與預算 信用卡帳單 預算 固定扣款 回饋`,
		`nav-group-3">資料與規則 發票`,
	}; !slices.Equal(got, want) {
		t.Errorf("the rest of the menu is\n%q, want\n%q", got, want)
	}

	// Every entry has a drawing, and every drawing that is used is one the page carries: a
	// name that is none would be a tab with nothing over its name.
	menu := between(page, `<nav class="site-nav"`, `</nav>`)
	used := iconUsed.FindAllStringSubmatch(menu, -1)
	if entries := strings.Count(menu, "<a href="); len(used) != entries+1 {
		t.Errorf("%d drawings in a menu of %d entries and a button", len(used), entries)
	}
	for _, m := range used {
		if !strings.Contains(page, `<symbol id="i-`+m[1]+`" `) {
			t.Errorf("the menu uses the drawing %q, which the page does not carry", m[1])
		}
	}
}
