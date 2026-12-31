package web

import (
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// seqID is the id of the n-th thing of a test: it has no meaning but to be the
// same every time and to differ from the others.
func seqID(n int) uuid.UUID {
	return uuid.MustParse(fmt.Sprintf("00000000-0000-7000-8000-%012d", n))
}

// accountPosting is a posting to an account.
func accountPosting(seq int, account, instrument uuid.UUID, quantity string) usecase.Posting {
	return usecase.Posting{Seq: seq, Book: "account", AccountID: &account, InstrumentID: instrument, Quantity: dec(quantity)}
}

// expensePosting is an expense of a category, with its amount in the base currency.
func expensePosting(seq int, category, instrument uuid.UUID, quantity, base string) usecase.Posting {
	b := dec(base)
	return usecase.Posting{Seq: seq, Book: "expense", CategoryID: &category, InstrumentID: instrument, Quantity: dec(quantity), BaseAmount: &b}
}

// dealingPosting is a posting of a dealing with a party.
func dealingPosting(seq int, party, instrument uuid.UUID, quantity string) usecase.Posting {
	return usecase.Posting{Seq: seq, Book: "dealing", PartyID: &party, InstrumentID: instrument, Quantity: dec(quantity)}
}

// transaction is a transaction of the kind and the status that happened on a day, a
// confirmed one when the status is not said otherwise by the test.
func transaction(id uuid.UUID, kind, status string, on time.Time, postings ...usecase.Posting) usecase.Transaction {
	t := usecase.Transaction{
		ID:         id,
		Kind:       kind,
		Status:     status,
		OccurredOn: on,
		Postings:   postings,
		CreatedAt:  time.Date(2026, time.November, 1, 3, 4, 0, 0, time.UTC),
	}
	if status == "confirmed" || status == "void" {
		t.ConfirmedAt = new(time.Date(2026, time.November, 2, 5, 6, 0, 0, time.UTC))
	}
	if status == "void" {
		t.VoidedAt = new(time.Date(2026, time.November, 3, 7, 8, 0, 0, time.UTC))
	}
	return t
}

// lunchTransaction is an expense of lunch paid from the account.
func lunchTransaction(n int, on time.Time, account uuid.UUID, amount string) usecase.Transaction {
	t := transaction(seqID(n), "expense", "confirmed", on,
		accountPosting(1, account, twd, "-"+amount),
		expensePosting(2, lunch, twd, amount, amount),
	)
	t.Description = fmt.Sprintf("午餐 %d", n)
	return t
}

// monthsEndingNow is the twelve months that end with November 2026 (the month of the fake's today), each
// with what was spent in it as the use case would say it.
func monthsEndingNow(totals ...string) usecase.GetSpendingTrendOutput {
	var months []usecase.MonthSpending
	for i, total := range totals {
		months = append(months, usecase.MonthSpending{Month: date(2025, time.December, 1).AddDate(0, i, 0), Total: dec(total)})
	}
	return usecase.GetSpendingTrendOutput{Months: months}
}

// A year of spending, the last month being this one.
var aYear = []string{"31200", "28400", "35100", "29800", "41500", "38200", "33900", "36700", "30100", "44800", "39600", "42350"}

// spentThisMonth is what was spent this month as GetSpending says it: the largest category first, and the
// total the categories add up to.
func spentThisMonth() usecase.GetSpendingOutput {
	return usecase.GetSpendingOutput{
		Total: dec("42350"),
		TopLevel: []usecase.TopLevelSpending{
			{CategoryID: rent, Total: dec("22000"), Own: dec("22000")},
			{CategoryID: food, Total: dec("15200"), Own: dec("12000"), Children: []usecase.CategorySpending{{CategoryID: lunch, Amount: dec("3200")}}},
			{CategoryID: fees, Total: dec("5150"), Own: dec("5150")},
		},
	}
}
