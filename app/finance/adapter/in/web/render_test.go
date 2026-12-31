package web

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	catalogusecase "github.com/maxjkfc/maxos/app/catalog/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// amount is how a page writes an amount in the markup, so that a test can look for
// it: the number, then the code of the instrument. The plus sign is the character
// reference that html/template writes for it.
func amount(text, unit string) string {
	text = strings.ReplaceAll(text, "+", "&#43;")
	return fmt.Sprintf(`%s<span class="unit"> %s</span></span>`, text, unit)
}

// part is how the table of the parts of a transaction writes the start of a row: what
// it is, and what it is to.
func part(role, target string) string {
	return `<th scope="row" role="rowheader">` + role + "</th>\n" + `<td role="cell" data-label="帳戶、類別或對象">` + target + `</td>`
}

// figure is a figure of a preview balance as the use case says it: what is confirmed of it and
// what the drafts add, with the total and what it is made of, as the model works them out. The
// words of the port are the model's, as the tests of the use case show.
func figure(confirmed, drafts string) usecase.PreviewFigure {
	f := model.PreviewFigure{Confirmed: dec(confirmed), Drafts: dec(drafts)}
	return usecase.PreviewFigure{Total: f.Total(), Confirmed: f.Confirmed, Drafts: f.Drafts, Basis: usecase.PreviewBasisOf(string(f.Basis()))}
}

// held is a balance that no draft changes: what an account holds of an instrument, with
// nothing of it waiting to be confirmed, and nothing unbilled.
func held(account, instrument uuid.UUID, quantity string) usecase.PreviewBalance {
	return usecase.PreviewBalance{AccountID: account, InstrumentID: instrument, Held: figure(quantity, "0"), Unbilled: figure("0", "0")}
}

// owing is a balance of an account that holds nothing of an instrument and owes some of the principal
// of its instalment plans that is not yet due, that no draft changes.
func owing(account, instrument uuid.UUID, unbilled string) usecase.PreviewBalance {
	return usecase.PreviewBalance{AccountID: account, InstrumentID: instrument, Held: figure("0", "0"), Unbilled: figure(unbilled, "0")}
}

func TestTheTransactionsOfAMonth(t *testing.T) {
	f := newFake()
	expense := lunchTransaction(1, date(2026, time.November, 14), cash, "120")
	expense.Merchant = "巷口麵店"
	expense.OccurredAt = new(time.Date(2026, time.November, 14, 4, 5, 0, 0, time.UTC)) // 12:05 for the user
	expense.AreaID, expense.ProjectID = &home, &trip
	draft := transaction(seqID(2), "income", "draft", date(2026, time.November, 13),
		accountPosting(1, checking, twd, "50000"), usecase.Posting{Seq: 2, Book: "income", CategoryID: &salary, InstrumentID: twd, Quantity: dec("-50000")})
	draft.Description = "十一月薪水"
	voided := transaction(seqID(3), "transfer", "void", date(2026, time.November, 12),
		accountPosting(1, checking, twd, "-1000"), accountPosting(2, cash, twd, "1000"))
	posted := lunchTransaction(4, date(2026, time.November, 5), card, "300")
	posted.PostedOn = new(date(2026, time.November, 7))
	postedOnTheDay := lunchTransaction(7, date(2026, time.November, 9), card, "80")
	postedOnTheDay.PostedOn = new(date(2026, time.November, 9))
	foreign := transaction(seqID(5), "expense", "confirmed", date(2026, time.November, 2),
		accountPosting(1, card, usd, "-100"), expensePosting(2, food, usd, "100", "3200"))
	plan := transaction(seqID(6), "instalment", "confirmed", date(2026, time.November, 1),
		accountPosting(1, card, twd, "-1030"), usecase.Posting{Seq: 2, Book: "instalment", AccountID: &card, InstrumentID: twd, Quantity: dec("1000")},
		expensePosting(3, interst, twd, "30", "30"))
	plan.PlanSeq = new(2)
	long := lunchTransaction(8, date(2026, time.November, 3), cash, "10")
	long.Description = strings.Repeat("很長的說明", 30)
	f.listed = []usecase.Transaction{expense, draft, voided, posted, postedOnTheDay, foreign, plan, long}
	f.hasMore = true
	s := f.site(t)
	page := s.page("/app/transactions?month=2026-11")

	t.Run("it asks for the month and the page", func(t *testing.T) {
		in := f.listedIn
		if in.From == nil || !in.From.Equal(date(2026, time.November, 1)) || in.To == nil || !in.To.Equal(date(2026, time.November, 30)) {
			t.Errorf("range = %v to %v, want the whole of November", in.From, in.To)
		}
		if in.Limit != pageSize || in.Offset != 0 || in.Status != "" || in.Kind != "" || in.AccountID != nil {
			t.Errorf("asked %+v", in)
		}
	})
	t.Run("every row is a link to its transaction", func(t *testing.T) {
		for _, tx := range f.listed {
			wantIn(t, page, `href="/app/transactions/`+tx.ID.String()+`"`)
		}
	})
	t.Run("a row says what it is called, what it is of, its status and its amount, each in a cell", func(t *testing.T) {
		row := rowOf(page, expense)
		wantCell(t, row, "tx-date", "2026-11-14 12:05")
		// The header of the row is what it is called and nothing else: a screen reader reads it
		// before every cell of the row, and what the row is of is a cell of its own.
		wantCell(t, row, "tx-main", "午餐 1")
		// The shop, then the area and the project.
		wantCell(t, row, "tx-sub", "巷口麵店 領域： 家庭 專案：日本旅行")
		wantCell(t, row, "tx-cat", "飲食 › 午餐")
		wantCell(t, row, "tx-acct", "現金")
		wantCell(t, row, "tx-status", "已確認")
		wantIn(t, row, amount("−120.00", "TWD"))
	})
	t.Run("a title that the list cuts short is whole in its tooltip", func(t *testing.T) {
		wantIn(t, rowOf(page, long), `title="`+long.Description+`"`)
	})
	t.Run("an amount that takes away has a minus sign and one that adds has a plus sign", func(t *testing.T) {
		wantCell(t, rowOf(page, expense), "tx-amount", "−120.00 TWD")
		wantCell(t, rowOf(page, draft), "tx-amount", "+50,000.00 TWD")
	})
	t.Run("the posting date is shown when it tells something", func(t *testing.T) {
		wantCell(t, rowOf(page, posted), "tx-date", "2026-11-05 入帳日 2026-11-07")
		// Neither a transaction with no posting date, nor one posted on the day it happened, has
		// anything to say about it.
		wantCell(t, rowOf(page, expense), "tx-date", "2026-11-14 12:05")
		wantCell(t, rowOf(page, postedOnTheDay), "tx-date", "2026-11-09")
	})
	t.Run("a draft is a row of its own look, and says it is a draft", func(t *testing.T) {
		wantIn(t, page, `<tr role="row" class="draft">`)
		row := rowOf(page, draft)
		wantCell(t, row, "tx-main", "十一月薪水")
		wantCell(t, row, "tx-cat", "薪水")
		wantCell(t, row, "tx-acct", "活期戶頭")
		wantCell(t, row, "tx-status", "草稿")
		wantIn(t, row, amount("+50,000.00", "TWD"))
	})
	t.Run("a void transaction is marked", func(t *testing.T) {
		wantIn(t, page, `<tr role="row" class="void">`)
		wantCell(t, rowOf(page, voided), "tx-status", "已作廢")
	})
	t.Run("a transfer shows what each account gained or lost", func(t *testing.T) {
		row := rowOf(page, voided)
		wantLabels(t, row, "活期戶頭", "現金")
		wantIn(t, row, amount("−1,000.00", "TWD"), amount("+1,000.00", "TWD"))
		// With nothing else to call it by it is called by its kind.
		wantCell(t, row, "tx-main", "轉帳")
		wantCell(t, row, "tx-cat", "轉帳")
		wantCell(t, row, "tx-acct", "活期戶頭、現金")
	})
	t.Run("a foreign amount is in its own instrument", func(t *testing.T) {
		wantIn(t, rowOf(page, foreign), amount("−100.00", "USD"))
	})
	t.Run("a period of an instalment plan says which", func(t *testing.T) {
		row := rowOf(page, plan)
		wantCell(t, row, "tx-main", "利息")
		wantCell(t, row, "tx-sub", "分期 · 分期第 2 期")
		wantCell(t, row, "tx-cat", "利息")
		wantCell(t, row, "tx-acct", "信用卡")
	})
	t.Run("the months around it, and the next page", func(t *testing.T) {
		wantIn(t, page,
			`href="/app/transactions?month=2026-10" rel="prev"`, `href="/app/transactions?month=2026-12" rel="next"`,
			`href="/app/transactions?month=2026-11">回到本月`,
			`href="/app/transactions?month=2026-11&amp;page=2" rel="next">下一頁`, "第 1 頁",
		)
		wantNotIn(t, page, "上一頁")
	})
}

// rowOf is the row of the list that is of the transaction, from its start tag to its end
// tag, and nothing when the list has none.
func rowOf(page string, t usecase.Transaction) string {
	at := strings.Index(page, `href="/app/transactions/`+t.ID.String()+`"`)
	if at < 0 {
		return ""
	}
	start := strings.LastIndex(page[:at], "<tr ")
	end := strings.Index(page[at:], "</tr>")
	if start < 0 || end < 0 {
		return ""
	}
	return page[start : at+end+len("</tr>")]
}

var markupTag = regexp.MustCompile(`<[^>]*>`)

// textOf is what a reader of the markup reads: its text, the words of one tag apart from
// those of the next, and a place where a line may break (<wbr>) nothing at all.
func textOf(markup string) string {
	markup = strings.ReplaceAll(markup, "<wbr>", "")
	return strings.Join(strings.Fields(html.UnescapeString(markupTag.ReplaceAllString(markup, " "))), " ")
}

// cellText is the text of the cell of the row that has the class, as a reader reads it, and
// nothing when the row has no such cell.
func cellText(row, class string) string {
	cell := regexp.MustCompile(`(?s)<(?:td|th)[^>]*class="` + regexp.QuoteMeta(class) + `"[^>]*>(.*?)</(?:td|th)>`)
	m := cell.FindStringSubmatch(row)
	if m == nil {
		return ""
	}
	return textOf(m[1])
}

// wantCell fails unless the cell of the row that has the class says what is wanted.
func wantCell(t *testing.T, row, class, want string) {
	t.Helper()
	if got := cellText(row, class); got != want {
		t.Errorf("the cell %q of the row says %q, want %q:\n%s", class, got, want, row)
	}
}

var whereLabel = regexp.MustCompile(`<span class="where">([^<]*)</span>`)

// wantLabels fails unless the amounts of the row are labelled with what it says, in
// order, and with nothing when it says nothing.
func wantLabels(t *testing.T, row string, want ...string) {
	t.Helper()
	var got []string
	for _, m := range whereLabel.FindAllStringSubmatch(row, -1) {
		got = append(got, m[1])
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the amounts of the row are labelled %q, want %q:\n%s", got, want, row)
	}
}

func TestTheAmountOfARowSaysWhatItIsWhenItIsNotAnAccounts(t *testing.T) {
	f := newFake()
	// A purchase paid in instalments moves no account: it makes principal owed that is not yet
	// due, and a row that showed only −3,000.00 would read as a balance of the card that fell
	// by that much.
	origin := transaction(seqID(1), "expense", "confirmed", date(2026, time.November, 1),
		usecase.Posting{Seq: 1, Book: "instalment", AccountID: &card, InstrumentID: twd, Quantity: dec("-3000")},
		expensePosting(2, rent, twd, "3000", "3000"))
	// A dinner that Bob paid for me moves no account either: what changes is what I owe him.
	paidBy := transaction(seqID(2), "expense", "confirmed", date(2026, time.November, 2),
		dealingPosting(1, bob, twd, "-300"), expensePosting(2, lunch, twd, "300", "300"))
	// An expense on an account says only the amount: the column of the accounts says whose.
	plain := lunchTransaction(3, date(2026, time.November, 3), cash, "120")
	// A transfer has an amount for each of its accounts, and says which is which.
	transfer := transaction(seqID(4), "transfer", "confirmed", date(2026, time.November, 4),
		accountPosting(1, checking, twd, "-10"), accountPosting(2, cash, twd, "10"))
	f.listed = []usecase.Transaction{origin, paidBy, plain, transfer}
	page := f.site(t).page("/app/transactions?month=2026-11")

	t.Run("principal that is not yet due", func(t *testing.T) {
		wantLabels(t, rowOf(page, origin), "信用卡・未到期分期")
		wantIn(t, rowOf(page, origin), amount("−3,000.00", "TWD"))
	})
	t.Run("what I owe a party", func(t *testing.T) {
		wantLabels(t, rowOf(page, paidBy), "往來・Bob")
		wantIn(t, rowOf(page, paidBy), amount("−300.00", "TWD"))
	})
	t.Run("an account's own amount has no label", func(t *testing.T) {
		wantLabels(t, rowOf(page, plain))
		wantIn(t, rowOf(page, plain), amount("−120.00", "TWD"))
	})
	t.Run("an amount of each account of a transfer is told apart", func(t *testing.T) {
		wantLabels(t, rowOf(page, transfer), "活期戶頭", "現金")
	})
}

