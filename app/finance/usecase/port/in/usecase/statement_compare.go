package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// ErrStatementUnusable is returned for a statement that cannot be compared as it was
// given; the error that wraps it says what is wrong.
var ErrStatementUnusable = errors.New("the statement cannot be compared")

const (
	// MaxComparedLines is the most lines CompareStatement takes.
	MaxComparedLines = 500
	// MaxComparedDays is the longest statement CompareStatement takes.
	MaxComparedDays = 366
	// MatchDays is how many days a line and the transaction it is may be apart.
	MatchDays = 3
)

// CompareStatement compares the lines of a statement that an institution sent, of a card
// or of any other account, with what the ledger has, and changes nothing. A line is a
// transaction when both move the same amount of the same currency on the account, and each
// is only one of the other: of two equal lines with one transaction, one is missing. A
// transaction that the ledger has on this statement may be MatchDays apart from its line;
// one that it does not has to be of the same day. When a transaction moves the account
// more than once, as a transfer and its fee do, the statement may have the sum or each.
// Drafts count, so that what was missing is not once it is noted; void transactions do
// not.
type CompareStatement interface {
	CompareStatement(ctx context.Context, in CompareStatementInput) (StatementComparison, error)
}

// CompareStatementInput is a statement as it was read.
type CompareStatementInput struct {
	Account string
	// From and To are the first and the last day of the statement. From may be nil for a
	// card with a closing day when To is a closing date of it.
	From *time.Time
	To   time.Time
	// Lines are all of the statement.
	Lines []StatementLine
}

// StatementLine is one line of a statement.
type StatementLine struct {
	// OccurredOn is the day of the purchase, and PostedOn the day the institution put it
	// on the statement, when it says so.
	OccurredOn time.Time
	PostedOn   *time.Time
	// Amount is negative for what was charged and positive for what was paid in.
	Amount   decimal.Decimal
	Currency string
}

// StatementComparison is what a comparison found.
type StatementComparison struct {
	Account  string
	From, To time.Time
	// Totals are the sums of the lines, to check them against those the statement prints.
	Totals []StatementTotal
	// Matched is how many lines are in the ledger, and Drafts how many of them only as a
	// draft.
	Matched, Drafts int
	// Doubtful are the matched lines to look at.
	Doubtful []StatementMatch
	// Missing are the lines that are not in the ledger.
	Missing []MissingLine
	// Extra are the transactions of the days of the statement that are not on it.
	Extra []ExtraTransaction
}

// StatementTotal is the sum of the lines in one currency, both positive.
type StatementTotal struct {
	Currency         string
	Charges, Credits decimal.Decimal
}

// StatementMatch is a line whose transaction is on another day, or is on another
// statement as the ledger has it.
type StatementMatch struct {
	// Line is the index of the line.
	Line        int
	Transaction NamedTransaction
	DaysApart   int
	// OtherStatement is true when the ledger has it on another statement of the card, and
	// PostedOn is the posting date that puts it on this one, when the line tells it.
	OtherStatement bool
	PostedOn       *time.Time
}

// MissingLine is a line that is not in the ledger.
type MissingLine struct {
	Line int
	// Maybe are transactions that no line has and that may be it: with another amount, at
	// most a tenth apart, in another currency, or on another statement.
	Maybe []MaybeRecorded
	// Equal are the lines of the same amount, bought or posted about the same day, that are
	// in the ledger: any of them may be the one that is missing instead.
	Equal []EqualLine
}

// MaybeRecorded is a transaction that may be a line. PostedOn is the posting date that puts
// it on this statement, when it moves the amount of the line and has none.
type MaybeRecorded struct {
	Transaction NamedTransaction
	PostedOn    *time.Time
}

// EqualLine is a line and the transaction it was matched with.
type EqualLine struct {
	Line        int
	Transaction NamedTransaction
}

// ExtraTransaction is a transaction that is not on the statement.
type ExtraTransaction struct {
	Transaction NamedTransaction
	// Amount is what is not on it: all that the transaction moves on the account, or the
	// part that no line has.
	Amount   decimal.Decimal
	Currency string
	// SameAs is a transaction that is on the statement with the same amount about the same
	// day, of which this one may be a second record.
	SameAs *uuid.UUID
	// MayBeNext is true for one of the last days, which the next statement may have.
	MayBeNext bool
}

// SetPostingDates sets the posting date of transactions, those of an import too; see
// SetPostingDate. It stops at the first that is refused, and returns how many it set
// before; setting them again is safe.
type SetPostingDates interface {
	SetPostingDates(ctx context.Context, in []SetPostingDateInput) (int, error)
}
