package model

import (
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

var taiwanCode = regexp.MustCompile(`^[0-9]{4,6}[A-Z]?$`)

// IsTaiwanCode reports whether the code is one of a security that is traded in Taiwan, such as
// 2330, 0050 or 00679B. Those of other markets have letters first, or a suffix.
func IsTaiwanCode(code string) bool { return taiwanCode.MatchString(code) }

// Dividends is the cash dividends that an instrument has paid, in the base currency.
type Dividends struct {
	InstrumentID uuid.UUID
	Amount       decimal.Decimal
	// First is the day of the first of them.
	First time.Time
}

// ShareChangeParams is the input of NewShareChange.
type ShareChangeParams struct {
	Header
	// Account holds the instrument, and must be in use.
	Account Account
	// Instrument is what there is more or less of. It must be in use, and not a currency.
	Instrument Instrument
	// Change is how much more the account holds, or less when it is negative.
	Change decimal.Decimal
}

// NewShareChange returns the draft of a change in how many shares an account holds that nobody
// paid for: a split, a stock dividend, or a reverse split when it is negative. Its postings are
//
//	account      +change   (instrument)
//	conversion   -change   (instrument)
func NewShareChange(p ShareChangeParams) (Transaction, error) {
	h, err := normalizeHeader(p.Header)
	if err != nil {
		return Transaction{}, err
	}
	if p.Instrument.IsCurrency {
		return Transaction{}, fmt.Errorf("%w: %s has no shares", ErrIsCurrency, p.Instrument.Code)
	}
	if err := checkAccount(p.Account); err != nil {
		return Transaction{}, err
	}
	if err := checkInstrument(p.Instrument); err != nil {
		return Transaction{}, err
	}
	if err := checkAmount(p.Instrument, p.Change.Abs()); err != nil {
		return Transaction{}, fmt.Errorf("change: %w", err)
	}
	return newTransaction(KindShareChange, h, []Posting{
		{Book: BookAccount, AccountID: new(p.Account.ID), InstrumentID: p.Instrument.ID, Quantity: p.Change},
		{Book: BookConversion, InstrumentID: p.Instrument.ID, Quantity: p.Change.Neg()},
	})
}

// checkShareChange checks a change of shares: an account posting and the conversion posting that
// mirrors it.
func (t Transaction) checkShareChange() error {
	books := t.booksOf()
	if len(books[BookAccount]) != 1 || len(books[BookConversion]) != 1 || len(t.Postings) != 2 {
		return fmt.Errorf("%w: a change of shares is one account posting and one conversion posting", ErrWrongPostings)
	}
	return nil
}