func TestTheTransactionsOfNoAccountAreAskedForByTheFilterThatSaysSo(t *testing.T) {
	f := newFake()
	s := f.site(t)
	page := s.page("/app/transactions?month=2026-11&account=none&status=draft")

	if in := f.listedIn; !in.WithoutAccount || in.AccountID != nil || in.Status != "draft" {
		t.Errorf("asked %+v, want the drafts of no account", in)
	}
	wantIn(t, page,
		`<option value="none" selected>沒有帳戶的交易</option>`,
		// The links around it keep the filter.
		`href="/app/transactions?account=none&amp;month=2026-10&amp;status=draft" rel="prev"`,
		"沒有符合篩選條件的交易。",
	)
	wantNotIn(t, between(page, `name="account"`, "</select>"), `<option value="" selected>`)

	// An account that is chosen is not the filter of no account, and the page without a
	// filter is neither.
	s.page("/app/transactions?month=2026-11&account=" + cash.String())
	if in := f.listedIn; in.WithoutAccount || in.AccountID == nil || *in.AccountID != cash {
		t.Errorf("asked %+v, want the account", in)
	}
	s.page("/app/transactions?month=2026-11")
	if in := f.listedIn; in.WithoutAccount || in.AccountID != nil {
		t.Errorf("asked %+v, want no account filter", in)
	}
}

// The status filter lists what has the status, the periods of a draft plan, which are
// drafts, included: a month that shows a period as a draft has it in the list of the
// drafts. The list that leaves the periods out is the one that the page of the drafts
// links to, which counts a plan once, and it says so and has a link to the whole list.
func TestThePeriodsOfPlansAreLeftOutOnlyByTheParameterThatSaysSo(t *testing.T) {
	f := newFake()
	s := f.site(t)

	// The status draft alone does not leave them out.
	page := s.page("/app/transactions?month=2026-12&status=draft")
	if in := f.listedIn; in.Status != "draft" || in.ExcludePlanPeriods {
		t.Errorf("asked %+v, want the drafts with their periods", in)
	}
	wantNotIn(t, page, "只列分期計畫的起點", `name="periods"`)

	// The parameter does, and the page says what the list leaves out, keeps the choice in
	// its form and in the links around it, and has the link to the list that has them.
	page = s.page("/app/transactions?month=2026-12&status=draft&periods=none")
	if in := f.listedIn; in.Status != "draft" || !in.ExcludePlanPeriods {
		t.Errorf("asked %+v, want the drafts, the periods of plans left out", in)
	}
	wantIn(t, page,
		"這份清單只列分期計畫的起點，各期不另外列。",
		`<a href="/app/transactions?month=2026-12&amp;status=draft">連各期一起列</a>`,
		`<input type="hidden" name="periods" value="none">`,
		`href="/app/transactions?month=2026-11&amp;periods=none&amp;status=draft" rel="prev"`,
		`href="/app/transactions?month=2027-01&amp;periods=none&amp;status=draft"`,
		// A filter that is set, which is cleared with the others.
		`<a href="/app/transactions?month=2026-12">清除篩選</a>`,
	)

	// It is not an account or a status: it goes with any of them, and with none.
	s.page("/app/transactions?month=2026-12&periods=none")
	if in := f.listedIn; in.Status != "" || !in.ExcludePlanPeriods {
		t.Errorf("asked %+v, want every status, the periods of plans left out", in)
	}
	s.page("/app/transactions?month=2026-12")
	if in := f.listedIn; in.ExcludePlanPeriods {
		t.Errorf("asked %+v, want the periods of plans listed", in)
	}

	// Anything but none is a 400 page that does not repeat it, and so is a second value.
	for _, target := range []string{
		"/app/transactions?month=2026-12&periods=all",
		"/app/transactions?month=2026-12&periods=NONE",
		"/app/transactions?month=2026-12&periods=none&periods=none",
	} {
		clear(f.calls)
		res := s.get(target)
		if res.Code != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400", target, res.Code)
		}
		if n := f.total(); n != 0 {
			t.Errorf("GET %s asked the use cases %d times, want none: the request does not read", target, n)
		}
	}
}

func TestTheFiltersOfTheTransactions(t *testing.T) {
	f := newFake()
	s := f.site(t)
	page := s.page("/app/transactions?month=2026-10&account=" + checking.String() + "&status=draft&kind=transfer&page=3")

	in := f.listedIn
	if in.AccountID == nil || *in.AccountID != checking || in.Status != "draft" || in.Kind != "transfer" {
		t.Errorf("asked %+v", in)
	}
	if in.Offset != 2*pageSize || in.Limit != pageSize {
		t.Errorf("page 3 = offset %d limit %d, want %d and %d", in.Offset, in.Limit, 2*pageSize, pageSize)
	}
	if in.From == nil || !in.From.Equal(date(2026, time.October, 1)) || !in.To.Equal(date(2026, time.October, 31)) {
		t.Errorf("range = %v to %v", in.From, in.To)
	}

	// What is chosen is selected in the form, and kept by the links around it.
	wantIn(t, page,
		`<option value="`+checking.String()+`" selected>活期戶頭</option>`,
		`<option value="draft" selected>草稿</option>`,
		`<option value="transfer" selected>轉帳</option>`,
		`<input type="hidden" name="month" value="2026-10">`,
		`<a href="/app/transactions?month=2026-10">清除篩選</a>`,
	)
	for _, link := range []string{
		fmt.Sprintf(`href="/app/transactions?account=%s&amp;kind=transfer&amp;month=2026-09&amp;status=draft"`, checking),
		fmt.Sprintf(`href="/app/transactions?account=%s&amp;kind=transfer&amp;month=2026-11&amp;status=draft"`, checking),
		fmt.Sprintf(`href="/app/transactions?account=%s&amp;kind=transfer&amp;month=2026-10&amp;page=2&amp;status=draft"`, checking),
	} {
		wantIn(t, page, link)
	}
	wantIn(t, page, "2026-10 沒有符合篩選條件的交易。")
	wantNotIn(t, page, "下一頁")
}

func TestAnEmptyMonthOfTransactions(t *testing.T) {
	page := newFake().site(t).page("/app/transactions")
	wantIn(t, page, "2026-11 沒有交易。")
	wantNotIn(t, page, "清除篩選", "<table")
}

func TestTextThatIsNotMarkupIsNotRunAsMarkup(t *testing.T) {
	evil := `<script>alert("x")</script>`
	img := `"><img src=x onerror=alert(1)>`
	f := newFake()
	tx := lunchTransaction(1, date(2026, time.November, 14), cash, "120")
	tx.Description, tx.Merchant = evil, img
	tx.Postings[1].Memo = evil
	tx.TagIDs = []uuid.UUID{tagA}
	f.tags = append(f.tags, catalogusecase.Tag{ID: seqID(90), Name: evil})
	tx.TagIDs = append(tx.TagIDs, seqID(90))
	f.accounts[3].Name = evil // 現金
	f.listed = []usecase.Transaction{tx}
	f.byID[tx.ID] = tx
	s := f.site(t)

	for _, target := range []string{"/app/transactions", "/app/transactions/" + tx.ID.String()} {
		page := s.page(target)
		wantIn(t, page, `&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt;`)
		wantNotIn(t, page, "<script", "<img", "onerror=alert(1)>")
	}
}

func TestOneTransactionWithAllItsParts(t *testing.T) {
	f := newFake()
	discount := dec("50")
	base := dec("1280")
	expense := transaction(seqID(1), "expense", "confirmed", date(2026, time.November, 14),
		accountPosting(1, card, usd, "-100"),
		usecase.Posting{Seq: 2, Book: "expense", CategoryID: &food, InstrumentID: usd, Quantity: dec("40"), BaseAmount: &base, Discount: &discount, Memo: "壽司"},
		dealingPosting(3, alice, usd, "60"),
	)
	expense.Description, expense.Merchant = "聚餐", "鮨"
	expense.AreaID, expense.ProjectID = &home, &trip
	expense.TagIDs = []uuid.UUID{tagA}
	expense.PostedOn = new(date(2026, time.November, 16))
	expense.OccurredAt = new(time.Date(2026, time.November, 14, 12, 30, 0, 0, time.UTC))
	expense.ConfirmedAt = new(time.Date(2026, time.November, 14, 20, 0, 0, 0, time.UTC))
	f.byID[expense.ID] = expense

	paidFor := transaction(seqID(2), "expense", "draft", date(2026, time.November, 14),
		dealingPosting(1, bob, twd, "-300"), expensePosting(2, lunch, twd, "300", "300"))
	f.byID[paidFor.ID] = paidFor

	transfer := transaction(seqID(3), "transfer", "confirmed", date(2026, time.November, 10),
		accountPosting(1, checking, twd, "-1000"), accountPosting(2, cash, twd, "1000"),
		accountPosting(3, checking, twd, "-15"), expensePosting(4, fees, twd, "15", "15"))
	f.byID[transfer.ID] = transfer

	reconciliation := transaction(seqID(4), "reconciliation", "confirmed", date(2026, time.November, 9),
		accountPosting(1, cash, twd, "-120"),
		usecase.Posting{Seq: 2, Book: "expense", CategoryID: &food, InstrumentID: twd, Quantity: dec("120"), BaseAmount: new(dec("120"))})
	f.byID[reconciliation.ID] = reconciliation

	s := f.site(t)
	page := s.page("/app/transactions/" + expense.ID.String())

	t.Run("the facts", func(t *testing.T) {
		wantIn(t, page,
			`<h2>支出 <span class="badge badge-confirmed">已確認</span></h2>`,
			"<dt>發生日</dt><dd>2026-11-14</dd>", "<dt>入帳日</dt><dd>2026-11-16</dd>",
			// The moments are in the timezone of the user (UTC+8 here), not UTC.
			"<dt>發生時間</dt><dd>2026-11-14 20:30</dd>", "<dt>確認時間</dt><dd>2026-11-15 04:00</dd>",
			"<dt>說明</dt><dd>聚餐</dd>", "<dt>商家</dt><dd>鮨</dd>", "<dt>領域</dt><dd>家庭</dd>", "<dt>專案</dt><dd>日本旅行</dd>",
			`<span class="badge">報帳</span>`,
		)
	})
	t.Run("the parts: the main amount, the discount, the share of someone", func(t *testing.T) {
		wantIn(t, page,
			part("帳戶", "信用卡"), amount("−100.00", "USD"),
			part("主要金額", "飲食"), amount("+40.00", "USD"), "壽司",
			`<th scope="row" role="rowheader">折扣</th>`, amount("50.00", "USD"), "不影響支出",
			part("分攤", "Alice"), amount("+60.00", "USD"),
		)
	})
	t.Run("a fee, a draft and what someone paid for me", func(t *testing.T) {
		fee := s.page("/app/transactions/" + transfer.ID.String())
		wantIn(t, fee, part("手續費", "手續費"), amount("+15.00", "TWD"), amount("−1,000.00", "TWD"), amount("+1,000.00", "TWD"))

		draft := s.page("/app/transactions/" + paidFor.ID.String())
		wantIn(t, draft, `badge-draft">草稿`, "這是草稿", part("往來（我欠對方）", "Bob"), amount("−300.00", "TWD"))
	})
	t.Run("what a reconciliation found missing", func(t *testing.T) {
		wantIn(t, s.page("/app/transactions/"+reconciliation.ID.String()), `<th scope="row" role="rowheader">未記錄</th>`)
	})
}

