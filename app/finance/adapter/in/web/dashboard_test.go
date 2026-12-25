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
				// The dashboard lists what happened by today, which is the 21st of November.
				to := tt.to
				if today := date(2026, 11, 21); path == "/app/dashboard" && to.After(today) {
					to = today
				}
				if in := f.listedIn; !in.From.Equal(tt.from) || !in.To.Equal(to) {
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
		"view=day&month=2026-02":                   "對不上",
		"on=2026-02-14":                            "對不上",
		"from=2026-02-01&to=2026-02-10":            "對不上",
		"view=week&from=2026-02-01":                "對不上",
		"view=range&on=2026-02-01":                 "對不上",
		"month=2026-02&to=2026-02-10":              "對不上",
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
		Begun: true, Partial: true, PeriodAmounts: amounts("1000", "10", "1500", "-490"), Previous: amounts("900", "0", "1000", "-100"), Since: amounts("100", "10", "500", "-390"),
		Categories: []usecase.PeriodCategory{{CategoryID: food, Amount: dec("1500"), Previous: dec("800"), Since: dec("700")}, {CategoryID: rent, Previous: dec("200"), Since: dec("-200")}},
		Step:       "day", Steps: []usecase.PeriodStep{{Days: day(20), PeriodAmounts: amounts("0", "0", "1000", "-1000")}, {Days: day(21), PeriodAmounts: amounts("1000", "10", "500", "510")}},
	}
	page := f.site(t).page("/app/dashboard")
	text := textOf(page)
	wantIn(t, text,
		"支出 1,500.00 TWD 之前 1,000.00 TWD ，相差 +500.00 TWD", "收入 1,000.00 TWD", "回饋 10.00 TWD", "存下來的錢 −490.00 TWD 之前 −100.00 TWD ，相差 −390.00 TWD",
		"「之前」是 2026-10-01 到 2026-10-21，這段時間還沒過完，所以只比到同樣的進度",
		"每日的支出", "2026-11-21（六） 1,000.00 500.00 +510.00", "房租 0.00 0.0% −200.00", "只列最近的 1 筆。",
	)
	// What came in has a chart beside that of what was spent, of the same steps.
	wantIn(t, text, "每日的收入")
	wantIn(t, between(page, `id="income-steps-title"`, "</section>"), "2026-11 的收入", "20: 0.00 TWD; 21: 1,000.00 TWD")
	wantIn(t, between(page, `id="steps-title"`, "</section>"), "2026-11 的支出", "20: 1,000.00 TWD; 21: 500.00 TWD")
	// What was left of each step is below nothing on the day more was spent, and marked so.
	saved := between(page, `id="saved-steps-title"`, "</section>")
	wantIn(t, saved, "2026-11 存下來的錢", "20: −1,000.00 TWD; 21: +510.00 TWD")
	if n := strings.Count(saved, "chart-bar-below"); n != 2 {
		t.Errorf("%d columns below nothing, want the one of the 20th in the wide chart and in the narrow one", n)
	}
	// The net worth has no chart until there is one, and is that of the months, not of the period.
	wantIn(t, between(page, `id="worth-title"`, "</section>"), `href="/app/networth"`, "還沒有可以畫的淨資產")
	f.worth = usecase.GetNetWorthOutput{Total: dec("1500"), Months: []usecase.NetWorthMonth{
		{Month: date(2026, 10, 1), Total: dec("1000")}, {Month: date(2026, 11, 1), Total: dec("1500")},
	}}
	page = f.site(t).page("/app/dashboard")
	wantIn(t, between(page, `id="worth-title"`, "</section>"), "10月: 1,000.00 TWD; 11月: 1,500.00 TWD", "今天", "1,500.00")
	wantNotIn(t, between(page, `id="worth-title"`, "</section>"), "查不到價格")
	// What has no price is not in the figure, and the page says which, today and of the months before.
	f.worth.Months[0].Missing, f.worth.Months[1].Missing = []string{"ETH"}, []string{"BTC"}
	// A month below nothing is drawn too, hanging from the line along zero.
	f.worth.Months[0].Total = dec("-200")
	gaps := between(f.site(t).page("/app/dashboard"), `id="worth-title"`, "</section>")
	wantIn(t, textOf(gaps), "不含 BTC：查不到價格", "有的月份有標的查不到價格")
	wantIn(t, gaps, "10月: −200.00 TWD（不完整）", "chart-bar-below")
	for _, id := range []string{"steps-title", "income-steps-title", "saved-steps-title", "worth-title", "dashboard-expense-title", "dashboard-income-title", "dashboard-saved-title", "dashboard-worth-title"} {
		if n := strings.Count(page, `id="`+id+`"`); n != 1 {
			t.Errorf("id %s is on the page %d times, want once", id, n)
		}
	}
	wantIn(t, page,
		`href="/app/transactions?category=`+food.String()+`&amp;from=2026-11-01&amp;status=confirmed&amp;to=2026-11-21&amp;view=range">飲食`,
		`href="/app/transactions?month=2026-11">查看全部交易`, `href="/app/dashboard?on=2026-11-21&amp;view=day"`,
		`<tr class="current" aria-current="true"><th scope="row"><a href="/app/dashboard?on=2026-11-21`,
	)
	// On its last day a month is compared with the whole of the one before.
	f.report.Partial = false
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
	clear(f.calls)
	wantIn(t, s.page("/app/dashboard?view=day&on=2026-12-01"), "2026-12-01（二） 還沒開始。")
	// The net worth, whose prices may be waited for, is not asked for a period that shows none of it.
	if n := f.calls["GetNetWorth"]; n != 0 {
		t.Errorf("the net worth was read %d times for a period to come", n)
	}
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
	wantIn(t, page, `<option value="">全部類別</option><optgroup label="支出">`, `<optgroup label="收入"><option value="`+salary.String()+`">薪水</option></optgroup>`)
	if res := s.get("/app/transactions?category=food"); res.Code != http.StatusBadRequest {
		t.Errorf("a category that is no id = %d", res.Code)
	}
}

