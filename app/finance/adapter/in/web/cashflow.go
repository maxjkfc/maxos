package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// cashFlowView is what is known to be paid in the months to come.
type cashFlowView struct {
	// Spans are the numbers of months to look at instead.
	Spans           []spanLink
	Day             string
	Months          int
	Cash, Due, Left amountView
	// Short is the payment that the money in the accounts does not reach, and empty when it
	// pays for all of them.
	Short    string
	Rows     []cashMonthRow
	Payments []cashPaymentRow
	Average  *cashAverageView
	// Without are the currencies whose rate is missing.
	Without []string
}

type cashMonthRow struct {
	Month                   string
	Current                 bool
	Cards, Other, Due, Left amountView
	// AtHand is nil for the month of today, and without an average.
	AtHand *amountView
}

type cashPaymentRow struct {
	// When is empty for a card that has no day to be paid by.
	When string
	Late bool
	// Who is the card that is paid or the charge, and From the account that a charge is of.
	Who, From string
	Parts     []netWorthPart
	Amount    amountView
	// Unknown are the charges in it whose amount is not known.
	Unknown []string
	Left    amountView
}

type cashAverageView struct {
	Months                         int
	Earned, Expense, Saved, AtHand amountView
}

func (h *handlers) cashFlow(r *http.Request) (webserver.Page, error) {
	ctx := r.Context()
	q, err := queryOf(r, "months")
	if err != nil {
		return webserver.Page{}, err
	}
	months := usecase.CashFlowMonths
	if value := q.Get("months"); value != "" {
		if months, err = strconv.Atoi(value); err != nil || months < 1 || months > usecase.MaxCashFlowMonths {
			return webserver.Page{}, webserver.BadRequest(fmt.Sprintf("months 必須是 1 到 %d 的整數。", usecase.MaxCashFlowMonths))
		}
	}
	flow, err := h.p.GetCashFlow.GetCashFlow(ctx, usecase.GetCashFlowInput{Months: months})
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	names, err := h.loadRefs(ctx, 0)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	v := buildCashFlow(names, flow)
	for _, n := range cashFlowSpans {
		v.Spans = append(v.Spans, spanLink{Label: strconv.Itoa(n) + " 個月", Href: link("/app/cashflow", url.Values{"months": {strconv.Itoa(n)}}), Selected: n == months})
	}
	return webserver.Page{Name: "cashflow", Title: "現金流預測", Nav: navCashFlow, Data: v}, nil
}

// cashFlowSpans are the numbers of months that the page offers; any other up to
// usecase.MaxCashFlowMonths is read from the address.
var cashFlowSpans = []int{3, 6, 12, 24}

func buildCashFlow(r *refs, in usecase.CashFlow) cashFlowView {
	v := cashFlowView{
		Day: webserver.FormatDate(in.Day), Months: len(in.Months), Cash: r.base(in.Cash), Due: r.base(in.Due), Left: r.base(in.Left), Without: in.Without,
	}
	for i, m := range in.Months {
		row := cashMonthRow{Month: webserver.FormatMonth(m.Month), Current: i == 0, Cards: r.base(m.Cards), Other: r.base(m.Other), Due: r.base(m.Due), Left: r.base(m.Left)}
		if m.AtHand != nil {
			row.AtHand = new(r.base(*m.AtHand))
		}
		v.Rows = append(v.Rows, row)
	}
	for _, p := range in.Payments {
		row := cashPaymentRow{Late: p.Late, Who: p.Account, Amount: r.base(p.Amount), Unknown: p.Unknown, Left: r.base(p.Left)}
		if p.DueOn != nil {
			row.When = webserver.FormatDate(*p.DueOn)
		}
		billed := "已結帳還沒繳的"
		switch {
		case !p.Card && p.Charge != "":
			row.Who, row.From = p.Charge, p.Account
		case !p.Card:
		case p.DueOn == nil:
			billed = "現在欠的"
		}
		for _, part := range []struct {
			label  string
			amount decimal.Decimal
		}{{billed, p.Billed}, {"還沒結帳，到今天為止", p.Open}, {"分期", p.Instalments}, {"固定扣款", p.Charges}, {"卡裡多的錢先抵掉", p.Credit.Neg()}} {
			// A charge of an account that is no card is nothing but itself.
			if !part.amount.IsZero() && (p.Card || p.Charge == "") {
				row.Parts = append(row.Parts, netWorthPart{part.label, r.base(part.amount)})
			}
		}
		if v.Short == "" && p.Left.IsNegative() {
			v.Short = row.Who
			if row.When != "" {
				v.Short = row.When + " 的" + row.Who
			}
		}
		v.Payments = append(v.Payments, row)
	}
	if a := in.Average; a != nil {
		v.Average = &cashAverageView{Months: a.Months, Earned: r.base(a.Earned), Expense: r.base(a.Expense), Saved: r.signed(model.BaseCurrencyID, a.Saved), AtHand: r.base(a.AtHand)}
	}
	return v
}