func TestAnInstalmentPlanAndItsOtherTransactions(t *testing.T) {
	f := newFake()
	origin := transaction(seqID(10), "expense", "confirmed", date(2026, time.October, 1),
		usecase.Posting{Seq: 1, Book: "instalment", AccountID: &card, InstrumentID: twd, Quantity: dec("-3000")},
		expensePosting(2, rent, twd, "3000", "3000"))
	origin.PlanID, origin.PlanSeq = &origin.ID, new(0)
	var periods []usecase.Transaction
	for i := 1; i <= 3; i++ {
		p := transaction(seqID(10+i), "instalment", "confirmed", date(2026, time.Month(10+i-1), 15),
			accountPosting(1, card, twd, "-1010"),
			usecase.Posting{Seq: 2, Book: "instalment", AccountID: &card, InstrumentID: twd, Quantity: dec("1000")},
			expensePosting(3, interst, twd, "10", "10"))
		p.PlanID, p.PlanSeq = &origin.ID, new(i)
		periods = append(periods, p)
		f.byID[p.ID] = p
	}
	f.byID[origin.ID] = origin
	f.plan = usecase.InstalmentPlan{Origin: origin, Periods: periods}
	s := f.site(t)

	page := s.page("/app/transactions/" + periods[1].ID.String())
	wantIn(t, page,
		"<h3>分期計畫：分期第 2 期，共 3 期</h3>",
		`<a href="/app/transactions/`+origin.ID.String()+`">分期起點</a>`,
		`<a href="/app/transactions/`+periods[0].ID.String()+`">分期第 1 期</a>`,
		`<a href="/app/transactions/`+periods[2].ID.String()+`">分期第 3 期</a>`,
		`<tr role="row" class="current" aria-current="true">`, "目前這筆",
		`<th scope="row" role="rowheader">利息</th>`, `<th scope="row" role="rowheader">未到期分期</th>`,
		// The origin only makes principal owed that is not yet due.
		amount("−3,000.00", "TWD"),
	)
	// The transaction of the plan is asked of once, and the plan once.
	if f.calls["GetInstalmentPlan"] != 1 || f.calls["GetTransaction"] != 1 {
		t.Errorf("calls = %v", f.calls)
	}
}

func TestTheCards(t *testing.T) {
	f := newFake()
	// Twenty statements, the newest first, the third of them being the one that is open
	// today (the 21st of November): closing on the 5th of December.
	f.statements = nil
	for i := range 20 {
		closing := date(2026, time.December, 5).AddDate(0, -i, 0)
		s := usecase.CardStatementSummary{
			From:      closing.AddDate(0, -1, 1),
			ClosingOn: closing,
			Closed:    closing.Before(date(2026, time.November, 21)),
			DueOn:     new(closing.AddDate(0, 0, 15)),
			Figures: []usecase.StatementFigures{
				{InstrumentID: twd, Previous: dec("-100"), Charges: dec("2500"), Credits: dec("100"), Closing: dec("-2500")},
				{InstrumentID: usd, Previous: dec("0"), Charges: dec("10"), Credits: dec("0"), Closing: dec("-10")},
			},
		}
		f.statements = append(f.statements, s)
	}
	// One statement after the open one has not begun, and is not shown.
	f.statements = append([]usecase.CardStatementSummary{{
		From: date(2026, time.December, 6), ClosingOn: date(2027, time.January, 5),
	}}, f.statements...)
	page := f.site(t).page("/app/cards")

	if len(f.statementIn) != 1 {
		t.Fatalf("%d calls for the statements, want one for the one card that has a closing day", len(f.statementIn))
	}
	in := f.statementIn[0]
	if in.AccountID != card || !in.From.Equal(date(2025, time.October, 21)) || !in.To.Equal(date(2026, time.December, 22)) {
		t.Errorf("asked %+v", in)
	}

	t.Run("the open statement and the last twelve closed ones", func(t *testing.T) {
		if n := strings.Count(page, `<th scope="row" role="rowheader" class="nowrap">`); n != 13 {
			t.Errorf("%d statements, want 13", n)
		}
		wantIn(t, page,
			`<tr role="row" class="current">`, `<span class="badge">未結帳</span>`,
			`href="/app/cards/`+card.String()+`?closing=2026-12-05">2026-12-05</a>`,
			`href="/app/cards/`+card.String()+`?closing=2025-12-05">2025-12-05</a>`,
			`<span class="nowrap">2026-11-06 至</span> <span class="nowrap">2026-12-05</span>`, "2026-12-20",
			amount("−100.00", "TWD"), amount("2,500.00", "TWD"), amount("−10.00", "USD"),
		)
		wantNotIn(t, page, "2027-01-05", "closing=2025-11-05", "closing=2025-10-05")
		if older := between(page, `<details class="fold">`, "</details>"); strings.Count(older, `role="rowheader"`) != 12 || strings.Contains(older, "closing=2026-12-05") {
			t.Error("all but the open one are folded away")
		}
		wantIn(t, page, "更早的 12 期")
	})
	t.Run("the last closed one is seen when none is open", func(t *testing.T) {
		all := f.statements
		f.statements = all[2:]
		page := f.site(t).page("/app/cards")
		f.statements = all
		seen, _, _ := strings.Cut(page, `<details class="fold">`)
		if strings.Count(seen, `role="rowheader"`) != 1 {
			t.Error("not one statement is seen")
		}
		wantIn(t, seen, "?closing=2026-11-05")
		wantIn(t, page, "更早的 11 期")
	})
	t.Run("the days of the card", func(t *testing.T) {
		wantIn(t, page, "結帳日：每月 5 日；繳款日：每月 20 日")
	})
	t.Run("a card with no closing day is listed, with a note", func(t *testing.T) {
		wantIn(t, page, "<h2>沒有結帳日的信用卡</h2>", "備用卡：沒有設定結帳日，所以不產生帳單。")
	})
}

func TestNoCards(t *testing.T) {
	f := newFake()
	f.accounts = f.accounts[3:]
	wantIn(t, f.site(t).page("/app/cards"), "沒有信用卡。")
}

func TestAStatement(t *testing.T) {
	f := newFake()
	closing := date(2026, time.November, 5)
	food1 := transaction(seqID(1), "expense", "confirmed", date(2026, time.October, 8),
		accountPosting(1, card, twd, "-500"), expensePosting(2, lunch, twd, "300", "300"), expensePosting(3, rent, twd, "200", "200"))
	food1.Description = "全聯"
	shared := transaction(seqID(2), "expense", "confirmed", date(2026, time.October, 20),
		accountPosting(1, card, twd, "-900"), expensePosting(2, food, twd, "300", "300"),
		dealingPosting(3, alice, twd, "300"), dealingPosting(4, bob, twd, "300"))
	payment := transaction(seqID(3), "transfer", "confirmed", date(2026, time.October, 25),
		accountPosting(1, checking, twd, "800"), accountPosting(2, card, twd, "800"))
	late := transaction(seqID(4), "expense", "confirmed", date(2026, time.November, 4),
		accountPosting(1, card, usd, "-20"), expensePosting(2, food, usd, "20", "640"))
	late.PostedOn = new(date(2026, time.November, 5))
	f.statement = usecase.CardStatement{
		CardStatementSummary: usecase.CardStatementSummary{
			From: date(2026, time.October, 6), ClosingOn: closing, DueOn: new(date(2026, time.November, 20)), Closed: true,
			Figures: []usecase.StatementFigures{
				{InstrumentID: twd, Previous: dec("-1000"), Charges: dec("1400"), Credits: dec("800"), Closing: dec("-1600")},
				{InstrumentID: usd, Charges: dec("20"), Closing: dec("-20")},
			},
		},
		Transactions: []usecase.StatementTransaction{
			{Transaction: food1, StatementDate: food1.OccurredOn, Amounts: []usecase.StatementAmount{{InstrumentID: twd, Quantity: dec("-500")}}},
			{Transaction: shared, StatementDate: shared.OccurredOn, Amounts: []usecase.StatementAmount{{InstrumentID: twd, Quantity: dec("-900")}}},
			{Transaction: payment, StatementDate: payment.OccurredOn, Amounts: []usecase.StatementAmount{{InstrumentID: twd, Quantity: dec("800")}}},
			{Transaction: late, StatementDate: date(2026, time.November, 5), Amounts: []usecase.StatementAmount{{InstrumentID: usd, Quantity: dec("-20")}}},
		},
		Drafts: 3,
		// What the use case divided the charges into: 300 + 300 of food (the lunch is under it),
		// 200 of rent, and the shares of Alice and Bob.
		Charges: []usecase.StatementCharges{
			{InstrumentID: twd, Categories: []usecase.CategoryCharge{{CategoryID: food, Amount: dec("600")}, {CategoryID: rent, Amount: dec("200")}}, Shares: dec("600")},
			{InstrumentID: usd, Categories: []usecase.CategoryCharge{{CategoryID: food, Amount: dec("20")}}},
		},
	}
	s := f.site(t)
	page := s.page("/app/cards/" + card.String() + "?closing=2026-11-05")

	if f.cardIn.AccountID != card || f.cardIn.ClosingOn == nil || !f.cardIn.ClosingOn.Equal(closing) {
		t.Errorf("asked %+v", f.cardIn)
	}
	t.Run("the days and the figures", func(t *testing.T) {
		wantIn(t, page,
			"<h2>信用卡</h2>", "2026-10-06 至 2026-11-05", "<dt>繳款日期</dt><dd>2026-11-20</dd>",
			amount("−1,000.00", "TWD"), amount("1,400.00", "TWD"), amount("800.00", "TWD"), amount("−1,600.00", "TWD"), amount("−20.00", "USD"),
		)
		wantNotIn(t, page, `<span class="badge">未結帳</span>`)
	})
	t.Run("the statements around it", func(t *testing.T) {
		wantIn(t, page,
			`href="/app/cards/`+card.String()+`?closing=2026-10-05" rel="prev"`,
			`href="/app/cards/`+card.String()+`?closing=2026-11-06" rel="next"`,
		)
	})
	t.Run("the transactions in the order of the use case, oldest first", func(t *testing.T) {
		wantIn(t, page, ">2026-10-08</a>", ">2026-10-20</a>", ">2026-10-25</a>", amount("−500.00", "TWD"), amount("+800.00", "TWD"), "全聯")
		if strings.Index(page, "2026-10-08") > strings.Index(page, "2026-10-25") {
			t.Error("the lines are not in the order they were given in")
		}
		// A transaction that happened on another day than it was posted says so.
		wantIn(t, page, `<td role="cell" data-label="發生日" class="nowrap">2026-11-04</td>`)
	})
	t.Run("the drafts that would change it", func(t *testing.T) {
		wantIn(t, page, "還有 <strong>3</strong> 筆草稿沒有確認", `<a href="/app/transactions?from=2000-01-01&amp;periods=none&amp;status=draft&amp;to=2099-12-31&amp;view=range">查看草稿</a>`)
	})
	t.Run("the charges by top-level category: a chart and the same numbers in a table", func(t *testing.T) {
		wantIn(t, page,
			"<h3>本期消費依類別</h3>", `<svg `, `class="chart chart-hbars"`, `id="charges-TWD-title"`, `id="charges-USD-title"`,
			"<caption>TWD</caption>",
		)
		table := between(page, "<caption>TWD</caption>", "</table>")
		wantIn(t, table,
			`<th scope="row">飲食</th><td class="num"><span class="amt">600.00`,
			`<th scope="row">房租</th><td class="num"><span class="amt">200.00`,
			`<th scope="row">分攤（我替別人付）</th><td class="num"><span class="amt">600.00`,
			// The total is the Charges of the figures, which the use case divided up.
			`<th scope="row">本期消費</th><td class="num"><span class="amt">1,400.00`,
		)
		if strings.Contains(table, "其他") {
			t.Errorf("a charge that is explained to the last cent has a row called other:\n%s", table)
		}
		if strings.Index(table, "飲食") > strings.Index(table, "房租") {
			t.Errorf("the lines are not in the order the use case gave them:\n%s", table)
		}
	})
}

// between is what is in text between the first from and the first to after it.
func between(text, from, to string) string {
	_, after, _ := strings.Cut(text, from)
	inside, _, _ := strings.Cut(after, to)
	return inside
}

func TestTheStatementThatIsOpen(t *testing.T) {
	f := newFake()
	f.statement = usecase.CardStatement{CardStatementSummary: usecase.CardStatementSummary{
		From: date(2026, time.November, 6), ClosingOn: date(2026, time.December, 5),
	}}
	page := f.site(t).page("/app/cards/" + card.String())
	if f.cardIn.ClosingOn != nil {
		t.Errorf("asked for %v: no day means the open statement, which is for the use case to find by today", f.cardIn.ClosingOn)
	}
	wantIn(t, page, `<span class="badge">未結帳</span>`, "<dt>繳款日期</dt><dd>—</dd>", "這一期沒有款項", "這一期沒有已確認的交易", "這一期沒有消費")
	wantNotIn(t, page, "草稿沒有確認")
}

