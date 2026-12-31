package model

import "github.com/google/uuid"

// UseDays is how many days back the use of the accounts and the categories is counted:
// long enough for what is paid once a month to count, short enough for a card that was
// put away to fall behind.
const UseDays = 90

// Use is how many transactions used each account and category, by id. An account is
// counted for what it was used for, since the one that pays the most is seldom the one
// that is paid into.
type Use struct {
	// Spending are the accounts of the expenses, and Earning those of the incomes.
	Spending, Earning map[uuid.UUID]int
	// From and To are the accounts the transfers took from and gave to.
	From, To map[uuid.UUID]int
	// Categories are those of the expenses and the incomes.
	Categories map[uuid.UUID]int
}

// NewUse is a use of nothing, to count into.
func NewUse() Use {
	return Use{
		Spending: make(map[uuid.UUID]int), Earning: make(map[uuid.UUID]int),
		From: make(map[uuid.UUID]int), To: make(map[uuid.UUID]int),
		Categories: make(map[uuid.UUID]int),
	}
}

// Count adds the times a kind of transaction used an account (which it added to or not)
// or a category. What is counted is what the transaction was of and not its fees, which
// whoever counts leaves out: of a transfer only the accounts count.
func (u Use) Count(kind Kind, account, category *uuid.UUID, adds bool, times int) {
	if category != nil && (kind == KindExpense || kind == KindIncome) {
		u.Categories[*category] += times
	}
	if account == nil {
		return
	}
	switch {
	case kind == KindExpense:
		u.Spending[*account] += times
	case kind == KindIncome:
		u.Earning[*account] += times
	case kind == KindTransfer && adds:
		u.To[*account] += times
	case kind == KindTransfer:
		u.From[*account] += times
	}
}
