package cmd_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

type compared struct {
	From, To string
	Totals   []struct{ Currency, Charges, Credits string } `json:"totals_read"`
	Matched  int
	Drafts   int `json:"matched_drafts"`
	ToCheck  []struct {
		Line        struct{ Description string }
		Transaction toolTransaction
		DaysApart   int    `json:"days_apart"`
		Other       bool   `json:"on_other_statement"`
		PostedOn    string `json:"posting_date_to_set"`
	} `json:"to_check"`
	Missing []struct {
		Line  struct{ Description string }
		Maybe []struct {
			Transaction toolTransaction
			PostedOn    string `json:"posting_date_to_set"`
		} `json:"maybe_recorded_as"`
		Equal []struct {
			Line        struct{ Description string }
			Transaction toolTransaction
		} `json:"equal_lines"`
	} `json:"not_recorded"`
	Extra []unlisted `json:"not_on_statement"`
}

type unlisted struct {
	Transaction toolTransaction
	Amount      string
	SameAs      string `json:"maybe_duplicate_of"`
	MayBeNext   bool   `json:"maybe_on_next_statement"`
}

// line is a line of a statement: "description date amount", then the day it was posted and
// the currency, TWD when it has none.
func line(text string) map[string]any {
	f := strings.Fields(text)
	l := map[string]any{"description": f[0], "date": f[1], "amount": f[2], "currency": "TWD"}
	if len(f) > 3 {
		l["posted_on"] = f[3]
	}
	if len(f) > 4 {
		l["currency"] = f[4]
	}
	return l
}

