package cmd_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// newBooksOfAllKinds is newBooks with what the other kinds of transactions name.
func newBooksOfAllKinds(t *testing.T) *books {
	t.Helper()
	b := newBooks(t)
	ctx, l := context.Background(), b.ledger
	made(l.CreateAccount.CreateAccount(ctx, usecase.CreateAccountInput{Name: "國泰銀行", Kind: "bank"}))
	made(l.CreateAccount.CreateAccount(ctx, usecase.CreateAccountInput{Name: "海妖", Kind: "exchange"}))
	made(l.CreateCategory.CreateCategory(ctx, usecase.CreateCategoryInput{Direction: "income", Name: "薪水"}))
	made(l.CreateCategory.CreateCategory(ctx, usecase.CreateCategoryInput{Direction: "expense", Name: "手續費"}))
	made(l.CreateInstrument.CreateInstrument(ctx, usecase.CreateInstrumentInput{Code: "BTC", Name: "BTC", Kind: "crypto", Decimals: 8}))
	return b
}

// asked is a request of any record tool: what they all need, and the fields given.
func asked(fields map[string]any) map[string]any {
	args := map[string]any{"original_text": "記一筆", "idempotency_key": uuid.NewString(), "date": "2026-11-14", "no_project": true}
	maps.Copy(args, fields)
	return args
}

// moves writes the postings as "book(name) amount currency", with the amount in TWD
// when there is one.
func moves(t toolTransaction) []string {
	out := make([]string, len(t.Postings))
	for i, p := range t.Postings {
		out[i] = p.Book + "(" + p.Name + ") " + p.Amount + " " + p.Currency
		if p.AmountTWD != "" {
			out[i] += " =" + p.AmountTWD
		}
	}
	return out
}

func fee(account, currency, amount string) []map[string]any {
	return []map[string]any{{"account": account, "currency": currency, "amount": amount, "category": "手續費"}}
}

