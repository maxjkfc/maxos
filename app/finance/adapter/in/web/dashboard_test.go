package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

func TestThePeriodOfAPageIsWhatItsParametersSay(t *testing.T) {
	tests := []struct {
		query    string
		span     string
		from, to time.Time
		title    string
		prev     string
	}{
		{"", "month", date(2026, 11, 1), date(2026, 11, 30), "2026-11", "month=2026-10"},
		{"?month=2026-02", "month", date(2026, 2, 1), date(2026, 2, 28), "2026-02", "month=2026-01"},
		{"?view=month&on=2026-02-14", "month", date(2026, 2, 1), date(2026, 2, 28), "2026-02", "month=2026-01"},
		{"?view=day", "day", date(2026, 11, 21), date(2026, 11, 21), "2026-11-21（六）", "on=2026-11-20&amp;view=day"},
		{"?view=week&on=2026-11-18", "week", date(2026, 11, 16), date(2026, 11, 22), "2026-11-16 到 2026-11-22", "on=2026-11-09&amp;view=week"},
		{"?view=year&on=2025-06-01", "year", date(2025, 1, 1), date(2025, 12, 31), "2025 年", "on=2024-01-01&amp;view=year"},
		{"?view=range&from=2026-11-01&to=2026-11-10", "", date(2026, 11, 1), date(2026, 11, 10), "2026-11-01 到 2026-11-10", "from=2026-10-22&amp;to=2026-10-31&amp;view=range"},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			f := newFake()
			s := f.site(t)
			for _, path := range []string{"/app/dashboard", "/app/transactions"} {
				page := s.page(path + tt.query)
				wantIn(t, page, "<strong>"+tt.title+"</strong>", `href="`+path+"?"+tt.prev+`" rel="prev"`)
				if in := f.listedIn; !in.From.Equal(tt.from) || !in.To.Equal(tt.to) {
					t.Errorf("%s lists from %v to %v", path, in.From, in.To)
				}
			}
			if in := f.reportIn; in.Span != tt.span || !in.From.Equal(tt.from) || !in.To.Equal(tt.to) {
				t.Errorf("reported on %+v", in)
			}
		})
	}
}

func TestAPeriodThatDoesNotReadIsRefused(t *testing.T) {
	f := newFake()
	s := f.site(t)
	for query, want := range map[string]string{
		"view=decade":                              "view 必須是",
		"view=day&on=2026-02-30":                   "on 必須是",
		"view=day&month=2026-02":                   "只能給一個",
		"view=range&from=2026-11-01":               "開始和結束",
		"view=range&from=2026-11-02&to=2026-11-01": "不能早於",
		"view=range&from=&to=":                     "開始和結束",
		"view=day&view=week":                       "view 只能給一個值",
	} {
		for _, path := range []string{"/app/dashboard?", "/app/transactions?"} {
			res := s.get(path + query)
			if res.Code != http.StatusBadRequest || !strings.Contains(res.Body, want) {
				t.Errorf("GET %s%s = %d, want 400 that says %q", path, query, res.Code, want)
			}
		}
	}
	if n := f.total(); n != 0 {
		t.Errorf("%d use cases ran", n)
	}
	f.failures["GetPeriodReport"] = usecase.ErrPeriodTooLong
	if res := s.get("/app/dashboard?view=range&from=1900-01-01&to=2026-01-01"); res.Code != http.StatusBadRequest {
		t.Errorf("a range that is too long = %d", res.Code)
	}
}

func TestTheOtherSpansAreOfTodayWhenItIsInThePeriod(t *testing.T) {
	s := newFake().site(t)
	spans := func(target string) string { return between(s.page(target), `<nav class="spans"`, "</nav>") }
	wantIn(t, spans("/app/transactions?month=2026-11&status=draft"),
		`href="/app/transactions?on=2026-11-21&amp;status=draft&amp;view=day"`, `href="/app/transactions?on=2026-11-16&amp;status=draft&amp;view=week"`,
		`href="/app/transactions?month=2026-11&amp;status=draft" aria-current="true">月`)
	wantIn(t, spans("/app/transactions?view=year&on=2025-07-01"), `href="/app/transactions?month=2025-01"`)
	// The form of a range keeps the filters and says the days it is of now.
	wantIn(t, between(s.page("/app/transactions?month=2026-11&status=draft"), `<form class="range"`, "</form>"),
		`name="view" value="range"`, `name="status" value="draft"`, `name="from" value="2026-11-01"`, `name="to" value="2026-11-30"`)
}

