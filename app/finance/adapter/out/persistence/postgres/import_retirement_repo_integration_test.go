package postgres_test

import (
	"context"
	"testing"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres"
	"github.com/maxjkfc/maxos/internal/testpg"
)

func TestTheImportIsRetiredOnce(t *testing.T) {
	ctx := context.Background()
	retirement := postgres.NewImportRetirementRepo(testpg.New(t))
	if at, err := retirement.RetiredAt(ctx); err != nil || at != nil {
		t.Fatalf("RetiredAt before: %v, %v", at, err)
	}
	if now, err := retirement.Retire(ctx); err != nil || !now {
		t.Fatalf("Retire: %v, %v", now, err)
	}
	first, err := retirement.RetiredAt(ctx)
	if err != nil || first == nil {
		t.Fatalf("RetiredAt after: %v, %v", first, err)
	}
	// Asking again changes nothing, the moment it was retired neither.
	if now, err := retirement.Retire(ctx); err != nil || now {
		t.Errorf("Retire again: %v, %v", now, err)
	}
	if again, err := retirement.RetiredAt(ctx); err != nil || again == nil || !again.Equal(*first) {
		t.Errorf("RetiredAt after asking again: %v, %v, want %v", again, err, first)
	}
}
