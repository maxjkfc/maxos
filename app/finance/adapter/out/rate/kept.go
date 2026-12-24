package rate

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
)

// Store keeps the prices that a history gave, by the code of the instrument, so that they can
// be had again when it no longer gives them.
type Store interface {
	// Keep stores the prices, each in place of that of the same day. An instrument that
	// there is none of by that code keeps nothing.
	Keep(ctx context.Context, code string, prices []rate.Rate) error
	// Kept returns what was stored of the days from the first to the last, both included,
	// oldest first.
	Kept(ctx context.Context, code string, from, to time.Time) ([]rate.Rate, error)
}

// Kept is a history that keeps what its source answers in a store, so that the prices of days
// gone by outlive a source that stops answering, or that no longer has them.
//
// What the source answers is kept, and given with the days that were kept before and that it
// did not answer for. When the source fails, what was kept of the days is given together with
// the failure: the prices are what there is, and the error says that they may lack the last
// days, and that the source is to be asked again. Cached knows to use both.
type Kept struct {
	source rate.History
	store  Store
	logger *slog.Logger
}

var _ rate.History = (*Kept)(nil)

// NewKept returns the history. The logger is told when the store fails, which the answers do
// not show.
func NewKept(source rate.History, store Store, logger *slog.Logger) *Kept {
	return &Kept{source: source, store: store, logger: logger}
}

// Prices asks the source. With an error it may still return prices: those that were kept.
func (k *Kept) Prices(ctx context.Context, i rate.Instrument, from, to time.Time) ([]rate.Rate, error) {
	if i.Adjusted {
		// They are not what a unit was worth, and change with every dividend: nothing of them is kept.
		return k.source.Prices(ctx, i, from, to)
	}
	prices, err := k.source.Prices(ctx, i, from, to)
	if ctx.Err() != nil {
		return nil, err // the caller went away, which says nothing of the source
	}
	if err == nil {
		if keepErr := k.store.Keep(ctx, i.Code, prices); keepErr != nil && ctx.Err() == nil {
			k.logger.WarnContext(ctx, "prices are not kept", "instrument", i.Code, "err", keepErr)
		}
	}
	kept, keptErr := k.store.Kept(ctx, i.Code, from, to)
	if keptErr != nil {
		if ctx.Err() == nil {
			k.logger.WarnContext(ctx, "kept prices are not to be read", "instrument", i.Code, "err", keptErr)
		}
		return prices, err
	}
	return mergeDays(prices, kept), err
}

// mergeDays returns the prices of both, oldest first; of a day that both have, the first's.
// Both are oldest first.
func mergeDays(first, second []rate.Rate) []rate.Rate {
	if len(second) == 0 {
		return first
	}
	if len(first) == 0 {
		return second
	}
	out := make([]rate.Rate, 0, len(first)+len(second))
	for len(first) > 0 && len(second) > 0 {
		switch c := first[0].On.Compare(second[0].On); {
		case c < 0:
			out, first = append(out, first[0]), first[1:]
		case c > 0:
			out, second = append(out, second[0]), second[1:]
		default:
			out, first, second = append(out, first[0]), first[1:], second[1:]
		}
	}
	return slices.Concat(out, first, second)
}

// reading is a store that keeps nothing: for a program whose connection to the database may
// only read.
type reading struct{ Store }

// Reading returns the store without its writing.
func Reading(store Store) Store { return reading{store} }

func (reading) Keep(context.Context, string, []rate.Rate) error { return nil }
