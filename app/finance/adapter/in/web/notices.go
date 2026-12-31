package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// The overview begins with three figures, the net worth of today and what was earned and
// spent this month, and then is what is worth a look today, a notice for each thing:
// a card that is to be paid soon, drafts that wait, how this month's spending stands
// beside the last one's and where the difference is, what was left of last month, how
// the net worth moved, and which investment gains or loses most. Every figure is a use
// case's, and each notice leads to the page that has the rest; the balances of the
// accounts are on a page of their own.

const (
	accountsHref    = "/app/accounts"
	investmentsHref = "/app/investments"
	netWorthHref    = "/app/networth"
	reviewHref      = "/app/review"

	// noticeDueDays is how many days ahead a payment due day is worth a notice.
	noticeDueDays = 14
	// noticeCharges is how many of the recurring charges that are due a notice names.
	noticeCharges = 4
	// noticeCategories is how many of the categories a notice of the spending names.
	noticeCategories = 3
	// noticeMonths is how many months of the net worth are read: this one, for how it moved,
	// and the one before, for what was left of it.
	noticeMonths = 2
)

// noticesView is the overview: the three figures that are asked for first, and the notices.
type noticesView struct {
	Today string
	// Worth is the net worth of today, and Income and Expense what was earned and spent
	// in Month so far, confirmed, as the dashboard has them.
	Worth, Income, Expense amountView
	// WorthMissing are the codes of what has no price, which Worth is without.
	WorthMissing         []string
	Month                string
	WorthHref, MonthHref string
	Notices              []notice
	Accounts             string
}

// notice is one thing worth a look: what it is of, what it says in a sentence, the figure
// it is about, a line of what stands behind it, and the few lines that say where.
type notice struct {
	Topic string
	Say   string
	// Figure is nil for a notice that is said whole in its sentence.
	Figure *amountView
	// Gains tells that the figures are gains and losses of investments, which have the
	// colours of the market of Taiwan, and Up that Figure is a gain.
	Gains, Up bool
	Sub       string
	// Lead is what the lines are, when they need saying.
	Lead  string
	Lines []noticeLine
	Href  string
	Link  string
}

// noticeLine is one line of a notice: a name, its figure, and a word about it.
type noticeLine struct {
	Name   string
	Amount amountView
	Up     bool
	Note   string
}

// overview reads what the notices are made of: the summary of the drafts, the statements of
// each card that has a closing day, this month beside the one before, the net worth of this
// month and the last, and the investments. The number of calls is fixed but for the cards.
func (h *handlers) overview(r *http.Request) (webserver.Page, error) {
	ctx := r.Context()
	today := h.today()
	month := periodOf(model.SpanMonth, today)

	drafts, err := h.p.GetDraftSummary.GetDraftSummary(ctx, usecase.GetDraftSummaryInput{})
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	report, err := h.p.GetPeriodReport.GetPeriodReport(ctx, usecase.GetPeriodReportInput{Span: string(month.Span), From: month.Days.From, To: month.Days.To})
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	// The investments first: they ask for the prices of every day they were held, and the
	// net worth, which asks for those of two months, then finds them kept.
	invested, err := h.p.GetInvestments.GetInvestments(ctx)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	worth, err := h.p.GetNetWorth.GetNetWorth(ctx, usecase.GetNetWorthInput{Months: noticeMonths})
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	charges, err := h.p.GetRecurringCharges.GetRecurringCharges(ctx)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	names, err := h.loadRefs(ctx, needAccounts|needCategories)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	cards, err := h.cardStatements(ctx, names, today)
	if err != nil {
		return webserver.Page{}, err
	}

	v := noticesView{
		Today: webserver.FormatDate(today), Accounts: accountsHref,
		Worth: names.base(worth.Total), Income: names.base(report.Income), Expense: names.base(report.Expense),
		Month: webserver.FormatMonth(today), WorthHref: netWorthHref, MonthHref: dashboardHref,
	}
	if n := len(worth.Months); n > 0 {
		v.WorthMissing = worth.Months[n-1].Missing
	}
	invoices, err := h.invoiceNotice(ctx)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	for _, n := range []*notice{
		invoices,
		dueNotice(names, today, cards),
		chargesNotice(charges, h.answers),
		draftsNotice(names, drafts),
		spendingNotice(names, report),
		savedNotice(names, worth.Savings),
		worthNotice(names, worth),
		investedNotice(names, invested),
	} {
		if n != nil {
			v.Notices = append(v.Notices, *n)
		}
	}
	return webserver.Page{Name: "overview", Title: "總覽", Nav: navOverview, Data: v}, nil
}

