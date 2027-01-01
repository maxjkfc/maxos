package cmd_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.uber.org/fx"

	financeinvoice "github.com/maxjkfc/maxos/app/finance/usecase/invoice"
	financeinvoices "github.com/maxjkfc/maxos/app/finance/usecase/port/out/invoices"
	financerate "github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/cmd"
)

// The draft of an invoice says that it may be there already when an expense is like it
// that the fetch did not take for the same: of some days before or after it, or paid in
// another currency, and also one that is recorded after the draft was. It stays a draft.
func TestADraftOfAnInvoiceSaysWhenItMayBeThereAlready(t *testing.T) {
	b := newBooks(t)
	at := func(d int) time.Time { return time.Date(2026, 11, d, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*60*60)) }
	sold := []struct {
		day            int
		amount, seller string
		// like is the expense that the draft says it may be; empty for none.
		like string
	}{
		{14, "690", "ChatGPT", "21.15 USD，國泰Cube 信用卡"},
		{13, "3960", "三天之後", "2026-11-10 三天之前</a>，3960 TWD"},
		{13, "135", "五天之後", ""},
		{12, "500", "外幣差太多", ""},
		// The first is the expense of its day; the second, of the day after, is another.
		{11, "75", "昨天的早餐", ""},
		{12, "75", "今天的早餐", ""},
		// Two in different currencies are like it: the one of its currency is said.
		{14, "331", "兩筆都像", "2026-11-12 同幣別</a>，331 TWD"},
		{13, "222", "後來才記", ""},
		// Of two alike, neither is the other.
		{12, "88", "連兩天的第一天", ""},
		{13, "88", "連兩天的第二天", ""},
		// Two are like one expense, which is one of them at the most.
		{13, "66", "像同一筆的甲", "另有 1 筆草稿也像這一筆支出"},
		{14, "66", "像同一筆的乙", "另有 1 筆草稿也像這一筆支出"},
		// Two that are the two expenses of the day before: both are said, and neither that
		// it is the only one.
		{13, "47", "隔天的甲", "它只會是其中一筆；其他的先看帳本裡有沒有另一筆"},
		{13, "47", "隔天的乙", "它只會是其中一筆；其他的先看帳本裡有沒有另一筆"},
		// Two expenses of a day, of which an invoice stands for one.
		{11, "55", "當天的便當", ""},
		{12, "55", "記錯一天的便當", "55 TWD"},
		{14, "444", "和手續費同額", ""},
	}
	// asExpense are those that are the expense of their day, which are not noted.
	asExpense := map[string]bool{"昨天的早餐": true, "當天的便當": true}
	source := &fakeInvoices{terms: map[string][]financeinvoices.Invoice{}}
	var entries []string
	for i, s := range sold {
		source.terms["11512"] = append(source.terms["11512"], financeinvoices.Invoice{
			Number: fmt.Sprintf("AB%08d", i+1), At: at(s.day), Amount: dec(s.amount), Currency: "TWD", Seller: s.seller,
		})
		entries = append(entries, fmt.Sprintf(`{"n": %d, "category": "飲食/午餐"}`, i+1))
	}
	for _, e := range []struct{ date, amount, currency, what string }{
		{"2026-11-14", "21.15", "USD", "ChatGPT月訂閱"},
		{"2026-11-10", "3960", "TWD", "三天之前"},
		{"2026-11-08", "135", "TWD", "五天之前"},
		{"2026-11-12", "16", "USD", "外幣"},
		{"2026-11-11", "75", "TWD", "早餐"},
		{"2026-11-14", "10", "USD", "另一種幣別"},
		{"2026-11-12", "331", "TWD", "同幣別"},
		{"2026-11-12", "66", "TWD", "只有一筆"},
		{"2026-11-11", "55", "TWD", "便當"},
		{"2026-11-11", "55", "TWD", "便當"},
		{"2026-11-12", "47", "TWD", "一樣的兩筆"},
		{"2026-11-12", "47", "TWD", "一樣的兩筆"},
		{"2026-11-13", "444", "TWD", "手續費"},
	} {
		b.spend(e.amount, map[string]any{"date": e.date, "currency": e.currency, "description": e.what})
	}
	// What a rule noted with another expense is not what an invoice is of.
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO fin_follow_on (transaction_id, origin_id, what)
		SELECT f.id, o.id, 'fee' FROM fin_transaction f, fin_transaction o WHERE f.description = '手續費' AND o.description = '外幣'`); err != nil {
		t.Fatalf("make the fee one: %v", err)
	}
	pages, _ := pagesHandler(t, b.pool, fx.Options(
		cmd.TailnetRecordModule(tailnetOwner),
		fx.Provide(func() financerate.Source { return b.rates }),
		cmd.ModelModuleWith(&fakeModel{chosen: `{"entries": [` + strings.Join(entries, ",") + `]}`}),
		cmd.InvoiceModuleWith(source, financeinvoice.Settings{Account: "國泰Cube 信用卡", Since: time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)}),
	))
	read := func(path string) string {
		t.Helper()
		rec := served(pages, servedRequest("GET", path))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d\n%s", path, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	token := formToken.FindStringSubmatch(read("/app/invoices"))[1]
	served(pages, sentForm("/app/invoices/fetch", url.Values{"token": {token}}))
	for deadline := time.Now().Add(10 * time.Second); strings.Contains(read("/app/invoices"), `http-equiv="refresh"`); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the invoices were never fetched")
		}
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction WHERE status = 'draft'`); n != len(sold)-len(asExpense) {
		t.Fatalf("%d drafts, want %d", n, len(sold)-len(asExpense))
	}

	// card is what the page says of the invoice of the seller.
	const says = "可能已經記過："
	card := func(page, seller string) string {
		t.Helper()
		for _, c := range strings.Split(page, `<li class="card"`)[1:] {
			if c, _, _ = strings.Cut(c, "</li>"); strings.Contains(c, seller) {
				return c
			}
		}
		t.Fatalf("%s is not on the page:\n%s", seller, page)
		return ""
	}
	for _, path := range []string{"/app/expenses/drafts", "/app/invoices"} {
		page := read(path)
		for _, s := range sold {
			if asExpense[s.seller] {
				continue
			}
			got := card(page, s.seller)
			if strings.Contains(got, says) != (s.like != "") || !strings.Contains(got, s.like) {
				t.Errorf("%s: %s should say it may be %q:\n%s", path, s.seller, s.like, got)
			}
		}
	}
	marked := 0
	for _, s := range sold {
		if s.like != "" {
			marked++
		}
	}
	if page := read("/app/expenses/drafts"); !strings.Contains(page, fmt.Sprintf("其中 %d 筆標了可能已經記過", marked)) {
		t.Errorf("confirming all does not say that %d may be there already:\n%s", marked, page)
	}

	// Recorded after the draft was, and a draft itself, an expense is said as well; once it
	// is discarded it is not.
	var later recorded
	b.ok("record_expense", expense(map[string]any{"date": "2026-11-14", "lines": []map[string]any{{"category": "午餐", "amount": "222"}}}), &later)
	if got := card(read("/app/expenses/drafts"), "後來才記"); !strings.Contains(got, says) || !strings.Contains(got, later.Draft.ID) || !strings.Contains(got, "（沒有說明）") {
		t.Errorf("an expense recorded later is not said:\n%s", got)
	}
	b.ok("discard_draft", map[string]any{"id": later.Draft.ID}, &struct{}{})
	if got := card(read("/app/expenses/drafts"), "後來才記"); strings.Contains(got, says) {
		t.Errorf("an expense that was discarded is said:\n%s", got)
	}

	// Once the draft of its own day is discarded for it, an expense is that invoice's, and
	// the draft of the day after is no more said to be it.
	b.spend("88", map[string]any{"date": "2026-11-12"})
	if got := card(read("/app/expenses/drafts"), "連兩天的第二天"); !strings.Contains(got, says) {
		t.Errorf("an expense of the day before is not said:\n%s", got)
	}
	var first string
	if err := b.pool.QueryRow(t.Context(), `SELECT id::text FROM fin_transaction WHERE description = '連兩天的第一天'`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	b.ok("discard_draft", map[string]any{"id": first}, &struct{}{})
	if got := card(read("/app/expenses/drafts"), "連兩天的第二天"); strings.Contains(got, says) {
		t.Errorf("an expense that the invoice of its day stands for is said:\n%s", got)
	}
}
