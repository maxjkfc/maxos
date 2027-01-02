package postgres_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
	"github.com/maxjkfc/maxos/internal/testpg"
	pkgpostgres "github.com/maxjkfc/maxos/pkg/postgres"
)

func TestAScanKeepsWhatWasReadAndWhatCameOfIt(t *testing.T) {
	ctx := context.Background()
	pool := testpg.New(t)
	scans := postgres.NewScanRepo(pool)
	if err := pkgpostgres.NewDB(pool).WithinTx(ctx, scans.Lock); err != nil {
		t.Fatalf("Lock: %v", err)
	}
	asked := time.Date(2026, 11, 14, 9, 30, 0, 0, time.UTC)
	give := func(at time.Time) model.Scan {
		t.Helper()
		s := model.NewScan(uuid.New(), "max@example.com", at)
		if err := scans.Create(ctx, s); err != nil {
			t.Fatalf("Create: %v", err)
		}
		return s
	}
	if _, err := scans.Get(ctx, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Get of none: %v, want ErrNotFound", err)
	}

	first := give(asked)
	got, err := scans.Get(ctx, first.ID)
	if err != nil || got.Status != model.AnalysisPending || len(got.Entries) != 0 || got.Actor != "max@example.com" || !got.RequestedAt.Equal(asked) || got.FinishedAt != nil {
		t.Fatalf("as stored: %+v, %v", got, err)
	}
	if id, err := scans.PendingSince(ctx, asked); err != nil || id == nil || *id != first.ID {
		t.Errorf("PendingSince: %v, %v", id, err)
	}

	// What was read is kept as it was read: an amount with every digit, a day as a day,
	// and what was not read as nothing.
	draft := uuid.New()
	day := time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)
	amount := decimal.RequireFromString("1250.50")
	entries := []model.ScanEntry{
		{TransactionID: &draft, Day: &day, Amount: &amount, Currency: "JPY", Account: "國泰Cube 信用卡", Category: "交通", Description: `東京メトロ "一日券" <b>`},
		{Skipped: model.ScanSkippedAmount, Account: "現金"},
	}
	done := asked.Add(15 * time.Second)
	result := repo.ScanResult{Entries: entries, Remark: "第二筆金額看不清楚", Model: "claude-sonnet-5-6", InputTokens: 1800, OutputTokens: 220}
	if ok, err := scans.Finish(ctx, first.ID, result, done); err != nil || !ok {
		t.Fatalf("Finish: %v, %v", ok, err)
	}
	// What is done stays as it is.
	if ok, err := scans.Fail(ctx, first.ID, model.AnalysisFailedBusy, nil, done.Add(time.Minute)); err != nil || ok {
		t.Errorf("Fail of what is done: %v, %v", ok, err)
	}
	got, err = scans.Get(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.AnalysisDone || got.Remark != result.Remark || got.Model != result.Model || got.InputTokens != 1800 || got.OutputTokens != 220 || got.FinishedAt == nil || !got.FinishedAt.Equal(done) {
		t.Errorf("after it was read: %+v", got)
	}
	if len(got.Entries) != 2 || !got.Entries[0].Amount.Equal(amount) || got.Entries[0].Amount.String() != "1250.5" || !got.Entries[0].Day.Equal(day) {
		t.Fatalf("the entries are %+v", got.Entries)
	}
	got.Entries[0].Amount, got.Entries[0].Day = &amount, &day
	if !reflect.DeepEqual(got.Entries, entries) {
		t.Errorf("the entries are\n%+v\nwant\n%+v", got.Entries, entries)
	}

	// One that failed keeps what was noted before it did.
	second := give(asked.Add(time.Hour))
	if ok, err := scans.Fail(ctx, second.ID, model.AnalysisFailedOther, entries[:1], asked.Add(time.Hour+time.Second)); err != nil || !ok {
		t.Fatalf("Fail: %v, %v", ok, err)
	}
	if got, err := scans.Get(ctx, second.ID); err != nil || got.Status != model.AnalysisFailed || got.Failure != model.AnalysisFailedOther || len(got.Entries) != 1 || *got.Entries[0].TransactionID != draft {
		t.Errorf("after the failure: %+v, %v", got, err)
	}
	third := give(asked.Add(2 * time.Hour))
	if id, err := scans.PendingSince(ctx, asked); err != nil || id == nil || *id != third.ID {
		t.Errorf("PendingSince with one that is done, one that failed and one that is pending: %v, %v", id, err)
	}
	for since, want := range map[time.Time]int{asked: 3, asked.Add(time.Hour): 2, asked.Add(3 * time.Hour): 0} {
		if n, err := scans.CountSince(ctx, since); err != nil || n != want {
			t.Errorf("CountSince(%s) = %d, %v, want %d", since.Format(time.TimeOnly), n, err, want)
		}
	}
}

// A picture without a draft goes, but not that of a scan whose drafts may be to come.
func TestThePictureOfAScanThatIsBeingNotedIsNotDropped(t *testing.T) {
	ctx := t.Context()
	scans := postgres.NewScanRepo(testpg.New(t))
	give := func(at time.Time) uuid.UUID {
		t.Helper()
		s := model.NewScan(uuid.New(), "max@example.com", at)
		if err := scans.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
		if err := scans.KeepPicture(ctx, s.ID, repo.ScanPicture{MediaType: "image/jpeg", Data: []byte("x")}); err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	// The database tells how long ago it was by its own clock.
	pending, done := give(time.Now()), give(time.Now())
	cut := give(time.Now().Add(-2 * time.Hour))
	if ok, err := scans.Finish(ctx, done, repo.ScanResult{}, time.Now()); err != nil || !ok {
		t.Fatalf("Finish: %v, %v", ok, err)
	}
	if err := scans.DropPictures(ctx); err != nil {
		t.Fatal(err)
	}
	// One that is still there cannot be kept again.
	again := func(id uuid.UUID) error {
		return scans.KeepPicture(ctx, id, repo.ScanPicture{MediaType: "image/jpeg", Data: []byte("x")})
	}
	if err := again(pending); err == nil {
		t.Error("the picture of a scan that is being noted was dropped")
	}
	if err := again(done); err != nil {
		t.Errorf("the picture of a scan that is done was not dropped: %v", err)
	}
	if err := again(cut); err != nil {
		t.Errorf("the picture of a scan that was cut off was not dropped: %v", err)
	}
}
