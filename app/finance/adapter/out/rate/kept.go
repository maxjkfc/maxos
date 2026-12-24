package rate

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
)

// Kept is a history that keeps what its source answers in a store, and answers from the store
// when the source fails. So the prices of days gone by outlive a source that stops answering,
// or that no longer has them. What the store has may lack the last days: a price says what day
// it is of.
type Kept struct {
	source rate.History
	store  rate.Store
	logger *slog.Logger
}

var _ rate.History = (*Kept)(nil)

// NewKept returns the history. The logger is told when the store answers for the source, and
// when the store itself fails, which the answers do not show.
func NewKept(source rate.History, store rate.Store, logger *slog.Logger) *Kept {
	return &Kept{source: source, store: store, logger: logger}
}

// Prices asks the source, and keeps what it says. A source that fails is answered for by what
// was kept of those days, when there is any; an instrument that no source has is not.
func (k *Kept) Prices(ctx context.Context, i rate.Instrument, from, to time.Time) ([]rate.Rate, error) {
	prices, err := k.source.Prices(ctx, i, from, to)
	switch {
	case err == nil:
		if err := k.store.Keep(ctx, i.Code, prices); err != nil && ctx.Err() == nil {
			k.logger.WarnContext(ctx, "prices are not kept", "instrument", i.Code, "err", err)
		}
		return prices, nil
	case errors.Is(err, rate.ErrNoSource) || ctx.Err() != nil:
		return nil, err
	}
	kept, keptErr := k.store.Kept(ctx, i.Code, from, to)
	if keptErr != nil {
		k.logger.WarnContext(ctx, "kept prices are not to be read", "instrument", i.Code, "err", keptErr)
		return nil, err
	}
	if len(kept) == 0 {
		return nil, err
	}
	k.logger.WarnContext(ctx, "prices are not to be had, so those that were kept are used", "instrument", i.Code, "err", err)
	return kept, nil
}
