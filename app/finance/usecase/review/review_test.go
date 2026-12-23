package review_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	catalogusecase "github.com/maxjkfc/maxos/app/catalog/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/review"
)

// books answers for each of the use cases that a review is put together of.
type books struct {
	compared   usecase.GetSpendingComparisonOutput
	categories []usecase.Category
	drafts     []usecase.DraftMonth
	balances   []usecase.Balance
	reconciled []usecase.ReconciledOn
	accounts   []usecase.Account
	asOf       time.Time
	today      time.Time // the 14th of November when it is zero
}

func (b *books) GetNetWorth(_ context.Context, in usecase.GetNetWorthInput) (usecase.GetNetWorthOutput, error) {
	return usecase.GetNetWorthOutput{}, nil
}

func (b *books) GetSpendingComparison(context.Context, usecase.GetSpendingComparisonInput) (usecase.GetSpendingComparisonOutput, error) {
	return b.compared, nil
}

func (b *books) GetAreaBudgets(context.Context, usecase.GetAreaBudgetsInput) (usecase.GetAreaBudgetsOutput, error) {
	return usecase.GetAreaBudgetsOutput{}, nil
}

func (b *books) GetDraftSummary(context.Context, usecase.GetDraftSummaryInput) (usecase.GetDraftSummaryOutput, error) {
	return usecase.GetDraftSummaryOutput{Months: b.drafts}, nil
}

func (b *books) GetBalances(_ context.Context, in usecase.GetBalancesInput) (usecase.GetBalancesOutput, error) {
	b.asOf = *in.AsOf
	return usecase.GetBalancesOutput{Balances: b.balances}, nil
}

func (b *books) GetLastReconciled(context.Context) ([]usecase.ReconciledOn, error) {
	return b.reconciled, nil
}

func (b *books) ListAccounts(_ context.Context, in usecase.ListAccountsInput) (usecase.ListAccountsOutput, error) {
	return usecase.ListAccountsOutput{Accounts: slices.DeleteFunc(slices.Clone(b.accounts), func(a usecase.Account) bool {
		return a.ArchivedAt != nil && !in.IncludeArchived
	})}, nil
}

func (b *books) ListCategories(context.Context, usecase.ListCategoriesInput) (usecase.ListCategoriesOutput, error) {
	return usecase.ListCategoriesOutput{Categories: b.categories}, nil
}

func (b *books) ListAreas(context.Context, catalogusecase.ListAreasInput) (catalogusecase.ListAreasOutput, error) {
	return catalogusecase.ListAreasOutput{}, nil
}

func (b *books) Now() time.Time {
	if b.today.IsZero() {
		return date(time.November, 14)
	}
	return b.today
}

func (b *books) october(t *testing.T) usecase.MonthlyReview {
	t.Helper()
	b.compared.Days = usecase.DayRange{From: date(time.October, 1), To: date(time.October, 31)}
	got, err := review.New(review.Deps{
		NetWorth: b, Comparison: b, AreaBudgets: b, Drafts: b, Balances: b, Reconciled: b, Accounts: b, Categories: b, Areas: b, Clock: b,
	}).GetMonthlyReview(context.Background(), usecase.GetMonthlyReviewInput{Month: date(time.October, 9)})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func date(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, time.UTC) }

func TestTheCategoriesOfAReview(t *testing.T) {
	b := &books{}
	// The most is spent on A; F grew the most and G is of the month before only.
	for i, since := range []int64{1, 2, -3, 4, 5, 60, -70, 3} {
		id := uuid.Must(uuid.NewV7())
		amount := int64(100 - i)
		if since == -70 {
			amount = 0
		}
		b.categories = append(b.categories, usecase.Category{ID: id, Name: string(rune('A' + i))})
		b.compared.Categories = append(b.compared.Categories, usecase.ComparedCategory{CategoryID: id, ComparedSpending: usecase.ComparedSpending{
			Amount: decimal.NewFromInt(amount), SinceLastMonth: decimal.NewFromInt(since),
		}})
	}
	got := b.october(t)
	names := func(in []usecase.ReviewedCategory) (s string) {
		for _, c := range in {
			s += c.Name
		}
		return s
	}
	if names(got.Top) != "ABCDE" || names(got.Rose) != "FEDHB" {
		t.Errorf("top %s and rose %s, want ABCDE and FEDHB", names(got.Top), names(got.Rose))
	}
}

func TestTheDraftsOfAReview(t *testing.T) {
	b := &books{drafts: []usecase.DraftMonth{{Month: date(time.August, 1), Count: 4}, {Month: date(time.September, 1), Count: 2}, {Month: date(time.October, 1), Count: 1}, {Month: date(time.November, 1), Count: 9}}}
	if got := b.october(t); got.Drafts != 1 || got.EarlierDrafts != 6 {
		t.Errorf("%d drafts and %d earlier, want 1 and 6", got.Drafts, got.EarlierDrafts)
	}
}

func TestTheAccountsThatAReviewCannotTrust(t *testing.T) {
	b := &books{}
	twd, usd := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	held := func(name string, archived bool, quantity int64, days map[uuid.UUID]time.Time, instruments ...uuid.UUID) {
		a := usecase.Account{ID: uuid.Must(uuid.NewV7()), Name: name}
		if archived {
			a.ArchivedAt = new(date(time.November, 1))
		}
		b.accounts = append(b.accounts, a)
		for _, i := range instruments {
			b.balances = append(b.balances, usecase.Balance{AccountID: a.ID, InstrumentID: i, Quantity: decimal.NewFromInt(quantity)})
			if on, ok := days[i]; ok {
				b.reconciled = append(b.reconciled, usecase.ReconciledOn{AccountID: a.ID, InstrumentID: i, Day: on})
			}
		}
	}
	type on = map[uuid.UUID]time.Time
	held("last day", false, 5, on{twd: date(time.October, 31)}, twd)
	held("since", false, 5, on{twd: date(time.November, 3)}, twd)
	held("the day before", false, 5, on{twd: date(time.October, 30)}, twd)
	held("never", false, 5, nil, twd)
	held("empty", false, 0, nil, twd)
	held("archived", true, 5, nil, twd)
	held("one of two", false, 5, on{twd: date(time.October, 31)}, twd, usd)
	held("never first", false, 5, on{usd: date(time.October, 2)}, twd, usd)
	held("the older", false, 5, on{twd: date(time.October, 9), usd: date(time.October, 2)}, twd, usd)

	var got []string
	for _, a := range b.october(t).Unreconciled {
		last := "never"
		if a.Last != nil {
			last = a.Last.Format(time.DateOnly)
		}
		got = append(got, fmt.Sprint(a.Account, ": ", last))
	}
	want := []string{"the day before: 2026-10-30", "never: never", "one of two: never", "never first: never", "the older: 2026-10-02"}
	if !slices.Equal(got, want) {
		t.Errorf("not reconciled:\n%q\nwant\n%q", got, want)
	}
	if !b.asOf.Equal(date(time.October, 31)) {
		t.Errorf("read the balances of %v, want those of the end of the month", b.asOf)
	}
}

func TestAMonthIsNotOverOnItsLastDay(t *testing.T) {
	for today, over := range map[time.Time]bool{date(time.October, 31): false, date(time.November, 1): true} {
		if got := (&books{today: today}).october(t); got.Over != over {
			t.Errorf("on %s October is over: %v", today.Format(time.DateOnly), got.Over)
		}
	}
}
