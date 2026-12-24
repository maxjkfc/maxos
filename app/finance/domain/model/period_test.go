package model

import (
	"testing"
	"time"
)

func span(from, to string) Days {
	parse := func(s string) time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			panic(err)
		}
		return d
	}
	return Days{From: parse(from), To: parse(to)}
}

func TestTheDaysOfASpanAndThoseAroundIt(t *testing.T) {
	tests := []struct {
		span                     Span
		day                      string
		want, previous, nextDays Days
	}{
		{SpanDay, "2026-03-01", span("2026-03-01", "2026-03-01"), span("2026-02-28", "2026-02-28"), span("2026-03-02", "2026-03-02")},
		// A Sunday is the last day of its week, and a Monday the first.
		{SpanWeek, "2027-01-03", span("2026-12-28", "2027-01-03"), span("2026-12-21", "2026-12-27"), span("2027-01-04", "2027-01-10")},
		{SpanWeek, "2026-12-28", span("2026-12-28", "2027-01-03"), span("2026-12-21", "2026-12-27"), span("2027-01-04", "2027-01-10")},
		{SpanMonth, "2028-02-10", span("2028-02-01", "2028-02-29"), span("2028-01-01", "2028-01-31"), span("2028-03-01", "2028-03-31")},
		{SpanYear, "2026-12-24", span("2026-01-01", "2026-12-31"), span("2025-01-01", "2025-12-31"), span("2027-01-01", "2027-12-31")},
	}
	for _, tt := range tests {
		got, ok := DaysOf(tt.span, span(tt.day, tt.day).From)
		if !ok || got != tt.want {
			t.Errorf("the %s of %s = %v, want %v", tt.span, tt.day, got, tt.want)
		}
		if p := got.Previous(tt.span); p != tt.previous {
			t.Errorf("before the %s of %s = %v, want %v", tt.span, tt.day, p, tt.previous)
		}
		if n := got.Next(tt.span); n != tt.nextDays {
			t.Errorf("after the %s of %s = %v, want %v", tt.span, tt.day, n, tt.nextDays)
		}
	}
	if _, ok := DaysOf("decade", time.Now()); ok {
		t.Error("a decade is a span")
	}
	days := span("2026-03-05", "2026-03-14")
	if got := days.Previous(""); got != span("2026-02-23", "2026-03-04") {
		t.Errorf("before ten days = %v", got)
	}
	if got := days.Next(""); got != span("2026-03-15", "2026-03-24") {
		t.Errorf("after ten days = %v", got)
	}
}

func TestAPeriodThatIsNotOverIsComparedWithAsMuchOfTheOneBefore(t *testing.T) {
	tests := []struct {
		name  string
		span  Span
		days  Days
		today string
		want  Days
	}{
		{"a month that is over", SpanMonth, span("2026-10-01", "2026-10-31"), "2026-11-05", span("2026-09-01", "2026-09-30")},
		{"on its last day", SpanMonth, span("2026-02-01", "2026-02-28"), "2026-02-28", span("2026-01-01", "2026-01-31")},
		{"on the fifth", SpanMonth, span("2026-10-01", "2026-10-31"), "2026-10-05", span("2026-09-01", "2026-09-05")},
		{"on a day the month before has not", SpanMonth, span("2026-03-01", "2026-03-31"), "2026-03-30", span("2026-02-01", "2026-02-28")},
		{"a week on its Wednesday", SpanWeek, span("2026-12-21", "2026-12-27"), "2026-12-23", span("2026-12-14", "2026-12-16")},
		{"a year after a leap year, to the same date", SpanYear, span("2029-01-01", "2029-12-31"), "2029-03-10", span("2028-01-01", "2028-03-10")},
		{"a leap day, to the last day of February", SpanYear, span("2028-01-01", "2028-12-31"), "2028-02-29", span("2027-01-01", "2027-02-28")},
		{"any days", "", span("2026-12-20", "2026-12-29"), "2026-12-21", span("2026-12-10", "2026-12-11")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.days.Comparable(tt.days.Previous(tt.span), tt.span, span(tt.today, tt.today).From)
			if got != tt.want {
				t.Errorf("compared with %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTheStepsCoverThePeriodOnceEach(t *testing.T) {
	tests := []struct {
		days        Days
		step        Span
		n           int
		first, last Days
	}{
		{span("2026-12-24", "2026-12-24"), SpanDay, 1, span("2026-12-24", "2026-12-24"), span("2026-12-24", "2026-12-24")},
		{span("2026-12-01", "2026-12-31"), SpanDay, 31, span("2026-12-01", "2026-12-01"), span("2026-12-31", "2026-12-31")},
		{span("2026-12-01", "2027-01-01"), SpanWeek, 5, span("2026-12-01", "2026-12-06"), span("2026-12-28", "2027-01-01")},
		{span("2026-01-05", "2026-07-05"), SpanWeek, 26, span("2026-01-05", "2026-01-11"), span("2026-06-29", "2026-07-05")}, // 182 days
		{span("2026-01-05", "2026-07-06"), SpanMonth, 7, span("2026-01-05", "2026-01-31"), span("2026-07-01", "2026-07-06")},
		{span("2025-01-31", "2026-12-01"), SpanMonth, 24, span("2025-01-31", "2025-01-31"), span("2026-12-01", "2026-12-01")},
		{span("2025-01-31", "2027-01-01"), SpanYear, 3, span("2025-01-31", "2025-12-31"), span("2027-01-01", "2027-01-01")},
		{span("2026-01-01", "2026-12-31"), SpanMonth, 12, span("2026-01-01", "2026-01-31"), span("2026-12-01", "2026-12-31")},
		{span("2024-06-15", "2026-12-24"), SpanYear, 3, span("2024-06-15", "2024-12-31"), span("2026-01-01", "2026-12-24")},
	}
	for _, tt := range tests {
		step, steps := tt.days.Steps()
		if step != tt.step || len(steps) != tt.n || steps[0] != tt.first || steps[len(steps)-1] != tt.last {
			t.Errorf("%v is %d of a %s, %v", tt.days, len(steps), step, steps)
			continue
		}
		days := 0
		for i, s := range steps {
			days += s.Count()
			if i > 0 && !s.From.Equal(steps[i-1].To.AddDate(0, 0, 1)) {
				t.Errorf("%v does not follow %v", s, steps[i-1])
			}
		}
		if days != tt.days.Count() {
			t.Errorf("the steps of %v have %d days", tt.days, days)
		}
	}
}