func TestEachKindIsNotedConfirmedAndCounts(t *testing.T) {
	tests := []struct {
		name, tool, kind string
		args             map[string]any
		want             []string
		balances         []string // of the accounts, once confirmed
	}{
		{
			name: "an income in another currency", tool: "record_income", kind: "income",
			args:     map[string]any{"account": "國泰銀行", "currency": "USD", "lines": []map[string]any{{"category": "薪水", "amount": "100"}}, "fees": fee("國泰銀行", "USD", "2")},
			want:     []string{"account(國泰銀行) 100 USD", "income(薪水) -100 USD =-3310.5", "account(國泰銀行) -2 USD", "expense(手續費) 2 USD =66.21"},
			balances: []string{"國泰銀行 98 USD"},
		},
		{
			name: "paying off a card with a fee", tool: "record_transfer", kind: "transfer",
			args:     map[string]any{"from_account": "國泰銀行", "to_account": "國泰Cube 信用卡", "currency": "TWD", "amount": "5000", "fees": fee("國泰銀行", "TWD", "15")},
			want:     []string{"account(國泰銀行) -5000 TWD", "account(國泰Cube 信用卡) 5000 TWD", "account(國泰銀行) -15 TWD", "expense(手續費) 15 TWD =15"},
			balances: []string{"國泰Cube 信用卡 5000 TWD", "國泰銀行 -5015 TWD"},
		},
		{
			// 100 were sent and 1 of them was the fee: as the description of amount says it.
			name: "a transfer with the fee taken out of it", tool: "record_transfer", kind: "transfer",
			args:     map[string]any{"from_account": "海妖", "to_account": "國泰銀行", "currency": "USDT", "amount": "99", "fees": fee("海妖", "USDT", "1")},
			want:     []string{"account(海妖) -99 USDT", "account(國泰銀行) 99 USDT", "account(海妖) -1 USDT", "expense(手續費) 1 USDT =33.11"},
			balances: []string{"國泰銀行 99 USDT", "海妖 -100 USDT"},
		},
		{
			name: "moving what is not a currency", tool: "record_transfer", kind: "transfer",
			args:     map[string]any{"from_account": "海妖", "to_account": "國泰銀行", "currency": "btc", "amount": "0.01"},
			want:     []string{"account(海妖) -0.01 BTC", "account(國泰銀行) 0.01 BTC"},
			balances: []string{"國泰銀行 0.01 BTC", "海妖 -0.01 BTC"},
		},
		{
			name: "an exchange", tool: "record_exchange", kind: "exchange",
			args: map[string]any{
				"from_account": "國泰銀行", "from_currency": "TWD", "from_amount": "3300",
				"to_account": "海妖", "to_currency": "USDT", "to_amount": "99.5", "fees": fee("海妖", "USDT", "1"),
			},
			want: []string{
				"account(國泰銀行) -3300 TWD", "account(海妖) -1 USDT", "account(海妖) 99.5 USDT",
				"conversion() -99.5 USDT", "conversion() 3300 TWD", "expense(手續費) 1 USDT =33.11",
			},
			balances: []string{"國泰銀行 -3300 TWD", "海妖 98.5 USDT"},
		},
		{
			name: "lending to a party", tool: "record_dealing", kind: "dealing",
			args:     map[string]any{"direction": "paid_out", "account": "國泰銀行", "party": "Joyce", "currency": "TWD", "amount": "500"},
			want:     []string{"account(國泰銀行) -500 TWD", "dealing(Joyce) 500 TWD"},
			balances: []string{"國泰銀行 -500 TWD"},
		},
		{
			name: "being paid back", tool: "record_dealing", kind: "dealing",
			args:     map[string]any{"direction": "received", "account": "國泰銀行", "party": "Joyce", "currency": "TWD", "amount": "500"},
			want:     []string{"account(國泰銀行) 500 TWD", "dealing(Joyce) -500 TWD"},
			balances: []string{"國泰銀行 500 TWD"},
		},
		{
			name: "cashback in another currency", tool: "record_reward", kind: "reward",
			args:     map[string]any{"account": "海妖", "currency": "USD", "amount": "3"},
			want:     []string{"account(海妖) 3 USD", "reward() -3 USD =-99.32"},
			balances: []string{"海妖 3 USD"},
		},
		{
			name: "a reward that is not a currency, at the amount of the owner", tool: "record_reward", kind: "reward",
			args:     map[string]any{"account": "海妖", "currency": "BTC", "amount": "0.0001", "amount_twd": "300"},
			want:     []string{"account(海妖) 0.0001 BTC", "reward() -0.0001 BTC =-300"},
			balances: []string{"海妖 0.0001 BTC"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBooksOfAllKinds(t)
			args := asked(tt.args)

			var got recorded
			b.ok(tt.tool, args, &got)
			gotMoves := moves(got.Draft)
			slices.Sort(gotMoves)
			slices.Sort(tt.want)
			if !slices.Equal(gotMoves, tt.want) {
				t.Errorf("recorded\n  %q\nwant\n  %q", gotMoves, tt.want)
			}
			if got.Draft.Kind != tt.kind || got.Draft.Status != "draft" || got.Duplicate {
				t.Errorf("recorded %+v, want a new draft of kind %s", got, tt.kind)
			}

			var again recorded
			b.ok(tt.tool, args, &again)
			if !again.Duplicate || again.Draft.ID != got.Draft.ID {
				t.Errorf("a repeated call gave %+v", again)
			}
			if d := b.drafts(); len(d) != 1 {
				t.Errorf("%d drafts listed, want 1", len(d))
			}

			var confirmed struct{ Transactions []toolTransaction }
			b.ok("confirm_drafts", map[string]any{"ids": []string{got.Draft.ID}}, &confirmed)
			if held := b.balances(); !slices.Equal(held, tt.balances) {
				t.Errorf("balances %q, want %q", held, tt.balances)
			}
		})
	}
}

