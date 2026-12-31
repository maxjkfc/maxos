package model

import "github.com/google/uuid"

// UseDays is how many days back the use of the accounts and the categories is counted:
// long enough for what is paid once a month to count, short enough for a card that was
// put away to fall behind.
const UseDays = 90

// Use is how many transactions moved each account and were of each category.
type Use struct {
	Accounts   map[uuid.UUID]int
	Categories map[uuid.UUID]int
}
