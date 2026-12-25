package web

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/svgchart"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

const (
	dashboardHref    = "/app/dashboard"
	transactionsHref = "/app/transactions"
	// latestRows is how many transactions the dashboard lists; the list has them all.
	latestRows = 20
	// dashboardBars is how many categories are drawn; the table has them all.
	dashboardBars = 8
	narrowChart   = 240
)

// dashboardView is how a period went: what was earned and spent, step by step and by category,
// and its latest transactions.
type dashboardView struct {
	Nav periodNav
	// Begun is false for a period to come.
	Begun bool
	// UnderWay tells that days of it are still to come, of which nothing is listed.
	UnderWay bool
	// Before is the days it is compared with, which are only a part of the period before when
	// Partial.
	Before  string
	Partial bool

	Expense, Income, Rewards, Saved dashboardFigure

	Chart, ChartNarrow             template.HTML
	IncomeChart, IncomeChartNarrow template.HTML
	SavedChart, SavedChartNarrow   template.HTML
	// Worth is the net worth at the end of each of the last months, whatever the period is,
	// and WorthNow what it is today; WorthHref is the page that says what it is made of.
	Worth, WorthNarrow template.HTML
	WorthNow           *amountView
	WorthHref          string
	// WorthMissing are the codes of what has no price today, which WorthNow is without, and
	// WorthGaps tells that an earlier month is without something too.
	WorthMissing []string
	WorthGaps    bool
	StepLabel    string
	Steps        []dashboardStep

	Bars       template.HTML
	Categories []dashboardCategory

	Rows    []txRow
	HasMore bool
	List    string
}

type dashboardFigure struct{ Amount, Before, Since amountView }

type dashboardStep struct {
	Label, Href            string
	Income, Expense, Saved amountView
	Current                bool
}

type dashboardCategory struct {
	Name, Href, Share string
	Amount, Since     amountView
}

// dashboard reads the report of the period and its latest transactions.
func (h *handlers) dashboard(r *http.Request) (webserver.Page, error) {
	ctx := r.Context()
	q, err := queryOf(r, periodParams...)
	if err != nil {
		return webserver.Page{}, err
	}
	today := h.today()
	p, err := periodParam(q, today)
	if err != nil {
		return webserver.Page{}, err
	}
	report, err := h.p.GetPeriodReport.GetPeriodReport(ctx, usecase.GetPeriodReportInput{Span: string(p.Span), From: p.Days.From, To: p.Days.To})
	if errors.Is(err, usecase.ErrPeriodTooLong) {
		return webserver.Page{}, webserver.BadRequest("區間最長 " + strconv.Itoa(usecase.MaxPeriodYears) + " 年。")
	}
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	// The latest are those that happened: the periods of instalment plans to come are in the
	// list of the transactions.
	counted := p
	if p.Days.Contains(today) && today.Before(p.Days.To) {
		counted = period{Days: model.Days{From: p.Days.From, To: today}}
	}
	listed, err := h.p.ListTransactions.ListTransactions(ctx, usecase.ListTransactionsInput{From: &counted.Days.From, To: &counted.Days.To, Limit: latestRows})
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	names, err := h.loadRefs(ctx, needAccounts|needCategories|needAreas|needProjects|needParties)
	if err != nil {
		return webserver.Page{}, fail(err)
	}

	v := buildDashboard(names, p, counted, report)
	v.Nav = p.nav(dashboardHref, nil, today)
	for i, s := range report.Steps {
		if (model.Days{From: s.Days.From, To: s.Days.To}).Contains(today) {
			v.Steps[i].Current = true
		}
	}
	v.Chart, v.ChartNarrow = stepCharts(names, p, report, v.Steps, "dashboard-expense", "支出", func(s usecase.PeriodStep) decimal.Decimal { return s.Expense })
	v.IncomeChart, v.IncomeChartNarrow = stepCharts(names, p, report, v.Steps, "dashboard-income", "收入", func(s usecase.PeriodStep) decimal.Decimal { return s.Income })
	v.SavedChart, v.SavedChartNarrow = savedCharts(names, p, report, v.Steps)
	v.WorthHref = webserver.Prefix + "/networth"
	// The net worth asks for prices, which may be waited for: a period to come shows none of it.
	if report.Begun {
		worth, err := h.p.GetNetWorth.GetNetWorth(ctx, usecase.GetNetWorthInput{})
		if err != nil {
			return webserver.Page{}, fail(err)
		}
		v.Worth, v.WorthNarrow = worthCharts(names, worth.Months)
		if n := len(worth.Months); n > 0 {
			// It is an amount, not a change: it has a sign only when it is below nothing.
			v.WorthNow = new(names.base(worth.Total))
			v.WorthMissing = worth.Months[n-1].Missing
			v.WorthGaps = slices.ContainsFunc(worth.Months[:n-1], func(m usecase.NetWorthMonth) bool { return len(m.Missing) > 0 })
		}
	}
	for _, t := range listed.Transactions {
		v.Rows = append(v.Rows, buildRow(names, t, h.location()))
	}
	v.UnderWay = counted != p
	v.HasMore, v.List = listed.HasMore, p.link(transactionsHref, nil)
	return webserver.Page{Name: "dashboard", Title: "儀表板", Nav: navDashboard, Data: v}, nil
}

