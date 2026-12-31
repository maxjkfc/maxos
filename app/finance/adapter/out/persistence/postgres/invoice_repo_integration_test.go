package postgres_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
	pkgpostgres "github.com/maxjkfc/maxos/pkg/postgres"
)

func TestAFetchOfTheInvoicesAndWhatItDealtWithAreKept(t *testing.T) {
	ctx := context.Background()
	e := newLedgerEnv(t)
	pool := e.pool
	invoices := postgres.NewInvoiceRepo(pool)
	if err := pkgpostgres.NewDB(pool).WithinTx(ctx, invoices.Lock); err != nil {
		t.Fatalf("Lock: %v", err)
	}
	if last, err := invoices.LastFetch(ctx); err != nil || last != nil {
		t.Fatalf("LastFetch of none: %+v, %v", last, err)
	}
	asked := time.Date(2026, 12, 25, 9, 30, 0, 0, time.UTC)
	begin := func(at time.Time) model.InvoiceFetch {
		t.Helper()
		f := model.NewInvoiceFetch(uuid.Must(uuid.NewV7()), "schedule", true, at)
		if err := invoices.CreateFetch(ctx, f); err != nil {
			t.Fatalf("CreateFetch: %v", err)
		}
		return f
	}
	first := begin(asked)
	if id, err := invoices.PendingFetchSince(ctx, asked); err != nil || id == nil || *id != first.ID {
		t.Errorf("PendingFetchSince: %v, %v", id, err)
	}
	if id, err := invoices.PendingFetchSince(ctx, asked.Add(time.Second)); err != nil || id != nil {
		t.Errorf("PendingFetchSince after it: %v, %v", id, err)
	}
	done := asked.Add(20 * time.Second)
	result := repo.InvoiceFetchResult{Found: 74, Unread: 3, Model: "claude-sonnet-5-6", InputTokens: 6984, OutputTokens: 2723}
	if ok, err := invoices.FinishFetch(ctx, first.ID, result, done); err != nil || !ok {
		t.Fatalf("FinishFetch: %v, %v", ok, err)
	}
	// What is done stays as it is.
	if ok, err := invoices.FailFetch(ctx, first.ID, model.InvoiceFetchFailedKey, repo.InvoiceFetchResult{}, done); err != nil || ok {
		t.Errorf("FailFetch of what is done: %v, %v", ok, err)
	}
	want := model.InvoiceFetch{
		ID: first.ID, Status: model.AnalysisDone, Found: 74, Unread: 3, Model: "claude-sonnet-5-6", InputTokens: 6984, OutputTokens: 2723,
		Actor: "schedule", Scheduled: true, RequestedAt: asked, FinishedAt: &done,
	}
	got, err := invoices.LastFetch(ctx)
	if err != nil || got == nil {
		t.Fatalf("LastFetch: %v", err)
	}
	got.RequestedAt, *got.FinishedAt = got.RequestedAt.UTC(), got.FinishedAt.UTC()
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("the fetch is\n%+v, want\n%+v", *got, want)
	}

	// The last is the one that was asked for last, and a failed one keeps what it found.
	second := begin(asked.Add(time.Hour))
	if ok, err := invoices.FailFetch(ctx, second.ID, model.InvoiceFetchFailedKey, repo.InvoiceFetchResult{Found: 2}, asked.Add(time.Hour+time.Second)); err != nil || !ok {
		t.Fatalf("FailFetch: %v, %v", ok, err)
	}
	if got, err := invoices.LastFetch(ctx); err != nil || got.ID != second.ID || got.Status != model.AnalysisFailed || got.Failure != model.InvoiceFetchFailedKey || got.Found != 2 {
		t.Errorf("the last fetch is %+v, %v", got, err)
	}
	// Those the clock asked for and those the owner asked for are counted apart; of two
	// of the same moment the one that was made later is the last.
	owners := model.NewInvoiceFetch(uuid.Must(uuid.NewV7()), "max@example.com", false, asked.Add(time.Hour))
	if err := invoices.CreateFetch(ctx, owners); err != nil {
		t.Fatalf("CreateFetch: %v", err)
	}
	if got, err := invoices.LastFetch(ctx); err != nil || got.ID != owners.ID || got.Scheduled {
		t.Errorf("the last of two of one moment is %+v, %v", got, err)
	}
	for scheduled, want := range map[bool]int{true: 2, false: 1} {
		if n, err := invoices.CountFetchesSince(ctx, asked, scheduled); err != nil || n != want {
			t.Errorf("CountFetchesSince, by the clock %v: %d, %v, want %d", scheduled, n, err, want)
		}
	}
	if n, err := invoices.CountFetchesSince(ctx, asked.Add(time.Minute), true); err != nil || n != 1 {
		t.Errorf("CountFetchesSince a minute later: %d, %v, want 1", n, err)
	}

	// An invoice that waits is stored anew, with what it waits with and how often it was
	// tried; once it is dealt with it stays as it is.
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var draft uuid.UUID
	if err := e.inTx(func(ctx context.Context) error {
		txn, err := e.txns.Insert(ctx, e.expenseOf(e.header("invoice:11512:BB00000001", day), "480"))
		draft = txn.ID
		return err
	}); err != nil {
		t.Fatalf("a draft to point at: %v", err)
	}
	seen := asked.Add(2 * time.Hour)
	noted := model.Invoice{
		Term: "11512", Number: "BB00000001", Day: day, Amount: decimal.RequireFromString("14.5"), Currency: "USD",
		Seller: "Anthropic", Description: `Anthropic "Claude" <b>`, Category: "個人/服務訂閱", TransactionID: &draft, FetchID: first.ID,
		// Stored again later: when it was first seen stays what it was.
		FirstSeen: seen.Add(24 * time.Hour),
	}
	twice := model.Invoice{Term: "11512", Number: "BB00000002", Day: day, Amount: decimal.RequireFromString("60"), Currency: "TWD", Skipped: model.ScanSkippedTwice, FetchID: first.ID, FirstSeen: seen}
	// The same number in another term is another invoice.
	older := model.Invoice{Term: "11510", Number: "BB00000001", Day: day.AddDate(0, -2, 0), Amount: decimal.RequireFromString("60"), Currency: "TWD", Skipped: model.ScanSkippedCategory, FetchID: first.ID, FirstSeen: seen}
	waiting := noted
	waiting.TransactionID, waiting.Skipped, waiting.Category, waiting.Attempts, waiting.FirstSeen = nil, model.InvoiceWaiting, "交通", 2, seen
	if err := invoices.Put(ctx, waiting); err != nil {
		t.Fatalf("Put one that waits: %v", err)
	}
	stored, err := invoices.OfTerm(ctx, "11512")
	if got := stored["BB00000001"]; err != nil || len(stored) != 1 || got.Skipped != model.InvoiceWaiting || got.Category != "交通" || got.Attempts != 2 ||
		!got.FirstSeen.Equal(seen) || !got.Day.Equal(day) || !got.Amount.Equal(noted.Amount) || got.Currency != "USD" || got.Description != noted.Description || got.Seller != "Anthropic" {
		t.Fatalf("OfTerm while it waits: %+v, %v", stored, err)
	}
	changed := noted
	changed.Category, changed.TransactionID, changed.Skipped = "飲食", nil, model.ScanSkippedOther
	for _, inv := range []model.Invoice{noted, twice, older, changed} {
		if err := invoices.Put(ctx, inv); err != nil {
			t.Fatalf("Put %s of %s: %v", inv.Number, inv.Term, err)
		}
	}
	stored, err = invoices.OfTerm(ctx, "11512")
	if err != nil || len(stored) != 2 || stored["BB00000001"].Skipped != "" || stored["BB00000002"].Skipped != model.ScanSkippedTwice || !stored["BB00000001"].FirstSeen.Equal(seen) {
		t.Errorf("OfTerm of 11512: %+v, %v", stored, err)
	}
	recent, err := invoices.Recent(ctx, 2)
	if err != nil || len(recent) != 2 {
		t.Fatalf("Recent: %+v, %v", recent, err)
	}
	// The latest first; of a day, by number downwards.
	if recent[0].Number != "BB00000002" || recent[1].Number != "BB00000001" || recent[1].Term != "11512" {
		t.Errorf("Recent is %s of %s, then %s of %s", recent[0].Number, recent[0].Term, recent[1].Number, recent[1].Term)
	}
	if got := recent[1]; !got.Amount.Equal(noted.Amount) || got.TransactionID == nil || *got.TransactionID != draft || got.Category != "個人/服務訂閱" || got.Description != noted.Description || !got.Day.Equal(day) || got.Skipped != "" {
		t.Errorf("the invoice that was noted is %+v", got)
	}
	if got := recent[0]; got.TransactionID != nil || got.Skipped != model.ScanSkippedTwice {
		t.Errorf("the invoice that was not noted is %+v", got)
	}
	// Neither has an expense of its day and amount in its currency: the draft is of 480.
	if recent[0].Booked || recent[1].Booked {
		t.Errorf("booked with no expense like them: %v, %v", recent[0].Booked, recent[1].Booked)
	}
	// Nor does an expense of the amount of another day make one booked.
	var later, like uuid.UUID
	if err := e.inTx(func(ctx context.Context) error {
		txn, err := e.txns.Insert(ctx, e.expenseOf(e.header("the day after", day.AddDate(0, 0, 1)), "60"))
		later = txn.ID
		return err
	}); err != nil {
		t.Fatalf("an expense of the day after: %v", err)
	}
	if recent, err = invoices.Recent(ctx, 2); err != nil || len(recent) != 2 || recent[0].Booked {
		t.Fatalf("booked by an expense of the day after: %+v, %v", recent, err)
	}
	if err := e.inTx(func(ctx context.Context) error {
		txn, err := e.txns.Insert(ctx, e.expenseOf(e.header("noted by hand", day), "60"))
		like = txn.ID
		return err
	}); err != nil {
		t.Fatalf("an expense like the invoice of 60: %v", err)
	}
	// Changed into one of a later day, the invoice is of that day as well as its own.
	if err := invoices.Move(ctx, draft, later); err != nil {
		t.Fatalf("Move to the day after: %v", err)
	}
	if ids, err := invoices.DraftsSince(ctx, day.AddDate(0, 0, 1)); err != nil || !reflect.DeepEqual(ids, []uuid.UUID{later}) {
		t.Errorf("DraftsSince the day after, of an invoice noted as an expense of that day: %v, %v", ids, err)
	}
	if err := invoices.Move(ctx, later, draft); err != nil {
		t.Fatalf("Move back: %v", err)
	}
	// The draft was changed into another: the invoice goes with it, and back. While the
	// expense of 60 is what another invoice is noted as, it books none.
	for _, to := range []uuid.UUID{like, draft} {
		from := draft
		if to == draft {
			from = like
		}
		if err := invoices.Move(ctx, from, to); err != nil {
			t.Fatalf("Move: %v", err)
		}
		recent, err = invoices.Recent(ctx, 2)
		if err != nil || len(recent) != 2 || recent[1].TransactionID == nil || *recent[1].TransactionID != to {
			t.Fatalf("Recent after the move to %s: %+v, %v", to, recent, err)
		}
		if got, want := recent[0].Booked, to == draft; got != want {
			t.Errorf("the invoice of 60 is booked %v while the expense of 60 is another invoice's %v, want %v", got, to == like, want)
		}
	}
	if !recent[0].Booked || recent[1].Booked {
		t.Errorf("booked with an expense of 60 TWD of the day: %v of 60 TWD, %v of 14.5 USD", recent[0].Booked, recent[1].Booked)
	}

	if ids, err := invoices.DraftsSince(ctx, day); err != nil || !reflect.DeepEqual(ids, []uuid.UUID{draft}) {
		t.Errorf("DraftsSince the day: %v, %v", ids, err)
	}
	if ids, err := invoices.DraftsSince(ctx, day.AddDate(0, 0, 1)); err != nil || len(ids) != 0 {
		t.Errorf("DraftsSince the day after: %v, %v", ids, err)
	}
	// 60 and 60.00 are one amount; another day, currency or reason is not counted, and
	// one that was noted and has its draft stands for nothing but that.
	if n, err := invoices.StandingFor(ctx, day, "TWD", decimal.RequireFromString("60.00")); err != nil || n != 1 {
		t.Errorf("StandingFor: %d, %v, want 1", n, err)
	}
	for name, n := range map[string]func() (int, error){
		"another day":      func() (int, error) { return invoices.StandingFor(ctx, day.AddDate(0, -2, 0), "TWD", twice.Amount) },
		"another currency": func() (int, error) { return invoices.StandingFor(ctx, day, "USD", twice.Amount) },
		"one with a draft": func() (int, error) { return invoices.StandingFor(ctx, day, "USD", noted.Amount) },
	} {
		if got, err := n(); err != nil || got != 0 {
			t.Errorf("StandingFor of %s: %d, %v, want 0", name, got, err)
		}
	}

	// A draft that is gone leaves the invoice dealt with, and pointing at nothing.
	if err := e.inTx(func(ctx context.Context) error { return e.txns.Delete(ctx, draft) }); err != nil {
		t.Fatalf("discard the draft: %v", err)
	}
	recent, err = invoices.Recent(ctx, 10)
	if err != nil || len(recent) != 3 {
		t.Fatalf("Recent: %d, %v", len(recent), err)
	}
	if got := recent[1]; got.Number != "BB00000001" || got.TransactionID != nil || got.Skipped != "" {
		t.Errorf("the invoice whose draft is gone is %+v", got)
	}
	// It then stands for an expense that may be in the ledger: the draft may have been
	// changed into another transaction.
	if n, err := invoices.StandingFor(ctx, day, "USD", noted.Amount); err != nil || n != 1 {
		t.Errorf("StandingFor of one whose draft is gone: %d, %v, want 1", n, err)
	}
}
