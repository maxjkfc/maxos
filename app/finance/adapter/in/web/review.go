package web

import (
	"errors"
	"net/http"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// reviewView is how a month went.
type reviewView struct {
	Month, Prev, Next, Current string
	Days, LastMonth            string
	Over                       bool

	Saved                    amountView
	Income, Rewards, Expense amountView
	// SavingRate is empty when nothing was earned.
	SavingRate    string
	Before, Since amountView
	Top, Rose     reviewCategories
	Worth         *reviewWorth
	Budgets       []reviewBudgetRow

	Drafts, EarlierDrafts int
	DraftsHref            string
	Unreconciled          []reviewAccount
}

type reviewCategories struct {
	Caption string
	Rows    []reviewCategoryRow
}

type reviewCategoryRow struct {
	Name          string
	Amount, Since amountView
}

type reviewAccount struct{ Name, Last string }

type reviewWorth struct {
	Total   amountView
	Missing []string
	Change  *netWorthChange
}

type reviewBudgetRow struct {
	Area          string
	Budget, Spent amountView
	Over, Ahead   bool
}

// review reads the review of the month: that of last month when it is not said, since that is
// the one that is over.
func (h *handlers) review(r *http.Request) (webserver.Page, error) {
	ctx := r.Context()
	q, err := queryOf(r, "month")
	if err != nil {
		return webserver.Page{}, err
	}
	month, err := monthParam(q, model.MonthOf(h.today()).AddDate(0, -1, 0))
	if err != nil {
		return webserver.Page{}, err
	}
	in, err := h.p.GetMonthlyReview.GetMonthlyReview(ctx, usecase.GetMonthlyReviewInput{Month: month})
	switch {
	case errors.Is(err, usecase.ErrMonthNotBegun):
		return webserver.Page{}, webserver.BadRequest("這個月還沒開始，沒有可以回顧的。")
	case errors.Is(err, model.ErrNetWorthMonths):
		return webserver.Page{}, webserver.BadRequest("這個月太久以前，回顧不到。")
	case err != nil:
		return webserver.Page{}, fail(err)
	}
	names, err := h.loadRefs(ctx, 0)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	v := buildReview(names, in)
	v.Month, v.Current = webserver.FormatMonth(month), monthLink("/app/review", h.today())
	v.Prev = monthLink("/app/review", month.AddDate(0, -1, 0))
	if in.Over { // the month after has begun
		v.Next = monthLink("/app/review", month.AddDate(0, 1, 0))
	}
	return webserver.Page{Name: "review", Title: "月回顧", Nav: navReview, Data: v}, nil
}

func buildReview(r *refs, in usecase.MonthlyReview) reviewView {
	days := func(d usecase.DayRange) string {
		return webserver.FormatDate(d.From) + " 到 " + webserver.FormatDate(d.To)
	}
	categories := func(caption string, in []usecase.ReviewedCategory) reviewCategories {
		out := reviewCategories{Caption: caption, Rows: make([]reviewCategoryRow, len(in))}
		for i, c := range in {
			out.Rows[i] = reviewCategoryRow{Name: c.Name, Amount: r.base(c.Amount), Since: r.changed(model.BaseCurrencyID, c.SinceLastMonth)}
		}
		return out
	}
	v := reviewView{
		Days: days(in.Days), LastMonth: days(in.LastMonth), Over: in.Over,
		Saved: r.signed(model.BaseCurrencyID, in.Saved), Income: r.base(in.Income), Rewards: r.base(in.Rewards), Expense: r.base(in.Expense),
		Before: r.base(in.Spent.LastMonth), Since: r.changed(model.BaseCurrencyID, in.Spent.SinceLastMonth),
		Top: categories("花最多的類別", in.Top), Rose: categories("比上個月增加最多的類別", in.Rose),
		Drafts: in.Drafts, EarlierDrafts: in.EarlierDrafts, DraftsHref: r.draftsHref(),
	}
	if in.SavingRate != nil {
		v.SavingRate = percentText(in.SavingRate)
	}
	if w := in.NetWorth; w != nil {
		v.Worth = &reviewWorth{Total: r.base(w.Total), Missing: w.Missing, Change: changeView(r, w.Change)}
	}
	for _, a := range in.Unreconciled {
		row := reviewAccount{Name: a.Account}
		if a.Last != nil {
			row.Last = webserver.FormatDate(*a.Last)
		}
		v.Unreconciled = append(v.Unreconciled, row)
	}
	for _, b := range in.Budgets {
		v.Budgets = append(v.Budgets, reviewBudgetRow{Area: b.Area, Budget: r.base(b.Budget), Spent: r.base(b.Spent), Over: b.Over, Ahead: b.Ahead && !b.Over})
	}
	return v
}
