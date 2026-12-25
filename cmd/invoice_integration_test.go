package cmd_test

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/fx"

	financeinvoice "github.com/maxjkfc/maxos/app/finance/usecase/invoice"
	financeinvoices "github.com/maxjkfc/maxos/app/finance/usecase/port/out/invoices"
	financerate "github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/cmd"
)

// fakeInvoices is where the invoices are kept, answering with those a test put in it.
type fakeInvoices struct {
	mu    sync.Mutex
	terms map[string][]financeinvoices.Invoice
	asked []string
}

func (f *fakeInvoices) List(_ context.Context, term string, _ int) (financeinvoices.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, term)
	return financeinvoices.Page{Invoices: f.terms[term], Pages: 1}, nil
}

// The invoices that are fetched on the pages of `view tailnet --record` become drafts of
// the ledger that charge the account the app was told of, in the category the model chose,
// which the owner confirms where drafts are confirmed. Fetched again, nothing is noted
// twice. Without a source of invoices there is no such page.
func TestTheInvoicesFetchedOnThePagesBecomeDrafts(t *testing.T) {
	b := newBooks(t)
	// The invoices are told the earliest first.
	model := &fakeModel{chosen: `{"entries": [{"n": 2, "category": "飲食/午餐"}, {"n": 1, "category": "沒有的類別"}]}`}
	without, _ := pagesHandler(t, b.pool, fx.Options(
		cmd.TailnetRecordModule(tailnetOwner),
		fx.Provide(func() financerate.Source { return b.rates }),
		cmd.ModelModuleWith(model),
	))
	if rec := served(without, servedRequest("GET", "/app/invoices")); rec.Code != http.StatusNotFound {
		t.Fatalf("the page without a source of invoices: %d, want 404", rec.Code)
	}

	taipei := time.FixedZone("UTC+8", 8*60*60)
	source := &fakeInvoices{terms: map[string][]financeinvoices.Invoice{"11512": {
		{Number: "AB00000001", At: time.Date(2026, 11, 13, 12, 30, 0, 0, taipei), Amount: dec("135"), Currency: "TWD", Seller: "池上便當", Items: []string{"招牌便當"}},
		{Number: "AB00000002", At: time.Date(2026, 11, 12, 8, 0, 0, 0, taipei), Amount: dec("60"), Currency: "TWD", Seller: "不知道的店"},
		// Before the day the app was told to begin at.
		{Number: "AB00000003", At: time.Date(2026, 11, 1, 8, 0, 0, 0, taipei), Amount: dec("999"), Currency: "TWD", Seller: "太早的店"},
	}}}
	settings := financeinvoice.Settings{Account: "國泰Cube 信用卡", Since: time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)}
	pages, _ := pagesHandler(t, b.pool, fx.Options(
		cmd.TailnetRecordModule(tailnetOwner),
		fx.Provide(func() financerate.Source { return b.rates }),
		cmd.ModelModuleWith(model),
		cmd.InvoiceModuleWith(source, settings),
	))
	page := served(pages, servedRequest("GET", "/app/invoices"))
	token := formToken.FindStringSubmatch(page.Body.String())
	if page.Code != http.StatusOK || token == nil || !strings.Contains(page.Body.String(), "還沒有抓過。") || !strings.Contains(page.Body.String(), "記成「國泰Cube 信用卡」的支出草稿") {
		t.Fatalf("the page of the invoices: %d\n%s", page.Code, page.Body)
	}

	fetch := func(token string) *http.Request {
		return sentForm("/app/invoices/fetch", url.Values{"token": {token}})
	}
	// A form that does not come from the page fetches nothing.
	if rec := served(pages, fetch("not-the-token")); rec.Code != http.StatusForbidden {
		t.Errorf("a fetch without the token: %d, want 403", rec.Code)
	}
	fetched := func() string {
		t.Helper()
		rec := served(pages, fetch(token[1]))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/app/invoices" {
			t.Fatalf("the form: %d to %q", rec.Code, rec.Header().Get("Location"))
		}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if body := served(pages, servedRequest("GET", "/app/invoices")).Body.String(); !strings.Contains(body, `http-equiv="refresh"`) {
				return body
			}
		}
		t.Fatal("the invoices were never fetched")
		return ""
	}

	got := fetched()
	for _, want := range []string{"找到 2 張新發票", "<h2>記成草稿的（1 張）</h2>", "池上便當 招牌便當", "2026-11-13・飲食/午餐・發票 AB00000001", "<h2>沒有記的（1 張）</h2>", "判斷不出類別", "（claude-test）"} {
		if !strings.Contains(got, want) {
			t.Errorf("the page of the invoices lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "太早的店") {
		t.Errorf("an invoice of before the day to begin at is on the page:\n%s", got)
	}
	asked := model.questions()
	if len(asked) != 1 || asked[0].Picture != nil || len(asked[0].Schema) == 0 {
		t.Fatalf("the model was asked %d times", len(asked))
	}
	for _, want := range []string{"- 飲食/午餐\n", "1｜不知道的店｜｜60 TWD", "2｜池上便當｜招牌便當｜135 TWD"} {
		if !strings.Contains(asked[0].Prompt, want) {
			t.Errorf("the model is not told %q:\n%s", want, asked[0].Prompt)
		}
	}
	for _, not := range []string{ownerLogin, "AB0000", "國泰Cube", "太早的店", "2026-11"} {
		if strings.Contains(asked[0].Prompt, not) {
			t.Errorf("the model is told %q:\n%s", not, asked[0].Prompt)
		}
	}

	// It is a draft like any that was noted: of the account that was told, and nothing
	// counts until the owner confirms it.
	if n := b.count(`SELECT count(*) FROM fin_transaction WHERE status = 'draft'`); n != 1 {
		t.Fatalf("%d drafts, want the one", n)
	}
	if got := b.balances(); len(got) != 0 {
		t.Errorf("the accounts hold %v before anything is confirmed", got)
	}
	drafts := served(pages, servedRequest("GET", "/app/expenses/new")).Body.String()
	id := draftForm.FindStringSubmatch(drafts)
	if id == nil || !strings.Contains(drafts, "池上便當 招牌便當") || !strings.Contains(drafts, "replaces="+id[1]) {
		t.Fatalf("the draft is not where drafts are confirmed and changed:\n%s", drafts)
	}
	if n := b.count(`SELECT count(*) FROM inbox_item WHERE source = 'invoice' AND payload::text LIKE '%從發票抓下%AB00000001%135%'`); n != 1 {
		t.Errorf("%d inbox items keep the invoice, want 1", n)
	}
	if n := b.count(`SELECT count(*) FROM fin_invoice i JOIN fin_transaction t ON t.id = i.transaction_id WHERE i.number = 'AB00000001' AND i.term = '11512' AND i.category = '飲食/午餐'`); n != 1 {
		t.Errorf("%d invoices point at their draft, want 1", n)
	}

	// Fetched again: both are dealt with, and the model is not asked.
	again := fetched()
	if !strings.Contains(again, "找到 0 張新發票") || len(model.questions()) != 1 {
		t.Errorf("fetched again, the model was asked %d times:\n%s", len(model.questions()), again)
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != 1 {
		t.Errorf("%d transactions after the second fetch, want 1", n)
	}

	// Confirmed where drafts are confirmed, it charges the card.
	if rec := served(pages, sentForm("/app/expenses/"+id[1]+"/confirm", url.Values{"token": {token[1]}})); rec.Code != http.StatusSeeOther {
		t.Fatalf("confirm the draft: %d\n%s", rec.Code, rec.Body)
	}
	if got := b.balances(); !slices.Equal(got, []string{"國泰Cube 信用卡 -135 TWD"}) {
		t.Errorf("the accounts hold %v, want what was confirmed", got)
	}
}