// buildDashboard lays the report of the period out. counted is the part of it that has gone by,
// which is what the figures are of, and so the lists that they link to.
func buildDashboard(r *refs, p, counted period, in usecase.PeriodReport) dashboardView {
	figure := func(now, before, since decimal.Decimal) dashboardFigure {
		return dashboardFigure{Amount: r.base(now), Before: r.plain(model.BaseCurrencyID, before), Since: r.changed(model.BaseCurrencyID, since)}
	}
	v := dashboardView{
		Begun: in.Begun, Partial: in.Partial, Before: daysText(model.Days(in.Before)),
		Expense: figure(in.Expense, in.Previous.Expense, in.Since.Expense),
		Income:  figure(in.Income, in.Previous.Income, in.Since.Income),
		Rewards: figure(in.Rewards, in.Previous.Rewards, in.Since.Rewards),
		Saved:   figure(in.Saved, in.Previous.Saved, in.Since.Saved),
	}
	v.Saved.Amount = r.signed(model.BaseCurrencyID, in.Saved)

	step := model.Span(in.Step)
	for _, s := range spanLabels {
		if s.Span == step {
			v.StepLabel = "每" + s.Label
		}
	}
	for _, s := range in.Steps {
		of := periodOfDays(step, model.Days(s.Days))
		v.Steps = append(v.Steps, dashboardStep{
			Label: of.title(), Href: of.link(dashboardHref, nil),
			Income: r.base(s.Income), Expense: r.base(s.Expense), Saved: r.changed(model.BaseCurrencyID, s.Saved),
		})
	}

	var bars []svgchart.Bar
	for _, c := range in.Categories {
		row := dashboardCategory{
			Name: r.categoryName(c.CategoryID), Share: webserver.FormatPercent(c.Amount, in.Expense),
			Amount: r.base(c.Amount), Since: r.changed(model.BaseCurrencyID, c.Since),
			Href: counted.link(transactionsHref, url.Values{"category": {c.CategoryID.String()}, "status": {string(model.StatusConfirmed)}}),
		}
		v.Categories = append(v.Categories, row)
		if c.Amount.IsPositive() && len(bars) < dashboardBars {
			bars = append(bars, svgchart.Bar{Label: row.Name, Value: c.Amount, Text: row.Amount.Text + " " + row.Amount.Unit, Href: row.Href})
		}
	}
	v.Bars = svgchart.HBars(svgchart.Chart{ID: "by-category", Title: p.title() + " 的支出（依類別）"}, bars)
	return v
}

