package period

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

// ledger is the repos and the clock. The methods
// that the report does not use are those of the nil interfaces.
type ledger struct {
	repo.TransactionRepo
	repo.BudgetRepo
	today time.Time
	flows []model.Flow
	asked []repo.SpendingFilter
	err   error
}

func (l *ledger) Now() time.Time { return l.today }

func (l *ledger) Flows(_ context.Context, day time.Time) ([]model.Flow, error) {
	return model.FlowsOf(l.flows, model.Days{To: day}), l.err
}

func (l *ledger) Spending(_ context.Context, f repo.SpendingFilter) ([]model.SpendingRow, error) {
	l.asked = append(l.asked, f)
	return nil, nil
}

func on(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

func TestAPeriodThatCannotBeReportedOnIsRefusedBeforeAnythingIsRead(t *testing.T) {
	for _, tt := range []struct {
		name string
		in   usecase.GetPeriodReportInput
		want error
	}{
		{"no days", usecase.GetPeriodReportInput{}, model.ErrDateRangeRequired},
		{"no last day", usecase.GetPeriodReportInput{From: on("2026-01-01")}, model.ErrDateRangeRequired},
		{"no day of the span", usecase.GetPeriodReportInput{Span: "month"}, model.ErrDateRangeRequired},
		{"a span that is none", usecase.GetPeriodReportInput{Span: "decade", From: on("2026-01-01")}, usecase.ErrInvalidSpan},
		{"the last day first", usecase.GetPeriodReportInput{From: on("2026-01-02"), To: on("2026-01-01")}, model.ErrDateRangeReversed},
		{"a day more than thirty years", usecase.GetPeriodReportInput{From: on("1996-01-01"), To: on("2026-01-01")}, usecase.ErrPeriodTooLong},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := &ledger{today: on("2026-06-01"), err: errors.New("it was read")}
			if _, err := New(l, l, l).GetPeriodReport(context.Background(), tt.in); !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
	l := &ledger{today: on("2026-06-01")}
	if _, err := New(l, l, l).GetPeriodReport(context.Background(), usecase.GetPeriodReportInput{From: on("1996-01-02"), To: on("2026-01-01")}); err != nil {
		t.Errorf("thirty years: %v", err)
	}
}

func TestWhatIsComparedInPart(t *testing.T) {
	flow := func(day string) model.Flow {
		return model.Flow{Day: on(day), Kind: model.KindExpense, Book: model.BookExpense, Base: decimal.NewFromInt(5)}
	}
	for _, tt := range []struct {
		name, today    string
		begun, partial bool
		spent, before  string
		until          string // the last day that the spending is asked for
	}{
		{"under way", "2026-06-10", true, true, "5", "5", "2026-06-10"},
		{"on its last day", "2026-06-30", true, false, "10", "10", "2026-06-30"},
		{"over", "2026-08-01", true, false, "10", "10", "2026-06-30"},
		{"to come", "2026-05-31", false, false, "0", "0", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := &ledger{today: on(tt.today), flows: []model.Flow{flow("2026-05-02"), flow("2026-05-31"), flow("2026-06-01"), flow("2026-06-30")}}
			got, err := New(l, l, l).GetPeriodReport(context.Background(), usecase.GetPeriodReportInput{Span: "month", From: on("2026-06-15")})
			if err != nil {
				t.Fatal(err)
			}
			if got.Begun != tt.begun || got.Partial != tt.partial || got.Expense.String() != tt.spent || got.Previous.Expense.String() != tt.before {
				t.Errorf("begun %v, in part %v, spent %s and before %s", got.Begun, got.Partial, got.Expense, got.Previous.Expense)
			}
			if tt.until == "" && len(l.asked) != 0 || tt.until != "" && (len(l.asked) != 2 || !l.asked[0].To.Equal(on(tt.until))) {
				t.Errorf("asked for the spending of %+v", l.asked)
			}
		})
	}
}