// TestADashboardWithNothingYetLeadsToWhatIsToCome: an instalment later this month is in the list.
func TestADashboardWithNothingYetLeadsToWhatIsToCome(t *testing.T) {
	f := newFake()
	f.report = usecase.PeriodReport{Begun: true, Step: "day"}
	page := f.site(t).page("/app/dashboard")
	wantIn(t, page, "到今天為止沒有交易。", `href="/app/transactions?month=2026-11">在交易頁查看`)
}

// TestTheFormsAndTheLinksOfAWeekKeepWhatIsChosen: a filter that is applied stays on the week, a
// range that is chosen keeps the filters, and the way back goes to the week that today is in.
func TestTheFormsAndTheLinksOfAWeekKeepWhatIsChosen(t *testing.T) {
	page := newFake().site(t).page("/app/transactions?view=week&on=2026-10-07&category=" + food.String())
	wantIn(t, between(page, `<form class="filters"`, "</form>"),
		`<input type="hidden" name="view" value="week">`, `<input type="hidden" name="on" value="2026-10-05">`)
	wantIn(t, between(page, `<form class="range"`, "</form>"), `<input type="hidden" name="category" value="`+food.String()+`">`)
	wantIn(t, page, `<a href="/app/transactions?category=`+food.String()+`&amp;on=2026-11-16&amp;view=week">回到本週</a>`)
	wantNotIn(t, newFake().site(t).page("/app/transactions?view=range&from=2026-10-01&to=2026-10-02"), "回到本")
}

// TestAStepThatIsCutShortSaysItsDays: it is no month, and is not called one.
func TestAStepThatIsCutShortSaysItsDays(t *testing.T) {
	f := newFake()
	step := func(from, to time.Time) usecase.PeriodStep {
		return usecase.PeriodStep{Days: usecase.DayRange{From: from, To: to}, PeriodAmounts: usecase.PeriodAmounts{Expense: dec("5")}}
	}
	f.report = usecase.PeriodReport{Begun: true, Step: "month", Steps: []usecase.PeriodStep{
		step(date(2026, 1, 15), date(2026, 1, 31)), step(date(2026, 2, 1), date(2026, 2, 28)), step(date(2026, 3, 1), date(2026, 3, 2)),
	}}
	page := f.site(t).page("/app/dashboard?view=range&from=2026-01-15&to=2026-03-02")
	wantIn(t, page, `<a href="/app/dashboard?from=2026-01-15&amp;to=2026-01-31&amp;view=range">2026-01-15 到 2026-01-31</a>`,
		`<a href="/app/dashboard?month=2026-02">2026-02</a>`, `2026-03-01 到 2026-03-02</a>`, ">1月</text>", ">3月</text>", "每月的支出")
	if f.listedIn.Limit != latestRows {
		t.Errorf("listed %d, want %d", f.listedIn.Limit, latestRows)
	}
}
