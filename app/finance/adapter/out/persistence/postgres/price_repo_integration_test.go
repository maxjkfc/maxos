package postgres_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/internal/testpg"
)

func TestPricesAreKeptByTheCodeOfTheInstrumentAndTheDay(t *testing.T) {
	ctx := context.Background()
	pool := testpg.New(t)
	if _, err := postgres.NewInstrumentRepo(pool).Insert(ctx, newInstrument(t, "2330")); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	prices := postgres.NewPriceRepo(pool)
	on := func(day int) time.Time { return time.Date(2026, time.October, day, 0, 0, 0, 0, time.UTC) }
	price := func(day int, value string) rate.Rate {
		return rate.Rate{Value: decimal.RequireFromString(value), On: on(day)}
	}
	kept := func(code string, from, to int) string {
		t.Helper()
		got, err := prices.Kept(ctx, code, on(from), on(to))
		if err != nil {
			t.Fatalf("Kept: %v", err)
		}
		out := make([]string, len(got))
		for i, p := range got {
			out[i] = fmt.Sprint(p.On.Day(), "=", p.Value)
		}
		return strings.Join(out, " ")
	}

	if err := prices.Keep(ctx, "2330", []rate.Rate{price(5, "1000.5"), price(2, "990"), price(3, "0.00001234")}); err != nil {
		t.Fatalf("Keep: %v", err)
	}
	if got := kept("2330", 1, 31); got != "2=990 3=0.00001234 5=1000.5" {
		t.Errorf("kept %q", got)
	}
	// A day that is told again is replaced, the others stay, and only the days asked for are given.
	if err := prices.Keep(ctx, "2330", []rate.Rate{price(5, "1001"), price(6, "1010")}); err != nil {
		t.Fatalf("Keep again: %v", err)
	}
	if got := kept("2330", 3, 5); got != "3=0.00001234 5=1001" {
		t.Errorf("after telling a day again, the 3rd to the 5th: %q", got)
	}
	// Nothing is kept of a code that is no instrument, and nothing of nothing.
	if err := prices.Keep(ctx, "NONE", []rate.Rate{price(5, "1")}); err != nil {
		t.Errorf("Keep of a code that is no instrument: %v", err)
	}
	if err := prices.Keep(ctx, "2330", nil); err != nil {
		t.Errorf("Keep of nothing: %v", err)
	}
	if got := kept("NONE", 1, 31) + kept("TWD", 1, 31); got != "" {
		t.Errorf("of what nothing was kept of: %q", got)
	}

	// A connection that may only read reads what there is, and says that it cannot keep: a
	// program that is not meant to write does not ask it to.
	cfg := pool.Config().Copy()
	cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	reading, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("a pool that only reads: %v", err)
	}
	defer reading.Close()
	onlyReads := postgres.NewPriceRepo(reading)
	if err := onlyReads.Keep(ctx, "2330", []rate.Rate{price(7, "1")}); err == nil {
		t.Error("Keep on a connection that only reads says nothing")
	}
	if got, err := onlyReads.Kept(ctx, "2330", on(6), on(7)); err != nil || len(got) != 1 || !got[0].Value.Equal(decimal.NewFromInt(1010)) {
		t.Errorf("on a connection that only reads: %v, %v", got, err)
	}
}
