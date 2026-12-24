package rate_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	adapter "github.com/maxjkfc/maxos/app/finance/adapter/out/rate"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
)

// sourceOf answers with those of its prices that are of the days asked for, or with the error.
type sourceOf struct {
	prices []rate.Rate
	err    error
	asked  int
}

func (s *sourceOf) Prices(_ context.Context, _ rate.Instrument, from, to time.Time) ([]rate.Rate, error) {
	s.asked++
	if s.err != nil {
		return nil, s.err
	}
	var out []rate.Rate
	for _, p := range s.prices {
		if !p.On.Before(from) && !p.On.After(to) {
			out = append(out, p)
		}
	}
	return out, nil
}

// shelf is a store in memory, by code and day, that can be made to fail.
type shelf struct {
	kept             map[string]map[time.Time]decimal.Decimal
	keepErr, keptErr error
}

func newShelf() *shelf { return &shelf{kept: map[string]map[time.Time]decimal.Decimal{}} }

func (s *shelf) Keep(_ context.Context, code string, prices []rate.Rate) error {
	if s.keepErr != nil {
		return s.keepErr
	}
	if s.kept[code] == nil {
		s.kept[code] = make(map[time.Time]decimal.Decimal)
	}
	for _, p := range prices {
		s.kept[code][p.On] = p.Value
	}
	return nil
}

func (s *shelf) Kept(_ context.Context, code string, from, to time.Time) ([]rate.Rate, error) {
	if s.keptErr != nil {
		return nil, s.keptErr
	}
	var out []rate.Rate
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		if v, ok := s.kept[code][d]; ok {
			out = append(out, rate.Rate{Value: v, On: d})
		}
	}
	return out, nil
}

func price(day, value string) rate.Rate {
	return rate.Rate{Value: decimal.RequireFromString(value), On: dayOf(day)}
}

var (
	bitcoin = rate.Instrument{Code: "BTC", Kind: "crypto"}
	errDown = errors.New("the source is down")
	quiet   = slog.New(slog.DiscardHandler)
)

func TestPricesThatWereKeptOutliveASourceThatNoLongerHasThem(t *testing.T) {
	ctx := context.Background()
	from, to := dayOf("2026-10-01"), dayOf("2026-10-31")
	source, store := &sourceOf{prices: []rate.Rate{price("2026-10-03", "100"), price("2026-10-04", "110")}}, newShelf()
	history := adapter.NewKept(source, store, quiet)
	answer := func(i rate.Instrument, from, to time.Time) (string, error) {
		got, err := history.Prices(ctx, i, from, to)
		return lines(got), err
	}
	if got, err := answer(bitcoin, from, to); err != nil || got != "10-03=100 10-04=110" {
		t.Fatalf("the source answers %q, %v", got, err)
	}

	// The source no longer has the 3rd, says the 4th again, and has a new day: the 3rd is still
	// answered, the 4th is what the source says now, and all are in their order.
	source.prices = []rate.Rate{price("2026-10-04", "111"), price("2026-10-06", "130")}
	if got, err := answer(bitcoin, from, to); err != nil || got != "10-03=100 10-04=111 10-06=130" {
		t.Errorf("a source with fewer days: %q, %v", got, err)
	}
	// One that answers with nothing is no different.
	source.prices = nil
	if got, err := answer(bitcoin, from, to); err != nil || got != "10-03=100 10-04=111 10-06=130" {
		t.Errorf("a source with no days: %q, %v", got, err)
	}
	if got, err := answer(bitcoin, dayOf("2026-10-04"), dayOf("2026-10-05")); err != nil || got != "10-04=111" {
		t.Errorf("only the days that are asked for: %q, %v", got, err)
	}

	// A source that fails: what was kept, and the failure with it.
	source.err = errDown
	if got, err := answer(bitcoin, from, to); !errors.Is(err, errDown) || got != "10-03=100 10-04=111 10-06=130" {
		t.Errorf("with the source down: %q, %v", got, err)
	}
	if got, err := answer(bitcoin, dayOf("2026-09-01"), dayOf("2026-09-30")); !errors.Is(err, errDown) || got != "" {
		t.Errorf("days that nothing was kept of: %q, %v", got, err)
	}
	if got, err := answer(rate.Instrument{Code: "ETH", Kind: "crypto"}, from, to); !errors.Is(err, errDown) || got != "" {
		t.Errorf("an instrument that nothing was kept of: %q, %v", got, err)
	}
	// A source that no longer knows the instrument, as of a share that left the market.
	source.err = rate.ErrNoSource
	if got, err := answer(bitcoin, from, to); !errors.Is(err, rate.ErrNoSource) || got != "10-03=100 10-04=111 10-06=130" {
		t.Errorf("an instrument that the source no longer has: %q, %v", got, err)
	}

	// A store that fails takes nothing from what the source says, and adds nothing to its failure.
	source.prices, source.err, store.keepErr = []rate.Rate{price("2026-10-07", "140")}, nil, errors.New("the disk is full")
	if got, err := answer(bitcoin, from, to); err != nil || got != "10-03=100 10-04=111 10-06=130 10-07=140" {
		t.Errorf("with a store that cannot keep: %q, %v", got, err)
	}
	store.keptErr = errors.New("the disk is gone")
	if got, err := answer(bitcoin, from, to); err != nil || got != "10-07=140" {
		t.Errorf("with a store that cannot be read: %q, %v", got, err)
	}
	source.err = errDown
	if got, err := answer(bitcoin, from, to); !errors.Is(err, errDown) || got != "" {
		t.Errorf("with both down: %q, %v", got, err)
	}
}

