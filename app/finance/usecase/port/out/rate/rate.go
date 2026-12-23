// Package rate declares where the finance use cases get exchange rates from.
package rate

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

// ErrNotFound is returned when the source has no rate for the currency on or before
// the day.
var ErrNotFound = errors.New("no exchange rate")

// Rate is what one unit of a currency was worth in the base currency on a day.
type Rate struct {
	Value decimal.Decimal
	// On is the day the rate is of, at midnight UTC: the day asked for, or the last
	// day before it that has a rate.
	On time.Time
}

// Source gives the rates of currencies in the base currency (TWD).
type Source interface {
	// Rate returns the rate of the currency, by its ISO code, on the day or, when
	// that day has none, on the last day before it that does.
	Rate(ctx context.Context, currency string, day time.Time) (Rate, error)
}