// dueNotice names the cards that owed something when their last statement closed and are
// to be paid within noticeDueDays, the nearest first. The statement does not say whether
// the card was paid since, and the notice says so.
func dueNotice(r *refs, today time.Time, cards []cardStatements) *notice {
	listed, _ := dueCardsOf(r, today, cards)
	n := notice{
		Topic: "信用卡", Say: "有信用卡快到繳款日了。", Sub: "金額是結帳時欠的，已經繳了的也還列著。",
		Href: cardsHref, Link: "查看帳單",
	}
	for _, c := range listed {
		if c.Last == nil || c.next == nil || c.Last.In == "" || calendarDays(today, *c.next) > noticeDueDays {
			continue
		}
		for _, amount := range c.Last.Amounts {
			n.Lines = append(n.Lines, noticeLine{Name: c.Name, Amount: amount, Note: c.Last.In + "（" + c.Last.DueOn + "）"})
		}
	}
	if len(n.Lines) == 0 {
		return nil
	}
	return &n
}

// chargesNotice asks whether the recurring charges that are due were charged, when the
// ledger does not have them.
func chargesNotice(in usecase.GetRecurringChargesOutput, answers bool) *notice {
	if len(in.Due) == 0 {
		return nil
	}
	names := make(map[uuid.UUID]string, len(in.Charges))
	for _, c := range in.Charges {
		names[c.ID] = c.Name
	}
	var said []string
	for _, d := range in.Due[:min(len(in.Due), noticeCharges)] {
		said = append(said, names[d.ChargeID]+"（"+webserver.FormatDate(d.DueOn)+"）")
	}
	n := notice{
		Topic: "固定扣款", Say: "有 " + countText(len(in.Due)) + " 筆固定扣款到期了，扣了嗎？", Sub: strings.Join(said, "、"),
		Href: recurringHref, Link: "查看固定扣款",
	}
	if len(in.Due) > noticeCharges {
		n.Sub += "等"
	}
	n.Sub += "，帳本裡還找不到。"
	if answers {
		n.Link = "去回答"
	}
	return &n
}

// draftsNotice says how many drafts wait, when any does.
func draftsNotice(r *refs, drafts usecase.GetDraftSummaryOutput) *notice {
	if drafts.Count == 0 {
		return nil
	}
	return &notice{
		Topic: "草稿", Say: "有 " + countText(drafts.Count) + " 筆草稿等著確認，確認之後才算進餘額與支出。",
		Href: r.draftsHref(), Link: "查看草稿",
	}
}

// spendingNotice says whether more or less was spent this month than in the days it is
// compared with, by how much, and in which categories most of the difference is. A month
// in which nothing was spent, beside days in which nothing was, has nothing to say.
func spendingNotice(r *refs, in usecase.PeriodReport) *notice {
	if !in.Begun || (in.Expense.IsZero() && in.Previous.Expense.IsZero()) {
		return nil
	}
	before := "上個月"
	if in.Partial {
		before = "上個月同期"
	}
	now, was := r.base(in.Expense), r.base(in.Previous.Expense)
	n := notice{
		Topic: "支出", Figure: new(r.changed(model.BaseCurrencyID, in.Since.Expense)),
		Sub:  "這個月到今天 " + now.Text + " " + now.Unit + "，" + before + " " + was.Text + " " + was.Unit + "。",
		Href: dashboardHref, Link: "查看儀表板",
	}
	sign := in.Since.Expense.Sign()
	switch {
	case sign > 0:
		n.Say, n.Lead = "這個月花得比"+before+"多。", "主要多在"
	case sign < 0:
		n.Say, n.Lead = "這個月花得比"+before+"少。", "主要少在"
	default:
		n.Say, n.Figure = "這個月花的和"+before+"一樣多。", nil
		return &n
	}
	// The categories that moved the way the whole did, the one that moved most first.
	moved := slices.DeleteFunc(slices.Clone(in.Categories), func(c usecase.PeriodCategory) bool { return c.Since.Sign() != sign })
	slices.SortStableFunc(moved, func(a, b usecase.PeriodCategory) int { return b.Since.Abs().Cmp(a.Since.Abs()) })
	for _, c := range moved[:min(len(moved), noticeCategories)] {
		n.Lines = append(n.Lines, noticeLine{Name: r.categoryName(c.CategoryID), Amount: r.changed(model.BaseCurrencyID, c.Since)})
	}
	if len(n.Lines) == 0 {
		n.Lead = ""
	}
	return &n
}

