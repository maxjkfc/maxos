package web

import (
	"html/template"
	"net/http"
	"slices"
	"strconv"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/svgchart"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// netWorthView is what everything is worth today, what it is made of, and how it came to it.
type netWorthView struct {
	Day   string
	Total amountView
	// Missing are the codes of what has no price today, which the total is without.
	Missing []string
	Lines   []netWorthLine
	// Groups are the ways the total is divided; a way that has no shares is left out.
	Groups []netWorthGroup
	// Unsettled tells that the ways by account are left out, because the ledger changed while
	// the page was being made.
	Unsettled bool
	Chart     template.HTML
	Months    []netWorthMonth
	// Short are the months whose total leaves out what had no price: the chart does not tell
	// them from the others, and the table that does is folded away.
	Short []netWorthMonth
	// Savings and Reserve are nil when there is no month that tells them.
	Savings *savingsView
	Reserve *reserveView
	// ReserveWithout are the currencies whose rate is missing, for which there is no reserve.
	ReserveWithout []string
	// Goal is nil when the owner has set none.
	Goal *goalView
	// Mix is nil when the owner has set none.
	Mix *mixView
}

// mixView is the mix that the owner wants, beside what the net worth is made of.
type mixView struct {
	// Compared is false when the net worth is not above nothing, and only what is wanted and
	// what there is are written.
	Compared bool
	Band     string
	// Off is whether any sort is that far from what is wanted.
	Off  bool
	Rows []mixRow
	// Missing are the codes of what has no price today, which every figure is without.
	Missing []string
}

type mixRow struct {
	Label           string
	Target, Percent string
	Value           amountView
	TargetValue     *amountView
	// Move is what is to be added, with its sign; nil when nothing is compared.
	Move *amountView
	Off  bool
}

// goalView is the goal of the owner and how far the net worth is from it. The texts are empty
// for what there is not.
type goalView struct {
	Amount, Left  amountView
	Percent       string
	Reached, Late bool
	// ThisMonth is whether the day to reach it by is in the month of today.
	ThisMonth     bool
	ReachBy       string
	MonthlySaved  *amountView
	MonthsToGo    string
	ExpectedIn    string
	MonthsLeft    string
	NeededMonthly *amountView
}

// savingsView is what was saved in the months that tell how the owner lives.
type savingsView struct {
	Rate                   string
	Months                 int
	From, To               string
	Earned, Expense, Saved amountView
}

// reserveView is how long the money at hand would last.
type reserveView struct {
	Months                 string
	AtHand, MonthlyExpense amountView
	OverMonths             int
}

type netWorthLine struct {
	Code string
	Name string
	// Parts say what the quantity is made of, when it is of more than accounts.
	Quantity amountView
	Parts    []netWorthPart
	Price    string
	PriceOn  string
	Value    *amountView
	Percent  string
}

// netWorthGroup is one way of dividing the net worth, and its shares.
type netWorthGroup struct {
	Title  string
	Column string
	Shares []netWorthShare
	Chart  template.HTML
}

type netWorthShare struct {
	// amount is Value as a number, for the chart.
	amount  decimal.Decimal
	Label   string
	Value   amountView
	Percent string
}

type netWorthPart struct {
	Label  string
	Amount amountView
}

type netWorthMonth struct {
	Month   string
	Current bool
	Total   amountView
	Missing []string
	Change  *netWorthChange
}

type netWorthChange struct {
	Total, Income, Rewards, Expense, Investment, FX, Other amountView
}

// netWorth reads the net worth, and the instruments that name what it is made of.
func (h *handlers) netWorth(r *http.Request) (webserver.Page, error) {
	ctx := r.Context()
	if _, err := queryOf(r); err != nil {
		return webserver.Page{}, err
	}
	worth, err := h.p.GetNetWorth.GetNetWorth(ctx, usecase.GetNetWorthInput{Composition: true, Goal: true, Mix: true})
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	names, err := h.loadRefs(ctx, needInstitutions)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	return webserver.Page{Name: "networth", Title: "淨資產", Nav: navNetWorth, Data: buildNetWorth(names, worth)}, nil
}

func buildNetWorth(r *refs, in usecase.GetNetWorthOutput) netWorthView {
	v := netWorthView{Day: webserver.FormatDate(in.Day), Total: r.base(in.Total), Unsettled: in.Unsettled}
	for _, l := range in.Lines {
		i, _ := r.instrument(l.InstrumentID)
		line := netWorthLine{Code: i.Code, Name: i.Name, Quantity: r.money(l.InstrumentID, l.Quantity)}
		for _, part := range []struct {
			label  string
			amount decimal.Decimal
		}{{"帳戶", l.Held}, {dealingLabel, l.Dealings}, {unbilledLabel, l.Unbilled}} {
			if !part.amount.IsZero() {
				line.Parts = append(line.Parts, netWorthPart{part.label, r.money(l.InstrumentID, part.amount)})
			}
		}
		if len(line.Parts) == 1 && !l.Held.IsZero() {
			line.Parts = nil
		}
		switch {
		case l.Value == nil:
			v.Missing = append(v.Missing, i.Code)
		case l.InstrumentID != model.BaseCurrencyID:
			line.Price, line.PriceOn = webserver.FormatAmount(*l.Price, pricePlaces(*l.Price)), webserver.FormatDate(*l.PriceOn)
		}
		if l.Value != nil {
			line.Value = new(r.base(*l.Value))
		}
		line.Percent = percentText(l.Percent)
		v.Lines = append(v.Lines, line)
	}

	classes := netWorthGroup{Title: "依標的的種類", Column: "種類"}
	for _, s := range in.Classes {
		classes.Shares = append(classes.Shares, shareView(r, netWorthClassLabel(s.Class), s.NetWorthShare))
	}
	kinds := netWorthGroup{Title: "依帳戶的種類", Column: "帳戶的種類"}
	for _, s := range in.AccountKinds {
		kinds.Shares = append(kinds.Shares, shareView(r, holderLabel(s, accountKindLabel(s.AccountKind)), s.NetWorthShare))
	}
	institutions := netWorthGroup{Title: "依機構", Column: "機構"}
	for _, s := range in.Institutions {
		label := "沒有機構"
		if s.InstitutionID != nil {
			label = r.name(*s.InstitutionID)
		}
		institutions.Shares = append(institutions.Shares, shareView(r, holderLabel(s, label), s.NetWorthShare))
	}
	for i, g := range []netWorthGroup{classes, kinds, institutions} {
		if len(g.Shares) > 0 {
			// The table has the same numbers: the chart is a picture of it. What is owed
			// has no bar, and its amount beside the empty track says why.
			bars := make([]svgchart.Bar, len(g.Shares))
			for j, s := range g.Shares {
				bars[j] = svgchart.Bar{Label: s.Label, Value: s.amount, Text: s.Value.Text + " " + s.Value.Unit}
			}
			g.Chart = svgchart.HBars(svgchart.Chart{ID: "made-of-" + strconv.Itoa(i), Title: "淨資產" + g.Title}, bars)
			v.Groups = append(v.Groups, g)
		}
	}

	if s := in.Savings; s != nil {
		v.Savings = &savingsView{
			Rate: percentText(s.Rate), Months: s.Months, From: webserver.FormatMonth(s.From), To: webserver.FormatMonth(s.To),
			Earned: r.base(s.Earned), Expense: r.base(s.Expense), Saved: r.signed(model.BaseCurrencyID, s.Saved),
		}
	}
	v.ReserveWithout = in.ReserveWithout
	if g := in.Goal; g != nil {
		goal := &goalView{
			Amount: r.base(g.Amount), Left: r.base(g.Left), Percent: webserver.FormatAmount(g.Percent, 1) + "%", Reached: g.Reached, Late: g.Late,
		}
		if g.ReachBy != nil {
			goal.ReachBy = webserver.FormatDate(*g.ReachBy)
		}
		if g.MonthlySaved != nil {
			goal.MonthlySaved = new(r.signed(model.BaseCurrencyID, *g.MonthlySaved))
		}
		if g.MonthsToGo != nil {
			goal.MonthsToGo, goal.ExpectedIn = strconv.Itoa(*g.MonthsToGo), webserver.FormatMonth(*g.ExpectedIn)
		}
		if g.MonthsLeft != nil {
			goal.MonthsLeft, goal.NeededMonthly, goal.ThisMonth = strconv.Itoa(*g.MonthsLeft), new(r.base(*g.NeededMonthly)), *g.MonthsLeft == 0
		}
		v.Goal = goal
	}
	if m := in.Mix; m != nil {
		mix := &mixView{Compared: m.Compared, Band: m.Band.String(), Missing: v.Missing}
		for _, s := range m.Shares {
			row := mixRow{
				Label: netWorthClassLabel(s.Class), Target: webserver.FormatAmount(s.Target, 1) + "%", Percent: percentText(s.Percent), Value: r.base(s.Value), Off: s.Off,
			}
			if s.Move != nil {
				row.TargetValue, row.Move = new(r.base(*s.TargetValue)), new(r.changed(model.BaseCurrencyID, *s.Move))
			}
			mix.Off = mix.Off || s.Off
			mix.Rows = append(mix.Rows, row)
		}
		v.Mix = mix
	}
	if x := in.Reserve; x != nil {
		v.Reserve = &reserveView{
			Months: webserver.FormatAmount(x.Months, 1), AtHand: r.base(x.AtHand), MonthlyExpense: r.base(x.MonthlyExpense), OverMonths: x.OverMonths,
		}
	}

	bars := make([]svgchart.Bar, 0, len(in.Months))
	for i, m := range in.Months {
		month := netWorthMonth{
			Month: webserver.FormatMonth(m.Month), Current: i == len(in.Months)-1, Total: r.base(m.Total), Missing: m.Missing,
		}
		month.Change = changeView(r, m.Change)
		// The latest month is the first row: it is what is looked for.
		v.Months = append([]netWorthMonth{month}, v.Months...)
		if len(month.Missing) > 0 {
			v.Short = append(v.Short, month)
		}
		bars = append(bars, svgchart.Bar{
			Label: strconv.Itoa(int(m.Month.Month())) + "月", Value: m.Total, Text: month.Total.Text + " " + month.Total.Unit, Highlight: month.Current,
		})
	}
	// The columns stand on nothing: a net worth below it has none, and the table says it.
	if len(bars) > 0 && !slices.ContainsFunc(in.Months, func(m usecase.NetWorthMonth) bool { return m.Total.IsNegative() }) {
		v.Chart = svgchart.Columns(svgchart.Chart{ID: "net-worth", Title: "每個月底的淨資產"}, bars)
	}
	return v
}

// holderLabel is what the holder of a share is called: the parties, or the label given.
func holderLabel(s usecase.NetWorthHolderShare, label string) string {
	if s.Dealings {
		return dealingLabel
	}
	return label
}

func shareView(r *refs, label string, s usecase.NetWorthShare) netWorthShare {
	return netWorthShare{Label: label, Value: r.base(s.Value), Percent: percentText(s.Percent), amount: s.Value}
}

// percentText writes a share of the net worth, and a dash when there is none to write.
func percentText(percent *decimal.Decimal) string {
	if percent == nil {
		return "—"
	}
	return webserver.FormatAmount(*percent, 1) + "%"
}

// changeView writes why the net worth changed, and is nil when that is not known.
func changeView(r *refs, c *usecase.NetWorthChange) *netWorthChange {
	if c == nil {
		return nil
	}
	signed := func(d decimal.Decimal) amountView { return r.changed(model.BaseCurrencyID, d) }
	return &netWorthChange{
		Total: signed(c.Total), Income: signed(c.Income), Rewards: signed(c.Rewards), Expense: signed(c.Expense.Neg()),
		Investment: signed(c.Investment), FX: signed(c.FX), Other: signed(c.Other),
	}
}

// pricePlaces is how many places a price is written with: at least four figures of one that is
// below ten, whose first may come after many zeros.
func pricePlaces(price decimal.Decimal) int {
	if price.IsZero() || price.GreaterThanOrEqual(decimal.NewFromInt(10)) {
		return 2
	}
	places := 4
	for limit := decimal.New(1, -1); places < 16 && price.LessThan(limit); limit = limit.Shift(-1) {
		places++
	}
	return places
}
