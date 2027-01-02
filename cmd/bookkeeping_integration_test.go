package cmd_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/fx"

	catalogusecase "github.com/maxjkfc/maxos/app/catalog/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	financeclock "github.com/maxjkfc/maxos/app/finance/usecase/port/out/clock"
	financerate "github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/cmd"
	"github.com/maxjkfc/maxos/internal/testpg"
	"github.com/maxjkfc/maxos/pkg/mcpserver"
)

// fakeRates answers every currency with one rate, or with an error, and keeps what it
// was asked. meanwhile is what else happens while it is asked.
type fakeRates struct {
	rate      financerate.Rate
	err       error
	asked     []string
	meanwhile func()
}

func (f *fakeRates) Rate(_ context.Context, currency string, day time.Time) (financerate.Rate, error) {
	f.asked = append(f.asked, currency+" "+day.Format(time.DateOnly))
	if f.meanwhile != nil {
		f.meanwhile()
	}
	return f.rate, f.err
}

// books is the bookkeeping tools as a model reaches them, on a real PostgreSQL. Only
// the exchange rates and the clock, which says noon of day (2026-11-14), are stand-ins.
type books struct {
	t        *testing.T
	pool     *pgxpool.Pool
	session  *mcp.ClientSession
	rates    *fakeRates
	prices   fakeHistory
	ledger   ledgerApp
	invested usecase.GetInvestments
	find     usecase.FindTransactions
	cash     usecase.Account
	lunch    usecase.Category
	trip     catalogusecase.Project
}

func newBooks(t *testing.T) *books {
	t.Helper()
	ctx := context.Background()
	b := &books{t: t, pool: testpg.New(t), rates: &fakeRates{rate: financerate.Rate{Value: dec("33.105"), On: day}}, prices: fakeHistory{}}
	var registry *mcpserver.Registry
	app := fx.New(
		fx.NopLogger,
		fx.Supply(b.pool),
		fx.Provide(
			func() financeclock.Clock { return newTestClock(day) },
			func() financerate.Source { return b.rates },
			func() financerate.History { return b.prices },
		),
		cmd.InboxModule(), cmd.CatalogModule(), cmd.FinanceModule(), cmd.BookkeepingModule(), cmd.MCPModule(),
		fx.Populate(&registry, &b.ledger, &b.invested, &b.find),
	)
	if err := app.Err(); err != nil {
		t.Fatalf("assemble the modules: %v", err)
	}

	l := b.ledger
	b.cash = made(l.CreateAccount.CreateAccount(ctx, usecase.CreateAccountInput{Name: "國泰Cube 信用卡", Kind: "card"}))
	food := made(l.CreateCategory.CreateCategory(ctx, usecase.CreateCategoryInput{Direction: "expense", Name: "飲食"}))
	fun := made(l.CreateCategory.CreateCategory(ctx, usecase.CreateCategoryInput{Direction: "expense", Name: "娛樂"}))
	b.lunch = made(l.CreateCategory.CreateCategory(ctx, usecase.CreateCategoryInput{Direction: "expense", Name: "午餐", ParentID: &food.ID}))
	for _, parent := range []uuid.UUID{food.ID, fun.ID} {
		made(l.CreateCategory.CreateCategory(ctx, usecase.CreateCategoryInput{Direction: "expense", Name: "其他", ParentID: &parent}))
	}
	for _, code := range []string{"USD", "USDT"} {
		made(l.CreateInstrument.CreateInstrument(ctx, usecase.CreateInstrumentInput{Code: code, Name: code, Kind: "fiat", IsCurrency: true, Decimals: 2}))
	}
	made(l.CreateParty.CreateParty(ctx, catalogusecase.CreatePartyInput{Name: "Joyce"}))
	area := made(l.CreateArea.CreateArea(ctx, catalogusecase.CreateAreaInput{Name: "旅遊"}))
	b.trip = made(l.CreateProject.CreateProject(ctx, catalogusecase.CreateProjectInput{
		Name: "沖繩", DefaultAreaID: &area.ID, ActivePeriod: &catalogusecase.Period{From: day, To: day},
	}))

	srv := httptest.NewServer(registry.HTTPHandler(func(*http.Request) (mcpserver.Caller, bool) {
		return mcpserver.Caller{Source: "mcp-http", Actor: "max@example.com"}, true
	}))
	t.Cleanup(srv.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "maxos-test", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	b.session = session
	return b
}

// made returns v, and stops the test with a panic when making it failed.
func made[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

type toolTransaction struct {
	ID, Kind, Status, Date, Project, Area string

	RecordedWith string `json:"recorded_with"`
	RecordedAs   string `json:"recorded_as"`

	ByTools    bool   `json:"recorded_by_tools"`
	PostedOn   string `json:"posted_on"`
	DividendOf string `json:"dividend_of"`
	Postings   []struct {
		Book, Name, Amount, Currency string
		AmountTWD                    string `json:"amount_twd"`
	}
}

type recorded struct {
	Draft     toolTransaction
	Duplicate bool
	Rates     []string `json:"exchange_rates"`
}

type listed struct {
	Drafts  []toolTransaction
	HasMore bool `json:"has_more"`
}

func (b *books) call(tool string, args map[string]any) *mcp.CallToolResult {
	b.t.Helper()
	res, err := b.session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		b.t.Fatalf("%s: %v", tool, err)
	}
	return res
}

func (b *books) ok(tool string, args map[string]any, out any) {
	b.t.Helper()
	res := b.call(tool, args)
	if res.IsError {
		b.t.Fatalf("%s failed: %s", tool, toolText(res))
	}
	remarshal(b.t, tool, res.StructuredContent, out)
}

func (b *books) refused(tool string, args map[string]any, want ...string) {
	b.t.Helper()
	res := b.call(tool, args)
	if !res.IsError {
		b.t.Fatalf("%s succeeded, want a refusal: %s", tool, toolText(res))
	}
	for _, w := range want {
		if !strings.Contains(toolText(res), w) {
			b.t.Errorf("%s: message %q lacks %q", tool, toolText(res), w)
		}
	}
}

// expense is a lunch of 120 TWD on the card, with the changes given; nil takes a field out.
func expense(changes map[string]any) map[string]any {
	args := map[string]any{
		"original_text": "午餐 120 刷國泰", "idempotency_key": uuid.NewString(), "date": "2026-11-14",
		"account": "國泰Cube信用卡", "currency": "twd",
		"lines": []map[string]any{{"category": "午餐", "amount": "120"}},
	}
	for k, v := range changes {
		if v == nil {
			delete(args, k)
		} else {
			args[k] = v
		}
	}
	return args
}

func (b *books) count(sql string, args ...any) (n int) {
	b.t.Helper()
	if err := b.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		b.t.Fatal(err)
	}
	return n
}