// balances writes the confirmed balances as "account quantity instrument", sorted.
func (b *books) balances() []string {
	b.t.Helper()
	rows, err := b.pool.Query(context.Background(), `SELECT a.name || ' ' || trim_scale(sum(p.quantity)) || ' ' || i.code
		FROM fin_posting p JOIN fin_transaction t ON t.id = p.transaction_id
		JOIN fin_account a ON a.id = p.account_id JOIN fin_instrument i ON i.id = p.instrument_id
		WHERE t.status = 'confirmed' GROUP BY a.name, i.code HAVING sum(p.quantity) <> 0`)
	if err != nil {
		b.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			b.t.Fatal(err)
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func TestWhatTheOtherKindsRefuse(t *testing.T) {
	b := newBooksOfAllKinds(t)
	exchange := func(from, to string) map[string]any {
		return map[string]any{"from_account": "國泰銀行", "from_currency": from, "from_amount": "1", "to_account": "海妖", "to_currency": to, "to_amount": "1"}
	}
	tests := []struct {
		name, tool string
		args       map[string]any
		want       []string
	}{
		{"an income of an expense category", "record_income", map[string]any{"account": "國泰銀行", "currency": "TWD", "lines": []map[string]any{{"category": "午餐", "amount": "1"}}}, []string{`no income category is called "午餐"`}},
		{"a transfer to the same account", "record_transfer", map[string]any{"from_account": "海妖", "to_account": "海妖", "currency": "TWD", "amount": "1"}, []string{"refused", "two different accounts"}},
		{"an exchange of one currency", "record_exchange", exchange("TWD", "TWD"), []string{"refused", "two different currencies"}},
		{"buying BTC", "record_exchange", exchange("USDT", "BTC"), []string{`no currency is called "BTC"`}},
		{"a direction there is not", "record_dealing", map[string]any{"direction": "lent", "account": "國泰銀行", "party": "Joyce", "currency": "TWD", "amount": "1"}, []string{"refused", "direction"}},
		{"a party there is not", "record_dealing", map[string]any{"direction": "paid_out", "account": "國泰銀行", "party": "Joy", "currency": "TWD", "amount": "1"}, []string{`no party is called "Joy"`, "Joyce"}},
		{"amounts that are no numbers", "record_transfer", map[string]any{"from_account": "海妖", "to_account": "國泰銀行", "currency": "TWD", "amount": "x", "fees": fee("海妖", "TWD", "y")}, []string{"amount must be", "fees[0].amount must be"}},
		{"NUL in the memo of a fee", "record_transfer", map[string]any{"from_account": "海妖", "to_account": "國泰銀行", "currency": "TWD", "amount": "1", "fees": []map[string]any{{"account": "海妖", "currency": "TWD", "amount": "1", "category": "手續費", "memo": "\x00"}}}, []string{"refused", "NUL"}},
		{"a reward of nothing", "record_reward", map[string]any{"account": "海妖", "currency": "USD", "amount": "0"}, []string{"refused", "greater than zero"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b.t = t
			b.refused(tt.tool, asked(tt.args), tt.want...)
		})
	}

	b.t = t
	b.rates.asked = nil
	b.refused("record_transfer", asked(map[string]any{"from_account": "海妖", "to_account": "國泰銀行", "currency": "BTC", "amount": "1", "fees": fee("海妖", "BTC", "0.0001")}),
		"no exchange rate of BTC", "no source of prices", "amount_twd")
	if len(b.rates.asked) != 0 {
		t.Errorf("asked for %q, and there is no rate of what is not a currency", b.rates.asked)
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != 0 {
		t.Errorf("%d transactions were stored by refused calls", n)
	}
}

func TestAKeyThatRecordedAnotherKindIsRefused(t *testing.T) {
	b := newBooksOfAllKinds(t)
	args := expense(nil)
	var wrong recorded
	b.ok("record_expense", args, &wrong)

	b.refused("record_reward", asked(map[string]any{
		"idempotency_key": args["idempotency_key"], "original_text": args["original_text"], "account": "海妖", "currency": "TWD", "amount": "120",
	}), "another kind", wrong.Draft.ID, "No draft was made", "discard_draft", "new idempotency_key")
}

func TestCallsAtTheSameTimeOfTwoKindsWithOneKeyRecordOne(t *testing.T) {
	b := newBooksOfAllKinds(t)
	spend := expense(nil)
	reward := asked(map[string]any{
		"idempotency_key": spend["idempotency_key"], "original_text": spend["original_text"], "account": "海妖", "currency": "TWD", "amount": "120",
	})
	type answer struct {
		tool string
		res  *mcp.CallToolResult
	}
	answers := make([]answer, 8)
	var wg sync.WaitGroup
	for i := range answers {
		wg.Go(func() {
			tool, args := "record_expense", spend
			if i%2 == 1 {
				tool, args = "record_reward", reward
			}
			res, _ := b.session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
			answers[i] = answer{tool, res}
		})
	}
	wg.Wait()

	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != 1 {
		t.Fatalf("%d transactions, want 1", n)
	}
	recordedBy := "record_" + b.drafts()[0].Kind
	for _, a := range answers {
		if a.res == nil || a.res.IsError == (a.tool == recordedBy) {
			t.Errorf("%s recorded it, and %s was answered %+v", recordedBy, a.tool, a.res)
		}
	}
}

func TestARateIsAskedForOnceForEachCurrency(t *testing.T) {
	b := newBooksOfAllKinds(t)
	var got recorded
	b.ok("record_income", asked(map[string]any{
		"account": "海妖", "currency": "USD", "lines": []map[string]any{{"category": "薪水", "amount": "1"}, {"category": "薪水", "amount": "2"}},
		"fees": fee("海妖", "USDT", "1"),
	}), &got)
	if len(b.rates.asked) != 1 || len(got.Rates) != 1 {
		t.Errorf("asked for %q and showed %q, want one of each: USDT takes the rate of USD", b.rates.asked, got.Rates)
	}
}

type found struct {
	Transactions []toolTransaction
	HasMore      bool `json:"has_more"`
}

func TestFindingTransactionsOfAnyOrigin(t *testing.T) {
	b := newBooksOfAllKinds(t)
	ctx := context.Background()
	imported := made(b.ledger.RecordExpense.RecordExpense(ctx, usecase.RecordExpenseInput{
		RecordDetails: usecase.RecordDetails{IdempotencyKey: "moze:00000001", OccurredOn: day.AddDate(0, 0, -1)},
		AccountID:     &b.cash.ID,
		InstrumentID:  uuid.MustParse("00000000-0000-7000-8000-000000000001"),
		Lines:         []usecase.CategoryLine{{CategoryID: b.lunch.ID, Amount: dec("99")}},
	})).Transaction.ID.String()
	var mine, lent recorded
	b.ok("record_expense", expense(nil), &mine)
	b.ok("record_dealing", asked(map[string]any{"direction": "paid_out", "account": "國泰銀行", "party": "Joyce", "currency": "TWD", "amount": "500"}), &lent)

	tests := []struct {
		name string
		args map[string]any
		want []string
	}{
		{"all, newest first", nil, []string{lent.Draft.ID, mine.Draft.ID, imported}},
		{"a day", map[string]any{"from": "2026-11-13", "to": "2026-11-13"}, []string{imported}},
		{"a kind", map[string]any{"kind": "dealing"}, []string{lent.Draft.ID}},
		{"an account", map[string]any{"account": "國泰cube信用卡"}, []string{mine.Draft.ID, imported}},
		{"a party", map[string]any{"party": "Joyce"}, []string{lent.Draft.ID}},
		{"a project", map[string]any{"project": "沖繩"}, []string{mine.Draft.ID}},
		{"an area", map[string]any{"area": "旅遊"}, []string{mine.Draft.ID}},
		{"a status that none has", map[string]any{"status": "void"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b.t = t
			var got found
			b.ok("find_transactions", tt.args, &got)
			var ids []string
			for _, x := range got.Transactions {
				ids = append(ids, x.ID)
				if x.ByTools != (x.ID != imported) {
					t.Errorf("%s: recorded_by_tools = %v", x.ID, x.ByTools)
				}
			}
			if !slices.Equal(ids, tt.want) {
				t.Errorf("found %q, want %q", ids, tt.want)
			}
		})
	}

	b.t = t
	var page found
	b.ok("find_transactions", map[string]any{"limit": 2}, &page)
	if len(page.Transactions) != 2 || !page.HasMore {
		t.Errorf("a page of 2 = %+v", page)
	}
	b.ok("find_transactions", map[string]any{"limit": 2, "offset": 2}, &page)
	if len(page.Transactions) != 1 || page.Transactions[0].ID != imported || page.HasMore {
		t.Errorf("the page after it = %+v, want only %s", page, imported)
	}

	// An archived account can be read of, unless one in use has the name.
	if _, err := b.pool.Exec(ctx, `UPDATE fin_account SET archived_at = now() WHERE id = $1`, b.cash.ID); err != nil {
		t.Fatal(err)
	}
	b.ok("find_transactions", map[string]any{"account": "國泰Cube 信用卡"}, &page)
	if len(page.Transactions) != 2 {
		t.Errorf("%d transactions of the archived card, want 2", len(page.Transactions))
	}
	made(b.ledger.CreateAccount.CreateAccount(ctx, usecase.CreateAccountInput{Name: "國泰cube 信用卡", Kind: "card"}))
	b.ok("find_transactions", map[string]any{"account": "國泰cube 信用卡"}, &page)
	if len(page.Transactions) != 0 {
		t.Errorf("%d transactions of the new card, want none", len(page.Transactions))
	}
	b.refused("find_transactions", map[string]any{"account": "國泰"}, `no account is called "國泰"`)
	b.refused("find_transactions", map[string]any{"kind": "lunch"}, "refused", "want expense, income")
	b.refused("find_transactions", map[string]any{"from": "2026-11-14", "to": "2026-11-01"}, "refused", "before its start")
	b.refused("find_transactions", map[string]any{"from": "昨天", "to": "今天"}, "from must be", "to must be")
}

func TestVoidingTakesBackWhatTheToolsRecordedAndNothingElse(t *testing.T) {
	b := newBooksOfAllKinds(t)
	ctx := context.Background()
	args := expense(nil)
	var got recorded
	b.ok("record_expense", args, &got)
	b.refused("void_transaction", map[string]any{"id": got.Draft.ID}, "refused", "not confirmed")
	b.ok("confirm_drafts", map[string]any{"ids": []string{got.Draft.ID}}, &struct{}{})

	for i, already := range []bool{false, true} {
		var out struct {
			Transaction toolTransaction
			AlreadyVoid bool `json:"already_void"`
		}
		b.ok("void_transaction", map[string]any{"id": got.Draft.ID}, &out)
		if out.Transaction.Status != "void" || out.AlreadyVoid != already {
			t.Errorf("call %d = %+v", i+1, out)
		}
	}
	if held := b.balances(); len(held) != 0 {
		t.Errorf("a void expense counts: %q", held)
	}

	// At the same time, one call voids it and the others find it void.
	var other recorded
	b.ok("record_expense", expense(nil), &other)
	b.ok("confirm_drafts", map[string]any{"ids": []string{other.Draft.ID}}, &struct{}{})
	results := make([]*mcp.CallToolResult, 6)
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() {
			results[i], _ = b.session.CallTool(ctx, &mcp.CallToolParams{Name: "void_transaction", Arguments: map[string]any{"id": other.Draft.ID}})
		})
	}
	wg.Wait()
	for _, res := range results {
		if res == nil || res.IsError {
			t.Errorf("a call to void at the same time was answered %+v", res)
		}
	}

	// A late repeat of the record shows the void one, and records nothing.
	var again recorded
	b.ok("record_expense", args, &again)
	if !again.Duplicate || again.Draft.Status != "void" {
		t.Errorf("a repeat after the void gave %+v", again)
	}

	imported := made(b.ledger.RecordExpense.RecordExpense(ctx, usecase.RecordExpenseInput{
		RecordDetails: usecase.RecordDetails{IdempotencyKey: "moze:00000001", OccurredOn: day},
		AccountID:     &b.cash.ID,
		InstrumentID:  uuid.MustParse("00000000-0000-7000-8000-000000000001"),
		Lines:         []usecase.CategoryLine{{CategoryID: b.lunch.ID, Amount: dec("99")}},
	})).Transaction.ID
	made(b.ledger.Confirm.ConfirmTransactions(ctx, usecase.ConfirmTransactionsInput{IDs: []uuid.UUID{imported}}))
	b.refused("void_transaction", map[string]any{"id": imported.String()}, "not recorded with these tools", "maxos import moze retire")
	b.refused("void_transaction", map[string]any{"id": uuid.NewString()}, "refused", "not found")
	if held := b.balances(); !slices.Equal(held, []string{"國泰Cube 信用卡 -99 TWD"}) {
		t.Errorf("balances %q, want the import as it was", held)
	}
	// Once the owner has retired the import, what it recorded is voided as anything else.
	b.retire()
	var taken struct {
		AlreadyVoid bool `json:"already_void"`
	}
	b.ok("void_transaction", map[string]any{"id": imported.String()}, &taken)
	if held := b.balances(); taken.AlreadyVoid || len(held) != 0 {
		t.Errorf("after the void of the import: already void %v, balances %q", taken.AlreadyVoid, held)
	}
}

// TestTheToolsSayWhichOnesChangeWhatCounts: a client asks its user before a tool that is
// marked destructive.
func TestTheToolsSayWhichOnesChangeWhatCounts(t *testing.T) {
	b := newBooks(t)
	tools, err := b.session.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	var destructive, readOnly []string
	for _, tool := range tools.Tools {
		if tool.Annotations.ReadOnlyHint {
			readOnly = append(readOnly, tool.Name)
		} else if d := tool.Annotations.DestructiveHint; d == nil || *d {
			destructive = append(destructive, tool.Name)
		}
	}
	if got, want := strings.Join(destructive, " "), "change_account confirm_drafts discard_draft set_active_project set_area_budget set_average_cost set_net_worth_goal set_posting_dates set_project_budget set_recurring_charge set_target_mix stop_recurring_charge void_transaction"; got != want {
		t.Errorf("destructive: %s, want %s", got, want)
	}
	if got, want := strings.Join(readOnly, " "), "bookkeeping_context compare_statement find_transactions get_balances get_budgets get_cash_flow get_dealings get_investments get_monthly_review get_net_worth get_recurring_charges inbox_recent list_drafts"; got != want {
		t.Errorf("read only: %s, want %s", got, want)
	}
}