func TestAStatementIsComparedWithTheLedger(t *testing.T) {
	b := newBooksOfAllKinds(t)
	ctx, l := context.Background(), b.ledger
	made(l.SetAccountStatementDays.SetAccountStatementDays(ctx, usecase.SetAccountStatementDaysInput{ID: b.cash.ID, ClosingDay: new(9)}))
	bought := func(date, amount string) string {
		t.Helper()
		args := map[string]any{"date": date, "lines": []map[string]any{{"category": "午餐", "amount": amount}}}
		var got recorded
		b.ok("record_expense", expense(args), &got)
		b.confirm(got.Draft.ID)
		return got.Draft.ID
	}
	late := bought("2026-10-09", "90") // on the closing day; the bank posted it the day after
	bought("2026-10-12", "30")
	near := bought("2026-10-15", "205")
	twice := bought("2026-10-20", "500")
	bought("2026-10-20", "500")
	moved := func(date, from, to, amount string, fees any) {
		t.Helper()
		var got recorded
		b.ok("record_transfer", asked(map[string]any{"date": date, "from_account": from, "to_account": to, "currency": "TWD", "amount": amount, "fees": fees}), &got)
		b.confirm(got.Draft.ID)
	}
	moved("2026-10-22", "國泰Cube 信用卡", "國泰銀行", "1000", fee("國泰Cube 信用卡", "TWD", "15")) // billed apart
	moved("2026-10-25", "國泰Cube 信用卡", "國泰銀行", "2000", fee("國泰Cube 信用卡", "TWD", "30")) // billed as one
	moved("2026-10-26", "國泰銀行", "國泰Cube 信用卡", "3000", nil)
	next := bought("2026-11-08", "77")
	var draft recorded
	b.ok("record_expense", expense(map[string]any{"date": "2026-10-28", "lines": []map[string]any{{"category": "午餐", "amount": "64"}}}), &draft)

	lines := []map[string]any{
		line("昨天的 2026-10-09 -90 2026-10-10"),
		line("車票 2026-10-12 -30 2026-10-13"), line("車票二 2026-10-12 -30 2026-10-13"),
		line("晚餐 2026-10-15 -200"),
		line("鞋 2026-10-21 -500"),
		line("刷卡 2026-10-22 -1000"), line("手續費 2026-10-22 -15"),
		line("國外 2026-10-25 -2030"),
		line("繳款 2026-10-26 3000"),
		line("草稿 2026-10-28 -64"),
	}
	args := map[string]any{"account": "國泰Cube信用卡", "to": "2026-11-09", "lines": lines}
	var got compared
	b.ok("compare_statement", args, &got)

	if got.From != "2026-10-10" || got.Matched != 8 || got.Drafts != 1 || fmt.Sprint(got.Totals) != "[{TWD 3959 3000}]" {
		t.Errorf("compared %+v", got)
	}
	if len(got.Missing) != 2 || got.Missing[1].Line.Description != "晚餐" || len(got.Missing[0].Maybe) != 0 ||
		len(got.Missing[1].Maybe) != 1 || got.Missing[1].Maybe[0].Transaction.ID != near {
		t.Errorf("missing %+v, want one of the tickets, and the dinner that was recorded as 205", got.Missing)
	}
	if len(got.ToCheck) != 2 || got.ToCheck[0].Transaction.ID != late || !got.ToCheck[0].Other || got.ToCheck[0].PostedOn != "2026-10-10" ||
		got.ToCheck[1].DaysApart != 1 || got.ToCheck[1].Other {
		t.Errorf("to check %+v, want the one of the closing day and the shoes", got.ToCheck)
	}
	extra := map[string]string{}
	for _, e := range got.Extra {
		extra[e.Transaction.ID] = fmt.Sprint(e.Amount, " ", e.SameAs != "", " ", e.MayBeNext)
	}
	if len(extra) != 3 || extra[near] != "-205 false false" || extra[next] != "-77 false true" {
		t.Errorf("extra %v", extra)
	}
	if n := slices.IndexFunc(got.Extra, func(e unlisted) bool {
		return e.Amount == "-500"
	}); n < 0 || got.Extra[n].SameAs == "" || got.Extra[n].SameAs == got.Extra[n].Transaction.ID {
		t.Errorf("the shoes were recorded twice, as %s: %+v", twice, got.Extra)
	}

	// The bank's day moves it to this statement, and the missing one is found once noted.
	var set struct{ Set int }
	b.ok("set_posting_dates", map[string]any{"transactions": []map[string]any{{"id": late, "posted_on": "2026-10-10"}}}, &set)
	b.ok("record_expense", expense(map[string]any{"date": "2026-10-12", "lines": []map[string]any{{"category": "午餐", "amount": "30"}}}), &struct{}{})
	var again compared
	b.ok("compare_statement", args, &again)
	if set.Set != 1 || len(again.Missing) != 1 || len(again.ToCheck) != 1 || again.Drafts != 2 {
		t.Errorf("then %+v", again)
	}
	// Told that it is on another statement, it is no longer this line, but named beside it.
	b.ok("set_posting_dates", map[string]any{"transactions": []map[string]any{{"id": late, "posted_on": "2026-12-01"}}}, &set)
	b.ok("compare_statement", args, &again)
	if len(again.Missing) != 2 || len(again.Missing[0].Maybe) != 1 || again.Missing[0].Maybe[0].Transaction.PostedOn != "2026-12-01" || again.Missing[0].Maybe[0].PostedOn != "" {
		t.Errorf("posted elsewhere: %+v", again)
	}

	b.refused("set_posting_dates", map[string]any{"transactions": []map[string]any{{"id": late, "posted_on": ""}, {"id": near, "posted_on": "2026-10-01"}}},
		"before the day", "The first 1 of them were set")
	b.refused("set_posting_dates", map[string]any{"transactions": []map[string]any{}}, "refused")
}

func TestAStatementOfAnotherAccountAndOnesThatCannotBe(t *testing.T) {
	b := newBooksOfAllKinds(t)
	made(b.ledger.CreateAccount.CreateAccount(context.Background(), usecase.CreateAccountInput{Name: "國泰Cube", Kind: "card", ClosingDay: new(9)}))
	var got compared
	args := func(changes map[string]any) map[string]any {
		a := map[string]any{"account": "國泰銀行", "from": "2026-10-01", "to": "2026-10-31", "lines": []map[string]any{line("a 2026-10-05 -10")}}
		for k, v := range changes {
			a[k] = v
		}
		return a
	}
	b.ok("compare_statement", args(nil), &got)
	if got.Matched != 0 || len(got.Missing) != 1 || len(got.Extra) != 0 {
		t.Errorf("an empty account: %+v", got)
	}
	// A line of long ago is found by the day it was posted.
	var paid recorded
	b.ok("record_income", asked(map[string]any{"date": "2026-10-20", "account": "國泰銀行", "currency": "TWD", "lines": []map[string]any{{"category": "薪水", "amount": "10"}}}), &paid)
	b.ok("compare_statement", args(map[string]any{"lines": []map[string]any{line("a 2026-05-01 10 2026-10-20")}}), &got)
	if got.Matched != 1 || len(got.ToCheck) != 1 || len(got.Extra) != 0 {
		t.Errorf("by the day it was posted: %+v", got)
	}
	for want, changes := range map[string]map[string]any{
		"closes on 2026-11-09":    {"account": "國泰Cube", "from": "", "to": "2026-11-10"},
		"no closing day":          {"from": ""},
		"has no lines":            {"lines": []map[string]any{}},
		"line 1 is zero":          {"lines": []map[string]any{line("a 2026-10-05 0")}},
		"after the last day":      {"lines": []map[string]any{line("a 2026-11-05 -10")}},
		"long before":             {"lines": []map[string]any{line("a 2025-10-05 -10")}},
		"was posted on":           {"lines": []map[string]any{line("a 2026-10-05 -10 2025-10-06")}},
		"before its start":        {"from": "2026-11-01"},
		"longer than":             {"from": "2024-01-01"},
		`called "無"`:              {"account": "無"},
		"lines[0].amount must":    {"lines": []map[string]any{line("a 2026-10-05 1,000")}},
		"lines[0].posted_on must": {"lines": []map[string]any{line("a 2026-10-05 -10 10/06")}},
	} {
		b.refused("compare_statement", args(changes), want)
	}
}