func TestTheBudgets(t *testing.T) {
	f := newFake()
	f.areaBudgets = usecase.GetAreaBudgetsOutput{Areas: []usecase.AreaBudgetStatus{
		{
			AreaID: home, Budget: new(dec("10000")), Spent: dec("12500"), SpentWithProjects: dec("15000"), Over: true,
			Allocations: []usecase.AllocationStatus{
				{CategoryID: food, Amount: dec("4000"), Spent: dec("4500"), Over: true},
				{CategoryID: rent, Amount: dec("5000"), Spent: dec("5000")},
			},
			Unallocated: dec("3000"),
		},
		{
			AreaID: work, Budget: new(dec("8000")), Spent: dec("2000"), SpentWithProjects: dec("2000"),
			// The use case says whether an allocation is over, and says it is not: the page does
			// not compare the two numbers again, so it shows no badge for this one.
			Allocations: []usecase.AllocationStatus{{CategoryID: fees, Amount: dec("1000"), Spent: dec("1500")}},
			Unallocated: dec("2000"),
		},
		{AreaID: seqID(50), Spent: dec("300"), SpentWithProjects: dec("300"), Unallocated: dec("300")},
		{AreaID: seqID(51), Budget: new(dec("0")), Spent: dec("50"), SpentWithProjects: dec("50"), Unallocated: dec("50"), Over: true},
	}}
	f.projectBudgets = usecase.GetProjectBudgetsOutput{Projects: []usecase.ProjectBudgetStatus{{
		ProjectID: trip, Budget: new(dec("100000")), Spent: dec("25000"), Unallocated: dec("25000"),
	}}}
	page := f.site(t).page("/app/budgets?month=2026-11")

	if !f.budgetMonth.Equal(date(2026, time.November, 1)) {
		t.Errorf("asked for %v", f.budgetMonth)
	}
	t.Run("an area over its budget is marked in words and in the picture", func(t *testing.T) {
		home := between(page, "<h3>家庭</h3>", "</section>")
		wantIn(t, home,
			`<span class="badge badge-over">超支 2,500.00 TWD</span>`,
			"<dt>預算</dt>", amount("10,000.00", "TWD"),
			"<dt>已花（不含專案）</dt>", amount("12,500.00", "TWD"), "<dt>已花（含專案）</dt>", amount("15,000.00", "TWD"),
			`chart-fill-over`, `chart-limit`, "已花預算的 125.0%",
			`<th scope="row" class="nowrap">飲食</th>`, `<span class="badge badge-over">超過分配</span>`,
			`<th scope="row" class="nowrap">未分配</th>`, amount("3,000.00", "TWD"),
		)
		if n := strings.Count(home, "超過分配"); n != 1 {
			t.Errorf("%d allocations are over, want 1: spending the whole of one is not over", n)
		}
	})
	t.Run("an area within it has what is left", func(t *testing.T) {
		work := between(page, "<h3>工作</h3>", "</section>")
		wantIn(t, work, `badge-ok">沒有超支`, "<dt>還剩</dt>", amount("6,000.00", "TWD"), "已花預算的 25.0%", `class="chart-fill"`)
		wantNotIn(t, work, "badge-over", "chart-fill-over")
	})
	t.Run("an area with spending and no budget says so and shows no bar", func(t *testing.T) {
		unknown := between(page, "<h3>"+seqID(50).String()+"</h3>", "</section>")
		wantIn(t, unknown, "沒有預算", amount("300.00", "TWD"))
		wantNotIn(t, unknown, "<svg", "已花預算的")
	})
	t.Run("a budget of nothing: what is spent is over it, and has no share to speak of", func(t *testing.T) {
		none := between(page, "<h3>"+seqID(51).String()+"</h3>", "</section>")
		wantIn(t, none, `<span class="badge badge-over">超支 50.00 TWD</span>`, "這個預算是 0：花任何錢都算超支。", `chart-fill-over`)
		wantNotIn(t, none, "已花預算的")
	})
	t.Run("the projects, the same way, with a note that they do not follow the month", func(t *testing.T) {
		project := between(page, "<h3>日本旅行</h3>", "</section>")
		wantIn(t, project, amount("100,000.00", "TWD"), amount("25,000.00", "TWD"), "已花預算的 25.0%")
		wantNotIn(t, project, "已花（含專案）")
		wantIn(t, page, "專案的預算和已花是整個專案的總額，不分月份，不會隨上面切換的月份改變。")
	})
}

func TestNoBudgets(t *testing.T) {
	page := newFake().site(t).page("/app/budgets")
	wantIn(t, page, "2026-11 沒有設預算的領域，也沒有領域花錢。", "還沒有專案設了預算或花過錢。")
}

func TestTheSpending(t *testing.T) {
	f := newFake()
	// The use case has done the adding up: each top-level category has its total, what was
	// spent on it itself and its subcategories, the largest total first. The page lays it out.
	f.spent = usecase.GetSpendingOutput{
		Total: dec("10000"),
		TopLevel: []usecase.TopLevelSpending{
			{CategoryID: rent, Total: dec("5500"), Own: dec("5500")},
			{CategoryID: food, Total: dec("4000"), Own: dec("1000"), Children: []usecase.CategorySpending{{CategoryID: lunch, Amount: dec("3000")}}},
			{CategoryID: fees, Total: dec("500"), Own: dec("500")},
		},
	}
	months := []usecase.MonthSpending{}
	for m := date(2025, time.December, 1); !m.After(date(2026, time.November, 1)); m = m.AddDate(0, 1, 0) {
		months = append(months, usecase.MonthSpending{Month: m, Total: dec(fmt.Sprint(1000 * (len(months) + 1)))})
	}
	f.trend = usecase.GetSpendingTrendOutput{Months: months}
	s := f.site(t)
	page := s.page("/app/spending?month=2026-09")

	t.Run("by top-level category, the largest first, with the subcategories", func(t *testing.T) {
		table := between(page, "<caption>各類別的支出和子類別</caption>", "</table>")
		wantIn(t, table,
			`<th scope="row">房租</th><td class="num"><span class="amt">5,500.00`, "55.0%",
			`<th scope="row">飲食</th><td class="num"><span class="amt">4,000.00`, "40.0%",
			`<th scope="row" class="indent">午餐</th><td class="num"><span class="amt">3,000.00`, "30.0%",
			`<th scope="row" class="indent">其他（直接記在這個類別）</th><td class="num"><span class="amt">1,000.00`,
			`<th scope="row">手續費</th><td class="num"><span class="amt">500.00`,
		)
		if strings.Index(table, "房租") >= strings.Index(table, "飲食") || strings.Index(table, "飲食") >= strings.Index(table, "手續費") {
			t.Errorf("not the largest first:\n%s", table)
		}
		wantIn(t, between(page, `id="hero-title"`, "</section>"), amount("10,000.00", "TWD"))
		wantIn(t, page, `class="chart chart-hbars"`, `id="by-category-title"`)
	})
	t.Run("the twelve months, the selected one highlighted, and the numbers in a table", func(t *testing.T) {
		wantIn(t, page, `class="chart chart-columns"`, `chart-bar chart-bar-hl`,
			`<tr class="current" aria-current="true"><th scope="row"><a href="/app/spending?month=2026-09">2026-09</a></th>`)
		if n := strings.Count(page, "chart-bar-hl"); n != 1 {
			t.Errorf("%d bars are highlighted, want 1", n)
		}
		table := between(page, "<caption>每月的支出合計</caption>", "</table>")
		if n := strings.Count(table, "<tr"); n != 13 { // the header and the months
			t.Errorf("%d rows in the table of the months, want 13", n)
		}
		wantIn(t, table, amount("1,000.00", "TWD"), amount("12,000.00", "TWD"))
	})
	t.Run("the window of the chart is asked for, and the heading says which months it is", func(t *testing.T) {
		if !f.trendIn.From.Equal(date(2025, time.December, 1)) || !f.trendIn.To.Equal(date(2026, time.November, 1)) {
			t.Errorf("the trend was asked from %v to %v, want the twelve months that end with this one", f.trendIn.From, f.trendIn.To)
		}
		wantIn(t, page, "<h2>最近十二個月每月的支出</h2>", `id="trend-title"`)
	})
	t.Run("a month that is out of the window ends it, and the heading is not about the last twelve months", func(t *testing.T) {
		old := s.page("/app/spending?month=2024-03")
		if !f.trendIn.From.Equal(date(2023, time.April, 1)) || !f.trendIn.To.Equal(date(2024, time.March, 1)) {
			t.Errorf("the trend was asked from %v to %v, want the twelve months that end with March 2024", f.trendIn.From, f.trendIn.To)
		}
		wantIn(t, old, "<h2>2023-04 到 2024-03 每月的支出</h2>")
		wantNotIn(t, old, "最近十二個月")
		s.page("/app/spending?month=2027-02")
		if !f.trendIn.To.Equal(date(2027, time.February, 1)) {
			t.Errorf("the trend ends %v, want February 2027", f.trendIn.To)
		}
	})
	t.Run("the definition of spent is said", func(t *testing.T) {
		wantIn(t, page, "統計已確認的支出，以本位幣金額計，和預算")
	})
}

func TestNothingSpent(t *testing.T) {
	page := newFake().site(t).page("/app/spending")
	wantIn(t, page, "2026-11 沒有支出。", `class="chart chart-columns"`)
	wantNotIn(t, page, "chart-hbars")
}

func TestTheSpendingBesideTheMonthsBefore(t *testing.T) {
	f := newFake()
	days := func(year int, month time.Month, to int) usecase.DayRange {
		return usecase.DayRange{From: date(year, month, 1), To: date(year, month, to)}
	}
	f.compared = usecase.GetSpendingComparisonOutput{
		Begun: true, Days: days(2026, time.November, 21), LastMonth: days(2026, time.October, 21), LastYear: days(2025, time.November, 21),
		Total: usecase.ComparedSpending{Amount: dec("100"), LastMonth: dec("250"), SinceLastMonth: dec("-150"), SinceLastYear: dec("100")},
		Categories: []usecase.ComparedCategory{{CategoryID: food, ComparedSpending: usecase.ComparedSpending{
			Amount: dec("100"), LastMonth: dec("40"), SinceLastMonth: dec("60"), SinceLastYear: dec("100"),
		}}},
	}
	s := f.site(t)
	page := s.page("/app/spending")
	table := between(page, "<caption>各類別的支出和之前比較</caption>", "</table>")
	wantIn(t, page, "只和同樣的天數比", "2026-11-01 到 2026-11-21", "2026-10-01 到 2026-10-21", "去年同期沒有支出")
	wantIn(t, table, `<th scope="row" role="rowheader" class="nowrap">合計</th>`, "−150.00", `<th scope="row" role="rowheader" class="nowrap">飲食</th>`, "&#43;60.00", `data-label="上個月（相差）"`)
	wantNotIn(t, table, "去年", "neg")

	f.compared.Days.To = date(2026, time.November, 30)
	wantNotIn(t, s.page("/app/spending?month=2026-09"), "只和同樣的天數比")
	if !f.comparedIn.Month.Equal(date(2026, time.September, 1)) {
		t.Errorf("compared %v, want the month that is looked at", f.comparedIn.Month)
	}
	f.compared.Total.LastMonth = dec("0")
	none := s.page("/app/spending")
	wantIn(t, none, "和之前比較", "上個月和去年的同期都沒有支出，沒有可以比較的。")
	wantNotIn(t, none, "<caption>各類別的支出和之前比較</caption>")
	f.compared = usecase.GetSpendingComparisonOutput{}
	wantNotIn(t, s.page("/app/spending"), "和之前比較")
}

func TestTheRewards(t *testing.T) {
	f := newFake()
	s := f.site(t)
	wantIn(t, s.page("/app/rewards"), "還沒有已確認的回饋")
	f.rewards.Years = []usecase.RewardYear{
		{Year: 2026, Total: dec("400"), Accounts: []usecase.AccountReward{{AccountID: card, Amount: dec("300")}, {AccountID: oldSaving, Amount: dec("100")}}},
	}
	wantIn(t, s.page("/app/rewards"), `id="year-2026">2026 年的回饋</h2>`, amount("400.00", "TWD"), `<th scope="row">信用卡</th>`, "75.0%", `<th scope="row">舊存摺</th>`)
}

func TestTheBudgetsSayHowMuchOfTheMonthHasGoneBy(t *testing.T) {
	f := newFake()
	f.areaBudgets = usecase.GetAreaBudgetsOutput{DaysBegun: 21, Days: 30, Areas: []usecase.AreaBudgetStatus{
		{AreaID: home, Budget: new(dec("100")), Spent: dec("80"), Ahead: true},
		{AreaID: work, Budget: new(dec("100")), Spent: dec("120"), Ahead: true, Over: true},
	}}
	s := f.site(t)
	page := s.page("/app/budgets")
	wantIn(t, page, "這個月過了 21 天，共 30 天（70.0%）", "已花預算的 80.0%，花得比時間快")
	if n := strings.Count(page, "花得比時間快"); n != 1 {
		t.Errorf("said %d times, want it only of the budget that is not over", n)
	}
	f.areaBudgets.DaysBegun = 30
	wantNotIn(t, s.page("/app/budgets"), "這個月過了")
}