func TestTheDashboardOfAMonth(t *testing.T) {
	f := newFake()
	f.listed = []usecase.Transaction{lunchTransaction(1, date(2026, 11, 14), cash, "120")}
	f.hasMore = true
	amounts := func(income, rewards, expense, saved string) usecase.PeriodAmounts {
		return usecase.PeriodAmounts{Income: dec(income), Rewards: dec(rewards), Expense: dec(expense), Saved: dec(saved)}
	}
	day := func(d int) usecase.DayRange { return usecase.DayRange{From: date(2026, 11, d), To: date(2026, 11, d)} }
	f.report = usecase.PeriodReport{
		Days: usecase.DayRange{From: date(2026, 11, 1), To: date(2026, 11, 30)}, Before: usecase.DayRange{From: date(2026, 10, 1), To: date(2026, 10, 21)},
		Begun: true, PeriodAmounts: amounts("1000", "10", "1500", "-490"), Previous: amounts("900", "0", "1000", "-100"), Since: amounts("100", "10", "500", "-390"),
		Categories: []usecase.PeriodCategory{{CategoryID: food, Amount: dec("1500"), Previous: dec("800"), Since: dec("700")}, {CategoryID: rent, Previous: dec("200"), Since: dec("-200")}},
		Step:       "day", Steps: []usecase.PeriodStep{{Days: day(20), PeriodAmounts: amounts("0", "0", "1000", "-1000")}, {Days: day(21), PeriodAmounts: amounts("1000", "10", "500", "510")}},
	}
	page := f.site(t).page("/app/dashboard")
	text := textOf(page)
	wantIn(t, text,
		"支出 1,500.00 TWD 之前 1,000.00 TWD ，相差 +500.00 TWD", "收入 1,000.00 TWD", "回饋 10.00 TWD", "存下來的錢 −490.00 TWD 之前 −100.00 TWD ，相差 −390.00 TWD",
		"「之前」是 2026-10-01 到 2026-10-21，這段時間還沒過完，所以只和同樣的天數比",
		"每日的支出", "2026-11-21（六） 1,000.00 500.00 +510.00", "房租 0.00 0.0% −200.00", "只列最近的 1 筆。",
	)
	wantIn(t, page,
		`href="/app/transactions?category=`+food.String()+`&amp;month=2026-11&amp;status=confirmed">飲食`,
		`href="/app/transactions?month=2026-11">查看全部交易`, `href="/app/dashboard?on=2026-11-21&amp;view=day"`,
		`<tr class="current" aria-current="true"><th scope="row"><a href="/app/dashboard?on=2026-11-21`,
	)
	// On its last day a month is compared with the whole of the one before.
	f.report.Before.To = date(2026, 10, 31)
	wantNotIn(t, f.site(t).page("/app/dashboard"), "還沒過完")
	// Nothing was spent on the rent now, so it has no bar.
	wantNotIn(t, between(page, "chart-hbars", "</svg>"), "房租")
}

func TestADashboardOfOneDayHasNoStepsAndOneToComeNothing(t *testing.T) {
	f := newFake()
	s := f.site(t)
	day := usecase.DayRange{From: date(2026, 11, 21), To: date(2026, 11, 21)}
	before := usecase.DayRange{From: date(2026, 11, 20), To: date(2026, 11, 20)}
	f.report = usecase.PeriodReport{Days: day, Before: before, Begun: true, Step: "day", Steps: []usecase.PeriodStep{{Days: day}}}
	page := s.page("/app/dashboard?view=day")
	wantIn(t, page, "沒有已確認的支出", "2026-11-21（六） 沒有交易。")
	wantNotIn(t, page, "每日的支出", "還沒過完")
	f.report = usecase.PeriodReport{Days: day, Step: "day"}
	wantIn(t, s.page("/app/dashboard?view=day&on=2026-12-01"), "2026-12-01（二） 還沒開始。")
}

func TestTheListOfACategory(t *testing.T) {
	f := newFake()
	s := f.site(t)
	page := s.page("/app/transactions?month=2026-11&category=" + food.String())
	if in := f.listedIn; in.CategoryID == nil || *in.CategoryID != food {
		t.Errorf("asked %+v", in)
	}
	wantIn(t, page, `<option value="`+food.String()+`" selected>飲食</option><option value="`+lunch.String()+`">飲食 › 午餐</option>`,
		"沒有符合篩選條件的交易", `&amp;month=2026-10" rel="prev"`, `<a href="/app/transactions?month=2026-11">清除篩選</a>`)
	wantIn(t, page, `href="/app/transactions?category=`+food.String()+`&amp;month=2026-10" rel="prev"`)
	if res := s.get("/app/transactions?category=food"); res.Code != http.StatusBadRequest {
		t.Errorf("a category that is no id = %d", res.Code)
	}
}
