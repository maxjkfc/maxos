package rate

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
)

const (
	// freshFor is how long prices are used before they are asked for again: only those of
	// today change.
	freshFor = time.Hour
	// failedFor is how long a source that failed is left alone, so that not every page waits
	// for it to fail again.
	failedFor = time.Minute
)

// Cached keeps what a history answered, in memory, for each instrument. When the source fails
// it answers with what it has, which may lack the last days: a price says what day it is of.
// A source that gives prices together with its failure, as Kept does, adds the days that the
// memory lacks, and is asked again as soon as any other that failed.
type Cached struct {
	source rate.History
	now    func() time.Time
	logger *slog.Logger
	fresh  time.Duration
	// honest is whether a failure is told even when there are prices from before.
	honest bool

	mu      sync.Mutex
	entries map[rate.Instrument]*entry
}

type entry struct {
	mu       sync.Mutex // held while the source is asked, so that it is asked once
	from, to time.Time
	prices   []rate.Rate
	err      error
	until    time.Time
}

var _ rate.History = (*Cached)(nil)

// NewCached returns the history with a memory. now is the time it is,
// and the logger is told of the failures, which the answers do not show.
func NewCached(source rate.History, now func() time.Time, logger *slog.Logger) *Cached {
	return &Cached{source: source, now: now, logger: logger, fresh: freshFor, entries: make(map[rate.Instrument]*entry)}
}

// NewShared returns the history for another that is remembered itself, and that asks for the same
// thing many times at once: it is asked once, and forgets soon. A failure is told, for what is
// worked out of prices that lack days must not be remembered as if it had them all.
func NewShared(source rate.History, now func() time.Time, logger *slog.Logger) *Cached {
	c := NewCached(source, now, logger)
	c.fresh, c.honest = failedFor, true
	return c
}

// Prices answers from memory when it has the days and they are fresh.
func (c *Cached) Prices(ctx context.Context, i rate.Instrument, from, to time.Time) ([]rate.Rate, error) {
	c.mu.Lock()
	e := c.entries[i]
	if e == nil {
		e = &entry{}
		c.entries[i] = e
	}
	c.mu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	known := !e.until.IsZero() && !from.Before(e.from) && !to.After(e.to)
	if !known || c.now().After(e.until) {
		e.ask(ctx, c, i, from, to)
	}
	if e.err != nil && (c.honest || len(e.prices) == 0) {
		return nil, e.err
	}
	var out []rate.Rate
	for _, p := range e.prices {
		if !p.On.Before(from) && !p.On.After(to) {
			out = append(out, p)
		}
	}
	return out, nil
}

// ask asks the source for the days, and for those it had, so that what is known only grows.
func (e *entry) ask(ctx context.Context, c *Cached, i rate.Instrument, from, to time.Time) {
	if !e.until.IsZero() {
		if e.from.Before(from) {
			from = e.from
		}
		if e.to.After(to) {
			to = e.to
		}
	}
	prices, err := c.source.Prices(ctx, i, from, to)
	if ctx.Err() != nil {
		// The caller went away, which says nothing of the source.
		if e.until.IsZero() {
			e.err = err
		}
		return
	}
	e.from, e.to, e.err = from, to, err
	if err != nil {
		// An instrument that never had a source is no news; one that had prices kept has lost it.
		if !errors.Is(err, rate.ErrNoSource) || len(prices) > 0 {
			c.logger.WarnContext(ctx, "prices are not to be had", "instrument", i.Code, "err", err)
		}
		e.prices = mergeDays(e.prices, prices)
		e.until = c.now().Add(failedFor)
		return
	}
	e.prices, e.until = prices, c.now().Add(c.fresh)
}
