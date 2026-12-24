package rate

import (
	"context"
	"errors"
	"time"
)

// ErrNoSource is returned for an instrument that no source has prices of.
var ErrNoSource = errors.New("no source of prices for the instrument")

// Instrument is what a price is asked of: a code, what kind of thing it is ("fiat", "crypto",
// "stock" or "fund"), and whether it is a currency.
type Instrument struct {
	Code       string
	Kind       string
	IsCurrency bool
}

// History gives what one unit of an instrument was worth in the base currency (TWD).
type History interface {
	// Prices returns the prices of the days from the first to the last, both included, oldest
	// first. A day that has none, such as a Sunday, is not in it. The price of today may be
	// that of now. The error is ErrNoSource for an instrument that no source has.
	Prices(ctx context.Context, instrument Instrument, from, to time.Time) ([]Rate, error)
}

// Store keeps the prices that a History gave, by the code of the instrument, so that they can
// be had again when it no longer gives them.
type Store interface {
	// Keep stores the prices, each in place of that of the same day. An instrument that
	// there is none of by that code keeps nothing.
	Keep(ctx context.Context, code string, prices []Rate) error
	// Kept returns what was stored of the days from the first to the last, both included,
	// oldest first.
	Kept(ctx context.Context, code string, from, to time.Time) ([]Rate, error)
}
