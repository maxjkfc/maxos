package model

import (
	"slices"
	"time"
)

// Span is a stretch of the calendar that a report is of.
type Span string

// The spans. A week starts on a Monday.
const (
	SpanDay   Span = "day"
	SpanWeek  Span = "week"
	SpanMonth Span = "month"
	SpanYear  Span = "year"
)

// Days is a range of days, both included, as dates that DateOf makes.
type Days struct {
	From, To time.Time
}

// DaysOf returns the days of the span that the day is in. ok is false for a span that is none.
func DaysOf(span Span, day time.Time) (days Days, ok bool) {
	day = DateOf(day)
	switch span {
	case SpanDay:
		return Days{From: day, To: day}, true
	case SpanWeek:
		monday := day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
		return Days{From: monday, To: monday.AddDate(0, 0, 6)}, true
	case SpanMonth:
		return Days{From: MonthOf(day), To: LastDayOf(day)}, true
	case SpanYear:
		first := time.Date(day.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
		return Days{From: first, To: first.AddDate(1, 0, -1)}, true
	default:
		return Days{}, false
	}
}

// Count is how many days there are.
func (d Days) Count() int { return int(d.To.Sub(d.From)/(24*time.Hour)) + 1 }

// Contains reports whether the day is one of them.
func (d Days) Contains(day time.Time) bool { return !day.Before(d.From) && !day.After(d.To) }

// Previous returns the days before: the span before, or as many days when it is of no span.
func (d Days) Previous(span Span) Days {
	if days, ok := DaysOf(span, d.From.AddDate(0, 0, -1)); ok {
		return days
	}
	return Days{From: d.From.AddDate(0, 0, -d.Count()), To: d.From.AddDate(0, 0, -1)}
}

// Next returns the days after, as Previous does those before.
func (d Days) Next(span Span) Days {
	if days, ok := DaysOf(span, d.To.AddDate(0, 0, 1)); ok {
		return days
	}
	return Days{From: d.To.AddDate(0, 0, 1), To: d.To.AddDate(0, 0, d.Count())}
}

// Comparable returns the part of the days before that is fairly compared with d on the day
// that today is: all of them when d is over, and as far into them as today is into d when it
// is not.
func (d Days) Comparable(before Days, span Span, today time.Time) Days {
	if !today.Before(d.To) {
		return before
	}
	through := before.From.AddDate(0, 0, Days{From: d.From, To: today}.Count()-1)
	if span == SpanYear {
		// The same date, whichever of the years is a leap year; the 28th for the 29th of February.
		through = today.AddDate(-1, 0, 0)
		if through.Day() != today.Day() {
			through = through.AddDate(0, 0, -1)
		}
	}
	if through.Before(before.To) {
		before.To = through
	}
	return before
}

// The most days that are divided into days and into weeks, and the most months into months.
const (
	stepDays   = 31
	stepWeeks  = 26 * 7
	stepMonths = 24
)

// Steps divides the days into days, weeks, months or years, whichever is the shortest that
// makes few enough to be seen beside each other. The first and the last are cut to the days.
func (d Days) Steps() (Span, []Days) {
	span := SpanYear
	switch {
	case d.Count() <= stepDays:
		span = SpanDay
	case d.Count() <= stepWeeks:
		span = SpanWeek
	case CountMonths(d.From, d.To) <= stepMonths:
		span = SpanMonth
	}
	var steps []Days
	for day := d.From; !day.After(d.To); {
		step, _ := DaysOf(span, day)
		day = step.To.AddDate(0, 0, 1)
		if step.From.Before(d.From) {
			step.From = d.From
		}
		if step.To.After(d.To) {
			step.To = d.To
		}
		steps = append(steps, step)
	}
	return span, steps
}

// EarningsOf adds up the flows of the days.
func EarningsOf(flows []Flow, d Days) Earnings {
	return EarningsBetween(flows, d.From.AddDate(0, 0, -1), d.To)
}

// FlowsOf returns the flows of the days.
func FlowsOf(flows []Flow, d Days) []Flow {
	return slices.DeleteFunc(slices.Clone(flows), func(f Flow) bool { return !d.Contains(f.Day) })
}

// Since returns how much more each is than before, less when it is negative.
func (e Earnings) Since(before Earnings) Earnings {
	return Earnings{Income: e.Income.Sub(before.Income), Rewards: e.Rewards.Sub(before.Rewards), Expense: e.Expense.Sub(before.Expense)}
}
