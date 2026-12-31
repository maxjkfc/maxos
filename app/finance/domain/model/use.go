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
	// In is how many times each account was used in each instrument, whatever for.
	In map[uuid.UUID]map[uuid.UUID]int
}

// NewUse is a use of nothing, to count into.
func NewUse() Use {
	return Use{
		Spending: make(map[uuid.UUID]int), Earning: make(map[uuid.UUID]int),
		From: make(map[uuid.UUID]int), To: make(map[uuid.UUID]int),
		Categories: make(map[uuid.UUID]int),
		In:         make(map[uuid.UUID]map[uuid.UUID]int),
	}
}

// Usual is the instrument an account was used in the most times, of those that among
// says count (all of them when it is nil), and whether it was used in any. Of those used
// as often it is the base currency, or else the one of the least id, so that it is the
// same each time.
func (u Use) Usual(account uuid.UUID, among func(instrument uuid.UUID) bool) (uuid.UUID, bool) {
	var usual uuid.UUID
	most := 0
	for instrument, times := range u.In[account] {
		if among != nil && !among(instrument) {
			continue
		}
		better := times > most
		if times == most && usual != BaseCurrencyID {
			better = instrument == BaseCurrencyID || instrument.String() < usual.String()
		}
		if better {
			usual, most = instrument, times
		}
	}
	return usual, most > 0
}

// Count adds the times a kind of transaction used an account (which it added to or not)
// or a category. What is counted is what the transaction was of and not its fees, which
// whoever counts leaves out: of a transfer only the accounts count. The instrument is what
// the account was moved in.
func (u Use) Count(kind Kind, account, category *uuid.UUID, instrument uuid.UUID, adds bool, times int) {
	if category != nil && (kind == KindExpense || kind == KindIncome) {
		u.Categories[*category] += times
	}
	if account == nil {
		return
	}
	if u.In[*account] == nil {
		u.In[*account] = make(map[uuid.UUID]int)
	}
	u.In[*account][instrument] += times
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