func TestTheNetWorth(t *testing.T) {
	f := newFake()
	s := f.site(t)
	wantIn(t, s.page("/app/networth"), "還沒有已確認的餘額")

	on := date(2026, time.November, 20)
	f.worth = usecase.GetNetWorthOutput{
		Day: date(2026, time.November, 21), Total: dec("-1000"),
		Lines: []usecase.NetWorthLine{
			{InstrumentID: twd, Held: dec("-5000"), Unbilled: dec("-300"), Dealings: dec("300"), Quantity: dec("-5000"), Price: new(dec("1")), PriceOn: &on, Value: new(dec("-5000"))},
			{InstrumentID: jpy, Held: dec("20000"), Quantity: dec("20000"), Price: new(dec("0.2")), PriceOn: &on, Value: new(dec("4000"))},
			{InstrumentID: btc, Held: dec("0.5"), Quantity: dec("0.5")},
		},
		Months: []usecase.NetWorthMonth{
			{Month: date(2026, time.October, 1), Total: dec("-1500"), Change: &usecase.NetWorthChange{
				Total: dec("-1500"), Income: dec("100"), Rewards: dec("5"), Expense: dec("700"), Investment: dec("-10"), FX: dec("7"), Opening: dec("-900"), Other: dec("-900"),
			}},
			{Month: date(2026, time.November, 1), Total: dec("-1000"), Missing: []string{"BTC"}},
		},
	}
	page := s.page("/app/networth")
	hero := between(page, `id="hero-title"`, "</section>")
	wantIn(t, hero, amount("−1,000.00", "TWD"), "amt neg", "不含 BTC：查不到價格")
	parts := between(page, "各標的的數量、價格與價值", "</table>")
	wantIn(t, parts, "帳戶　−5,000.00", "往來　300.00", "未到期分期　−300.00", "0.2000", "2026-11-20", "未計入", "查不到")
	months := between(page, "每個月的淨資產與變化的原因", "</table>")
	wantIn(t, months, "&#43;100.00", "&#43;5.00", "&#43;7.00", "−700.00", "−10.00", "&#43;5.00", "−900.00", "不含 BTC", "缺少價格，算不出來")
	// Below nothing there is no chart, and the table is all there is to see.
	wantNotIn(t, page, "chart-columns")
	wantIn(t, page, `<details class="fold" open><summary>2 個月的數字與變化的原因</summary>`)
	if strings.Index(months, "2026-11") > strings.Index(months, "2026-10") {
		t.Error("the latest month is not first")
	}
}

func TestWhatTheNetWorthIsMadeOf(t *testing.T) {
	f := newFake()
	s := f.site(t)
	on := date(2026, time.November, 20)
	share := func(value, percent string) usecase.NetWorthShare {
		return usecase.NetWorthShare{Value: dec(value), Percent: new(dec(percent))}
	}
	f.worth = usecase.GetNetWorthOutput{
		Day: on, Total: dec("1000"),
		Lines: []usecase.NetWorthLine{
			{InstrumentID: twd, Held: dec("600"), Quantity: dec("600"), Price: new(dec("1")), PriceOn: &on, Value: new(dec("600")), Percent: new(dec("60"))},
			{InstrumentID: btc, Held: dec("0.5"), Quantity: dec("0.5")},
		},
		Classes: []usecase.NetWorthClassShare{
			{Class: usecase.NetWorthClassBase, NetWorthShare: share("600", "60")}, {Class: usecase.NetWorthClassForeign, NetWorthShare: share("250", "25")},
			{Class: usecase.NetWorthClassStock, NetWorthShare: share("100", "10")}, {Class: usecase.NetWorthClassFund, NetWorthShare: share("30", "3")},
			{Class: usecase.NetWorthClassCrypto, NetWorthShare: share("20", "2")},
		},
		AccountKinds: []usecase.NetWorthHolderShare{
			{AccountKind: "bank", NetWorthShare: share("1500", "150")}, {Dealings: true, NetWorthShare: share("200", "20")},
			{AccountKind: "card", NetWorthShare: share("-700", "-70")},
		},
		Institutions: []usecase.NetWorthHolderShare{
			{InstitutionID: &bank, NetWorthShare: share("800.5", "80.1")}, {Dealings: true, NetWorthShare: share("200", "20")},
			{NetWorthShare: usecase.NetWorthShare{Value: dec("-0.5")}},
		},
		Months: []usecase.NetWorthMonth{{Month: date(2026, time.November, 1), Total: dec("1000")}},
	}
	page := s.page("/app/networth")
	lines := between(page, "各標的的數量、價格與價值", "</table>")
	wantIn(t, lines, `data-label="佔淨資產" class="num">60.0%<`, `data-label="佔淨資產" class="num">—<`)
	classes := between(page, "淨資產依標的的種類的價值與比例", "</table>")
	wantIn(t, classes, "本位幣", "外幣", "股票", "基金", "加密貨幣", "25.0%", amount("600.00", "TWD"))
	kinds := between(page, "淨資產依帳戶的種類的價值與比例", "</table>")
	wantIn(t, kinds, "銀行戶頭", "150.0%", "往來", "20.0%", "信用卡", amount("−700.00", "TWD"), "−70.0%")
	institutions := between(page, "淨資產依機構的價值與比例", "</table>")
	wantIn(t, institutions, "好銀行", "80.1%", "往來", "沒有機構", amount("−0.50", "TWD"), ">—<")
	for _, way := range []string{"依標的的種類", "依帳戶的種類", "依機構"} {
		wantIn(t, page, `<details class="fold"><summary><span class="sr-only">`+way+`的</span>價值與比例</summary>`)
	}
	// Each way has a picture of its table, in which what is owed is written and has no bar.
	if n := strings.Count(page, `class="chart `) - strings.Count(between(page, "<h2>每個月的變化</h2>", "</main>"), `class="chart `); n != 3 {
		t.Errorf("%d charts of what the net worth is made of, want one for each of the three ways", n)
	}
	wantIn(t, between(page, `<h3>依帳戶的種類</h3>`, "<table"), "淨資產依帳戶的種類", "信用卡", "−700.00 TWD")
	if strings.Index(kinds, "銀行戶頭") > strings.Index(kinds, "信用卡") {
		t.Error("the shares are not in the order of the use case")
	}

	wantNotIn(t, page, "重新整理")

	// A way that has no shares is not a table, and the page says why two are left out.
	f.worth.AccountKinds, f.worth.Institutions, f.worth.Unsettled = nil, nil, true
	page = s.page("/app/networth")
	wantIn(t, page, "依標的的種類", "這次沒有列出", "重新整理就會有")
	wantNotIn(t, page, `<h3>依帳戶的種類</h3>`, `<h3>依機構</h3>`)
}

func TestTheSavingRateAndTheReserve(t *testing.T) {
	f := newFake()
	s := f.site(t)
	month := date(2026, time.October, 1)
	f.worth = usecase.GetNetWorthOutput{Total: dec("1000"), Months: []usecase.NetWorthMonth{{Month: month, Total: dec("1000")}}}
	wantNotIn(t, s.page("/app/networth"), "儲蓄率", "預備金")

	f.worth.Savings = &usecase.NetWorthSavings{
		Months: 4, From: date(2026, time.June, 1), To: month,
		Income: dec("150000"), Rewards: dec("1000"), Earned: dec("151000"), Expense: dec("125000"), Saved: dec("26000"), Rate: new(dec("17.2")),
	}
	f.worth.Reserve = &usecase.NetWorthReserve{AtHand: dec("105000"), MonthlyExpense: dec("31250"), OverMonths: 4, Months: dec("3.4")}
	stats := between(s.page("/app/networth"), "<h2>儲蓄率與預備金</h2>", "<h2>每個月的變化</h2>")
	wantIn(t, stats, "<dd>17.2%</dd>", "&#43;26,000.00", "<dd>3.4 個月</dd>", amount("105,000.00", "TWD"), amount("31,250.00", "TWD"),
		"2026-06 到 2026-10，4 個過完而且有收支的月份，收入與回饋 151,000.00，支出 125,000.00", "最近 4 個過完而且有收支的月份")

	// More was spent than earned, in the one month there is; nothing earned has no rate.
	f.worth.Savings = &usecase.NetWorthSavings{Months: 1, From: month, To: month, Expense: dec("500"), Saved: dec("-500"), Rate: new(dec("-25"))}
	f.worth.Reserve = nil
	stats = between(s.page("/app/networth"), "<h2>儲蓄率與預備金</h2>", "<h2>每個月的變化</h2>")
	wantIn(t, stats, "<dd>−25.0%</dd>", `amt neg">−500.00`, "多少：2026-10，1 個")
	wantNotIn(t, stats, "預備金撐得住", " 到 ", "算不出預備金")
	// A currency without a rate: the page says why there is no reserve.
	f.worth.ReserveWithout = []string{"JPY", "USD"}
	wantIn(t, s.page("/app/networth"), "查不到 JPY、USD 的匯率，算不出預備金。")
	f.worth.ReserveWithout = nil
	f.worth.Savings.Rate = nil
	wantIn(t, s.page("/app/networth"), "<dt>儲蓄率</dt><dd>—</dd>")

	// The review of a month says its own.
	f.reviewed = usecase.MonthlyReview{Income: dec("100"), Expense: dec("60"), Saved: dec("40"), SavingRate: new(dec("40"))}
	wantIn(t, s.page("/app/review"), "儲蓄率 40.0%")
	f.reviewed.SavingRate = nil
	wantNotIn(t, s.page("/app/review"), "儲蓄率 ")
}

func TestTheGoalOfTheNetWorth(t *testing.T) {
	f := newFake()
	s := f.site(t)
	month := date(2026, time.October, 1)
	f.worth = usecase.GetNetWorthOutput{Total: dec("400000"), Months: []usecase.NetWorthMonth{{Month: month, Total: dec("400000")}}}
	wantNotIn(t, s.page("/app/networth"), "<h2>目標</h2>")
	goal := func() string {
		t.Helper()
		page := s.page("/app/networth")
		if strings.Contains(page, "<h2>每個月的變化</h2>") {
			return between(page, "<h2>目標</h2>", "<h2>每個月的變化</h2>")
		}
		return between(page, "<h2>目標</h2>", "</main>")
	}

	// On its way, with a day to reach it by.
	by := date(2027, time.June, 30)
	f.worth.Goal = &usecase.NetWorthGoal{
		Amount: dec("1000000"), ReachBy: &by, Left: dec("600000"), Percent: dec("40"), MonthlySaved: new(dec("25000")),
		MonthsToGo: new(24), ExpectedIn: new(date(2028, time.November, 1)), MonthsLeft: new(7), NeededMonthly: new(dec("85714.29")),
	}
	text := goal()
	wantIn(t, text, amount("1,000,000.00", "TWD"), "<dd>40.0%</dd>", amount("600,000.00", "TWD"), "還要 24 個月", "要趕上期限，每個月要存", amount("85,714.29", "TWD"),
		"進度是今天的淨資產佔目標的多少", "最近平均每個月存下 &#43;25,000.00，照這個速度大約 2028-11 達到；這只照存下來的錢推算，不計之後投資的漲跌與匯率的變動。",
		"期限是 2027-06-30，這個月之後還有 7 個月。")
	// The day is in this month: this month has to save it.
	f.worth.Goal.MonthsLeft, f.worth.Goal.NeededMonthly = new(0), new(dec("600000"))
	wantIn(t, goal(), "要趕上期限，這個月要存", "期限是 2027-06-30，就在這個月。")
	// The day has passed: there is nothing to be in time for.
	f.worth.Goal.MonthsLeft, f.worth.Goal.NeededMonthly, f.worth.Goal.Late = nil, nil, true
	text = goal()
	wantIn(t, text, "期限是 2027-06-30，已經過了。", "還要 24 個月")
	wantNotIn(t, text, "要趕上期限")
	// Nothing is saved: it is not told how long, and nothing is said of what is not reckoned.
	f.worth.Goal = &usecase.NetWorthGoal{Amount: dec("1000000"), Left: dec("600000"), Percent: dec("40"), MonthlySaved: new(dec("-500"))}
	text = goal()
	wantIn(t, text, "最近平均每個月存下 −500.00，照這個速度存不到，或要超過一百年。")
	wantNotIn(t, text, "還要 ", "期限", "要趕上期限", "不計之後")
	f.worth.Goal.MonthlySaved = nil
	wantIn(t, goal(), "還沒有過完而且有收支的月份，算不出要多久。")
	// Reached: by what the net worth is today, however it came to it.
	f.worth.Goal = &usecase.NetWorthGoal{Amount: dec("300000"), Percent: dec("133.3"), Reached: true, ReachBy: &by}
	text = goal()
	wantIn(t, text, "<dd>133.3%</dd>", "<dd>已經達到</dd>", "投資與外幣照今天的價格算。淨資產已經不低於目標。")
	wantNotIn(t, text, "已經過了", "還要 ", "要趕上期限", "只照存下來的錢")

	// A ledger with nothing confirmed has no net worth to show, and still shows the goal.
	f.worth = usecase.GetNetWorthOutput{Goal: &usecase.NetWorthGoal{Amount: dec("5000"), Left: dec("5000"), Percent: dec("0")}}
	page := s.page("/app/networth")
	wantIn(t, page, "還沒有已確認的餘額", "<h2>目標</h2>", amount("5,000.00", "TWD"), "<dd>0.0%</dd>")
}

