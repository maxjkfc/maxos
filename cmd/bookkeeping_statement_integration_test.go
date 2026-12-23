package cmd_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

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
		Close []toolTransaction `json:"maybe_with_another_amount"`
	} `json:"not_recorded"`
	Extra []unlisted `json:"not_on_statement"`
}

type unlisted struct {
	Transaction toolTransaction
	Amount      string
	SameAs      string `json:"maybe_duplicate_of"`
	MayBeNext   bool   `json:"maybe_on_next_statement"`
}

// line is a line of a statement: "description date amount", and the day it was posted.
func line(text string) map[string]any {
	f := strings.Fields(text)
	l := map[string]any{"description": f[0], "date": f[1], "amount": f[2], "currency": "TWD"}
	if len(f) > 3 {
		l["posted_on"] = f[3]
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
	if len(got.Missing) != 2 || got.Missing[1].Line.Description != "晚餐" || len(got.Missing[0].Close) != 0 ||
		len(got.Missing[1].Close) != 1 || got.Missing[1].Close[0].ID != near {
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
	// Told that it is on another statement, it is still not missing.
	b.ok("set_posting_dates", map[string]any{"transactions": []map[string]any{{"id": late, "posted_on": "2026-12-01"}}}, &set)
	b.ok("compare_statement", args, &again)
	if len(again.Missing) != 1 || len(again.ToCheck) != 2 || again.ToCheck[0].PostedOn != "2026-10-10" {
		t.Errorf("posted elsewhere: %+v", again)
	}

	b.refused("set_posting_dates", map[string]any{"transactions": []map[string]any{{"id": late, "posted_on": ""}, {"id": near, "posted_on": "2026-10-01"}}},
		"before the day", "The first 1 of them were set")
	b.refused("set_posting_dates", map[string]any{"transactions": []map[string]any{}}, "refused")
}

func TestAStatementOfAnotherAccountAndOnesThatCannotBe(t *testing.T) {
	b := newBooksOfAllKinds(t)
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
	// An instalment is on the statement by the day of its purchase, long ago, and the day it was posted.
	var paid recorded
	b.ok("record_income", asked(map[string]any{"date": "2026-10-20", "account": "國泰銀行", "currency": "TWD", "lines": []map[string]any{{"category": "薪水", "amount": "10"}}}), &paid)
	b.ok("compare_statement", args(map[string]any{"lines": []map[string]any{line("a 2026-05-01 10 2026-10-20")}}), &got)
	if got.Matched != 1 || len(got.ToCheck) != 0 || len(got.Extra) != 0 {
		t.Errorf("by the day it was posted: %+v", got)
	}
	for want, changes := range map[string]map[string]any{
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
