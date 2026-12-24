package rate_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	adapter "github.com/maxjkfc/maxos/app/finance/adapter/out/rate"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
)

// sourceOf answers with the prices, or with the error.
type sourceOf struct {
	prices []rate.Rate
	err    error
}

func (s *sourceOf) Prices(context.Context, rate.Instrument, time.Time, time.Time) ([]rate.Rate, error) {
	return s.prices, s.err
}

// shelf is a store in memory, by code and day, that can be made to fail.
type shelf struct {
	kept             map[string]map[time.Time]decimal.Decimal
	keepErr, keptErr error
}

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

func TestPricesThatWereKeptAnswerForASourceThatFails(t *testing.T) {
	ctx := context.Background()
	price := func(day, value string) rate.Rate {
		return rate.Rate{Value: decimal.RequireFromString(value), On: dayOf(day)}
	}
	btc := rate.Instrument{Code: "BTC", Kind: "crypto"}
	from, to := dayOf("2026-10-01"), dayOf("2026-10-31")
	down := errors.New("the source is down")

	source, store := &sourceOf{prices: []rate.Rate{price("2026-10-03", "100"), price("2026-10-04", "110")}}, &shelf{kept: map[string]map[time.Time]decimal.Decimal{}}
	history := adapter.NewKept(source, store, slog.New(slog.DiscardHandler))
	if got, err := history.Prices(ctx, btc, from, to); err != nil || lines(got) != "10-03=100 10-04=110" {
		t.Fatalf("the source answers %q, %v", lines(got), err)
	}

	// The day that is told again is replaced, and the day that is no longer told stays.
	source.prices = []rate.Rate{price("2026-10-04", "111"), price("2026-10-05", "120")}
	if got, err := history.Prices(ctx, btc, from, to); err != nil || lines(got) != "10-04=111 10-05=120" {
		t.Fatalf("the source answers %q, %v", lines(got), err)
	}
	source.prices, source.err = nil, down
	if got, err := history.Prices(ctx, btc, from, to); err != nil || lines(got) != "10-03=100 10-04=111 10-05=120" {
		t.Errorf("with the source down: %q, %v", lines(got), err)
	}
	if got, err := history.Prices(ctx, btc, dayOf("2026-10-04"), dayOf("2026-10-04")); err != nil || lines(got) != "10-04=111" {
		t.Errorf("only the days that are asked for: %q, %v", lines(got), err)
	}

	// Nothing was kept of these: the failure is told as it is.
	if _, err := history.Prices(ctx, btc, dayOf("2026-09-01"), dayOf("2026-09-30")); !errors.Is(err, down) {
		t.Errorf("days that nothing was kept of: %v", err)
	}
	if _, err := history.Prices(ctx, rate.Instrument{Code: "ETH", Kind: "crypto"}, from, to); !errors.Is(err, down) {
		t.Errorf("an instrument that nothing was kept of: %v", err)
	}
	// What no source has is not answered for, whatever is on the shelf.
	source.err = rate.ErrNoSource
	if _, err := history.Prices(ctx, btc, from, to); !errors.Is(err, rate.ErrNoSource) {
		t.Errorf("an instrument without a source: %v", err)
	}
	// A store that fails takes nothing from what the source says, and adds nothing to its failure.
	source.prices, source.err, store.keepErr = []rate.Rate{price("2026-10-06", "130")}, nil, errors.New("the disk is full")
	if got, err := history.Prices(ctx, btc, from, to); err != nil || lines(got) != "10-06=130" {
		t.Errorf("with a store that cannot keep: %q, %v", lines(got), err)
	}
	source.err, store.keptErr = down, errors.New("the disk is gone")
	if _, err := history.Prices(ctx, btc, from, to); !errors.Is(err, down) {
		t.Errorf("with a store that cannot be read: %v", err)
	}
}