// TestWhichTransactionALineIs has a card of its own for each case, which closes on the 9th.
// The ledger is written "name date amount", then the posting date or - and the currency,
// and "void", "draft" or "plan": periods of the amount on that day and on that of the next
// two months. The lines are those of the statement of November.
func TestWhichTransactionALineIs(t *testing.T) {
	b := newBooksOfAllKinds(t)
	ctx, l := context.Background(), b.ledger
	currencies := map[string]uuid.UUID{}
	for _, code := range []string{"TWD", "USD"} {
		var id uuid.UUID
		if err := b.pool.QueryRow(ctx, `SELECT id FROM fin_instrument WHERE code = $1`, code).Scan(&id); err != nil {
			t.Fatal(err)
		}
		currencies[code] = id
	}
	keys := 0
	for name, tt := range map[string]struct {
		ledger, lines []string
		want          string
		days          string // the first and the last, when it is not the statement of November
	}{
		"one of the statement before does not hide a missing one": {
			[]string{"before 2026-10-08 30", "a 2026-10-10 30"}, []string{"A 2026-10-10 -30 2026-10-10", "B 2026-10-12 -30 2026-10-12"},
			"matched 1; B missing, equal to A=a", "",
		},
		"one of the statement before is only a maybe": {
			[]string{"before 2026-10-08 30"}, []string{"A 2026-10-10 -30 2026-10-10"},
			"matched 0; A missing, maybe before posted 2026-10-10", "",
		},
		"one that was posted before is only a maybe": {
			[]string{"before 2026-10-08 30 2026-10-09"}, []string{"A 2026-10-10 -30 2026-10-11"},
			"matched 0; A missing, maybe before", "",
		},
		"one of this statement goes before one of the next": {
			[]string{"a 2026-11-08 30", "next 2026-11-10 30"}, []string{"A 2026-11-09 -30 2026-11-09"},
			"matched 1; A=a 1 apart", "",
		},
		"the day of the purchase goes before a near one": {
			[]string{"before 2026-10-09 30", "a 2026-10-10 30"}, []string{"A 2026-10-09 -30 2026-10-10"},
			"matched 1; A=before posted 2026-10-10; a extra like before", "",
		},
		"a line that has only the day it was posted": {
			[]string{"a 2026-10-05 88 2026-10-12"}, []string{"A 2026-10-12 -88"},
			"matched 1", "",
		},
		"one that the ledger posted here is not on it": {
			[]string{"a 2026-10-01 99 2026-10-12", "b 2026-10-20 50"}, []string{"B 2026-10-20 -50"},
			"matched 1; a extra", "",
		},
		"a purchase of long ago": {
			[]string{"a 2026-07-20 700"}, []string{"A 2026-07-20 -700 2026-10-20"},
			"matched 1; A=a posted 2026-10-20", "",
		},
		"an instalment dated by its purchase": {
			[]string{"p 2026-09-12 1000 - TWD plan"}, []string{"A 2026-09-12 -1000 2026-10-12"},
			"matched 1", "",
		},
		"an instalment that differs a little": {
			[]string{"p 2026-09-12 1000 - TWD plan"}, []string{"A 2026-05-12 -1001 2026-11-01"},
			"matched 0; A missing, maybe p2; p2 extra", "",
		},
		"a purchase in another currency": {
			[]string{"a 2026-10-12 100 - USD"}, []string{"A 2026-10-12 -3310"},
			"matched 0; A missing, maybe a; a extra", "",
		},
		"a void one is none": {
			[]string{"a 2026-10-12 30 - TWD void"}, []string{"A 2026-10-12 -30"},
			"matched 0; A missing", "",
		},
		"more than a tenth is another": {
			[]string{"a 2026-10-12 30"}, []string{"A 2026-10-12 -34"},
			"matched 0; A missing; a extra", "",
		},
		"the same amount days later is no duplicate": {
			[]string{"a 2026-10-12 30", "b 2026-10-16 30"}, []string{"A 2026-10-12 -30"},
			"matched 1; b extra", "",
		},
		"and is one a day later": {
			[]string{"a 2026-10-12 30", "b 2026-10-13 30"}, []string{"A 2026-10-12 -30"},
			"matched 1; b extra like a", "",
		},
		"another day than that of the purchase is always told": {
			[]string{"a 2026-11-09 30"}, []string{"A 2026-11-07 -30 2026-11-09"},
			"matched 1; A=a 2 apart", "",
		},
		"the day of the purchase goes before the day it was posted": {
			[]string{"a 2026-10-10 30", "b 2026-10-12 30"}, []string{"A 2026-10-10 -30 2026-10-12"},
			"matched 1; b extra like a", "",
		},
		"an old purchase is an instalment before it is another purchase": {
			[]string{"p 2026-09-12 1000 - TWD plan", "x 2026-10-13 1000"}, []string{"A 2026-05-12 -1000 2026-10-13"},
			"matched 1; A=p2 1 apart; x extra like p2", "",
		},
		"a new purchase is no instalment when there is another": {
			[]string{"p 2026-09-12 1000 - TWD plan", "x 2026-10-10 1000"}, []string{"A 2026-10-11 -1000 2026-10-12"},
			"matched 1; A=x 1 apart; p2 extra like x", "",
		},
		"a new purchase that only an instalment can be is told": {
			[]string{"p 2026-09-12 1000 - TWD plan"}, []string{"A 2026-10-11 -1000 2026-10-12"},
			"matched 1; A=p2 1 apart", "",
		},
		"a first instalment that was posted late": {
			[]string{"p 2026-10-12 1000 - TWD plan"}, []string{"A 2026-10-13 -1000 2026-10-16"},
			"matched 1; A=p1 1 apart", "",
		},
		"an instalment of another statement is not this one": {
			[]string{"p 2026-09-12 1000 - TWD plan"}, []string{"A 2026-09-12 -1000 2026-10-20"},
			"matched 0; A missing, maybe p2; p2 extra", "",
		},
		"the posting dates go before a near day": {
			[]string{"a 2026-10-05 88 2026-10-12", "b 2026-10-13 88"}, []string{"A 2026-10-12 -88"},
			"matched 1; b extra", "",
		},
		"a day near the purchase goes before one near the posting": {
			[]string{"a 2026-10-12 30", "b 2026-10-16 30"}, []string{"A 2026-10-11 -30 2026-10-17"},
			"matched 1; A=a 1 apart; b extra", "",
		},
		"near the posting is the last": {
			[]string{"a 2026-10-16 30"}, []string{"A 2026-10-11 -30 2026-10-17"},
			"matched 1; A=a 5 apart", "",
		},
		"instalments of the same amount": {
			[]string{"p 2026-09-12 1000 - TWD plan"}, []string{"PHONE 2026-08-12 -1000 2026-10-12", "TV 2026-06-12 -1000 2026-10-12"},
			"matched 1; PHONE missing, equal to TV=p2", "",
		},
		"the same amount another week is not equal": {
			[]string{"a 2026-10-12 30"}, []string{"A 2026-10-12 -30", "B 2026-10-20 -30"},
			"matched 1; B missing", "",
		},
		"a line of before that has one day": {
			[]string{"a 2026-10-09 30"}, []string{"A 2026-10-09 -30"},
			"matched 1; A=a posted ", "",
		},
		"near the posting date with another amount": {
			[]string{"a 2026-10-20 100"}, []string{"A 2026-10-01 -101 2026-10-20"},
			"matched 0; A missing, maybe a; a extra", "",
		},
		"what it is worth counts for a line in TWD only": {
			[]string{"a 2026-10-12 100 - USD"}, []string{"A 2026-10-12 -3200 2026-10-12 USDT"},
			"matched 0; A missing; a extra", "",
		},
		"some days of one statement": {
			[]string{"a 2026-10-14 30"}, []string{"A 2026-10-14 -30 2026-10-15"},
			"matched 1", "2026-10-15 2026-10-20",
		},
		"and one before them": {
			[]string{"a 2026-10-14 30"}, []string{"A 2026-10-15 -30 2026-10-15"},
			"matched 0; A missing, maybe a", "2026-10-15 2026-10-20",
		},
		"an instalment cannot be given a posting date": {
			[]string{"p 2026-10-09 1000 - TWD plan"}, []string{"A 2026-08-01 -1000 2026-11-10"},
			"matched 1; A=p2 1 apart posted ", "2026-10-20 2026-11-20",
		},
		"nor a posting date of before the purchase": {
			[]string{"a 2026-11-11 30"}, []string{"A 2026-11-09 -30 2026-11-09"},
			"matched 1; A=a 2 apart posted ", "2026-10-20 2026-11-20",
		},
		"a draft": {
			[]string{"a 2026-10-12 30 - TWD draft"}, []string{"A 2026-10-12 -30"},
			"matched 1", "",
		},
	} {
		t.Run(name, func(t *testing.T) {
			b.t = t
			card := made(l.CreateAccount.CreateAccount(ctx, usecase.CreateAccountInput{Name: name, Kind: "card", ClosingDay: new(9)}))
			names := map[string]string{}
			for _, row := range tt.ledger {
				f := append(strings.Fields(row), "-", "TWD", "confirmed")
				if n := len(strings.Fields(row)); n > 3 {
					f = append(strings.Fields(row), []string{"-", "TWD", "confirmed"}[n-3:]...)
				}
				keys++
				on := made(time.Parse(time.DateOnly, f[1]))
				in := usecase.RecordExpenseInput{
					RecordDetails: usecase.RecordDetails{IdempotencyKey: fmt.Sprintf("statement:%08d", keys), OccurredOn: on, NoProject: true},
					AccountID:     &card.ID, InstrumentID: currencies[f[4]], Lines: []usecase.CategoryLine{{CategoryID: b.lunch.ID, Amount: dec(f[2])}},
				}
				if f[3] != "-" {
					in.PostedOn = new(made(time.Parse(time.DateOnly, f[3])))
				}
				if f[4] == "USD" {
					in.Lines[0].BaseAmount = new(in.Lines[0].Amount.Mul(dec("32")))
				}
				if f[5] == "plan" {
					in.Instalments = &usecase.InstalmentSchedule{}
					for m := range 3 {
						in.Instalments.Periods = append(in.Instalments.Periods, usecase.InstalmentPeriod{DueOn: on.AddDate(0, m, 0), Principal: dec(f[2])})
					}
					in.Lines[0].Amount = in.Lines[0].Amount.Mul(dec("3"))
				}
				id := made(l.RecordExpense.RecordExpense(ctx, in)).Transaction.ID
				names[id.String()] = f[0]
				if f[5] == "draft" {
					continue
				}
				made(l.Confirm.ConfirmTransactions(ctx, usecase.ConfirmTransactionsInput{IDs: []uuid.UUID{id}}))
				switch f[5] {
				case "void":
					made(l.Void.VoidTransaction(ctx, id))
				case "plan":
					for _, p := range made(l.ListTransactions.ListTransactions(ctx, usecase.ListTransactionsInput{PlanID: &id})).Transactions {
						names[p.ID.String()] = fmt.Sprint(f[0], *p.PlanSeq)
					}
				}
			}
			var lines []map[string]any
			for _, text := range tt.lines {
				lines = append(lines, line(text))
			}
			from, to := "", "2026-11-09"
			if days := strings.Fields(tt.days); len(days) == 2 {
				from, to = days[0], days[1]
			}
			var got compared
			b.ok("compare_statement", map[string]any{"account": name, "from": from, "to": to, "lines": lines}, &got)

			say := []string{fmt.Sprint("matched ", got.Matched)}
			for _, c := range got.ToCheck {
				s := c.Line.Description + "=" + names[c.Transaction.ID]
				if c.DaysApart > 0 {
					s += fmt.Sprintf(" %d apart", c.DaysApart)
				}
				if c.Other {
					s += " posted " + c.PostedOn
				}
				say = append(say, s)
			}
			for _, m := range got.Missing {
				s := m.Line.Description + " missing"
				for _, c := range m.Maybe {
					s += ", maybe " + names[c.Transaction.ID]
					if c.PostedOn != "" {
						s += " posted " + c.PostedOn
					}
				}
				for _, e := range m.Equal {
					s += ", equal to " + e.Line.Description + "=" + names[e.Transaction.ID]
				}
				say = append(say, s)
			}
			for _, e := range got.Extra {
				s := names[e.Transaction.ID] + " extra"
				if e.SameAs != "" {
					s += " like " + names[e.SameAs]
				}
				say = append(say, s)
			}
			if s := strings.Join(say, "; "); s != tt.want {
				t.Errorf("got  %s\nwant %s", s, tt.want)
			}
		})
	}
	b.t = t
}

