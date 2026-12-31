package web

import (
	"net/url"
	"slices"
	"time"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// period is the days a page is of: a day, a week, a month or a year, or any range of days
// when Span is empty.
type period struct {
	Span model.Span
	Days model.Days
}

// rangeView is what the view parameter says for a range of days. The others are the spans.
const rangeView = "range"

// periodParams are the parameters that say the period of a page: month, which is a month, as
// on the other pages; or view, with the day on, or with from and to when it is a range.
var periodParams = []string{"month", "view", "on", "from", "to"}

// periodParam reads the period, which is this month when nothing says otherwise. A parameter
// that does not go with the view is refused, and not left out without a word.
func periodParam(q url.Values, today time.Time) (period, error) {
	view := q.Get("view")
	reads := map[string][]string{"": {"month"}, rangeView: {"from", "to"}}[view]
	if reads == nil {
		reads = []string{"on"}
	}
	for _, name := range periodParams {
		if name != "view" && q.Get(name) != "" && !slices.Contains(reads, name) {
			return period{}, webserver.BadRequest(name + " 和 view 對不上：不給 view 時只能給 month，view=range 給 from 和 to，其他的 view 給 on。")
		}
	}
	if view == "" {
		month, err := monthParam(q, today)
		if err != nil {
			return period{}, err
		}
		return periodOf(model.SpanMonth, month), nil
	}
	if view == rangeView {
		from, err := dateParam(q, "from")
		if err != nil {
			return period{}, err
		}
		to, err := dateParam(q, "to")
		if err != nil {
			return period{}, err
		}
		if from == nil || to == nil {
			return period{}, webserver.BadRequest("指定區間要有開始和結束的日期。")
		}
		if to.Before(*from) {
			return period{}, webserver.BadRequest("結束的日期不能早於開始的日期。")
		}
		return period{Days: model.Days{From: *from, To: *to}}, nil
	}
	on, err := dateParam(q, "on")
	if err != nil {
		return period{}, err
	}
	if on == nil {
		on = &today
	}
	days, ok := model.DaysOf(model.Span(view), *on)
	if !ok {
		return period{}, webserver.BadRequest("view 必須是 day、week、month、year 或 range。")
	}
	return period{Span: model.Span(view), Days: days}, nil
}

// periodOfDays is the period of the days: the span when they are all of it, and a range when
// they are only a part.
func periodOfDays(span model.Span, days model.Days) period {
	if whole := periodOf(span, days.From); whole.Days == days {
		return whole
	}
	return period{Days: days}
}

func periodOf(span model.Span, day time.Time) period {
	days, _ := model.DaysOf(span, day)
	return period{Span: span, Days: days}
}

// values are the parameters that say the period.
func (p period) values() url.Values {
	switch p.Span {
	case "":
		return url.Values{"view": {rangeView}, "from": {webserver.FormatDate(p.Days.From)}, "to": {webserver.FormatDate(p.Days.To)}}
	case model.SpanMonth:
		return url.Values{"month": {webserver.FormatMonth(p.Days.From)}}
	default:
		return url.Values{"view": {string(p.Span)}, "on": {webserver.FormatDate(p.Days.From)}}
	}
}

// link is the page of the period, with the other parameters it has.
func (p period) link(path string, others url.Values) string {
	q := p.values()
	for name, values := range others {
		q[name] = values
	}
	return link(path, q)
}

// title is what the period is called.
func (p period) title() string {
	switch p.Span {
	case model.SpanDay:
		return webserver.FormatDate(p.Days.From) + "（" + weekdayLabel(p.Days.From) + "）"
	case model.SpanMonth:
		return webserver.FormatMonth(p.Days.From)
	case model.SpanYear:
		return p.Days.From.Format("2006") + " 年"
	default:
		return daysText(p.Days)
	}
}

func daysText(d model.Days) string {
	if d.From.Equal(d.To) {
		return webserver.FormatDate(d.From)
	}
	return webserver.FormatDate(d.From) + " 到 " + webserver.FormatDate(d.To)
}

func weekdayLabel(day time.Time) string {
	return [...]string{"日", "一", "二", "三", "四", "五", "六"}[day.Weekday()]
}

// periodNav is the links between the periods, and the form of a range of days.
type periodNav struct {
	Title string
	Spans []spanLink
	// Prev and Next are the periods around it, and Current the one today is in, which a range
	// has none of.
	Prev, PrevLabel, Next, NextLabel, Current, CurrentLabel string

	Action   string
	From, To string
	// Others are the parameters that the form keeps.
	Others []param
}

type spanLink struct {
	Label, Href string
	Selected    bool
}

type param struct{ Name, Value string }

// spanLabels are the spans in the order they are offered, with what the links call them.
var spanLabels = []struct {
	Span                      model.Span
	Label, Prev, Next, Return string
}{
	{model.SpanDay, "日", "前一天", "後一天", "回到今天"},
	{model.SpanWeek, "週", "上一週", "下一週", "回到本週"},
	{model.SpanMonth, "月", "上個月", "下個月", "回到本月"},
	{model.SpanYear, "年", "前一年", "後一年", "回到今年"},
}

// nav lays out the links of the period on a page, which keep the other parameters. The other
// spans are those of today when it is in the period, and of its first day when it is not.
func (p period) nav(path string, others url.Values, today time.Time) periodNav {
	v := periodNav{
		Title: p.title(), Action: path,
		From: webserver.FormatDate(p.Days.From), To: webserver.FormatDate(p.Days.To),
		PrevLabel: "前一段", NextLabel: "後一段",
	}
	// A period that reaches past the years a page takes is one it would refuse: no link
	// leads to it.
	if prev := p.Days.Previous(p.Span); prev.From.Year() >= firstYear {
		v.Prev = period{p.Span, prev}.link(path, others)
	}
	if next := p.Days.Next(p.Span); next.To.Year() <= lastYear {
		v.Next = period{p.Span, next}.link(path, others)
	}
	day := p.Days.From
	if p.Days.Contains(today) {
		day = today
	}
	for _, s := range spanLabels {
		v.Spans = append(v.Spans, spanLink{Label: s.Label, Href: periodOf(s.Span, day).link(path, others), Selected: s.Span == p.Span})
		if s.Span == p.Span {
			v.PrevLabel, v.NextLabel = s.Prev, s.Next
			v.Current, v.CurrentLabel = periodOf(s.Span, today).link(path, others), s.Return
		}
	}
	v.Others = params(others)
	return v
}

// params are the parameters that have a value, each once, in a fixed order.
func params(q url.Values) []param {
	var out []param
	for _, name := range []string{"month", "view", "on", "from", "to", "account", "category", "instrument", "status", "kind", "periods"} {
		if value := q.Get(name); value != "" {
			out = append(out, param{name, value})
		}
	}
	return out
}
