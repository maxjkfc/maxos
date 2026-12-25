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
	if _, _, err := mixes.Get(ctx); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Get with none: %v", err)
	}
	if err := mixes.Delete(ctx); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Delete with none: %v", err)
	}
	dec := decimal.RequireFromString
	five := model.RebalanceBand
	if err := mixes.Set(ctx, model.TargetMix{model.MixBase: dec("20.5"), model.MixForeign: dec("9.5"), model.MixStock: dec("70")}, dec("2.5")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if m, band, err := mixes.Get(ctx); err != nil || fmt.Sprint(m, band) != "map[base:20.5 foreign:9.5 stock:70] 2.5" {
		t.Errorf("Get: %v, %v, %v", m, band, err)
	}
	// Set again, it takes the place of the other, the sorts that are no longer wanted too.
	if err := mixes.Set(ctx, model.TargetMix{model.MixCrypto: dec("10"), model.MixFund: dec("90")}, five); err != nil {
		t.Fatalf("Set again: %v", err)
	}
	if m, band, err := mixes.Get(ctx); err != nil || fmt.Sprint(m, band) != "map[crypto:10 fund:90] 5" {
		t.Errorf("Get after setting again: %v, %v, %v", m, band, err)
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM fin_target_mix`).Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d mixes, %v", rows, err)
	}
	// The database refuses what the model does.
	wantConstraint(t, mixes.Set(ctx, model.TargetMix{model.MixBase: dec("99")}, five), checkViolation, "fin_target_mix_whole_check")
	wantConstraint(t, mixes.Set(ctx, model.TargetMix{model.MixBase: dec("110"), model.MixStock: dec("-10")}, five), checkViolation, "fin_target_mix_share_check")
	wantConstraint(t, mixes.Set(ctx, model.TargetMix{model.MixBase: dec("50.25"), model.MixStock: dec("49.75")}, five), checkViolation, "fin_target_mix_places_check")
	for _, band := range []string{"0", "100.1", "2.55"} {
		wantConstraint(t, mixes.Set(ctx, model.TargetMix{model.MixBase: dec("100")}, dec(band)), checkViolation, "fin_target_mix_band_check")
	}
	if err := mixes.Delete(ctx); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, _, err := mixes.Get(ctx); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Get after Delete: %v", err)
	}
}