// TestALongStatement reads more transactions than a page of the ledger has.
func TestALongStatement(t *testing.T) {
	b := newBooks(t)
	ctx, l := context.Background(), b.ledger
	var lines []map[string]any
	for i := range usecase.MaxListLimit + 5 {
		made(l.RecordExpense.RecordExpense(ctx, usecase.RecordExpenseInput{
			RecordDetails: usecase.RecordDetails{IdempotencyKey: fmt.Sprintf("statement:%08d", i), OccurredOn: day.AddDate(0, 0, -i%20), NoProject: true},
			AccountID:     &b.cash.ID, InstrumentID: uuid.MustParse("00000000-0000-7000-8000-000000000001"),
			Lines: []usecase.CategoryLine{{CategoryID: b.lunch.ID, Amount: dec(fmt.Sprint(i%7 + 1))}},
		}))
		lines = append(lines, line(fmt.Sprintf("a %s -%d", day.AddDate(0, 0, -i%20).Format(time.DateOnly), i%7+1)))
	}
	var got compared
	b.ok("compare_statement", map[string]any{"account": "國泰Cube 信用卡", "from": "2026-10-20", "to": "2026-11-14", "lines": lines}, &got)
	if got.Matched != len(lines) || len(got.Missing)+len(got.Extra)+len(got.ToCheck) != 0 {
		t.Errorf("%d of %d matched, %d missing, %d extra, %d to check", got.Matched, len(lines), len(got.Missing), len(got.Extra), len(got.ToCheck))
	}
}

