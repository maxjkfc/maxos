package cmd_test

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/fx"

	financeinvoice "github.com/maxjkfc/maxos/app/finance/usecase/invoice"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	financeinvoices "github.com/maxjkfc/maxos/app/finance/usecase/port/out/invoices"
	financerate "github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/cmd"
)

// The draft of an invoice charges the account that paid most of the last confirmed
// expenses at its seller, and the one that was told where the ledger tells none.
func TestTheDraftOfAnInvoiceChargesWhatPaidItsSellerBefore(t *testing.T) {
	const told, wallet, card, old, split = "國泰Cube 信用卡", "錢包", "聯邦卡", "舊卡", "分期卡"
	b := newBooks(t)
	for _, name := range []string{wallet, card, old} {
		made(b.ledger.CreateAccount.CreateAccount(t.Context(), usecase.CreateAccountInput{Name: name, Kind: "card"}))
	}
	// Every expense has an amount of its own, which no invoice has.
	spent := 1000
	spend := func(date, account, currency, merchant, what string) {
		t.Helper()
		spent++
		b.spend(fmt.Sprint(spent), map[string]any{"date": date, "account": account, "currency": currency, "merchant": merchant, "description": what})
	}
	spend("2026-10-01", wallet, "TWD", "全家便利商店", "")
	// Most of the last five, not of all there are and not the last.
	for _, day := range []string{"2026-06-01", "2026-06-02", "2026-06-03", "2026-06-04"} {
		spend(day, wallet, "TWD", "換過卡", "")
	}
	for _, day := range []string{"2026-07-01", "2026-07-02", "2026-07-03"} {
		spend(day, card, "TWD", "換過卡", "")
	}
	spend("2026-07-04", wallet, "TWD", "換過卡", "")
	// Of as many, the one that paid last.
	spend("2026-08-01", wallet, "TWD", "各一次", "")
	spend("2026-08-02", card, "TWD", "各一次", "")
	// None of these tells: too long ago, another currency, an account that is archived, a
	// merchant of one character, one that is not how the seller begins, and a draft.
	spend("2025-10-01", wallet, "TWD", "一年多前", "")
	spend("2026-10-01", wallet, "USD", "美元付的", "")
	spend("2026-10-01", old, "TWD", "停用的卡", "")
	spend("2026-10-01", wallet, "TWD", "單", "")
	spend("2026-10-01", wallet, "TWD", "百貨", "")
	b.ok("record_expense", expense(map[string]any{"date": "2026-10-01", "account": wallet, "merchant": "還是草稿"}), &recorded{})
	// A percent sign is a character of a name like any other.
	spend("2026-10-01", wallet, "TWD", "%%", "")
	// An expense that an invoice of another branch of the company is noted as tells, and
	// one that a rule noted with another does not.
	spend("2026-10-02", wallet, "TWD", "", "早餐發票")
	spend("2026-10-02", card, "TWD", "有手續費的店", "原本那筆")
	spend("2026-10-03", wallet, "TWD", "有手續費的店", "手續費")
	// What was paid after the invoice tells nothing of it, and what was paid that day does.
	spend("2026-11-13", wallet, "TWD", "之後換卡", "")
	spend("2026-11-14", card, "TWD", "之後換卡", "")
	spend("2026-11-14", card, "TWD", "之後換卡", "")
	// Archived accounts do not take the place of the last five.
	spend("2026-09-01", wallet, "TWD", "換掉舊卡", "")
	for range 5 {
		spend("2026-10-01", old, "TWD", "換掉舊卡", "")
	}
	// One without a merchant, which an invoice of its day and amount was not noted for.
	spend("2026-10-04", wallet, "TWD", "", "手記的晚餐")
	// Of two alike, the one that an invoice of another seller is noted as is not it.
	b.spend("777", map[string]any{"date": "2026-10-04", "account": wallet, "description": "手記的宵夜"})
	b.spend("777", map[string]any{"date": "2026-10-04", "account": card, "description": "別家的發票"})
	// An invoice of the company tells before a merchant that only begins like it, and of
	// two such merchants the longer does.
	spend("2026-10-05", wallet, "TWD", "", "全家福的鞋")
	for range 5 {
		spend("2026-10-06", card, "TWD", "全家", "")
		spend("2026-10-06", card, "TWD", "統一", "")
	}
	spend("2026-10-05", wallet, "TWD", "統一速達", "")
	// One paid in instalments, of which the account owes each on its day.
	var twd uuid.UUID
	if err := b.pool.QueryRow(t.Context(), `SELECT id FROM fin_instrument WHERE code = 'TWD'`).Scan(&twd); err != nil {
		t.Fatal(err)
	}
	splitting := made(b.ledger.CreateAccount.CreateAccount(t.Context(), usecase.CreateAccountInput{Name: split, Kind: "card"}))
	plan := made(b.ledger.RecordExpense.RecordExpense(t.Context(), usecase.RecordExpenseInput{
		RecordDetails: usecase.RecordDetails{OccurredOn: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), Merchant: "分期的店", IdempotencyKey: "moze:00000003"},
		AccountID:     &splitting.ID, InstrumentID: twd,
		Lines: []usecase.CategoryLine{{CategoryID: b.lunch.ID, Amount: dec("3000")}},
		Instalments: &usecase.InstalmentSchedule{Periods: []usecase.InstalmentPeriod{
			{DueOn: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), Principal: dec("1500")}, {DueOn: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), Principal: dec("1500")},
		}},
	}))
	made(b.ledger.Confirm.ConfirmTransactions(t.Context(), usecase.ConfirmTransactionsInput{IDs: []uuid.UUID{plan.Transaction.ID}}))
	for _, sql := range []string{
		`UPDATE fin_account SET archived_at = now() WHERE name = '舊卡'`,
		`INSERT INTO fin_follow_on (transaction_id, origin_id, what) SELECT f.id, o.id, 'fee' FROM fin_transaction f, fin_transaction o WHERE f.description = '手續費' AND o.description = '原本那筆'`,
		`INSERT INTO fin_invoice_fetch (id, actor, scheduled, requested_at, status, finished_at) VALUES (gen_random_uuid(), 'x', true, '2026-10-02', 'done', '2026-10-02')`,
		`INSERT INTO fin_invoice (term, number, day, amount, currency, seller, transaction_id, fetch_id, first_seen_at)
			SELECT '11510', 'ZZ00000001', '2026-10-02', 1, 'TWD', '統一超商股份有限公司台北分公司', t.id, f.id, '2026-10-02' FROM fin_transaction t, fin_invoice_fetch f WHERE t.description = '早餐發票'`,
		`INSERT INTO fin_invoice (term, number, day, amount, currency, seller, transaction_id, fetch_id, first_seen_at)
			SELECT '11510', 'ZZ00000002', '2026-10-05', 1, 'TWD', '全家福股份有限公司', t.id, f.id, '2026-10-05' FROM fin_transaction t, fin_invoice_fetch f WHERE t.description = '全家福的鞋'`,
		`INSERT INTO fin_invoice (term, number, day, amount, currency, seller, skipped, fetch_id, first_seen_at)
			SELECT '11510', 'ZZ00000003', t.occurred_on, -p.quantity, 'TWD', '手記過的餐廳', 'twice', f.id, '2026-10-05'
			FROM fin_transaction t JOIN fin_posting p ON p.transaction_id = t.id AND p.book = 'account', fin_invoice_fetch f WHERE t.description = '手記的晚餐'`,
		`INSERT INTO fin_invoice (term, number, day, amount, currency, seller, transaction_id, fetch_id, first_seen_at)
			SELECT '11510', 'ZZ00000004', '2026-10-04', 777, 'TWD', '別家', t.id, f.id, '2026-10-05' FROM fin_transaction t, fin_invoice_fetch f WHERE t.description = '別家的發票'`,
		`INSERT INTO fin_invoice (term, number, day, amount, currency, seller, skipped, fetch_id, first_seen_at)
			SELECT '11510', 'ZZ00000005', '2026-10-04', 777, 'TWD', '宵夜店', 'twice', f.id, '2026-10-05' FROM fin_invoice_fetch f`,
	} {
		if _, err := b.pool.Exec(t.Context(), sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}

	want := []struct{ seller, account string }{
		{"全家便利商店股份有限公司台中昌盛分公司", wallet},
		{"換過卡", card},
		{"各一次", card},
		{"統一超商股份有限公司台中分公司", wallet},
		{"有手續費的店", card},
		{"之後換卡", wallet},
		{"換掉舊卡", wallet},
		{"手記過的餐廳", wallet},
		{"宵夜店", wallet},
		{"別家", card},
		{"全家福股份有限公司台中分公司", wallet},
		{"統一速達股份有限公司", wallet},
		{"分期的店", split},
		{"一年多前", told},
		{"美元付的", told},
		{"停用的卡", told},
		{"單字開頭的店", told},
		{"新光百貨", told},
		{"還是草稿", told},
		{"什麼都沒有", told},
	}
	source := &fakeInvoices{terms: map[string][]financeinvoices.Invoice{}}
	var entries []string
	for i, w := range want {
		source.terms["11512"] = append(source.terms["11512"], financeinvoices.Invoice{
			Number: fmt.Sprintf("AB%08d", i+1), At: time.Date(2026, 11, 13, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*60*60)),
			Amount: dec(fmt.Sprint(10 + i)), Currency: "TWD", Seller: w.seller,
		})
		entries = append(entries, fmt.Sprintf(`{"n": %d, "category": "飲食/午餐"}`, i+1))
	}
	pages, _ := pagesHandler(t, b.pool, fx.Options(
		cmd.TailnetRecordModule(tailnetOwner),
		fx.Provide(func() financerate.Source { return b.rates }),
		cmd.ModelModuleWith(&fakeModel{chosen: `{"entries": [` + strings.Join(entries, ",") + `]}`}),
		cmd.InvoiceModuleWith(source, financeinvoice.Settings{Account: told, Since: time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)}),
	))
	page := func() string { return served(pages, servedRequest("GET", "/app/invoices")).Body.String() }
	token := formToken.FindStringSubmatch(page())[1]
	served(pages, sentForm("/app/invoices/fetch", url.Values{"token": {token}}))
	for deadline := time.Now().Add(10 * time.Second); strings.Contains(page(), `http-equiv="refresh"`); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the invoices were never fetched")
		}
	}
	for i, w := range want {
		var got string
		if err := b.pool.QueryRow(t.Context(), `SELECT a.name FROM fin_invoice i JOIN fin_posting p ON p.transaction_id = i.transaction_id AND p.book = 'account'
			JOIN fin_account a ON a.id = p.account_id WHERE i.number = $1`, fmt.Sprintf("AB%08d", i+1)).Scan(&got); err != nil {
			t.Errorf("the draft of %s: %v", w.seller, err)
		} else if got != w.account {
			t.Errorf("the draft of %s charges %s, want %s", w.seller, got, w.account)
		}
	}
}
