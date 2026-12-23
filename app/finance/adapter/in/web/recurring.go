package web

import (
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// recurringView is the charges that come back, and those of them that are due.
type recurringView struct {
	PerMonth []amountView
	Due      []dueRow
	Going    []recurringRow
	Ended    []recurringRow
}

type dueRow struct {
	Name   string
	Day    string
	Amount *amountView
	Maybe  int
}

type recurringRow struct {
	Name, Account, Category string
	// Amount is nil when it differs every time.
	Amount *amountView
	Every  string
	// Next is empty for one that has ended, and Last for one that goes on.
	Next, Last string
}

func (h *handlers) recurring(r *http.Request) (webserver.Page, error) {
	ctx := r.Context()
	if _, err := queryOf(r); err != nil {
		return webserver.Page{}, err
	}
	charges, err := h.p.GetRecurringCharges.GetRecurringCharges(ctx)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	names, err := h.loadRefs(ctx, needAccounts|needCategories)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	return webserver.Page{Name: "recurring", Title: "固定扣款", Nav: navRecurring, Data: buildRecurring(names, charges)}, nil
}

func buildRecurring(r *refs, in usecase.GetRecurringChargesOutput) recurringView {
	amount := func(instrument uuid.UUID, a *decimal.Decimal) *amountView {
		if a == nil {
			return nil
		}
		return new(r.money(instrument, *a))
	}
	var v recurringView
	for _, a := range in.PerMonth {
		v.PerMonth = append(v.PerMonth, r.money(a.InstrumentID, a.Amount))
	}
	byID := make(map[uuid.UUID]usecase.RecurringCharge, len(in.Charges))
	for _, c := range in.Charges {
		byID[c.ID] = c
		row := recurringRow{
			Name: c.Name, Account: r.accountName(c.AccountID), Category: r.categoryName(c.CategoryID), Amount: amount(c.InstrumentID, c.Amount), Every: everyMonths(c.EveryMonths),
		}
		if c.EndsOn != nil {
			row.Last = webserver.FormatDate(*c.EndsOn)
		}
		if c.NextDue == nil {
			v.Ended = append(v.Ended, row)
			continue
		}
		row.Next = webserver.FormatDate(*c.NextDue)
		v.Going = append(v.Going, row)
	}
	for _, d := range in.Due {
		c := byID[d.ChargeID]
		v.Due = append(v.Due, dueRow{Name: c.Name, Day: webserver.FormatDate(d.DueOn), Amount: amount(c.InstrumentID, c.Amount), Maybe: len(d.Maybe)})
	}
	return v
}

func everyMonths(n int) string {
	switch n {
	case 1:
		return "每月"
	case 12:
		return "每年"
	}
	return fmt.Sprintf("每 %d 個月", n)
}
