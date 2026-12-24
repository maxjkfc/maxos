package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/internal/testpg"
)

func TestThereIsOneTargetMixOrNone(t *testing.T) {
	ctx := context.Background()
	pool := testpg.New(t)
	mixes := postgres.NewMixRepo(pool)
	if _, err := mixes.Get(ctx); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Get with none: %v", err)
	}
	if err := mixes.Delete(ctx); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Delete with none: %v", err)
	}
	dec := decimal.RequireFromString
	if err := mixes.Set(ctx, model.TargetMix{model.MixBase: dec("20.5"), model.MixForeign: dec("9.5"), model.MixStock: dec("70")}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if m, err := mixes.Get(ctx); err != nil || fmt.Sprint(m) != "map[base:20.5 foreign:9.5 stock:70]" {
		t.Errorf("Get: %v, %v", m, err)
	}
	// Set again, it takes the place of the other, the sorts that are no longer wanted too.
	if err := mixes.Set(ctx, model.TargetMix{model.MixCrypto: dec("10"), model.MixFund: dec("90")}); err != nil {
		t.Fatalf("Set again: %v", err)
	}
	if m, err := mixes.Get(ctx); err != nil || fmt.Sprint(m) != "map[crypto:10 fund:90]" {
		t.Errorf("Get after setting again: %v, %v", m, err)
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM fin_target_mix`).Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d mixes, %v", rows, err)
	}
	// The database refuses what the model does.
	wantConstraint(t, mixes.Set(ctx, model.TargetMix{model.MixBase: dec("99")}), checkViolation, "fin_target_mix_whole_check")
	wantConstraint(t, mixes.Set(ctx, model.TargetMix{model.MixBase: dec("110"), model.MixStock: dec("-10")}), checkViolation, "fin_target_mix_share_check")
	wantConstraint(t, mixes.Set(ctx, model.TargetMix{model.MixBase: dec("50.25"), model.MixStock: dec("49.75")}), checkViolation, "fin_target_mix_places_check")
	if err := mixes.Delete(ctx); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := mixes.Get(ctx); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Get after Delete: %v", err)
	}
}