func TestThePricesOfTheNetWorthHaveFiguresAndItsHistoryOutlivesWhatIsHeld(t *testing.T) {
	f := newFake()
	s := f.site(t)
	on := date(2026, time.November, 20)
	for price, want := range map[string]string{"12.345": "12.35", "9.8668": "9.8668", "0.2061": "0.2061", "0.0000321": "0.00003210"} {
		f.worth = usecase.GetNetWorthOutput{
			Lines:  []usecase.NetWorthLine{{InstrumentID: btc, Held: dec("1"), Quantity: dec("1"), Price: new(dec(price)), PriceOn: &on, Value: new(dec("1"))}},
			Months: []usecase.NetWorthMonth{{Month: on, Total: dec("1")}},
		}
		wantIn(t, s.page("/app/networth"), "<span>"+want+"<", "chart-columns",
			`<details class="fold"><summary>1 個標的的數量、價格與價值</summary>`, `<details class="fold"><summary>1 個月的數字與變化的原因</summary>`)
	}
	f.worth.Lines = nil
	page := s.page("/app/networth")
	wantIn(t, page, "每個月的變化")
	wantNotIn(t, page, "還沒有已確認的餘額", "組成", "淨資產不完整")

	// A month that is short of a price is told beside the chart, and not in the folded table alone.
	f.worth.Months = []usecase.NetWorthMonth{
		{Month: date(2026, time.September, 1), Total: dec("1"), Missing: []string{"BTC", "USD"}},
		{Month: date(2026, time.October, 1), Total: dec("2"), Missing: []string{"BTC"}},
		{Month: date(2026, time.November, 1), Total: dec("3")},
	}
	seen := between(s.page("/app/networth"), "<h2>每個月的變化</h2>", "<details")
	wantIn(t, seen, "chart-columns", `<span class="nowrap">2026-09</span> 不含 BTC、USD；<span class="nowrap">2026-10</span> 不含 BTC。`)
}

func TestTheInvestments(t *testing.T) {
	f := newFake()
	s := f.site(t)
	wantIn(t, s.page("/app/investments"), "還沒有已確認的投資標的")
	on := date(2026, time.November, 20)
	f.invested = usecase.GetInvestmentsOutput{
		Cost: new(dec("100")), Value: new(dec("80")), Unrealised: new(dec("-20")), Realised: dec("7"), Incomplete: true,
		Investments: []usecase.Investment{
			{InstrumentID: btc, Quantity: dec("0.5"), Cost: new(dec("100")), AverageCost: new(dec("200")), Realised: new(dec("7")), Estimated: true, CostSetOn: &on,
				Price: new(dec("160")), PriceOn: &on, Value: new(dec("80")), Unrealised: new(dec("-20"))},
			{InstrumentID: seqID(9), Quantity: dec("1")},
		},
	}
	page := s.page("/app/investments")
	wantIn(t, between(page, `id="hero-title"`, "</section>"), `<span class="amt neg">−20.00`, "−20.0%", "&#43;7.00", "沒有算進它缺的合計")
	f.invested.Cost, f.invested.Value, f.invested.Unrealised = nil, nil, nil
	unknown := between(s.page("/app/investments"), `id="hero-title"`, "</section>")
	wantIn(t, unknown, `<p class="hero-figure">算不出來</p>`, "&#43;7.00")
	wantNotIn(t, unknown, "現值 ")
	table := between(page, "各標的的成本、現值與損益", "</table>")
	wantIn(t, table, "200.00", "含估計", "2026-11-20 訂正", "160.00", "2026-11-20", `amt neg">−20.00`, "算不出來", "查不到")
	wantNotIn(t, page, "報酬率 <span", "，自 ")
	// A gain is marked as one, and a loss is not: it has its own mark.
	wantIn(t, table, `data-label="已實現損益" class="num pos">`, `data-label="未實現損益" class="num">`)
	wantIn(t, between(page, `id="hero-title"`, "</section>"), `已實現損益 <span class="pos"><span class="amt">&#43;7.00`)

	// The return: of a year or of less, with its sign, and a dash for what has none.
	since := date(2025, time.March, 4)
	f.invested.Return = &usecase.InvestmentReturn{Percent: dec("12.34"), Annualised: true, Since: since}
	f.invested.Investments[0].Return = &usecase.InvestmentReturn{Percent: dec("-8.5"), Since: on}
	page = s.page("/app/investments")
	wantIn(t, between(page, `id="hero-title"`, "</section>"), `報酬率 <span class="amt pos">&#43;12.3%</span>`, "年化，自 2025-03-04")
	rows := strings.Split(between(page, "<tbody", "</tbody>"), "</tr>")
	wantIn(t, rows[0], `data-label="報酬率" class="num"><span><span class="amt neg">−8.5%</span>`, "整段期間，未年化", "自 2026-11-20")

	// A return that is written as nothing is neither a gain nor a loss, whichever side of nothing it is.
	for _, percent := range []string{"0.04", "-0.04", "0"} {
		f.invested.Return = &usecase.InvestmentReturn{Percent: dec(percent), Annualised: true, Since: since}
		wantIn(t, between(s.page("/app/investments"), `id="hero-title"`, "</section>"), `報酬率 <span class="amt">0.0%</span>`)
	}
	f.invested.Return = &usecase.InvestmentReturn{Percent: dec("12.34"), Annualised: true, Since: since}
	wantIn(t, rows[1], `data-label="報酬率" class="num">—<`)

	// The market: what the same money would be worth in it, and who is ahead.
	wantNotIn(t, page, "同樣的錢", "對照")
	f.invested.Day = date(2026, time.November, 21)
	f.invested.Benchmarks = []usecase.InvestmentBenchmark{{
		Market: usecase.MarketStock, Code: "0050", PriceOn: date(2026, time.November, 21), Held: dec("1000"), Value: dec("1440"), Lead: dec("-440"),
		Own: usecase.InvestmentReturn{Percent: dec("33.3"), Since: since}, Return: usecase.InvestmentReturn{Percent: dec("70"), Since: since},
	}}
	hero := between(s.page("/app/investments"), `id="hero-title"`, "</section>")
	wantIn(t, hero, "股票與基金和 0050 對照：", "你的現值 "+`<span class="amt">1,000.00`, `<span class="amt pos">&#43;33.3%</span>（整段期間，未年化）`,
		"同樣的錢同一天買 0050：現值 "+`<span class="amt">1,440.00`, `報酬率 <span class="amt pos">&#43;70.0%</span>（整段期間，未年化）`, "你少 "+`<span class="amt">440.00`, "它是台股")
	wantNotIn(t, hero, "不含 2330", "的價格。", "加密貨幣和 BTC 對照")
	// Some are left out, the market did worse, and its price is of an earlier day; the crypto
	// is beside its own market, under that of the shares.
	b := &f.invested.Benchmarks[0]
	b.Lead, b.Return.Percent, b.Without, b.PriceOn = dec("12.5"), dec("-3"), []string{"2330", "00631L"}, date(2026, time.November, 19)
	f.invested.Benchmarks = append(f.invested.Benchmarks, usecase.InvestmentBenchmark{
		Market: usecase.MarketCrypto, Code: "BTC", PriceOn: date(2026, time.November, 21), Held: dec("500"), Value: dec("400"), Lead: dec("100"),
		Own: usecase.InvestmentReturn{Percent: dec("25"), Since: since}, Return: usecase.InvestmentReturn{Percent: dec("0"), Since: since},
	})
	hero = between(s.page("/app/investments"), `id="hero-title"`, "</section>")
	wantIn(t, hero, "股票與基金和 0050 對照（不含 2330、00631L）：", `<span class="amt neg">−3.0%</span>`, "你多 "+`<span class="amt">12.50`,
		"0050 用的是 2026-11-19 的價格。", "加密貨幣和 BTC 對照：", "同樣的錢同一天買 BTC：現值 "+`<span class="amt">400.00`, "你多 "+`<span class="amt">100.00`)
	if strings.Index(hero, "股票與基金和 0050 對照") > strings.Index(hero, "加密貨幣和 BTC 對照") {
		t.Error("the market of the crypto comes before that of the shares")
	}
	// Why a market has no figures, which does not take those of the other away.
	for gap, want := range map[usecase.BenchmarkGap]string{
		usecase.BenchmarkNoPrices:          "查不到 0050 的價格，這次沒有拿股票與基金和它對照。",
		usecase.BenchmarkShort:             "有一天拿回的比同樣的錢放在 0050 會有的還多",
		usecase.BenchmarkNothingComparable: "2330、00631L 都訂正過成本，或已經持有時對帳又補了、扣了數量",
	} {
		f.invested.Benchmarks[0] = usecase.InvestmentBenchmark{Market: usecase.MarketStock, Code: "0050", Gap: gap, Without: []string{"2330", "00631L"}}
		hero = between(s.page("/app/investments"), `id="hero-title"`, "</section>")
		wantIn(t, hero, want, "同樣的錢同一天買 BTC")
		wantNotIn(t, hero, "同樣的錢同一天買 0050")
	}
}

func TestTheDividendsAndTheTransactionsOfAnInvestment(t *testing.T) {
	f := newFake()
	stock := seqID(50)
	f.instruments = append(f.instruments, usecase.Instrument{ID: stock, Code: "0050", Name: "元大台灣50", Kind: "stock"})
	f.invested = usecase.GetInvestmentsOutput{Day: date(2026, 11, 21), Dividends: dec("270"), Investments: []usecase.Investment{
		{InstrumentID: stock, Quantity: dec("450"), Dividends: dec("270"), Since: date(2025, 3, 4)}, {InstrumentID: btc, Quantity: dec("1"), Since: date(2025, 3, 4)},
	}}
	s := f.site(t)
	page := s.page("/app/investments")
	wantIn(t, textOf(page), "領過的股利 270.00 TWD", "0050 元大台灣50 股票 450 股（0050）")
	if n := strings.Count(textOf(page), "查不到"); n != 2 {
		t.Errorf("%d have no price to be found, want the two that are held", n)
	}
	f.invested.Investments[0].Quantity = dec("0")
	if n := strings.Count(textOf(s.page("/app/investments")), "查不到"); n != 1 {
		t.Errorf("%d have no price to be found, want the one that is held", n)
	}
	href := "/app/transactions?from=2025-03-04&amp;instrument=" + stock.String() + "&amp;to=2026-11-21&amp;view=range"
	wantIn(t, page, `<a href="`+href+`">0050</a>`)

	dividend := transaction(seqID(1), "income", "confirmed", date(2026, 11, 6), accountPosting(1, checking, twd, "270"),
		usecase.Posting{Seq: 2, Book: "income", CategoryID: &salary, InstrumentID: twd, Quantity: dec("-270")})
	dividend.DividendOf = &stock
	split := transaction(seqID(2), "share_change", "confirmed", date(2026, 11, 4), accountPosting(1, checking, stock, "300"),
		usecase.Posting{Seq: 2, Book: "conversion", InstrumentID: stock, Quantity: dec("-300")})
	f.listed = []usecase.Transaction{dividend, split}
	f.byID[dividend.ID] = dividend
	page = s.page("/app/transactions?month=2026-11&instrument=" + stock.String())
	if in := f.listedIn; in.InstrumentID == nil || *in.InstrumentID != stock {
		t.Errorf("asked %+v", in)
	}
	wantIn(t, page, `<option value="`+stock.String()+`" selected>0050 元大台灣50</option>`, `instrument=`+stock.String()+`&amp;month=2026-10" rel="prev"`)
	wantIn(t, between(page, `<form class="range"`, "</form>"), `name="instrument" value="`+stock.String()+`"`)
	wantCell(t, rowOf(page, dividend), "tx-sub", "0050 元大台灣50 的股利")
	wantCell(t, rowOf(page, split), "tx-cat", "配股與分割")
	wantIn(t, textOf(s.page("/app/transactions/"+dividend.ID.String())), "股利來自 0050 元大台灣50")
	f.byID[split.ID] = split
	wantIn(t, textOf(s.page("/app/transactions/"+split.ID.String())), "中介（配股與分割）")
}

