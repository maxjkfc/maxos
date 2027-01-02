package modelcost

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/advisor"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

var taipei = time.FixedZone("UTC+8", 8*60*60)

// desk is the model, the store and the clock, as a test sets them.
type desk struct {
	said   advisor.Answer
	err    error
	putErr error
	stored []model.ModelCall
	begins []time.Time
	spans  []repo.ModelSpendOfSpan
}

func (d *desk) Now() time.Time { return time.Date(2027, 1, 2, 0, 30, 0, 0, taipei) }

func (d *desk) Ask(context.Context, advisor.Question) (advisor.Answer, error) { return d.said, d.err }

func (d *desk) Put(ctx context.Context, c model.ModelCall) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	d.stored = append(d.stored, c)
	return d.putErr
}

func (d *desk) Recent(context.Context, int) ([]model.ModelCall, error) { return d.stored, nil }

func (d *desk) Spans(_ context.Context, begins []time.Time) ([]repo.ModelSpendOfSpan, error) {
	d.begins = begins
	return d.spans, nil
}

func (d *desk) Of(context.Context, uuid.UUID) (repo.ModelSpend, error) { return repo.ModelSpend{}, nil }

func price(name string, input, output int) (decimal.Decimal, bool) {
	return decimal.NewFromInt(int64(input + output)), name == "known"
}

func TestEveryAnswerThatIsPaidForIsStoredWhateverComesOfIt(t *testing.T) {
	scan := uuid.New()
	paid := advisor.Answer{Text: "好", Model: "known", InputTokens: 30, OutputTokens: 4}
	for name, c := range map[string]struct {
		said        advisor.Answer
		err, putErr error
		stored      bool
		priced      bool
	}{
		"an answer":                   {said: paid, stored: true, priced: true},
		"one that the model declined": {said: advisor.Answer{Model: "known", InputTokens: 30}, err: advisor.ErrRefused, stored: true, priced: true},
		"a model of no known price":   {said: advisor.Answer{Model: "new", InputTokens: 30}, stored: true},
		"no answer":                   {err: advisor.ErrBusy},
		"one that cannot be stored":   {said: paid, putErr: errors.New("away"), stored: true, priced: true},
	} {
		t.Run(name, func(t *testing.T) {
			d := &desk{said: c.said, err: c.err, putErr: c.putErr}
			// The one who asked has run out of time as the answer comes.
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			said, err := NewMeter(d, price, d, d, slog.New(slog.DiscardHandler)).Ask(ctx, advisor.Question{For: model.ModelForScan, Subject: scan})
			if said != c.said || !errors.Is(err, c.err) {
				t.Errorf("the answer is %+v, %v, want it as it was given", said, err)
			}
			if (len(d.stored) == 1) != c.stored {
				t.Fatalf("%d calls are stored", len(d.stored))
			}
			if !c.stored {
				return
			}
			if got := d.stored[0]; got.Purpose != model.ModelForScan || got.SubjectID != scan || got.InputTokens != c.said.InputTokens || got.OutputTokens != c.said.OutputTokens || (got.Cost != nil) != c.priced {
				t.Errorf("stored as %+v", got)
			}
		})
	}
}

func TestTheCostsAreOfTheMonthsOfTheOwner(t *testing.T) {
	spend := func(calls int, cost string, unpriced int) repo.ModelSpend {
		return repo.ModelSpend{Calls: calls, Cost: decimal.RequireFromString(cost), Unpriced: unpriced}
	}
	d := &desk{spans: []repo.ModelSpendOfSpan{
		{Span: 10, Purpose: model.ModelForInvoices, ModelSpend: spend(1, "0.5", 0)},
		{Span: 11, Purpose: model.ModelForScan, ModelSpend: spend(3, "0.25", 1)},
		{Span: 11, Purpose: model.ModelForAnalysis, ModelSpend: spend(1, "1", 0)},
	}}
	got, err := New(d, d).GetModelCosts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if first, last := d.begins[0], d.begins[11]; !first.Equal(time.Date(2026, 2, 1, 0, 0, 0, 0, taipei)) || !last.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, taipei)) {
		t.Errorf("the months begin at %v to %v", first, last)
	}
	now, before := got.Months[0], got.Months[1]
	if len(got.Months) != usecase.ModelCostMonths || !now.Month.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) || now.Calls != 4 || now.Cost.String() != "1.25" || now.Unpriced != 1 || now.Scan.Calls != 3 || now.Analysis.Calls != 1 || now.Invoices.Calls != 0 {
		t.Errorf("this month is %+v", now)
	}
	if !before.Month.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || before.Invoices.Cost.String() != "0.5" {
		t.Errorf("the month before is %+v", before)
	}
}
