package postgres_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/internal/testpg"
)

// A call is of the month of the owner that it was made in, to the moment.
func TestTheCallsOfAModelAreAddedUpByTheSpansTheyAreIn(t *testing.T) {
	calls := postgres.NewModelCallRepo(testpg.New(t))
	taipei := time.FixedZone("UTC+8", 8*60*60)
	january := time.Date(2027, 1, 1, 0, 0, 0, 0, taipei)
	december := january.AddDate(0, -1, 0)
	subject := uuid.New()
	put := func(at time.Time, purpose model.ModelPurpose, cost string) {
		t.Helper()
		c := model.ModelCall{ID: uuid.New(), Purpose: purpose, SubjectID: subject, Model: "m", InputTokens: 1, OutputTokens: 2, AskedAt: at}
		if cost != "" {
			c.Cost = new(decimal.Decimal)
			*c.Cost = decimal.RequireFromString(cost)
		}
		if err := calls.Put(t.Context(), c); err != nil {
			t.Fatal(err)
		}
	}
	put(december.Add(-time.Microsecond), model.ModelForScan, "100")
	put(december, model.ModelForScan, "0.01")
	put(january.Add(-time.Microsecond), model.ModelForScan, "0.02")
	put(january, model.ModelForScan, "0.000005")
	put(january.Add(time.Hour), model.ModelForScan, "")
	put(january.Add(2*time.Hour), model.ModelForInvoices, "1")

	got, err := calls.Spans(t.Context(), []time.Time{december, january})
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		span            int
		purpose         model.ModelPurpose
		calls, unpriced int
		cost            string
	}{{0, model.ModelForScan, 2, 0, "0.03"}, {1, model.ModelForInvoices, 1, 0, "1"}, {1, model.ModelForScan, 2, 1, "0.000005"}}
	if len(got) != len(want) {
		t.Fatalf("the spans are %+v", got)
	}
	for i, w := range want {
		if g := got[i]; g.Span != w.span || g.Purpose != w.purpose || g.Calls != w.calls || g.Unpriced != w.unpriced || g.Cost.String() != w.cost {
			t.Errorf("span %d is %+v, want %+v", i, g, w)
		}
	}
	if all, err := calls.Of(t.Context(), subject); err != nil || all.Calls != 6 || all.Unpriced != 1 || all.Cost.String() != "101.030005" {
		t.Errorf("all of the subject: %+v, %v", all, err)
	}
	recent, err := calls.Recent(t.Context(), 2)
	if err != nil || len(recent) != 2 || recent[0].Purpose != model.ModelForInvoices || recent[1].Cost != nil {
		t.Errorf("the last two: %+v, %v", recent, err)
	}
}
