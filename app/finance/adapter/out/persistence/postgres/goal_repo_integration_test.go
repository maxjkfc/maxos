package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/internal/testpg"
)

func TestThereIsOneGoalOrNone(t *testing.T) {
	ctx := context.Background()
	pool := testpg.New(t)
	goals := postgres.NewGoalRepo(pool)
	if _, err := goals.Get(ctx); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Get with none: %v", err)
	}
	if err := goals.Delete(ctx); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Delete with none: %v", err)
	}
	by := time.Date(2030, time.June, 30, 0, 0, 0, 0, time.UTC)
	if err := goals.Set(ctx, model.Goal{Amount: decimal.RequireFromString("3000000.50"), ReachBy: &by}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if g, err := goals.Get(ctx); err != nil || g.Amount.String() != "3000000.5" || g.ReachBy == nil || !g.ReachBy.Equal(by) {
		t.Errorf("Get: %+v, %v", g, err)
	}
	// Set again, it takes the place of the other, the day too.
	if err := goals.Set(ctx, model.Goal{Amount: decimal.NewFromInt(5000000)}); err != nil {
		t.Fatalf("Set again: %v", err)
	}
	if g, err := goals.Get(ctx); err != nil || g.Amount.String() != "5000000" || g.ReachBy != nil {
		t.Errorf("Get after setting again: %+v, %v", g, err)
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM fin_goal`).Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d goals, %v", rows, err)
	}
	// The database refuses what the model does.
	wantConstraint(t, goals.Set(ctx, model.Goal{Amount: decimal.Zero}), checkViolation, "fin_goal_amount_check")
	if err := goals.Delete(ctx); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := goals.Get(ctx); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Get after Delete: %v", err)
	}
}
