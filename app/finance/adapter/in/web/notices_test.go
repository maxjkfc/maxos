package web

import (
	"regexp"
	"strings"
	"testing"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// totalsOf are the figures above the notices as they are read, each card on one line.
func totalsOf(t *testing.T, page string) []string {
	t.Helper()
	var said []string
	for _, m := range regexp.MustCompile(`(?s)<div class="card(?: card-lead)?"><div class="card-head"><h2 class="card-title">(.*?)</h2>.*?<p class="stat-figure">(.*?)</p>`).FindAllStringSubmatch(page, 3) {
		said = append(said, textOf(m[1])+" "+textOf(m[2]))
	}
	return said
}

// noticesOf are the notices of the overview as they are read, each on one line.
func noticesOf(t *testing.T, page string) []string {
	t.Helper()
	var said []string
	for _, m := range regexp.MustCompile(`(?s)<li class="card heads-up[^"]*">(.*?)\n</li>`).FindAllStringSubmatch(page, -1) {
		said = append(said, textOf(m[1]))
	}
	return said
}

// A ledger of which there is nothing to say says so, and still leads to the accounts.
func TestTheOverviewOfNothingSaysThatNothingNeedsALook(t *testing.T) {
	page := newFake().site(t).page("/app/")
	wantIn(t, page, "到今天（2026-11-21）為止", "最近沒有要特別注意的事。", `<a href="/app/accounts">所有帳戶的餘額</a>`)
	// The three figures are there all the same.
	wantIn(t, page, `<h2 class="card-title">淨資產</h2>`, `<h2 class="card-title">本月收入 <span class="muted">2026-11</span></h2>`, `<h2 class="card-title">本月支出 <span class="muted">2026-11</span></h2>`)
	if strings.Contains(page, "查不到價格") {
		t.Error("the net worth of nothing says that something has no price")
	}
	if said := noticesOf(t, page); len(said) != 0 {
		t.Errorf("notices of nothing: %q", said)
	}
}

// Each notice says one thing in a sentence, the figure it is about, and where: the card that is
// to be paid soon first, then the drafts, the spending beside last month's with the categories
// that moved the way it did, what was left of last month, how the net worth moved, and the
// investment that gains most and the one that loses most.
func TestTheOverviewIsTheNoticesOfToday(t *testing.T) {
	f := newFake()
	f.statements = []usecase.CardStatementSummary{
		statement(date(2026, 11, 6), date(2026, 12, 5), new(date(2026, 12, 20)), false, "3650", "-11650"),
		// Closed, and to be paid by tomorrow.
		statement(date(2026, 10, 6), date(2026, 11, 5), new(date(2026, 11, 22)), true, "8000", "-8000"),
	}
	f.drafts = usecase.GetDraftSummaryOutput{Count: 1200}
	amounts := func(income, rewards, expense, saved string) usecase.PeriodAmounts {
		return usecase.PeriodAmounts{Income: dec(income), Rewards: dec(rewards), Expense: dec(expense), Saved: dec(saved)}
	}
	f.report = usecase.PeriodReport{
		Days: usecase.DayRange{From: date(2026, 11, 1), To: date(2026, 11, 30)}, Before: usecase.DayRange{From: date(2026, 10, 1), To: date(2026, 10, 21)},
		Begun: true, Partial: true, PeriodAmounts: amounts("200", "30", "1500", "-1270"), Previous: amounts("0", "0", "1000", "-1000"), Since: amounts("200", "30", "500", "-270"),
		Categories: []usecase.PeriodCategory{
			{CategoryID: rent, Amount: dec("100"), Previous: dec("300"), Since: dec("-200")}, // went the other way
			{CategoryID: food, Amount: dec("1400"), Previous: dec("700"), Since: dec("700")},
		},
	}
	f.worth = usecase.GetNetWorthOutput{
		Total: dec("50000"),
		Months: []usecase.NetWorthMonth{
			{Month: date(2026, 10, 1), Total: dec("48000")},
			// An account that was entered this month with what it held is said as that, not as a gain.
			{Month: date(2026, 11, 1), Total: dec("50000"), Change: &usecase.NetWorthChange{Total: dec("2000"), Investment: dec("2500"), FX: dec("-120"), Other: dec("300")}},
		},
		Savings: &usecase.NetWorthSavings{
			Months: 1, From: date(2026, 10, 1), To: date(2026, 10, 1),
			Income: dec("3000"), Rewards: dec("10"), Earned: dec("3010"), Expense: dec("2000"), Saved: dec("1010"), Rate: new(dec("33.6")),
		},
	}
	gain, loss, small := dec("900"), dec("-300"), dec("20")
	f.invested = usecase.GetInvestmentsOutput{Unrealised: new(dec("620")), Incomplete: true, Investments: []usecase.Investment{
		{InstrumentID: seqID(50), Code: "0050", Quantity: dec("10"), Unrealised: &gain, Estimated: true},
		{InstrumentID: seqID(51), Code: "BTC", Quantity: dec("1"), Unrealised: &loss},
		{InstrumentID: seqID(52), Code: "2330", Quantity: dec("3"), Unrealised: &small},
		// Sold out, with a gain that cannot be told: it is in no figure of what is held.
		{InstrumentID: seqID(53), Code: "ETH"},
	}}
	page := f.site(t).page("/app/")
	// Above them, the net worth of today and what was earned and spent this month.
	if got, want := strings.Join(totalsOf(t, page), " | "), "淨資產 50,000.00 TWD | 本月收入 2026-11 200.00 TWD | 本月支出 2026-11 1,500.00 TWD"; got != want {
		t.Errorf("totals:\n got %s\nwant %s", got, want)
	}
	// What has no price is not in the net worth, and the figure says so.
	f.worth.Months[1].Missing = []string{"LINK", "TRX"}
	wantIn(t, f.site(t).page("/app/"), "以最近的價格換算。不含 LINK、TRX：查不到價格。")
	f.worth.Months[1].Missing = nil
	want := []string{
		"信用卡 查看帳單 有信用卡快到繳款日了。 金額是結帳時欠的，已經繳了的也還列著。 信用卡 −8,000.00 TWD 1 天後（2026-11-22）",
		"草稿 查看草稿 有 1,200 筆草稿等著確認，確認之後才算進餘額與支出。",
		"支出 查看儀表板 這個月花得比上個月同期多。 +500.00 TWD 這個月到今天 1,500.00 TWD，上個月同期 1,000.00 TWD。 主要多在 飲食 +700.00 TWD",
		"存下來的錢 查看月回顧 10 月有存下錢。 +1,010.00 TWD 收入 3,000.00 TWD，回饋 10.00 TWD，支出 2,000.00 TWD。儲蓄率 33.6%。",
		"淨資產 查看淨資產 淨資產這個月多了。 +2,000.00 TWD 現在 50,000.00 TWD。 其中 投資的漲跌 +2,500.00 TWD 匯率的漲跌 −120.00 TWD 期初餘額與數量修正 +300.00 TWD",
		"投資 查看投資 投資目前是賺的。 +620.00 TWD 到今天的未實現損益，還沒賣的。有的成本含估計，損益也是估計的，原因在投資頁。 賺最多：0050 +900.00 TWD 含估計 賠最多：BTC −300.00 TWD",
	}
	said := noticesOf(t, page)
	if len(said) != len(want) {
		t.Fatalf("%d notices, want %d:\n%s", len(said), len(want), strings.Join(said, "\n"))
	}
	for i := range want {
		if said[i] != want[i] {
			t.Errorf("notice %d says\n%q, want\n%q", i, said[i], want[i])
		}
	}
	// Each leads to the page that has the rest, and only the one of the investments has the colours of a gain.
	wantIn(t, page, `href="/app/cards"`, `href="/app/transactions?from=2000-01-01&amp;periods=none&amp;status=draft&amp;to=2099-12-31&amp;view=range"`, `href="/app/dashboard"`, `href="/app/review?month=2026-10"`, `href="/app/networth"`, `href="/app/investments"`)
	if n := strings.Count(page, `class="card heads-up gains"`); n != 1 {
		t.Errorf("%d notices have the colours of a gain, want the one of the investments", n)
	}
	wantIn(t, page, `<p class="stat-figure pos">`, `<span class="line pos">`)
}

// What went down is said as such, with the categories that went down; a card that is due later than
// the notice looks ahead, a month that only stood still, and a gain that cannot be told say nothing.
func TestTheNoticesSayLessAndNothing(t *testing.T) {
	f := newFake()
	f.statements = []usecase.CardStatementSummary{
		statement(date(2026, 11, 6), date(2026, 12, 5), new(date(2026, 12, 20)), false, "3650", "-11650"),
		statement(date(2026, 10, 6), date(2026, 11, 5), new(date(2026, 12, 6)), true, "8000", "-8000"), // fifteen days off
	}
	amounts := func(expense string) usecase.PeriodAmounts { return usecase.PeriodAmounts{Expense: dec(expense)} }
	f.report = usecase.PeriodReport{
		Begun: true, PeriodAmounts: amounts("600"), Previous: amounts("1000"), Since: amounts("-400"),
		Categories: []usecase.PeriodCategory{
			{CategoryID: food, Since: dec("-100")}, {CategoryID: rent, Since: dec("-350")}, {CategoryID: seqID(900), Since: dec("50")},
		},
	}
	f.worth = usecase.GetNetWorthOutput{
		Total: dec("50000"),
		Months: []usecase.NetWorthMonth{
			{Month: date(2026, 10, 1), Expense: dec("900"), Saved: dec("-900")},
			{Month: date(2026, 11, 1), Total: dec("50000"), Change: &usecase.NetWorthChange{}},
		},
		Savings: &usecase.NetWorthSavings{Months: 1, From: date(2026, 10, 1), To: date(2026, 10, 1), Expense: dec("900"), Saved: dec("-900")},
	}
	f.invested = usecase.GetInvestmentsOutput{Incomplete: true}
	said := noticesOf(t, f.site(t).page("/app/"))
	want := []string{
		// The month is over in the report, so it is the whole of the month before that it stands beside.
		"支出 查看儀表板 這個月花得比上個月少。 −400.00 TWD 這個月到今天 600.00 TWD，上個月 1,000.00 TWD。 主要少在 房租 −350.00 TWD 飲食 −100.00 TWD",
		"存下來的錢 查看月回顧 10 月花的比賺的多。 −900.00 TWD 收入 0.00 TWD，回饋 0.00 TWD，支出 900.00 TWD。",
	}
	if len(said) != len(want) {
		t.Fatalf("%d notices, want %d:\n%s", len(said), len(want), strings.Join(said, "\n"))
	}
	for i := range want {
		if said[i] != want[i] {
			t.Errorf("notice %d says\n%q, want\n%q", i, said[i], want[i])
		}
	}

	// A month that the ledger began in the middle of is in no savings of the use case, and is not
	// judged; something held that has no gain to tell is said to be left out of the figure.
	f.worth.Savings = nil
	held, none := dec("5"), dec("0")
	f.invested = usecase.GetInvestmentsOutput{Unrealised: &held, Incomplete: true, Investments: []usecase.Investment{
		{InstrumentID: seqID(50), Code: "0050", Quantity: dec("10"), Unrealised: &held}, {InstrumentID: seqID(53), Code: "ETH", Quantity: dec("2")},
		// Sold out: it keeps the mark of a cost that was estimated, and has nothing in the figure.
		{InstrumentID: seqID(52), Code: "2330", Unrealised: &none, Estimated: true},
	}}
	said = noticesOf(t, f.site(t).page("/app/"))
	if len(said) != 2 || !strings.HasPrefix(said[0], "支出 ") || !strings.Contains(said[1], "有持有的標的缺少價格或匯率，沒有算進去。") {
		t.Errorf("with a month that is not whole and a holding with no price:\n%s", strings.Join(said, "\n"))
	}
	if len(said) == 2 && strings.Contains(said[1], "含估計") {
		t.Errorf("a holding that is sold out makes the gain of what is held an estimate:\n%s", said[1])
	}
}