func TestAdjustedPricesAreNotKept(t *testing.T) {
	ctx := context.Background()
	from, to := dayOf("2026-11-01"), dayOf("2026-11-30")
	source := &sourceOf{prices: []rate.Rate{{Value: decimal.NewFromInt(50), On: dayOf("2026-11-10")}}}
	store := newShelf()
	history := adapter.NewKept(source, store, slog.New(slog.DiscardHandler))
	fund := rate.Instrument{Code: "0050", Kind: "stock"}
	adjusted := fund
	adjusted.Adjusted = true
	if got, err := history.Prices(ctx, adjusted, from, to); err != nil || lines(got) != "11-10=50" || len(store.kept) != 0 {
		t.Errorf("adjusted: %s, %v, and %d kept", lines(got), err, len(store.kept))
	}
	// What was kept of it as it was traded is not what answers for it adjusted when the source fails.
	if _, err := history.Prices(ctx, fund, from, to); err != nil || len(store.kept["0050"]) != 1 {
		t.Fatalf("as it was traded: %v, %v kept", err, store.kept)
	}
	source.err = errors.New("down")
	if got, err := history.Prices(ctx, adjusted, from, to); err == nil || len(got) != 0 {
		t.Errorf("adjusted with the source down: %s, %v", lines(got), err)
	}
}

// byForm answers with one price for an instrument as it was traded, and another adjusted.
type byForm struct{}

func (byForm) Prices(_ context.Context, i rate.Instrument, _, _ time.Time) ([]rate.Rate, error) {
	value := decimal.NewFromInt(200)
	if i.Adjusted {
		value = decimal.NewFromInt(50)
	}
	return []rate.Rate{{Value: value, On: dayOf("2026-11-10")}}, nil
}

func TestTheMemoryKeepsAdjustedPricesApartFromThoseAsTraded(t *testing.T) {
	ctx := context.Background()
	from, to := dayOf("2026-11-01"), dayOf("2026-11-30")
	memory := adapter.NewCached(byForm{}, func() time.Time { return dayOf("2026-11-14") }, slog.New(slog.DiscardHandler))
	fund := rate.Instrument{Code: "0050", Kind: "stock"}
	adjusted := fund
	adjusted.Adjusted = true
	for range 2 {
		traded, err := memory.Prices(ctx, fund, from, to)
		other, otherErr := memory.Prices(ctx, adjusted, from, to)
		if err != nil || otherErr != nil || lines(traded) != "11-10=200" || lines(other) != "11-10=50" {
			t.Errorf("as traded %s, %v; adjusted %s, %v", lines(traded), err, lines(other), otherErr)
		}
	}
}