func TestTheReviewOfAMonth(t *testing.T) {
	f := newFake() // the 21st of November
	s := f.site(t)
	f.reviewed = usecase.MonthlyReview{
		Days:      usecase.DayRange{From: date(2026, time.October, 1), To: date(2026, time.October, 31)},
		LastMonth: usecase.DayRange{From: date(2026, time.September, 1), To: date(2026, time.September, 30)}, Over: true,
		Income: dec("100"), Rewards: dec("5"), Expense: dec("305"), Saved: dec("-200"),
		Spent:    usecase.ComparedSpending{Amount: dec("305"), LastMonth: dec("280"), SinceLastMonth: dec("25")},
		Top:      []usecase.ReviewedCategory{{Name: "飲食", ComparedSpending: usecase.ComparedSpending{Amount: dec("300"), SinceLastMonth: dec("-7")}}},
		NetWorth: &usecase.NetWorthMonth{Total: dec("9000"), Change: &usecase.NetWorthChange{Total: dec("-190"), Investment: dec("4"), FX: dec("6"), Other: dec("8")}},
		Drafts:   3, EarlierDrafts: 7, Unreconciled: []usecase.UnreconciledAccount{{Account: "現金", Last: new(date(2026, time.October, 1))}, {Account: "海妖"}},
	}
	page := s.page("/app/review")
	if !f.reviewedIn.Month.Equal(date(2026, time.October, 1)) {
		t.Errorf("reviewed %v, want last month when none is named", f.reviewedIn.Month)
	}
	wantIn(t, between(page, `id="hero-title"`, "</section>"), `amt neg">−200.00`, "收入", "100.00", "回饋", "305.00")
	wantIn(t, page, "還有 3 筆草稿", "還有 7 筆草稿", `rel="next"`, "&#43;25.00", "280.00", "飲食", "−7.00", "9,000.00", "−190.00", "&#43;4.00", "&#43;6.00", "&#43;8.00", "上次對帳 2026-10-01", "海妖", "沒有對過帳", "月底的餘額還沒對過")
	wantNotIn(t, page, "還沒過完")

	f.reviewed = usecase.MonthlyReview{NetWorth: &usecase.NetWorthMonth{Missing: []string{"BTC"}}}
	current := s.page("/app/review?month=2026-11")
	wantNotIn(t, current, `rel="next"`)
	wantIn(t, current, "還沒過完", "不含 BTC", "缺少價格，算不出", "今天的餘額都對過了")
	for err, want := range map[error]string{usecase.ErrMonthNotBegun: "還沒開始", model.ErrNetWorthMonths: "太久以前"} {
		f.failures["GetMonthlyReview"] = err
		if res := s.get("/app/review?month=2026-12"); res.Code != http.StatusBadRequest || !strings.Contains(res.Body, want) {
			t.Errorf("%v: %d, want 400 that says %q", err, res.Code, want)
		}
	}
}

func TestTheTargetMixOfTheNetWorth(t *testing.T) {
	f := newFake()
	s := f.site(t)
	month := date(2026, time.October, 1)
	f.worth = usecase.GetNetWorthOutput{Total: dec("115699"), Months: []usecase.NetWorthMonth{{Month: month, Total: dec("115699")}}}
	wantNotIn(t, s.page("/app/networth"), "<h2>目標配置</h2>")

	f.worth.Mix = &usecase.NetWorthMix{Compared: true, Band: dec("5"), Shares: []usecase.NetWorthMixShare{
		{Class: usecase.NetWorthClassBase, Target: dec("50"), Value: dec("84999"), Percent: new(dec("73.5")), TargetValue: new(dec("57849.5")), Move: new(dec("-27149.5")), Off: true},
		{Class: usecase.NetWorthClassForeign, Target: dec("30"), Value: dec("30000"), Percent: new(dec("25.9")), TargetValue: new(dec("34709.7")), Move: new(dec("4709.7"))},
		{Class: usecase.NetWorthClassStock, Target: dec("20.5"), Value: dec("700"), Percent: new(dec("0.6")), TargetValue: new(dec("23139.8")), Move: new(dec("22439.8")), Off: true},
	}}
	text := between(s.page("/app/networth"), "<h2>目標配置</h2>", "<h2>每個月的變化</h2>")
	wantNotIn(t, text, "<details") // what to move is seen
	rows := strings.Split(text, `<tr role="row"`)
	wantIn(t, rows[2], `class="current"`, "本位幣", "離目標 5 個百分點以上", amount("84,999.00", "TWD"), "73.5%", "50.0%", amount("57,849.50", "TWD"), amount("−27,149.50", "TWD"))
	wantIn(t, rows[3], "外幣", "25.9%", "30.0%", amount("+4,709.70", "TWD"))
	wantNotIn(t, rows[3], `class="current"`, "離目標")
	wantIn(t, rows[4], "股票", "20.5%", amount("+22,439.80", "TWD"))
	wantIn(t, text, "有種類離目標 5 個百分點以上", "這只是算術，不是建議")
	wantNotIn(t, text, "查不到")
	// What has no price is in none of it, and that is said here, where the figures are.
	f.worth.Lines = []usecase.NetWorthLine{{InstrumentID: btc, Held: dec("0.5"), Quantity: dec("0.5")}}
	wantIn(t, between(s.page("/app/networth"), "<h2>目標配置</h2>", "<h2>每個月的變化</h2>"), "查不到 BTC 的價格：下面的數字都不含它。")
	f.worth.Lines = nil
	// Near enough, nothing is pointed out.
	for i := range f.worth.Mix.Shares {
		f.worth.Mix.Shares[i].Off = false
	}
	text = between(s.page("/app/networth"), "<h2>目標配置</h2>", "<h2>每個月的變化</h2>")
	wantIn(t, text, "每一種離目標都不到 5 個百分點。")
	wantNotIn(t, text, `class="current"`)
	// A band that the owner set is written as it is, and not rounded to a whole number.
	f.worth.Mix.Band = dec("2.5")
	wantIn(t, between(s.page("/app/networth"), "<h2>目標配置</h2>", "<h2>每個月的變化</h2>"), "每一種離目標都不到 2.5 個百分點。")

	// A ledger with nothing confirmed has what is wanted, and nothing to compare it with.
	f.worth = usecase.GetNetWorthOutput{Mix: &usecase.NetWorthMix{Band: dec("5"), Shares: []usecase.NetWorthMixShare{
		{Class: usecase.NetWorthClassBase, Target: dec("40")}, {Class: usecase.NetWorthClassFund, Target: dec("60")},
	}}}
	text = between(s.page("/app/networth"), "<h2>目標配置</h2>", "</main>")
	wantIn(t, text, "本位幣", "40.0%", "基金", "60.0%", "淨資產不大於零，比例沒有意義")
	wantNotIn(t, text, "要增加或減少</th>", "這只是算術")
}

func TestTheCashFlow(t *testing.T) {
	f := newFake()
	s := f.site(t)
	f.cashFlow = usecase.CashFlow{Day: date(2026, time.November, 21), Months: []usecase.CashMonth{{Month: date(2026, time.November, 1)}}}
	page := s.page("/app/cashflow")
	wantIn(t, page, "接下來 1 個月已知要付的", "這 1 個月沒有已知要付的", "繳款日在這 1 個月之後的卡費", "所以沒有「照平均」的數字")
	wantNotIn(t, page, "就不夠了", "查不到 ")
	// Six months are asked for unless the address says another number, which the page offers.
	wantIn(t, page, `<a href="/app/cashflow?months=6" aria-current="true">6 個月</a>`, `<a href="/app/cashflow?months=24">24 個月</a>`)
	if f.cashFlowMonths != usecase.CashFlowMonths {
		t.Errorf("%d months were asked for, want %d", f.cashFlowMonths, usecase.CashFlowMonths)
	}
	if page := s.page("/app/cashflow?months=12"); f.cashFlowMonths != 12 || !strings.Contains(page, `<a href="/app/cashflow?months=12" aria-current="true">`) {
		t.Errorf("months=12 asked for %d", f.cashFlowMonths)
	}
	for _, bad := range []string{"0", "25", "-1", "six", "6&months=12"} {
		if res := s.get("/app/cashflow?months=" + bad); res.Code != http.StatusBadRequest {
			t.Errorf("months=%s: %d, want 400", bad, res.Code)
		}
	}

	late, due, rent := date(2026, time.November, 10), date(2026, time.December, 20), date(2026, time.December, 1)
	f.cashFlow = usecase.CashFlow{
		Day: date(2026, time.November, 21), Cash: dec("20000"), Due: dec("23640"), Left: dec("-3640"), Without: []string{"EUR"},
		Payments: []usecase.CashPayment{
			{Account: "玉山信用卡", Card: true, Billed: dec("2300"), Amount: dec("2300"), Left: dec("17700")},
			{Account: "永豐大戶信用卡", Card: true, DueOn: &late, Late: true, Billed: dec("700"), Amount: dec("700"), Left: dec("17000")},
			{Account: "國泰銀行", Charge: "房租", DueOn: &rent, Charges: dec("15000"), Amount: dec("15000"), Left: dec("2000")},
			{Account: "國泰銀行", Charge: "電費", DueOn: &due, Unknown: []string{"電費"}, Left: dec("2000")},
			{
				Account: "國泰Cube 信用卡", Card: true, DueOn: &due, Open: dec("3000"), Instalments: dec("2500"), Charges: dec("390"), Credit: dec("250"), Amount: dec("5640"),
				Unknown: []string{"水費"}, Left: dec("-3640"),
			},
		},
		Months: []usecase.CashMonth{
			{Month: date(2026, time.November, 1), Cards: dec("3000"), Due: dec("3000"), Left: dec("17000")},
			{Month: date(2026, time.December, 1), Cards: dec("5640"), Other: dec("15000"), Due: dec("20640"), Left: dec("-3640"), AtHand: new(dec("109200"))},
		},
		Average: &usecase.CashAverage{Months: 4, Earned: dec("37750"), Expense: dec("31250"), Saved: dec("6500"), AtHand: dec("102700")},
	}
	page = s.page("/app/cashflow")
	hero := between(page, `id="hero-title"`, "</section>")
	wantIn(t, hero, "接下來 2 個月已知要付的", amount("23,640.00", "TWD"), "帳戶裡的錢", amount("20,000.00", "TWD"), amount("−3,640.00", "TWD"),
		"付到 2026-12-20 的國泰Cube 信用卡 時帳戶裡的錢就不夠了", "查不到 EUR 的匯率")
	rows := strings.Split(between(page, "每個月已知要付的", "</table>"), `<tr role="row"`)
	wantIn(t, rows[2], "2026-11", "今天以後，和已經過期的", "3,000.00", "17,000.00", "—")
	wantIn(t, rows[3], "2026-12", "5,640.00", "15,000.00", "20,640.00", "−3,640.00", "109,200.00")
	wantIn(t, page, "最近 4 個過完而且有收支的月份", "收入與回饋 37,750.00", "支出 31,250.00", "存下 &#43;6,500.00", "手邊的錢 102,700.00")
	paid := strings.Split(between(page, "要付的每一筆", "</table>"), `<tr role="row">`)
	wantIn(t, paid[2], "沒有設定繳款日", "玉山信用卡", "現在欠的　2,300.00", "17,700.00")
	wantIn(t, paid[3], "2026-11-10", "已經過了", "永豐大戶信用卡", "已結帳還沒繳的　700.00")
	wantIn(t, paid[4], "2026-12-01", "房租", "從 國泰銀行 扣", "15,000.00")
	wantNotIn(t, paid[4], "固定扣款　")
	wantIn(t, paid[5], "電費", "金額每次不同、沒有算進來的：電費", amount("0.00", "TWD"))
	wantIn(t, paid[6], "國泰Cube 信用卡", "還沒結帳，到今天為止　3,000.00", "分期　2,500.00", "固定扣款　390.00", "卡裡多的錢先抵掉　−250.00", "沒有算進來的：水費", amount("−3,640.00", "TWD"))
	wantNotIn(t, paid[6], "從 ")
}

// chargeAnswers stands in for the use cases that the answers of a charge call: it remembers
// what it was asked, in order.
type chargeAnswers struct {
	*notes
	asked     []string
	recordErr error
	settleErr error
	// again is the status of what was recorded before, and before what the day was.
	again  string
	before *usecase.Transaction
}

func (a *chargeAnswers) RecordCharge(_ context.Context, in usecase.RecordChargeInput) (usecase.NoteOutput, error) {
	a.asked = append(a.asked, fmt.Sprintf("record %s %s %s seen %d foreign %v", in.Name, in.DueOn.Format(time.DateOnly), in.Amount, len(in.Seen), in.Foreign))
	if in.NotRecorded {
		a.asked = append(a.asked, "whatever may be it")
	}
	return usecase.NoteOutput{Transaction: usecase.NamedTransaction{ID: seqID(70), Status: a.again}, Duplicate: a.again != "", FollowErr: a.followErr}, a.recordErr
}

