// Package invoices declares what the finance use cases need of where the owner's invoices
// are kept: the invoices of a term, a page at a time. It is outside, and only read.
package invoices

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

// ErrKey is returned when the source refuses the key it is asked with: mistyped, run out
// or deleted. Asking again does not help until the key is another.
var ErrKey = errors.New("the source of the invoices refused the key")

// Invoice is an invoice as the source has it.
type Invoice struct {
	// Number is its number, as AB12345678: letters and digits, and not many.
	Number string
	// At is when it was issued.
	At time.Time
	// Amount is what was paid, in Currency, the three letters of it: of an invoice from
	// abroad, in the currency it was issued in. It has no more digits than an amount of
	// money has.
	Amount   decimal.Decimal
	Currency string
	// Seller is the name of who issued it.
	Seller string
	// Items are the names of what was bought; there may be none.
	Items []string
}

// Page is a page of the invoices of a term, and how many pages the term has. Unread is
// how many of the page the source had and could not be read as invoices: they are left
// out, and the rest of the page is there. A source of which nothing at all can be read
// is for the one who asks to tell from them.
type Page struct {
	Invoices []Invoice
	Pages    int
	Unread   int
}

// Source reads the invoices of the owner. A term is the two months invoices are drawn
// for, written as the year of the Republic and the second of the months: 11512 is
// November and December of 2026. Pages are counted from 1.
type Source interface {
	List(ctx context.Context, term string, page int) (Page, error)
}
