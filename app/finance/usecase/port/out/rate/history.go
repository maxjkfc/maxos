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
//
// Adjusted asks, of a stock or a fund, for prices that the splits and the dividends since are
// taken out of: what a unit of today, with its dividends put back in, was worth then. They say
// how much it grew from one day to another, and value nothing that is recorded, which is of
// the units and the prices of its day. They are not kept, and are an error when the source
// has none.
type Instrument struct {
	Code       string
	Kind       string
	IsCurrency bool
	Adjusted   bool
}

// History gives what one unit of an instrument was worth in the base currency (TWD).
type History interface {
	// Prices returns the prices of the days from the first to the last, both included, oldest
	// first. A day that has none, such as a Sunday, is not in it. The price of today may be
	// that of now. The error is ErrNoSource for an instrument that no source has.
	Prices(ctx context.Context, instrument Instrument, from, to time.Time) ([]Rate, error)
}
