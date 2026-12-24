package web

import (
	"net/http"
	"net/url"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// investmentsView is what is held of what is not a currency, and what was gained by it.
type investmentsView struct {
	Day  string
	Rows []investmentRow
	// Total has the sums of those that everything is known of.
	Total  investmentFigures
	Return *returnView
	// Benchmark is nil when there is none to compare with; NoBenchmark says why when something
	// is held all the same, and is empty otherwise.
	Benchmark   *benchmarkView
	NoBenchmark string
	Dividends   amountView
	Incomplete  bool
	// Estimated is whether any of the rows is.
	Estimated bool
	// Corrected is whether the owner set the cost of any.
	Corrected bool
}

type investmentRow struct {
	Code, Name string
	// Kind is what it is, and Href the list of its transactions.
	Kind, Href string
	// Dividends is nil for what has paid none.
	Dividends   *amountView
	Quantity    amountView
	AverageCost string
	Price       string
	// Held is whether there is any of it now.
	Held      bool
	PriceOn   string
	CostSetOn string
	Estimated bool
	// RealisedEstimated is of the realised gain, and Estimated of the cost.
	RealisedEstimated bool
	// Return is nil when it cannot be told.
	Return *returnView
	investmentFigures
}

// benchmarkView is what the same money would have come to in the market.
type benchmarkView struct {
	Code              string
	Held, Value, Lead amountView
	// Behind is whether the market did better.
	Behind      bool
	Own, Market returnView
	// PriceOn is the day that the price of the market is of, when that is not today.
	PriceOn string
	// Without are the codes of what is held and not in it.
	Without []string
}

// returnView is what the money that was put in has earned: the rate, with its sign, whether
// it is below nothing, and what time it is of.
type returnView struct {
	Percent  string
	Negative bool
	// Note is "年化" for a rate of a year, and otherwise says that it is of the whole time.
	Note  string
	Since string
}

func returnOf(r *usecase.InvestmentReturn) *returnView {
	if r == nil {
		return nil
	}
	v := &returnView{Percent: webserver.FormatAmount(r.Percent, 1) + "%", Negative: r.Percent.IsNegative(), Note: "整段期間，未年化", Since: webserver.FormatDate(r.Since)}
	if r.Percent.IsPositive() {
		v.Percent = "+" + v.Percent
	}
	if r.Annualised {
		v.Note = "年化"
	}
	return v
}

// investmentFigures are nil for what is not known. Rate is the unrealised gain over the cost.
type investmentFigures struct {
	Cost, Value, Unrealised, Realised *amountView
	Rate                              string
}

func (h *handlers) investments(r *http.Request) (webserver.Page, error) {
	ctx := r.Context()
	if _, err := queryOf(r); err != nil {
		return webserver.Page{}, err
	}
	in, err := h.p.GetInvestments.GetInvestments(ctx)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	names, err := h.loadRefs(ctx, 0)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	return webserver.Page{Name: "investments", Title: "投資", Nav: navInvestments, Data: buildInvestments(names, in)}, nil
}

func buildInvestments(r *refs, in usecase.GetInvestmentsOutput) investmentsView {
	figures := func(cost, value, unrealised, realised *decimal.Decimal) investmentFigures {
		var f investmentFigures
		if cost != nil {
			f.Cost = new(r.base(*cost))
		}
		if value != nil {
			f.Value = new(r.base(*value))
		}
		// A loss is a loss: these are the figures that are red for being below nothing.
		if unrealised != nil {
			f.Unrealised = new(r.signed(model.BaseCurrencyID, *unrealised))
			if cost != nil && cost.IsPositive() {
				f.Rate = webserver.FormatPercent(*unrealised, *cost)
			}
		}
		if realised != nil {
			f.Realised = new(r.signed(model.BaseCurrencyID, *realised))
		}
		return f
	}
	v := investmentsView{
		Day: webserver.FormatDate(in.Day), Incomplete: in.Incomplete,
		Total:     figures(in.Cost, in.Value, in.Unrealised, &in.Realised),
		Return:    returnOf(in.Return),
		Dividends: r.base(in.Dividends), NoBenchmark: string(in.NoBenchmark),
	}
	if b := in.Benchmark; b != nil {
		v.Benchmark = &benchmarkView{
			Code: b.Code, Held: r.base(b.Held), Value: r.base(b.Value), Lead: r.base(b.Lead.Abs()), Behind: b.Lead.IsNegative(),
			Own: *returnOf(&b.Own), Market: *returnOf(&b.Market), Without: b.Without,
		}
		if !b.PriceOn.Equal(in.Day) {
			v.Benchmark.PriceOn = webserver.FormatDate(b.PriceOn)
		}
	}
	for _, i := range in.Investments {
		instrument, _ := r.instrument(i.InstrumentID)
		row := investmentRow{
			Code: instrument.Code, Name: instrument.Name, Quantity: r.money(i.InstrumentID, i.Quantity), Held: !i.Quantity.IsZero(), Estimated: i.Estimated, RealisedEstimated: i.RealisedEstimated,
			investmentFigures: figures(i.Cost, i.Value, i.Unrealised, i.Realised),
			Return:            returnOf(i.Return),
		}
		if i.AverageCost != nil && (i.CostSetOn != nil || !i.AverageCost.IsZero()) {
			row.AverageCost = webserver.FormatAmount(*i.AverageCost, pricePlaces(*i.AverageCost))
		}
		if !i.Dividends.IsZero() {
			row.Dividends = new(r.base(i.Dividends))
		}
		row.Kind = instrumentKindLabel(instrument.Kind)
		row.Href = period{Days: model.Days{From: i.Since, To: in.Day}}.link(transactionsHref, url.Values{"instrument": {i.InstrumentID.String()}})
		if i.CostSetOn != nil {
			row.CostSetOn = webserver.FormatDate(*i.CostSetOn)
			v.Corrected = true
		}
		if i.Price != nil {
			row.Price, row.PriceOn = webserver.FormatAmount(*i.Price, pricePlaces(*i.Price)), webserver.FormatDate(*i.PriceOn)
		}
		v.Estimated = v.Estimated || i.Estimated || i.RealisedEstimated
		v.Rows = append(v.Rows, row)
	}
	return v
}