// The chain as the programs have it: the memory in front of the store.
func TestTheMemoryAndTheStoreTogether(t *testing.T) {
	ctx := context.Background()
	from, to := dayOf("2026-10-01"), dayOf("2026-10-31")
	now := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	full := []rate.Rate{price("2026-10-03", "100"), price("2026-10-20", "200")}
	chain := func(source rate.History, store adapter.Store) func() string {
		c := adapter.NewCached(adapter.NewKept(source, store, quiet), clock, quiet)
		return func() string {
			got, err := c.Prices(ctx, bitcoin, from, to)
			if err != nil {
				return "error: " + err.Error()
			}
			return lines(got)
		}
	}

	// A program that only reads, with a store that another wrote less into: a failure does not
	// take from its memory what the store lacks.
	store := newShelf()
	_ = store.Keep(ctx, "BTC", full[:1])
	source := &sourceOf{prices: full}
	ask := chain(source, adapter.Reading(store))
	if got := ask(); got != "10-03=100 10-20=200" {
		t.Fatalf("the source answers %q", got)
	}
	if len(store.kept["BTC"]) != 1 {
		t.Errorf("a store that only reads was written to: %v", store.kept)
	}
	now, source.err = now.Add(2*time.Hour), errDown
	if got := ask(); got != "10-03=100 10-20=200" {
		t.Errorf("after a failure the memory has %q", got)
	}

	// A program that has just started while the source is down answers from the store, and asks
	// the source again after a minute, not after an hour.
	store = newShelf()
	source = &sourceOf{prices: full}
	if got := chain(source, store)(); got != "10-03=100 10-20=200" { // an earlier run, which kept them
		t.Fatalf("the source answers %q", got)
	}
	source.err, source.asked = errDown, 0
	ask = chain(source, store)
	if got := ask(); got != "10-03=100 10-20=200" || source.asked != 1 {
		t.Errorf("started with the source down: %q after asking %d times", got, source.asked)
	}
	ask()
	if source.asked != 1 {
		t.Errorf("a source that failed was asked again at once: %d times", source.asked)
	}
	now, source.err = now.Add(2*time.Minute), nil
	source.prices = append(full, price("2026-10-21", "210"))
	if got := ask(); got != "10-03=100 10-20=200 10-21=210" || source.asked != 2 {
		t.Errorf("two minutes later, with the source back: %q after asking %d times", got, source.asked)
	}

	// Nothing kept and nothing remembered: the failure is told.
	source = &sourceOf{err: errDown}
	if got := chain(source, newShelf())(); got != "error: "+errDown.Error() {
		t.Errorf("with nothing at all: %q", got)
	}

	// An instrument that never had a source is no news. One whose source is gone, while prices of
	// it were kept, is answered for and is news.
	var logged strings.Builder
	logger := slog.New(slog.NewTextHandler(&logged, nil))
	gone := &sourceOf{err: rate.ErrNoSource}
	if _, err := adapter.NewCached(adapter.NewKept(gone, newShelf(), logger), clock, logger).Prices(ctx, bitcoin, from, to); !errors.Is(err, rate.ErrNoSource) || logged.Len() != 0 {
		t.Errorf("one that never had a source: %v, logged %q", err, logged.String())
	}
	if got, err := adapter.NewCached(adapter.NewKept(gone, store, logger), clock, logger).Prices(ctx, bitcoin, from, to); err != nil || lines(got) != "10-03=100 10-20=200 10-21=210" || !strings.Contains(logged.String(), "instrument=BTC") {
		t.Errorf("one whose source is gone: %q, %v, logged %q", lines(got), err, logged.String())
	}
}