// TestALineOfAnExchangeAndOfATransferInParts: a transaction may move an account in two
// currencies, and in parts that are billed apart.
func TestALineOfAnExchangeAndOfATransferInParts(t *testing.T) {
	b := newBooksOfAllKinds(t)
	compare := func(from, to string, lines ...string) string {
		t.Helper()
		var ls []map[string]any
		for _, text := range lines {
			ls = append(ls, line(text))
		}
		var got compared
		b.ok("compare_statement", map[string]any{"account": "國泰銀行", "from": from, "to": to, "lines": ls}, &got)
		s := fmt.Sprintf("matched %d, missing %d, extra", got.Matched, len(got.Missing))
		for _, m := range got.Missing {
			s += fmt.Sprintf(" maybe %d", len(m.Maybe))
		}
		for _, e := range got.Extra {
			s += " " + e.Amount
		}
		return s
	}
	b.ok("record_exchange", asked(map[string]any{
		"date": "2026-10-20", "from_account": "國泰銀行", "from_currency": "TWD", "from_amount": "3200", "to_account": "國泰銀行", "to_currency": "USD", "to_amount": "100",
	}), &struct{}{})
	b.ok("record_transfer", asked(map[string]any{
		"date": "2026-10-08", "from_account": "國泰銀行", "to_account": "海妖", "currency": "TWD", "amount": "1000", "fees": fee("國泰銀行", "TWD", "150"),
	}), &struct{}{})
	for want, got := range map[string]string{
		"matched 1, missing 0, extra 100":             compare("2026-10-19", "2026-10-21", "a 2026-10-20 -3200"),
		"matched 2, missing 0, extra":                 compare("2026-10-19", "2026-10-21", "a 2026-10-20 -3200", "b 2026-10-20 100 2026-10-20 USD"),
		"matched 0, missing 2, extra maybe 1 maybe 1": compare("2026-10-10", "2026-10-12", "a 2026-10-10 -1000", "b 2026-10-10 -150"),
		"matched 1, missing 0, extra -150":            compare("2026-10-07", "2026-10-09", "a 2026-10-08 -1000"),
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