// savedNotice says what was left of the month before this one, the last that is over: what
// was earned less what was spent. It is what the use case says was saved in the months that
// are read, which is that month alone, and nothing when nothing was earned or spent in it or
// the ledger began in the middle of it: half a month is not judged as a whole one.
func savedNotice(r *refs, m *usecase.NetWorthSavings) *notice {
	if m == nil || m.Months != 1 {
		return nil
	}
	name := strconv.Itoa(int(m.To.Month())) + " 月"
	income, rewards, expense := r.base(m.Income), r.base(m.Rewards), r.base(m.Expense)
	n := notice{
		Topic: "存下來的錢", Figure: new(r.signed(model.BaseCurrencyID, m.Saved)),
		Sub:  "收入 " + income.Text + " " + income.Unit + "，回饋 " + rewards.Text + " " + rewards.Unit + "，支出 " + expense.Text + " " + expense.Unit + "。",
		Href: monthLink(reviewHref, m.To), Link: "查看月回顧",
	}
	switch m.Saved.Sign() {
	case 1:
		n.Say = name + "有存下錢。"
	case -1:
		n.Say = name + "花的比賺的多。"
	default:
		n.Say = name + "賺的剛好花完。"
	}
	if m.Rate != nil && m.Saved.IsPositive() {
		n.Sub += "儲蓄率 " + webserver.FormatAmount(*m.Rate, 1) + "%。"
	}
	return &n
}

// worthNotice says how the net worth moved since the end of last month, and how much of
// that the investments and the exchange rates made, and what was only recorded: an account
// that is entered with what it held is no gain. There is none when that cannot be worked
// out, which is when a price is missing, or when it did not move.
func worthNotice(r *refs, in usecase.GetNetWorthOutput) *notice {
	if len(in.Months) == 0 {
		return nil
	}
	m := in.Months[len(in.Months)-1]
	if m.Change == nil || m.Change.Total.IsZero() {
		return nil
	}
	total := r.base(in.Total)
	n := notice{
		Topic: "淨資產", Figure: new(r.changed(model.BaseCurrencyID, m.Change.Total)),
		Sub:  "現在 " + total.Text + " " + total.Unit + "。",
		Href: netWorthHref, Link: "查看淨資產",
	}
	if m.Change.Total.IsPositive() {
		n.Say = "淨資產這個月多了。"
	} else {
		n.Say = "淨資產這個月少了。"
	}
	for _, part := range []struct {
		name   string
		amount decimal.Decimal
	}{{"投資的漲跌", m.Change.Investment}, {"匯率的漲跌", m.Change.FX}, {"期初餘額與數量修正", m.Change.Other}} {
		if !part.amount.IsZero() {
			n.Lines = append(n.Lines, noticeLine{Name: part.name, Amount: r.changed(model.BaseCurrencyID, part.amount)})
		}
	}
	if len(n.Lines) > 0 {
		n.Lead = "其中"
	}
	return &n
}

// investedNotice says whether what is held is worth more than it cost or less, and which
// one gains most and which loses most. There is none when the gain cannot be told.
func investedNotice(r *refs, in usecase.GetInvestmentsOutput) *notice {
	if in.Unrealised == nil || in.Unrealised.IsZero() {
		return nil
	}
	n := notice{
		Topic: "投資", Gains: true, Up: in.Unrealised.IsPositive(), Figure: new(r.signed(model.BaseCurrencyID, *in.Unrealised)),
		Sub:  "到今天的未實現損益，還沒賣的。",
		Href: investmentsHref, Link: "查看投資",
	}
	if n.Up {
		n.Say = "投資目前是賺的。"
	} else {
		n.Say = "投資目前是賠的。"
	}
	var best, worst *usecase.Investment
	left, estimated := false, false
	for i := range in.Investments {
		held := &in.Investments[i]
		if held.Unrealised == nil {
			// Something that is held and has no gain to tell is not in the figure.
			left = left || !held.Quantity.IsZero()
			continue
		}
		// One that is sold out keeps the mark of its cost, and has nothing in the figure.
		estimated = estimated || (held.Estimated && !held.Quantity.IsZero())
		if held.Unrealised.IsPositive() && (best == nil || held.Unrealised.GreaterThan(*best.Unrealised)) {
			best = held
		}
		if held.Unrealised.IsNegative() && (worst == nil || held.Unrealised.LessThan(*worst.Unrealised)) {
			worst = held
		}
	}
	for _, pick := range []struct {
		word string
		held *usecase.Investment
	}{{"賺最多", best}, {"賠最多", worst}} {
		if pick.held != nil {
			line := noticeLine{
				Name: pick.word + "：" + pick.held.Code, Amount: r.signed(model.BaseCurrencyID, *pick.held.Unrealised), Up: pick.held.Unrealised.IsPositive(),
			}
			if pick.held.Estimated {
				line.Note = "含估計"
			}
			n.Lines = append(n.Lines, line)
		}
	}
	// A cost is estimated for more than one reason, which the page of the investments tells
	// apart: here it is enough that the gain is as much of an estimate as the cost.
	if estimated {
		n.Sub += "有的成本含估計，損益也是估計的，原因在投資頁。"
	}
	if left {
		n.Sub += "有持有的標的缺少價格或匯率，沒有算進去。"
	}
	return &n
}