func (b *books) drafts() []toolTransaction {
	b.t.Helper()
	var out listed
	b.ok("list_drafts", map[string]any{}, &out)
	return out.Drafts
}

func TestAnExpenseIsNotedShownConfirmedAndThenCounts(t *testing.T) {
	b := newBooks(t)
	args := expense(nil)

	var got recorded
	b.ok("record_expense", args, &got)

	d := got.Draft
	if d.Status != "draft" || d.Date != "2026-11-14" || d.Project != "沖繩" || d.Area != "旅遊" || got.Rates != nil {
		t.Errorf("recorded %+v, want a draft of the day in the active project and its area, with no rate", got)
	}
	if len(d.Postings) != 2 || d.Postings[0].Name != "國泰Cube 信用卡" || d.Postings[0].Amount != "-120" || d.Postings[1].Name != "飲食/午餐" {
		t.Errorf("postings = %+v", d.Postings)
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction t JOIN inbox_item i ON i.id = t.inbox_item_id WHERE i.payload->>'text' = '午餐 120 刷國泰'`); n != 1 {
		t.Errorf("%d transactions linked to the owner's words, want 1", n)
	}
	if held := made(b.ledger.GetBalances.GetBalances(context.Background(), usecase.GetBalancesInput{})); len(held.Balances) != 0 {
		t.Errorf("a draft changed the balances: %+v", held.Balances)
	}

	// The same call again, as after a timeout, records nothing.
	var again recorded
	b.ok("record_expense", args, &again)
	if !again.Duplicate || again.Draft.ID != d.ID || len(b.drafts()) != 1 {
		t.Errorf("a repeated call gave %+v", again)
	}

	for i, already := range []int{0, 1} {
		var confirmed struct {
			Transactions     []toolTransaction
			AlreadyConfirmed int `json:"already_confirmed"`
		}
		b.ok("confirm_drafts", map[string]any{"ids": []string{d.ID, d.ID}}, &confirmed)
		if len(confirmed.Transactions) != 1 || confirmed.Transactions[0].Status != "confirmed" || confirmed.AlreadyConfirmed != already {
			t.Errorf("confirmation %d = %+v", i+1, confirmed)
		}
	}
	held := made(b.ledger.GetBalances.GetBalances(context.Background(), usecase.GetBalancesInput{}))
	if len(held.Balances) != 1 || held.Balances[0].Quantity.String() != "-120" {
		t.Errorf("balances = %+v, want -120 on the card", held.Balances)
	}
	b.refused("discard_draft", map[string]any{"id": d.ID}, "refused", "not a draft")
}

func TestAnExpenseInAnotherCurrencyGetsTheRateOfItsDay(t *testing.T) {
	b := newBooks(t)
	usd := func(changes map[string]any) map[string]any {
		args := expense(map[string]any{"currency": "USD", "lines": []map[string]any{{"category": "午餐", "amount": "12.50"}}})
		for k, v := range changes {
			args[k] = v
		}
		return args
	}

	var got recorded
	b.ok("record_expense", usd(nil), &got)
	if got.Draft.Postings[1].AmountTWD != "413.81" || !strings.Contains(strings.Join(got.Rates, ";"), "1 USD = 33.105 TWD on 2026-11-14") {
		t.Errorf("recorded %+v, want 12.50 x 33.105 = 413.81 and the rate", got)
	}
	b.ok("record_expense", usd(map[string]any{"currency": "USDT"}), &got)
	b.ok("record_expense", usd(map[string]any{"date": "2026-12-25"}), &got)
	if want := "USD 2026-11-14,USD 2026-11-14,USD 2026-11-14"; strings.Join(b.rates.asked, ",") != want {
		t.Errorf("asked for %v, want %s: USDT as USD, and today for a day to come", b.rates.asked, want)
	}

	// The amount of the owner goes before any rate.
	asked := len(b.rates.asked)
	b.ok("record_expense", usd(map[string]any{"lines": []map[string]any{{"category": "午餐", "amount": "12.50", "amount_twd": "420"}}}), &got)
	if got.Draft.Postings[1].AmountTWD != "420" || len(b.rates.asked) != asked {
		t.Errorf("recorded %+v after asking %v, want 420 and no question", got, b.rates.asked)
	}

	// No rate, or one that is too old: refused with a way out, and the same key records
	// it once the amount is given.
	args := usd(nil)
	b.rates.err = errors.New("connection refused")
	b.refused("record_expense", args, "no exchange rate of USD", "amount_twd")
	b.rates.err, b.rates.rate.On = nil, day.AddDate(0, 0, -15)
	b.refused("record_expense", args, "no exchange rate of USD", "2026-10-30")
	args["lines"] = []map[string]any{{"category": "午餐", "amount": "12.50", "amount_twd": "415"}}
	b.ok("record_expense", args, &got)
	if got.Duplicate || got.Draft.Postings[1].AmountTWD != "415" {
		t.Errorf("recorded %+v, want a new draft of 415", got)
	}

	// Too little to be an amount in TWD.
	b.rates.rate = financerate.Rate{Value: dec("0.0018"), On: day}
	b.refused("record_expense", usd(map[string]any{"currency": "USDT", "lines": []map[string]any{{"category": "午餐", "amount": "2"}}}), "2 USDT is worth less than the ledger can hold")

	// A repeated call needs no rate.
	b.rates.err = errors.New("connection refused")
	b.ok("record_expense", args, &got)
	if !got.Duplicate {
		t.Errorf("a repeated call gave %+v", got)
	}
}

func TestAnExpenseThatCannotBeRecordedSaysWhy(t *testing.T) {
	b := newBooks(t)
	line := func(category, amount string) []map[string]any {
		return []map[string]any{{"category": category, "amount": amount}}
	}
	tests := []struct {
		name    string
		changes map[string]any
		want    []string
	}{
		{"every wrong name at once", map[string]any{"account": "國泰", "area": "旅行"}, []string{`no account is called "國泰"`, "國泰Cube 信用卡", `no area is called "旅行"`, "旅遊"}},
		{"a subcategory of two parents", map[string]any{"lines": line("其他", "1")}, []string{"more than one expense category", "飲食/其他", "娛樂/其他"}},
		{"the category of reconciliations", map[string]any{"lines": line("未記錄", "1")}, []string{"no expense category"}},
		{"no account", map[string]any{"account": nil}, []string{"refused", "needs the account"}},
		{"account and party", map[string]any{"paid_by": "Joyce"}, []string{"refused", "not both"}},
		{"not a number", map[string]any{"lines": line("午餐", "NT$1,200")}, []string{"lines[0].amount must be a plain decimal number"}},
		{"an exponent", map[string]any{"lines": line("午餐", "1e999999")}, []string{"plain decimal number"}},
		{"nothing", map[string]any{"lines": line("午餐", "0")}, []string{"refused", "greater than zero"}},
		{"too many decimals", map[string]any{"lines": line("午餐", "1.234")}, []string{"refused", "decimal places"}},
		{"no lines", map[string]any{"lines": []map[string]any{}}, []string{"refused", "at least one category"}},
		{"not a date", map[string]any{"date": "昨天"}, []string{"YYYY-MM-DD"}},
		{"no words", map[string]any{"original_text": " "}, []string{"refused", "empty"}},
		{"too many words", map[string]any{"original_text": strings.Repeat("字", 4001)}, []string{"refused", "too long"}},
		{"NUL in the merchant", map[string]any{"merchant": "a\x00b"}, []string{"refused", "NUL"}},
		{"NUL in the key", map[string]any{"idempotency_key": "12345678\x00"}, []string{"refused", "NUL"}},
		{"a short key", map[string]any{"idempotency_key": "short"}, []string{"refused", "8 to 128"}},
		{"a project and none", map[string]any{"project": "沖繩", "no_project": true}, []string{"refused", "not both"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b.t = t
			b.refused("record_expense", expense(tt.changes), tt.want...)
		})
	}
	b.t = t
	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != 0 {
		t.Errorf("%d transactions were stored by refused calls", n)
	}
	// Every call but the five whose words or key are no good left the words.
	if n := b.count(`SELECT count(*) FROM inbox_item`); n != len(tests)-5 {
		t.Errorf("%d inbox items, want %d", n, len(tests)-5)
	}
}

func TestAKeyStandsForOneExpense(t *testing.T) {
	b := newBooks(t)

	// Put right with the same key and words, an expense that could not be read is recorded.
	args := expense(map[string]any{"date": "昨天"})
	b.refused("record_expense", args, "No draft was made", "same idempotency_key")
	args["date"] = "2026-11-13"
	var got recorded
	b.ok("record_expense", args, &got)
	if got.Duplicate || got.Draft.Date != "2026-11-13" {
		t.Errorf("recorded %+v, want a new draft", got)
	}

	// Once recorded, it is what the key is answered with, even when the repeat is garbled.
	first := got.Draft.ID
	args["date"] = "昨天"
	b.ok("record_expense", args, &got)
	if !got.Duplicate || got.Draft.ID != first {
		t.Errorf("a garbled repeat gave %+v, want the draft %s", got, first)
	}

	// With other words it is another expense, whichever tool used the key first.
	args["original_text"] = "晚餐 500"
	b.refused("record_expense", args, "another original text", "list_drafts", "new idempotency_key")
	var note captured
	b.ok("capture", map[string]any{"text": "早餐 50", "idempotency_key": "shared-key-1"}, &note)
	b.refused("record_expense", expense(map[string]any{"idempotency_key": "shared-key-1"}), "another original text")

	// The key of an import is not the key of an expense of the tools.
	made(b.ledger.RecordExpense.RecordExpense(context.Background(), usecase.RecordExpenseInput{
		RecordDetails: usecase.RecordDetails{IdempotencyKey: "moze:00000001", OccurredOn: day},
		AccountID:     &b.cash.ID,
		InstrumentID:  uuid.MustParse("00000000-0000-7000-8000-000000000001"),
		Lines:         []usecase.CategoryLine{{CategoryID: b.lunch.ID, Amount: dec("99")}},
	}))
	b.ok("record_expense", expense(map[string]any{"idempotency_key": "moze:00000001"}), &got)
	if got.Duplicate || got.Draft.Postings[0].Amount != "-120" {
		t.Errorf("recorded %+v, want a new draft of 120", got)
	}
}

func TestCallsAtTheSameTimeWithOneKeyRecordOneExpense(t *testing.T) {
	b := newBooks(t)
	args := expense(nil)
	var wg sync.WaitGroup
	results := make([]*mcp.CallToolResult, 8)
	for i := range results {
		wg.Go(func() {
			results[i], _ = b.session.CallTool(context.Background(), &mcp.CallToolParams{Name: "record_expense", Arguments: args})
		})
	}
	wg.Wait()

	created := 0
	for _, res := range results {
		if res == nil || res.IsError {
			t.Fatalf("a call failed: %+v", res)
		}
		var got recorded
		remarshal(t, "record_expense", res.StructuredContent, &got)
		if !got.Duplicate {
			created++
		}
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != 1 || created != 1 {
		t.Errorf("%d transactions, %d calls that say they made one; want 1 and 1", n, created)
	}
}

// TestACallUnderWayDoesNotBringADiscardedDraftBack holds the lock that a call which is
// recording the expense holds, and has the draft of that call discarded, while a repeat
// of it waits.
func TestACallUnderWayDoesNotBringADiscardedDraftBack(t *testing.T) {
	t.Run("record_expense", func(t *testing.T) {
		b := newBooks(t)
		b.discardedUnderWay("record_expense", expense(map[string]any{"date": "昨天"}))
	})
	t.Run("reconcile_account", func(t *testing.T) {
		b := newBooks(t)
		b.discardedUnderWay("reconcile_account", asked(map[string]any{"date": "昨天", "account": "國泰Cube 信用卡", "currency": "TWD", "actual_balance": "-5"}))
	})
}

func (b *books) discardedUnderWay(tool string, args map[string]any) {
	t := b.t
	ctx := context.Background()
	b.refused(tool, args) // leaves the inbox item, and no more
	args["date"] = "2026-11-14"
	var item uuid.UUID
	if err := b.pool.QueryRow(ctx, `SELECT id FROM inbox_item`).Scan(&item); err != nil {
		t.Fatal(err)
	}

	other := made(b.pool.Begin(ctx))
	defer func() { _ = other.Rollback(ctx) }()
	if _, err := other.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fin_inbox_item:' || $1::uuid, 0))`, item); err != nil {
		t.Fatal(err)
	}
	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		res, _ := b.session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		done <- res
	}()
	waiting := `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
		AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`
	for deadline := time.Now().Add(10 * time.Second); b.count(waiting) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the repeat does not wait for the call that is under way")
		}
	}
	if _, err := other.Exec(ctx, `INSERT INTO fin_discarded_inbox_item (inbox_item_id) VALUES ($1)`, item); err != nil {
		t.Fatal(err)
	}
	if err := other.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	if res := <-done; res == nil || !res.IsError || !strings.Contains(toolText(res), "then discarded") {
		t.Errorf("the repeat gave %+v, want it refused", res)
	}
	if d := b.drafts(); len(d) != 0 {
		t.Errorf("the discarded draft is back: %+v", d)
	}
}

