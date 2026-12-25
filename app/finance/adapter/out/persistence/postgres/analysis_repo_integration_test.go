package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/internal/testpg"
	pkgpostgres "github.com/maxjkfc/maxos/pkg/postgres"
)

func TestAnAnalysisIsAnsweredOrFailedOnce(t *testing.T) {
	ctx := context.Background()
	pool := testpg.New(t)
	analyses := postgres.NewAnalysisRepo(pool)
	// The lock is taken in a transaction, and is let go with it: the next one takes it too.
	for range 2 {
		if err := pkgpostgres.NewDB(pool).WithinTx(ctx, analyses.Lock); err != nil {
			t.Fatalf("Lock: %v", err)
		}
	}
	asked := time.Date(2026, 11, 14, 9, 30, 0, 0, time.UTC)
	october := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	ask := func(at time.Time, question string) model.Analysis {
		t.Helper()
		a, err := model.NewAnalysis(uuid.New(), october, question, "max@example.com", at)
		if err != nil {
			t.Fatal(err)
		}
		if err := analyses.Create(ctx, a); err != nil {
			t.Fatalf("Create: %v", err)
		}
		return a
	}

	if _, err := analyses.Get(ctx, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Get of none: %v, want ErrNotFound", err)
	}
	first := ask(asked, "為什麼飲食變多")
	got, err := analyses.Get(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.AnalysisPending || !got.Month.Equal(october) || got.Question != "為什麼飲食變多" || got.Actor != "max@example.com" || !got.RequestedAt.Equal(asked) || got.FinishedAt != nil {
		t.Errorf("as stored: %+v", got)
	}
	if id, err := analyses.PendingSince(ctx, asked); err != nil || id == nil || *id != first.ID {
		t.Errorf("PendingSince when it was asked: %v, %v", id, err)
	}
	// One that was asked before the moment is not pending since it.
	if id, err := analyses.PendingSince(ctx, asked.Add(time.Second)); err != nil || id != nil {
		t.Errorf("PendingSince a second later: %v, %v", id, err)
	}

	done := asked.Add(20 * time.Second)
	answer := model.AnalysisAnswer{Text: "## 結論\n花得比較多。", Truncated: true, Model: "claude-sonnet-5-6", InputTokens: 1500, OutputTokens: 300}
	if ok, err := analyses.Finish(ctx, first.ID, answer, done); err != nil || !ok {
		t.Fatalf("Finish: %v, %v", ok, err)
	}
	// What is done stays as it is: neither a failure nor another answer changes it.
	if ok, err := analyses.Fail(ctx, first.ID, model.AnalysisFailedBusy, done.Add(time.Minute)); err != nil || ok {
		t.Errorf("Fail of what is done: %v, %v", ok, err)
	}
	if ok, err := analyses.Finish(ctx, first.ID, model.AnalysisAnswer{Text: "別的"}, done.Add(time.Minute)); err != nil || ok {
		t.Errorf("Finish again: %v, %v", ok, err)
	}
	got, err = analyses.Get(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.AnalysisDone || got.Answer != answer.Text || !got.Truncated || got.Model != answer.Model || got.InputTokens != 1500 || got.OutputTokens != 300 || got.FinishedAt == nil || !got.FinishedAt.Equal(done) {
		t.Errorf("after the answer: %+v", got)
	}
	if id, err := analyses.PendingSince(ctx, asked); err != nil || id != nil {
		t.Errorf("PendingSince after the answer: %v, %v", id, err)
	}

	second := ask(asked.Add(time.Hour), "")
	if ok, err := analyses.Fail(ctx, second.ID, model.AnalysisFailedCredit, asked.Add(time.Hour+time.Second)); err != nil || !ok {
		t.Fatalf("Fail: %v, %v", ok, err)
	}
	if got, err := analyses.Get(ctx, second.ID); err != nil || got.Status != model.AnalysisFailed || got.Failure != model.AnalysisFailedCredit || got.Truncated || got.FinishedAt == nil {
		t.Errorf("after the failure: %+v, %v", got, err)
	}
	third := ask(asked.Add(2*time.Hour), "")

	// The last asked first, and no more than asked for.
	listed, err := analyses.List(ctx, 2)
	if err != nil || len(listed) != 2 || listed[0].ID != third.ID || listed[1].ID != second.ID {
		t.Errorf("List(2): %+v, %v", listed, err)
	}
	// Every one counts, whatever became of it.
	for since, want := range map[time.Time]int{asked: 3, asked.Add(time.Hour): 2, asked.Add(3 * time.Hour): 0} {
		if n, err := analyses.CountSince(ctx, since); err != nil || n != want {
			t.Errorf("CountSince(%s) = %d, %v, want %d", since.Format(time.TimeOnly), n, err, want)
		}
	}
}
