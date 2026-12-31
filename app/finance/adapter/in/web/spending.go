package web

import (
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/svgchart"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// The months the chart of the trend shows, and what the chart is called when they are the
// last twelve.
const (
	trendMonths      = 12
	lastTwelveMonths = "最近十二個月每月的支出"
)

// spendingView is what was spent in a period, by category, and in each of the
// months of the trend. Every chart has a table with the same numbers: the table is
// what is read, the chart a picture of it.
type spendingView struct {
	Nav periodNav
	// Begun is false for a period to come, and UnderWay true for the one that today is in.
	Begun, UnderWay bool
	Total           amountView
	// Top are the top-level categories, the largest first, each with the
	// subcategories it is made of.
	Top             []topCategoryView
	ByCategoryChart template.HTML
	// TrendTitle says which months the trend is of: the last twelve, or the twelve
	// that end with the month that the period ends in when that is not among them.
	TrendTitle string
	Trend      []trendRow
	TrendChart template.HTML
	// Compared is nil for a month to come, and for a period that is not a month: it is a
	// month that is compared with other months.
	Compared *comparedView
}

// comparedView is the month beside the month before and the same month of the year before.
// The columns of one of those in which nothing was spent, as before the ledger began, are
// left out: every amount would be an increase over nothing.
type comparedView struct {
	Month string
	// Days, LastMonth and LastYear say which days are compared.
	Days, LastMonth, LastYear string
	// Partial is whether the month is not over, so that parts of months are compared.
	Partial                   bool
	HasLastMonth, HasLastYear bool
	Rows                      []comparedRow
	Total                     comparedRow
}

type comparedRow struct {
	Name                        string
	Amount                      amountView
	LastMonth, SinceLastMonth   amountView
	LastYear, SinceLastYear     amountView
	ShowLastMonth, ShowLastYear bool
}

type topCategoryView struct {
	Name  string
	Total amountView
	Share string
	// Children are the subcategories, the largest first. When a category has some
	// and was also spent on itself, the rest is a child of its own, called Own.
	Children []childCategoryView
}

type childCategoryView struct {
	Name   string
	Amount amountView
	Share  string
}

type trendRow struct {
	Month    string
	Href     string
	Total    amountView
	Selected bool
	// Partial is true for the month that is not over.
	Partial bool
}

// ownLabel is the part of a category that was spent on the category itself and on
// none of its subcategories.
const ownLabel = "其他（直接記在這個類別）"

// spending reads what was spent in the period, which is this month when nothing says
// otherwise, and in the months of the chart, and for a month the months it is compared
// with: at most three calls and the list of categories.
func (h *handlers) spending(r *http.Request) (webserver.Page, error) {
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
	current := model.MonthOf(today)
	// The chart is by month: it is of the month the period ends in, or of this one when
	// today is in the period. Only a period that is a month is marked on it.
	last := p.Days.To
	if p.Days.Contains(today) {
		last = today
	}
	from, to := trendWindow(model.MonthOf(last), current)
	// A period that is gone by or to come and begins before those months ends the chart, so
	// that the chart has as much of it as twelve months hold.
	if !p.Days.Contains(today) && model.MonthOf(p.Days.From).Before(from) {
		to = model.MonthOf(p.Days.To)
		from = to.AddDate(0, -(trendMonths - 1), 0)
	}
	var selected time.Time
	in := usecase.GetSpendingInput{Days: &usecase.DayRange{From: p.Days.From, To: p.Days.To}}
	if p.Span == model.SpanMonth {
		selected = p.Days.From
		in = usecase.GetSpendingInput{Month: selected}
	}

	spent, err := h.p.GetSpending.GetSpending(ctx, in)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	trend, err := h.p.GetSpendingTrend.GetSpendingTrend(ctx, usecase.GetSpendingTrendInput{From: from, To: to})
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	var compared *usecase.GetSpendingComparisonOutput
	if p.Span == model.SpanMonth {
		out, err := h.p.GetSpendingComparison.GetSpendingComparison(ctx, usecase.GetSpendingComparisonInput{Month: selected})
		if err != nil {
			return webserver.Page{}, fail(err)
		}
		compared = &out
	}
	names, err := h.loadRefs(ctx, needCategories)
	if err != nil {
		return webserver.Page{}, fail(err)
	}

	trendTitle := lastTwelveMonths
	if !to.Equal(current) {
		trendTitle = fmt.Sprintf("%s 到 %s 每月的支出", webserver.FormatMonth(from), webserver.FormatMonth(to))
	}
	// On its last day a month is over, as the comparison of the page has it: none is
	// marked as not over then.
	unfinished := current
	if !today.Before(model.LastDayOf(today)) {
		unfinished = time.Time{}
	}
	v := buildSpending(names, p.title(), selected, unfinished, spent, trend.Months, trendTitle)
	v.Begun, v.UnderWay = !today.Before(p.Days.From), p.Days.Contains(today)
	v.Nav = p.nav("/app/spending", nil, today)
	if compared != nil {
		v.Compared = buildCompared(names, *compared)
	}
	return webserver.Page{Name: "spending", Title: "支出", Nav: navSpending, Data: v}, nil
}

// trendWindow is the twelve months the chart shows: those that end with the month
// today is in, which is where the eye looks for the last year, unless the month
// that is looked at is not among them. Then they end with that month, so that it is
// always one of the bars.
func trendWindow(selected, current time.Time) (from, to time.Time) {
	to = current
	if from = to.AddDate(0, -(trendMonths - 1), 0); selected.Before(from) || selected.After(to) {
		to = selected
		from = to.AddDate(0, -(trendMonths - 1), 0)
	}
	return from, to
}

// buildSpending lays out the period and the months of the trend. The use case gives
// each top-level category with its total, what was spent on it itself and its
// subcategories, so the page adds nothing up: the shares are shares of the total of
// the period, which title names. selected is the month marked in the trend, zero for
// none, and current the month that is not over.
func buildSpending(r *refs, title string, selected, current time.Time, spent usecase.GetSpendingOutput, months []usecase.MonthSpending, trendTitle string) spendingView {
	v := spendingView{Total: r.base(spent.Total), TrendTitle: trendTitle}

	bars := make([]svgchart.Bar, 0, len(spent.TopLevel))
	for _, t := range spent.TopLevel {
		name := r.categoryName(t.CategoryID)
		top := topCategoryView{Name: name, Total: r.base(t.Total), Share: webserver.FormatPercent(t.Total, spent.Total)}

		// The rows under a category: its subcategories and, when it has some, what was
		// spent on the category itself, the largest first.
		type child struct {
			name   string
			amount decimal.Decimal
		}
		children := make([]child, 0, len(t.Children)+1)
		for _, c := range t.Children {
			children = append(children, child{r.categoryName(c.CategoryID), c.Amount})
		}
		if len(t.Children) > 0 && !t.Own.IsZero() {
			children = append(children, child{ownLabel, t.Own})
		}
		slices.SortStableFunc(children, func(a, b child) int { return b.amount.Cmp(a.amount) })
		for _, c := range children {
			top.Children = append(top.Children, childCategoryView{Name: c.name, Amount: r.base(c.amount), Share: webserver.FormatPercent(c.amount, spent.Total)})
		}

		v.Top = append(v.Top, top)
		bars = append(bars, svgchart.Bar{Label: name, Value: t.Total, Text: top.Total.Text + " " + top.Total.Unit})
	}
	v.ByCategoryChart = svgchart.HBars(svgchart.Chart{ID: "by-category", Title: title + " 的支出（依類別）"}, bars)

	rows, columns := trendBars(r, months, selected, current)
	v.Trend = rows
	v.TrendChart = svgchart.Columns(svgchart.Chart{ID: "trend", Title: trendTitle}, columns)
	return v
}

// buildCompared lays the comparison out; the differences are the use case's.
func buildCompared(r *refs, in usecase.GetSpendingComparisonOutput) *comparedView {
	hasMonth, hasYear := !in.Total.LastMonth.IsZero(), !in.Total.LastYear.IsZero()
	if !in.Begun {
		return nil
	}
	days := func(d usecase.DayRange) string {
		return webserver.FormatDate(d.From) + " 到 " + webserver.FormatDate(d.To)
	}
	row := func(name string, c usecase.ComparedSpending) comparedRow {
		return comparedRow{
			Name: name, Amount: r.base(c.Amount),
			LastMonth: r.base(c.LastMonth), SinceLastMonth: r.changed(model.BaseCurrencyID, c.SinceLastMonth), ShowLastMonth: hasMonth,
			LastYear: r.base(c.LastYear), SinceLastYear: r.changed(model.BaseCurrencyID, c.SinceLastYear), ShowLastYear: hasYear,
		}
	}
	v := &comparedView{
		Month: webserver.FormatMonth(in.Days.From), Days: days(in.Days), LastMonth: days(in.LastMonth), LastYear: days(in.LastYear),
		Partial:      in.Days.To.Before(model.LastDayOf(in.Days.From)),
		HasLastMonth: hasMonth, HasLastYear: hasYear,
		Total: row("合計", in.Total),
	}
	for _, c := range in.Categories {
		v.Rows = append(v.Rows, row(r.categoryName(c.CategoryID), c.ComparedSpending))
	}
	return v
}

// trendBars is the months of a trend as the rows of the table that has their numbers
// and the columns that draw them, the selected month marked in both: each month links
// to the spending of that month. The number of a month is the use case's.
func trendBars(r *refs, months []usecase.MonthSpending, selected, current time.Time) ([]trendRow, []svgchart.Bar) {
	rows := make([]trendRow, 0, len(months))
	columns := make([]svgchart.Bar, 0, len(months))
	for _, m := range months {
		chosen := m.Month.Equal(selected)
		total := r.base(m.Total)
		href := monthLink("/app/spending", m.Month)
		rows = append(rows, trendRow{Month: webserver.FormatMonth(m.Month), Href: href, Total: total, Selected: chosen, Partial: m.Month.Equal(current)})
		columns = append(columns, svgchart.Bar{
			Label:     strconv.Itoa(int(m.Month.Month())) + "月",
			Value:     m.Total,
			Text:      total.Text + " " + total.Unit,
			Href:      href,
			Highlight: chosen,
		})
	}
	return rows, columns
}
