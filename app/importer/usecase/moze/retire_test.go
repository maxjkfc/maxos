package moze_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/maxjkfc/maxos/app/importer/usecase/port/in/usecase"
)

// Once the owner has retired the import, what changes the ledger refuses before it reads
// a file or the ledger, and what only reads still runs.
func TestARetiredImportRecordsConfirmsAndVoidsNothing(t *testing.T) {
	w := newWorld(t, fixture(), fixtureMapping()).reviewed()
	w.apply()
	had := len(w.ledger.txns)
	at := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	w.ledger.retired = &at

	ctx := context.Background()
	if _, err := w.imp.Apply(ctx, usecase.ApplyInput{Files: w.files}); !errors.Is(err, usecase.ErrRetired) {
		t.Errorf("Apply: %v", err)
	}
	if _, err := w.confirm("2026-01"); !errors.Is(err, usecase.ErrRetired) {
		t.Errorf("Confirm: %v", err)
	}
	if _, err := w.imp.Void(ctx, usecase.VoidInput{Files: w.files}); !errors.Is(err, usecase.ErrRetired) {
		t.Errorf("Void: %v", err)
	}
	if len(w.ledger.txns) != had || len(w.ledger.confirms) != 0 {
		t.Errorf("the ledger was changed: %d transactions, then %d; %d confirmations", had, len(w.ledger.txns), len(w.ledger.confirms))
	}
	if _, err := w.imp.Status(ctx, usecase.StatusInput{Files: w.files}); err != nil {
		t.Errorf("Status: %v", err)
	}
	if _, err := w.imp.Verify(ctx, usecase.VerifyInput{Files: w.files}); err != nil {
		t.Errorf("Verify: %v", err)
	}
}
