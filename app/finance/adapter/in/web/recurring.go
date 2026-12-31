package web

import (
	"cmp"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

const recurringHref = "/app/recurring"

// recurringView is the charges that come back, and those of them that are due.
type recurringView struct {
	Done, Refused string
	// Answers is whether the page takes answers of what is due, and Cancel then the
	// charges that can be cancelled before they are.
	Answers  bool
	Cancel   []choice
	PerMonth []amountView
	Due      []dueRow
	Going    []recurringRow
	Ended    []recurringRow
}

type dueRow struct {
	Name, Account string
	Day           string
	Amount        *amountView
	// Fill is what the field of the amount begins with, in Currency; empty when the amount
	// differs every time.
	Fill, Currency string
	Maybe          []maybeRow
	// Href is what the forms of the answers are sent under, Key the anchor of the card,
	// and Terms the account and currency that it is said to be charged in.
	Href, Key, Terms string
	// AsksForeign says that the account has a fee for a purchase abroad, and Foreign that
	// this was said to be one.
	AsksForeign, Foreign bool
	// Refused is why the last answer was not taken.
	Refused string
}

// maybeRow is an expense that may be the charge.
type maybeRow struct {
	ID, Name, Day string
	Amount        *amountView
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
	q, err := queryOf(r, "done", "refused", fieldCharge, fieldDay, fieldAmount, fieldForeign)
	if err != nil {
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
	v := buildRecurring(names, charges)
	v.Answers = h.answers
	v.Done, v.Refused = recurringDone[q.Get("done")], recurringRefused[refusal(q.Get("refused"))]
	if v.Answers {
		// What was refused is said in the card it is of, when that is there still.
		told, err := h.fillAnswers(ctx, &v, charges, q)
		if err != nil {
			return webserver.Page{}, fail(err)
		}
		if told {
			v.Refused = ""
		}
	}
	return webserver.Page{Name: "recurring", Title: "固定扣款", Nav: navRecurring, Data: v}, nil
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
		v.Cancel = append(v.Cancel, choice{Value: c.ID.String(), Label: c.Name})
	}
	for _, d := range in.Due {
		c := byID[d.ChargeID]
		day := webserver.FormatDate(d.DueOn)
		row := dueRow{
			Name: c.Name, Account: r.accountName(c.AccountID), Day: day, Amount: amount(c.InstrumentID, c.Amount),
			Currency: r.money(c.InstrumentID, decimal.Zero).Unit, Href: recurringHref + "/" + c.ID.String() + "/" + day,
			Key: chargeKey(c.ID.String(), day), Terms: chargeTerms(c),
		}
		if c.Amount != nil {
			row.Fill = c.Amount.String()
		}
		for _, t := range d.Maybe {
			name, _, _ := strings.Cut(t.Description, "\n")
			maybe := maybeRow{ID: t.ID.String(), Name: cmp.Or(name, t.Merchant, "沒有說明的支出"), Day: webserver.FormatDate(t.OccurredOn)}
			for _, p := range t.Postings {
				if p.AccountID != nil && p.Book == string(model.BookAccount) {
					maybe.Amount = new(r.money(p.InstrumentID, p.Quantity.Neg()))
					break
				}
			}
			row.Maybe = append(row.Maybe, maybe)
		}
		v.Due = append(v.Due, row)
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