func TestAnExpenseForOthersPaidByOthersAndOutsideTheProject(t *testing.T) {
	b := newBooks(t)
	var got recorded

	b.ok("record_expense", expense(map[string]any{"shares": []map[string]any{{"party": "joyce", "amount": "80"}}}), &got)
	if p := got.Draft.Postings; len(p) != 3 || p[0].Amount != "-200" || p[2].Book != "dealing" || p[2].Name != "Joyce" || p[2].Amount != "80" {
		t.Errorf("shared: %+v, want 200 from the card and Joyce owing 80", p)
	}
	b.ok("record_expense", expense(map[string]any{"account": nil, "paid_by": "Joyce"}), &got)
	if p := got.Draft.Postings; len(p) != 2 || p[0].Name != "Joyce" || p[0].Amount != "-120" {
		t.Errorf("paid by Joyce: %+v, want the owner owing her 120", p)
	}
	var fixed recorded // a new one: what a result leaves out would keep its old value
	b.ok("record_expense", expense(map[string]any{"no_project": true}), &fixed)
	if fixed.Draft.Project != "" || fixed.Draft.Area != "" {
		t.Errorf("a fixed charge went to project %q, area %q", fixed.Draft.Project, fixed.Draft.Area)
	}
}

func TestTheToolsLeaveTheDraftsOfAnImportAlone(t *testing.T) {
	b := newBooks(t)
	imported := made(b.ledger.RecordExpense.RecordExpense(context.Background(), usecase.RecordExpenseInput{
		RecordDetails: usecase.RecordDetails{IdempotencyKey: "moze:00000001", OccurredOn: day},
		AccountID:     &b.cash.ID,
		InstrumentID:  uuid.MustParse("00000000-0000-7000-8000-000000000001"),
		Lines:         []usecase.CategoryLine{{CategoryID: b.lunch.ID, Amount: dec("99")}},
	})).Transaction.ID.String()
	var mine recorded
	b.ok("record_expense", expense(nil), &mine)

	if d := b.drafts(); len(d) != 1 || d[0].ID != mine.Draft.ID {
		t.Errorf("listed %+v, want only the draft of the tools", d)
	}
	b.refused("confirm_drafts", map[string]any{"ids": []string{mine.Draft.ID, imported}}, imported, "not recorded with these tools")
	b.refused("discard_draft", map[string]any{"id": imported}, "not recorded with these tools")
	if n := b.count(`SELECT count(*) FROM fin_transaction WHERE status = 'draft'`); n != 2 {
		t.Errorf("%d drafts left, want both", n)
	}

	// Once the owner has retired the import, its drafts are confirmed and discarded as the others.
	other := made(b.ledger.RecordExpense.RecordExpense(context.Background(), usecase.RecordExpenseInput{
		RecordDetails: usecase.RecordDetails{IdempotencyKey: "moze:00000002", OccurredOn: day},
		AccountID:     &b.cash.ID,
		InstrumentID:  uuid.MustParse("00000000-0000-7000-8000-000000000001"),
		Lines:         []usecase.CategoryLine{{CategoryID: b.lunch.ID, Amount: dec("50")}},
	})).Transaction.ID.String()
	b.retire()
	if d := b.drafts(); len(d) != 1 || d[0].ID != mine.Draft.ID {
		t.Errorf("listed %+v after the import was retired, want only the draft of the tools still", d)
	}
	b.ok("discard_draft", map[string]any{"id": other}, &struct{}{})
	// One of the tools and one of the import are confirmed together.
	b.ok("confirm_drafts", map[string]any{"ids": []string{mine.Draft.ID, imported}}, &struct{}{})
	if n := b.count(`SELECT count(*) FROM fin_transaction WHERE status = 'confirmed'`); n != 2 {
		t.Errorf("%d confirmed, want the one of the tools and the one of the import", n)
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction WHERE status = 'draft'`); n != 0 {
		t.Errorf("%d drafts left, want none", n)
	}
}

// An instalment plan and an opening balance of the import are what no tool records: once
// the import is retired too, nothing could put one back, so the tools take neither back.
// A plan goes whole through its first transaction, the periods that were charged too.
func TestTheToolsKeepWhatNothingCouldRecordAgain(t *testing.T) {
	b := newBooks(t)
	ctx, twd := context.Background(), uuid.MustParse("00000000-0000-7000-8000-000000000001")
	plan := made(b.ledger.RecordExpense.RecordExpense(ctx, usecase.RecordExpenseInput{
		RecordDetails: usecase.RecordDetails{IdempotencyKey: "moze:00000003", OccurredOn: day},
		AccountID:     &b.cash.ID, InstrumentID: twd,
		Lines: []usecase.CategoryLine{{CategoryID: b.lunch.ID, Amount: dec("300")}},
		Instalments: &usecase.InstalmentSchedule{Periods: []usecase.InstalmentPeriod{
			{DueOn: day.AddDate(0, 1, 0), Principal: dec("150")}, {DueOn: day.AddDate(0, 2, 0), Principal: dec("150")},
		}},
	})).Transaction.ID
	opening := made(b.ledger.SetOpeningBalance.SetOpeningBalance(ctx, usecase.SetOpeningBalanceInput{
		RecordDetails: usecase.RecordDetails{IdempotencyKey: "moze:00000004", OccurredOn: day.AddDate(0, 0, -1)},
		AccountID:     b.cash.ID, InstrumentID: twd, Amount: dec("-500"),
	})).Transaction.ID
	b.retire()

	for _, id := range []uuid.UUID{plan, opening} {
		b.refused("discard_draft", map[string]any{"id": id.String()}, "cannot record again", "Nothing was changed")
	}
	// Confirming is not taking back: the plan is confirmed whole, and the opening.
	b.ok("confirm_drafts", map[string]any{"ids": []string{plan.String(), opening.String()}}, &struct{}{})
	b.refused("void_transaction", map[string]any{"id": plan.String()}, "part of an instalment plan", "cannot record again")
	b.refused("void_transaction", map[string]any{"id": opening.String()}, "an opening balance", "cannot record again")
	if n := b.count(`SELECT count(*) FROM fin_transaction WHERE status = 'confirmed'`); n != 4 {
		t.Errorf("%d confirmed, want the plan, its two periods and the opening", n)
	}
}

// retire retires the import, as the owner does with `maxos import moze retire --yes`.
func (b *books) retire() {
	b.t.Helper()
	if _, err := b.pool.Exec(context.Background(), `INSERT INTO fin_import_retired DEFAULT VALUES`); err != nil {
		b.t.Fatalf("retire the import: %v", err)
	}
}

func TestDiscardingKeepsTheWordsAndCanBeRepeated(t *testing.T) {
	b := newBooks(t)
	var got recorded
	args := expense(nil)
	b.ok("record_expense", args, &got)

	for i, want := range []bool{true, false} {
		var out struct{ Discarded bool }
		b.ok("discard_draft", map[string]any{"id": got.Draft.ID}, &out)
		if out.Discarded != want {
			t.Errorf("call %d: discarded = %v, want %v", i+1, out.Discarded, want)
		}
	}
	if n := b.count(`SELECT count(*) FROM inbox_item`); n != 1 || len(b.drafts()) != 0 {
		t.Errorf("%d inbox items and %d drafts, want 1 and 0", n, len(b.drafts()))
	}
	b.refused("confirm_drafts", map[string]any{"ids": []string{got.Draft.ID}}, "refused", got.Draft.ID)
	b.refused("confirm_drafts", map[string]any{"ids": []string{}}, "refused")
	b.refused("confirm_drafts", map[string]any{"ids": []string{"x", "y"}}, "ids[0]", "ids[1]")

	// A late repeat of the first call does not bring it back.
	b.refused("record_expense", args, "then discarded", "new idempotency_key")
	if d := b.drafts(); len(d) != 0 {
		t.Errorf("the discarded draft is back: %+v", d)
	}
}

func TestTheContextNamesWhatAnExpenseCanUse(t *testing.T) {
	b := newBooks(t)
	var c struct {
		Today             string
		Accounts          []struct{ Name string }
		ExpenseCategories []string `json:"expense_categories"`
		Projects          []struct {
			Name        string
			ActiveToday bool   `json:"active_today"`
			From        string `json:"active_from"`
			To          string `json:"active_to"`
		}
	}
	b.ok("bookkeeping_context", map[string]any{}, &c)

	if c.Today != "2026-11-14" || len(c.Accounts) != 1 || len(c.Projects) != 1 || !c.Projects[0].ActiveToday || c.Projects[0].From == "" || c.Projects[0].To == "" {
		t.Errorf("context = %+v", c)
	}
	if got, want := strings.Join(c.ExpenseCategories, " "), "娛樂 娛樂/其他 飲食 飲食/其他 飲食/午餐"; got != want {
		t.Errorf("categories = %s, want %s: no category of reconciliations", got, want)
	}
}