func (a *chargeAnswers) SettleRecurringCharge(_ context.Context, in usecase.SettleRecurringChargeInput) (*usecase.Transaction, error) {
	a.asked = append(a.asked, fmt.Sprintf("settle %s %s %v", in.ChargeID, in.DueOn.Format(time.DateOnly), in.TransactionID))
	return a.before, a.settleErr
}

func (a *chargeAnswers) GetAccountRules(context.Context) ([]usecase.NamedAccountRule, error) {
	return []usecase.NamedAccountRule{{AccountID: card, FeePct: new(dec("1.5"))}, {AccountID: cash, FeePct: new(dec("1")), FeeOff: true}}, nil
}

func (a *chargeAnswers) StopRecurringCharge(_ context.Context, id uuid.UUID) (usecase.RecurringCharge, error) {
	a.asked = append(a.asked, "stop "+id.String())
	return usecase.RecurringCharge{}, nil
}

func TestTheAnswersOfAChargeThatIsDue(t *testing.T) {
	next := date(2026, time.December, 20)
	one, two := seqID(1), seqID(2)
	at := func(id uuid.UUID, day string) string { return "/app/recurring/" + id.String() + "/" + day }
	maybe := lunchTransaction(9, date(2026, 11, 12), cash, "488")
	drafted := lunchTransaction(8, date(2026, 9, 20), cash, "480")
	drafted.Status = string(model.StatusDraft)
	charged := func(account uuid.UUID, amount string, more ...string) url.Values {
		form := url.Values{"amount": {amount}, "terms": {account.String() + "|" + twd.String()}}
		for i := 0; i+1 < len(more); i += 2 {
			form.Add(more[i], more[i+1])
		}
		return form
	}
	world := func(a *chargeAnswers) *site {
		f := newFake()
		f.recurring = usecase.GetRecurringChargesOutput{
			Charges: []usecase.RecurringCharge{
				{ID: one, Name: "Apple One", AccountID: card, InstrumentID: twd, Amount: new(dec("490")), EveryMonths: 1, NextDue: &next},
				{ID: two, Name: "網路費", AccountID: cash, InstrumentID: twd, EveryMonths: 2, NextDue: &next},
			},
			Due: []usecase.DueCharge{{ChargeID: one, DueOn: date(2026, 11, 20)}, {ChargeID: two, DueOn: date(2026, 11, 21), Maybe: []usecase.Transaction{maybe}}},
			Recorded: []usecase.RecordedCharge{
				{ChargeID: one, DueOn: date(2026, 9, 20), TransactionID: &drafted.ID}, {ChargeID: one, DueOn: date(2026, 8, 20), TransactionID: &maybe.ID}, {ChargeID: one, DueOn: date(2026, 7, 20)},
			},
		}
		f.byID[drafted.ID], f.byID[maybe.ID] = drafted, maybe
		return f.writingSite(t, a.notes, func(p *Ports) {
			p.RecordCharge, p.SettleRecurringCharge, p.StopRecurringCharge, p.GetAccountRules = a, a, a, a
		})
	}

	s := world(&chargeAnswers{notes: &notes{}})
	page := s.page("/app/recurring")
	wantIn(t, page, at(one, "2026-11-20")+"/charged", `name="amount" value="490"`, ">有扣款<", ">這次沒扣<", ">已取消<",
		at(two, "2026-11-21")+"/link", `name="transaction" value="`+maybe.ID.String()+`"`, "就是這筆", "都不是，有扣款", `name="seen" value="`+maybe.ID.String()+`"`, `name="amount" value=""`,
		`<option value="`+one.String()+`">Apple One</option>`)
	wantNotIn(t, page, "請 AI 記成草稿")
	// Only the account whose fee is on asks whether it was bought abroad.
	if n := strings.Count(page, `name="foreign"`); n != 1 {
		t.Errorf("%d charges ask whether they were bought abroad, want the one on the card", n)
	}
	// An answer that was refused is told in its card, which keeps what was filled in.
	back := s.page("/app/recurring?refused=maybe&foreign=1&amount=520&charge=" + one.String() + "&day=2026-11-20")
	wantIn(t, between(back, `id="due-`+one.String()+`-2026-11-20">`, "</li>"), "帳本裡多了可能就是它的支出", `name="amount" value="520"`, `name="foreign" value="1" checked`)
	if n := strings.Count(back, `role="alert"`); n != 1 {
		t.Errorf("it is told %d times, want once", n)
	}
	wantIn(t, s.page("/app/"), "有 2 筆固定扣款到期了，扣了嗎？", "Apple One（2026-11-20）、網路費（2026-11-21），帳本裡還找不到。", `href="/app/recurring">去回答</a>`)

	settled := func(id uuid.UUID, day string, as any) string { return fmt.Sprintf("settle %s %s %v", id, day, as) }
	for _, tt := range []struct {
		name, path string
		form       url.Values
		answers    chargeAnswers
		next       string
		asked      []string
		confirmed  int
	}{
		{"it was charged", at(one, "2026-11-20") + "/charged", charged(card, "1,490.5", "foreign", "1"), chargeAnswers{}, "done=recorded", []string{"record Apple One 2026-11-20 1490.5 seen 0 foreign true"}, 1},
		{"none of what may be it is", at(two, "2026-11-21") + "/charged", charged(cash, "900", "seen", maybe.ID.String()), chargeAnswers{}, "done=recorded", []string{"record 網路費 2026-11-21 900 seen 1 foreign false"}, 1},
		{"no amount", at(two, "2026-11-21") + "/charged", charged(cash, ""), chargeAnswers{}, "refused=amount", nil, 0},
		{"it is charged to another account now", at(one, "2026-11-20") + "/charged", charged(cash, "490"), chargeAnswers{}, "refused=terms", nil, 0},
		{"an expense came since that may be it", at(one, "2026-11-20") + "/charged", charged(card, "520"), chargeAnswers{recordErr: usecase.ErrChargeMaybeRecorded}, "refused=maybe", []string{"record Apple One 2026-11-20 520 seen 0 foreign false"}, 0},
		{"no rate", at(one, "2026-11-20") + "/charged", charged(card, "490"), chargeAnswers{recordErr: &usecase.RateUnavailableError{}}, "refused=unavailable", []string{"record Apple One 2026-11-20 490 seen 0 foreign false"}, 0},
		{"recorded a moment ago", at(one, "2026-11-20") + "/charged", charged(card, "490"), chargeAnswers{again: "confirmed"}, "done=already", []string{"record Apple One 2026-11-20 490 seen 0 foreign false"}, 0},
		{"a draft since a moment ago", at(one, "2026-11-20") + "/charged", charged(card, "490"), chargeAnswers{again: "draft"}, "done=waiting", []string{"record Apple One 2026-11-20 490 seen 0 foreign false"}, 0},
		{"a day that a draft is of", at(one, "2026-09-20") + "/charged", charged(card, "490"), chargeAnswers{}, "done=waiting", nil, 0},
		{"a day that is recorded", at(one, "2026-08-20") + "/skip", url.Values{}, chargeAnswers{}, "done=already", nil, 0},
		{"a day that was skipped", at(one, "2026-07-20") + "/charged", charged(card, "490"), chargeAnswers{}, "refused=answered", nil, 0},
		{"the reward was not noted", at(one, "2026-11-20") + "/charged", charged(card, "490"), chargeAnswers{notes: &notes{followErr: errors.New("x")}}, "done=held", []string{"record Apple One 2026-11-20 490 seen 0 foreign false"}, 0},
		{"not confirmed", at(one, "2026-11-20") + "/charged", charged(card, "490"), chargeAnswers{notes: &notes{draftErr: errors.New("x")}}, "done=unconfirmed", []string{"record Apple One 2026-11-20 490 seen 0 foreign false"}, 1},
		{"not charged, and the AI noted it meanwhile", at(one, "2026-11-20") + "/skip", url.Values{}, chargeAnswers{before: &maybe}, "done=skipped_still", []string{settled(one, "2026-11-20", nil)}, 0},
		{"it is that one", at(two, "2026-11-21") + "/link", url.Values{"transaction": {maybe.ID.String()}}, chargeAnswers{}, "done=linked", []string{settled(two, "2026-11-21", maybe.ID)}, 0},
		{"that one is another", at(two, "2026-11-21") + "/link", url.Values{"transaction": {maybe.ID.String()}}, chargeAnswers{settleErr: usecase.ErrNotTheExpense}, "refused=not_it", []string{settled(two, "2026-11-21", maybe.ID)}, 0},
		{"it was not charged", at(one, "2026-11-20") + "/skip", url.Values{}, chargeAnswers{}, "done=skipped", []string{settled(one, "2026-11-20", nil)}, 0},
		{"it is cancelled, and is due still in this world", at(one, "2026-11-20") + "/cancel", url.Values{}, chargeAnswers{}, "done=stopped_due", []string{"stop " + one.String(), settled(one, "2026-11-20", nil)}, 0},
		{"a day that is not due", at(one, "2026-10-20") + "/skip", url.Values{}, chargeAnswers{}, "refused=answered", nil, 0},
		{"cancelled on a page from before the day was answered", at(one, "2026-08-20") + "/cancel", url.Values{}, chargeAnswers{}, "done=stopped_due", []string{"stop " + one.String()}, 0},
		{"no day", at(one, "today") + "/cancel", url.Values{}, chargeAnswers{}, "refused=answered", nil, 0},
		{"cancelled before it is due", "/app/recurring/cancel", url.Values{"charge": {seqID(3).String()}}, chargeAnswers{}, "done=stopped", []string{"stop " + seqID(3).String()}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := tt.answers
			if a.notes == nil {
				a.notes = &notes{}
			}
			s := world(&a)
			res := s.send(tt.path, tt.form)
			next, err := url.Parse(res.Header.Get("Location"))
			if err != nil || res.Code != http.StatusSeeOther || next.Path != "/app/recurring" {
				t.Fatalf("goes to %v (%d): %v", next, res.Code, err)
			}
			q := next.Query()
			if name, want, _ := strings.Cut(tt.next, "="); q.Get(name) != want {
				t.Fatalf("goes to %v, want %s", next, tt.next)
			}
			if q.Get("refused") == "terms" {
				// What was filled in was of another account or currency.
				if q.Has("amount") {
					t.Errorf("the amount %q of other terms comes back", q.Get("amount"))
				}
			} else if q.Has("refused") && q.Get("amount") != tt.form.Get("amount") {
				t.Errorf("the amount %q comes back as %q", tt.form.Get("amount"), q.Get("amount"))
			}
			if !slices.Equal(a.asked, tt.asked) || len(a.confirmed) != tt.confirmed {
				t.Errorf("asked %q and confirmed %d times, want %q and %d", a.asked, len(a.confirmed), tt.asked, tt.confirmed)
			}
			// Whatever it was answered, the page says it in words.
			if page := s.page("/app/recurring?" + tt.next); !strings.Contains(page, `class="notice`) {
				t.Errorf("the page says nothing of %s", tt.next)
			}
		})
	}
}

func TestTheRecurringCharges(t *testing.T) {
	f := newFake()
	s := f.site(t)
	wantIn(t, s.page("/app/recurring"), "還沒有設定固定扣款")
	next, last := date(2026, time.December, 20), date(2026, time.October, 31)
	f.recurring = usecase.GetRecurringChargesOutput{
		Charges: []usecase.RecurringCharge{
			{ID: seqID(1), Name: "Apple One", AccountID: card, InstrumentID: twd, Amount: new(dec("490")), EveryMonths: 1, NextDue: &next},
			{ID: seqID(2), Name: "網路費", AccountID: cash, InstrumentID: twd, EveryMonths: 2, NextDue: &next},
			{ID: seqID(3), Name: "舊的", AccountID: cash, InstrumentID: usd, Amount: new(dec("5")), EveryMonths: 12, EndsOn: &last},
		},
		Due:      []usecase.DueCharge{{ChargeID: seqID(1), DueOn: date(2026, time.November, 20), Maybe: []usecase.Transaction{{}}}},
		PerMonth: []usecase.InstrumentAmount{{InstrumentID: twd, Amount: dec("490")}},
	}
	page := s.page("/app/recurring")
	// A site that takes no forms lists what is due, and has nothing to answer it with.
	wantNotIn(t, page, "<form", "有扣款", "已取消")
	wantIn(t, between(page, `id="hero-title"`, "</section>"), "490.00")
	wantIn(t, between(page, "到期還沒記的固定扣款", "</table>"), "2026-11-20", "Apple One", "有 1 筆支出可能就是它", "490.00")
	going := between(page, "<h2>還在扣的</h2>", "</table>")
	wantIn(t, going, "下次 2026-12-20", "每月", "網路費", "每 2 個月", "每次不同")
	wantNotIn(t, going, "舊的")
	wantIn(t, between(page, "<h2>已經結束的</h2>", "</table>"), "舊的", "每年", "到 2026-10-31 為止")
}