// stepCharts draws one amount of each step, what was spent or what came in, for a wide screen
// and for a phone. id names the chart on the page, apart from the heading of its card, whose id
// ends in -title as those of the chart do, and what says what the amount is. There is
// no chart of a period of one step, nor of one in which there was none of it.
func stepCharts(r *refs, p period, in usecase.PeriodReport, steps []dashboardStep, id, what string, of func(usecase.PeriodStep) decimal.Decimal) (wide, narrow template.HTML) {
	if len(in.Steps) < 2 {
		return "", ""
	}
	any := false
	bars := make([]svgchart.Bar, len(in.Steps))
	for i, s := range in.Steps {
		value := of(s)
		any = any || value.IsPositive()
		amount := r.base(value)
		bars[i] = svgchart.Bar{
			Label: stepLabel(p.Span, model.Span(in.Step), model.Days(s.Days), i, len(in.Steps)), Value: value,
			Text: amount.Text + " " + amount.Unit, Href: steps[i].Href, Highlight: steps[i].Current,
		}
	}
	if !any {
		return "", ""
	}
	chart := svgchart.Chart{ID: id, Title: p.title() + " 的" + what, MarkMax: true, NumbersApart: true}
	wide = svgchart.Columns(chart, bars)
	chart.ID, chart.Width = id+"-narrow", narrowChart
	return wide, svgchart.Columns(chart, bars)
}

// savedCharts draws what was left of each step, what came in less what was spent, which is
// below nothing when more was spent: for a wide screen and for a phone. There is no chart of a
// period of one step, nor of one in which nothing was left or missing in any step.
func savedCharts(r *refs, p period, in usecase.PeriodReport, steps []dashboardStep) (wide, narrow template.HTML) {
	if len(in.Steps) < 2 {
		return "", ""
	}
	any := false
	bars := make([]svgchart.Bar, len(in.Steps))
	for i, s := range in.Steps {
		any = any || !s.Saved.IsZero()
		amount := r.signed(model.BaseCurrencyID, s.Saved)
		bars[i] = svgchart.Bar{
			Label: stepLabel(p.Span, model.Span(in.Step), model.Days(s.Days), i, len(in.Steps)), Value: s.Saved,
			Text: amount.Text + " " + amount.Unit, Href: steps[i].Href, Highlight: steps[i].Current,
		}
	}
	if !any {
		return "", ""
	}
	chart := svgchart.Chart{ID: "dashboard-saved", Title: p.title() + " 存下來的錢"}
	wide = svgchart.SignedColumns(chart, bars)
	chart.ID, chart.Width = "dashboard-saved-narrow", narrowChart
	return wide, svgchart.SignedColumns(chart, bars)
}

// worthCharts draws the net worth at the end of each month, the one today is in last, for a
// wide screen and for a phone. A month that is without what had no price says so in what
// is read of its column, in a word: that text is written on the chart too when the column
// is the largest, where a list of codes would run off it; the codes are beside today's
// figure and on the page of the net worth. When a month is below nothing the columns hang
// from the line along zero.
func worthCharts(r *refs, months []usecase.NetWorthMonth) (wide, narrow template.HTML) {
	if len(months) == 0 {
		return "", ""
	}
	below := false
	bars := make([]svgchart.Bar, len(months))
	for i, m := range months {
		below = below || m.Total.IsNegative()
		total := r.base(m.Total)
		text := total.Text + " " + total.Unit
		if len(m.Missing) > 0 {
			text += "（不完整）"
		}
		bars[i] = svgchart.Bar{Label: strconv.Itoa(int(m.Month.Month())) + "月", Value: m.Total, Text: text, Highlight: i == len(months)-1}
	}
	draw := svgchart.Columns
	if below {
		draw = svgchart.SignedColumns
	}
	chart := svgchart.Chart{ID: "dashboard-worth", Title: "每個月底的淨資產", MarkMax: true, NumbersApart: true}
	wide = draw(chart, bars)
	chart.ID, chart.Width = "dashboard-worth-narrow", narrowChart
	return wide, draw(chart, bars)
}

// stepLabel is what is written under a column: not under every one when there are too many for
// their labels to be apart.
func stepLabel(of, step model.Span, d model.Days, i, n int) string {
	every := func(k int) bool { return i%k == 0 }
	switch step {
	case model.SpanDay:
		day := d.From.Day()
		switch {
		case of == model.SpanWeek:
			return weekdayLabel(d.From)
		case n <= 10 || day == 1 || day%5 == 0 && day < 30:
			return strconv.Itoa(day)
		}
	case model.SpanWeek:
		if every(4) {
			return d.From.Format("1/2")
		}
	case model.SpanMonth:
		if n <= 12 || every(3) {
			return strconv.Itoa(int(d.From.Month())) + "月"
		}
	case model.SpanYear:
		if n <= 8 || every(5) {
			return d.From.Format("2006")
		}
	}
	return ""
}
