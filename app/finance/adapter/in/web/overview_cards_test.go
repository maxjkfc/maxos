package web

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// The cards of the overview, and what each says in the states the ledger is in: every number is a use
// case's, so what these tests show is what the page makes of them, and that the cards agree with the
// accounts they are about.

func TestTheHeadlineIsTheTotalOfTheBaseCurrencyAndEachOtherInstrumentIsBesideItWithItsOwnCode(t *testing.T) {
	f := newFake()
	f.balances = []usecase.PreviewBalance{
		held(cash, twd, "1000"),
		held(checking, twd, "250.5"),
		held(checking, usd, "10"),
		held(emptyAcct, usd, "5.25"),
		held(checking, jpy, "1500"),
		held(emptyAcct, btc, "0.12345678"),
	}
	hero := cardOf(t, f.site(t).page("/app/accounts"), "hero-title")

	if got := paragraph(hero, "hero-figure"); got != "1,250.50 TWD" {
		t.Errorf("the headline says %q, want the base currency's total, and only that", got)
	}
	// The others are each their own total, by code, and none is the sum of two instruments.
	if got, want := tilesOf(hero), []string{"0.12345678 BTC", "1,500 JPY", "15.25 USD"}; !slices.Equal(got, want) {
		t.Errorf("the others say %q, want %q", got, want)
	}

	// What is held of another instrument does not move the headline: nothing is converted into it.
	g := newFake()
	g.balances = f.balances[:2]
	if got := paragraph(cardOf(t, g.site(t).page("/app/accounts"), "hero-title"), "hero-figure"); got != "1,250.50 TWD" {
		t.Errorf("the headline says %q without the other instruments, which is not what it says with them", got)
	}
}

func TestTheHeadlineSaysWhatItIsMadeOfAsTheBalancesDo(t *testing.T) {
	tests := []struct {
		name  string
		world func(f *fake)
		// figure is what the headline says; under is what is under it; red is whether it is the colour of a
		// loss; preview is whether it says that it is a preview; drafty is whether the note says that nothing
		// is confirmed.
		figure, under        string
		red, preview, drafty bool
	}{
		{
			name: "no draft: the balance, with nothing said of a preview",
			world: func(f *fake) {
				f.balances = []usecase.PreviewBalance{held(cash, twd, "880")}
			},
			figure: "880.00 TWD",
		},
		{
			name: "confirmed and changed by drafts: what it would be, with what is confirmed of it under it",
			world: func(f *fake) {
				f.balances = []usecase.PreviewBalance{{AccountID: cash, InstrumentID: twd, Held: figure("1000", "-250"), Unbilled: figure("0", "0")}}
				f.drafts = usecase.GetDraftSummaryOutput{Count: 4}
			},
			figure: "750.00 TWD", under: "已確認 1,000.00 TWD", preview: true,
		},
		{
			name: "all of it drafts': nothing of it is confirmed, which is said, and it is not red though it is owed",
			world: func(f *fake) {
				f.balances = []usecase.PreviewBalance{{AccountID: cash, InstrumentID: twd, Held: figure("0", "-900"), Unbilled: figure("0", "0")}}
				f.drafts = usecase.GetDraftSummaryOutput{Count: 4}
			},
			figure: "−900.00 TWD", under: "尚未確認", preview: true, drafty: true,
		},
		{
			name: "owed of what is confirmed: red, as the loss it is",
			world: func(f *fake) {
				f.balances = []usecase.PreviewBalance{held(card, twd, "-500")}
			},
			figure: "−500.00 TWD", red: true,
		},
		{
			name: "owed in part of what is confirmed and in part by drafts: red, and says what is confirmed",
			world: func(f *fake) {
				f.balances = []usecase.PreviewBalance{{AccountID: card, InstrumentID: twd, Held: figure("-500", "-2000"), Unbilled: figure("0", "0")}}
				f.drafts = usecase.GetDraftSummaryOutput{Count: 1}
			},
			figure: "−2,500.00 TWD", under: "已確認 −500.00 TWD", red: true, preview: true,
		},
		{
			name: "owed only because the drafts would take more than there is, of an account that holds something confirmed: its sign, and not the colour of a loss",
			world: func(f *fake) {
				f.balances = []usecase.PreviewBalance{{AccountID: checking, InstrumentID: twd, Held: figure("800", "-5300"), Unbilled: figure("0", "0")}}
				f.drafts = usecase.GetDraftSummaryOutput{Count: 3}
			},
			figure: "−4,500.00 TWD", under: "已確認 800.00 TWD", preview: true,
		},
		{
			name: "owed of what is confirmed and paid off by the drafts: it is not owed, and is not red",
			world: func(f *fake) {
				f.balances = []usecase.PreviewBalance{{AccountID: card, InstrumentID: twd, Held: figure("-500", "900"), Unbilled: figure("0", "0")}}
				f.drafts = usecase.GetDraftSummaryOutput{Count: 1}
			},
			figure: "400.00 TWD", under: "已確認 −500.00 TWD", preview: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake()
			tt.world(f)
			hero := cardOf(t, f.site(t).page("/app/accounts"), "hero-title")

			if got := paragraph(hero, "hero-figure"); got != tt.figure {
				t.Errorf("the headline says %q, want %q", got, tt.figure)
			}
			if got := paragraph(hero, "hero-sub"); got != tt.under {
				t.Errorf("under the headline it says %q, want %q", got, tt.under)
			}
			if got := strings.Contains(between(hero, `<p class="hero-figure">`, "</p>"), `class="amt neg"`); got != tt.red {
				t.Errorf("the headline is red = %v, want %v", got, tt.red)
			}
			if got := strings.Contains(hero, `<span class="pill pill-draft">`); got != tt.preview {
				t.Errorf("the headline says it is a preview = %v, want %v", got, tt.preview)
			}
			if got := strings.Contains(hero, "全是草稿"); got != tt.drafty {
				t.Errorf("the headline says that every number is a draft's = %v, want %v", got, tt.drafty)
			}
		})
	}
}

// What is owed in instalments that are not yet due is not in the balance, and is a line of its own under the
// headline, written as the rows of the accounts write it.
func TestTheHeadlineHasWhatIsNotYetDueApartFromTheBalance(t *testing.T) {
	f := newFake()
	f.balances = []usecase.PreviewBalance{
		{AccountID: card, InstrumentID: twd, Held: figure("-500", "-2000"), Unbilled: figure("-11000", "-6000")},
		held(cash, twd, "3000"),
	}
	f.drafts = usecase.GetDraftSummaryOutput{Count: 1}
	hero := cardOf(t, f.site(t).page("/app/accounts"), "hero-title")

	if got := paragraph(hero, "hero-figure"); got != "500.00 TWD" {
		t.Errorf("the headline says %q, want what the accounts hold, without what is not yet due", got)
	}
	subs := regexp.MustCompile(`(?s)<p class="hero-sub[^"]*">(.*?)</p>`).FindAllStringSubmatch(hero, -1)
	var lines []string
	for _, m := range subs {
		lines = append(lines, textOf(m[1]))
	}
	// What is confirmed of what the accounts hold, which the debt of the card is a part of, and then what is not yet due.
	want := []string{"已確認 2,500.00 TWD", "未到期分期 −17,000.00 TWD 已確認 −11,000.00 TWD"}
	if !slices.Equal(lines, want) {
		t.Errorf("under the headline: %q, want %q", lines, want)
	}
}

// With nothing of the base currency, the headline is the first instrument that is held, by code: a headline of nothing over the
// figures of what is held is not what a reader looks for, and nothing is converted into it. The others are beside it, and the
// base currency, which is nothing, is not among them.
func TestWhenTheBaseCurrencyHoldsNothingTheFirstInstrumentThatIsHeldIsTheHeadline(t *testing.T) {
	f := newFake()
	f.balances = []usecase.PreviewBalance{held(checking, usd, "5"), held(emptyAcct, jpy, "1500"), held(cash, btc, "0.5")}
	hero := cardOf(t, f.site(t).page("/app/accounts"), "hero-title")

	if got := paragraph(hero, "hero-figure"); got != "0.50000000 BTC" {
		t.Errorf("the headline says %q, want the first instrument that is held, by code", got)
	}
	if got, want := tilesOf(hero), []string{"1,500 JPY", "5.00 USD"}; !slices.Equal(got, want) {
		t.Errorf("the others say %q, want %q", got, want)
	}
	wantNotIn(t, hero, "TWD")

	// Only one is held: it is the headline, and there is nothing beside it.
	g := newFake()
	g.balances = []usecase.PreviewBalance{held(checking, usd, "5")}
	hero = cardOf(t, g.site(t).page("/app/accounts"), "hero-title")
	if got := paragraph(hero, "hero-figure"); got != "5.00 USD" {
		t.Errorf("the headline says %q, want the one instrument that is held", got)
	}
	wantNotIn(t, hero, `class="tiles"`, "TWD")
}

// What the accounts hold can add up to nothing of every instrument, as when what one holds is what another owes: there is
// a balance to write all the same, and the headline says that it adds up to nothing of the base currency, and not that
// there is no balance, which the accounts under it would contradict. An instrument that adds up to nothing has no figure.
func TestTheHeadlineWhenWhatTheAccountsHoldAddsUpToNothing(t *testing.T) {
	f := newFake()
	f.balances = []usecase.PreviewBalance{
		held(cash, twd, "5000"), held(card, twd, "-5000"),
		held(checking, usd, "12.5"), held(emptyAcct, usd, "-12.5"),
	}
	page := f.site(t).page("/app/accounts")
	hero := cardOf(t, page, "hero-title")

	if got := paragraph(hero, "hero-figure"); got != "0.00 TWD" {
		t.Errorf("the headline says %q, want nothing of the base currency", got)
	}
	wantNotIn(t, hero, "還沒有已確認的餘額", `class="tiles"`, "USD")
	wantIn(t, page, amount("5,000.00", "TWD"), amount("12.50", "USD"))
}

// A figure of more characters is written smaller, by how many it has, so that it stays inside its card on a phone: the page
// says which size by a class, and the stylesheet has the sizes.
func TestAHeadlineOfManyCharactersIsWrittenSmallerByHowManyThereAre(t *testing.T) {
	for _, tt := range []struct{ quantity, figure, class string }{
		{"1234567.89", "1,234,567.89", ""},
		{"-123456789.12", "−123,456,789.12", ""},                          // fifteen characters
		{"1234567890.12", "1,234,567,890.12", "hero-m"},                   // sixteen
		{"-123456789012.34", "−123,456,789,012.34", "hero-m"},             // nineteen
		{"1234567890123.45", "1,234,567,890,123.45", "hero-l"},            // twenty
		{"123456789012345678.90", "123,456,789,012,345,678.90", "hero-l"}, // twenty-six
	} {
		f := newFake()
		f.balances = []usecase.PreviewBalance{held(cash, twd, tt.quantity)}
		page := f.site(t).page("/app/accounts")

		if got := paragraph(cardOf(t, page, "hero-title"), "hero-figure"); got != tt.figure+" TWD" {
			t.Errorf("%s: the headline says %q", tt.quantity, got)
		}
		m := regexp.MustCompile(`<section class="card hero([^"]*)" aria-labelledby="hero-title"`).FindStringSubmatch(page)
		if m == nil || strings.TrimSpace(m[1]) != tt.class {
			t.Errorf("%s: the headline is of the class %q, want %q", tt.quantity, m, tt.class)
		}
	}
}

// Drafts that move no balance today are waiting, and the ledger has no balance: the headline says that, with
// how many drafts wait, and has no figure.
func TestTheHeadlineWhenDraftsWaitAndNoAccountHoldsAnythingToday(t *testing.T) {
	f := newFake()
	f.drafts = usecase.GetDraftSummaryOutput{Count: 2}
	hero := cardOf(t, f.site(t).page("/app/accounts"), "hero-title")

	wantIn(t, hero, `<span class="pill pill-draft">預覽（含 2 筆草稿）</span>`, "還沒有已確認的餘額")
	wantNotIn(t, hero, `class="hero-figure"`, `class="tiles"`, "全是草稿")
}

// The number of drafts is written with the commas of its thousands, as every figure of the page is.
func TestHowManyDraftsWaitIsWrittenWithTheCommasOfItsThousands(t *testing.T) {
	f := newFake()
	f.balances = []usecase.PreviewBalance{held(cash, twd, "1")}
	f.drafts = usecase.GetDraftSummaryOutput{Count: 2945}
	page := f.site(t).page("/app/accounts")

	wantIn(t, cardOf(t, page, "hero-title"), "預覽（含 2,945 筆草稿）")
}

// rowsOf is the rows of the accounts alone, without what a group adds up to in its head: the heads write their figures as the
// rows do, and a reader adding up the rows would count them twice.
func rowsOf(accounts string) string {
	return regexp.MustCompile(`(?s)<div class="group-head">.*?</div>`).ReplaceAllString(accounts, "")
}

func TestTheDealingsCardIsThereOnlyWhenSomethingIsOwed(t *testing.T) {
	f := newFake()
	f.dealings = []usecase.Dealing{
		{PartyID: alice, InstrumentID: twd, Quantity: dec("300")},
		{PartyID: alice, InstrumentID: usd, Quantity: dec("-12.5")},
		{PartyID: bob, InstrumentID: twd, Quantity: dec("0")},
	}
	page := f.site(t).page("/app/accounts")
	dealings := cardOf(t, page, "dealings-title")

	// A party is a row, with a line for each instrument, which says whose the amount is; the party whose
	// dealings add up to nothing is only named.
	wantAmounts(t, dealings, "300.00 TWD", "−12.50 USD")
	if got := textOf(between(dealings, `<ul class="stat-rows">`, "</ul>")); got != "Alice 300.00 TWD 對方欠我 −12.50 USD 我欠對方" {
		t.Errorf("the card says %q", got)
	}
	wantIn(t, dealings, "<li>Bob</li>")

	// What is all nothing is nothing to show: there is no card.
	f.dealings = []usecase.Dealing{{PartyID: bob, InstrumentID: twd, Quantity: dec("0")}}
	if page = f.site(t).page("/app/accounts"); hasCard(page, "dealings-title") {
		t.Errorf("the page has a card of dealings when all of them are nothing:\n%s", page)
	}
	f.dealings = nil
	if page = f.site(t).page("/app/accounts"); hasCard(page, "dealings-title") {
		t.Errorf("the page has a card of dealings when there are none:\n%s", page)
	}
}

// statement is a statement of a card, with what the card did of the base currency on it, as ListCardStatements says it: no
// charges is a statement with no figure at all, and no closing balance is a balance of nothing.
func statement(from, closing time.Time, due *time.Time, closed bool, charges, closingBalance string) usecase.CardStatementSummary {
	s := usecase.CardStatementSummary{From: from, ClosingOn: closing, DueOn: due, Closed: closed}
	if closingBalance == "" {
		closingBalance = "0"
	}
	if charges != "" {
		s.Figures = []usecase.StatementFigures{{InstrumentID: twd, Charges: dec(charges), Closing: dec(closingBalance)}}
	}
	return s
}

func TestThePaymentsCardSaysWhatEachCardOwesAndWhenItIsDue(t *testing.T) {
	f := newFake()
	second := seqID(310)
	f.accounts = append(f.accounts,
		usecase.Account{ID: second, Name: "第二張卡", Kind: "card", ClosingDay: new(12), PaymentDueDay: new(28)},
		// A card that is archived is not asked about, and one with no closing day has no statement.
		usecase.Account{ID: seqID(311), Name: "封存的卡", Kind: "card", ClosingDay: new(12), ArchivedAt: new(date(2026, 1, 1))},
	)
	f.statements = []usecase.CardStatementSummary{
		// Open, the newest first: the days of one that has not begun are not listed.
		statement(date(2026, 12, 6), date(2027, 1, 5), new(date(2027, 1, 20)), false, "", ""),
		statement(date(2026, 11, 6), date(2026, 12, 5), new(date(2026, 12, 20)), false, "3650", "-11650"),
		// Closed, and to be paid by tomorrow.
		statement(date(2026, 10, 6), date(2026, 11, 5), new(date(2026, 11, 22)), true, "8000", "-8000"),
		statement(date(2026, 9, 6), date(2026, 10, 5), new(date(2026, 10, 20)), true, "5000", "-5000"),
	}
	page := f.site(t).page("/app/accounts")
	payments := cardOf(t, page, "payments-title")

	// Each card in use that has a closing day is a tile: the statement that closed last while it is to be paid, and the one that
	// is open, each with its due day and how far off it is; the amounts are what the statements say, and a card that owes is no loss.
	rows := regexp.MustCompile(`(?s)<li>(.*?)</li>`).FindAllStringSubmatch(payments, -1)
	if len(rows) != 2 {
		t.Fatalf("%d cards, want the two that are in use and have a closing day:\n%s", len(rows), payments)
	}
	want := "信用卡 上一期 繳款日 2026-11-22 1 天後 期末餘額 −8,000.00 TWD 本期 繳款日 2026-12-20 29 天後 本期消費 3,650.00 TWD"
	if got := textOf(rows[0][1]); got != want {
		t.Errorf("the first card says %q, want %q", got, want)
	}
	if got := textOf(rows[1][1]); !strings.HasPrefix(got, "第二張卡 ") {
		t.Errorf("the second card says %q", got)
	}
	wantNotIn(t, payments, `class="amt neg"`, "封存的卡", "備用卡")
	// What a closing balance is is said once, as a statement that closed is listed; every open statement has something on it, so
	// there is nothing to say of what is missing, and no card is left out.
	wantIn(t, payments, "期末餘額是結帳時欠的")
	wantNotIn(t, payments, "帳單只算已確認的款項", "沒有要繳的款項")
	// The name of a card is not a link, for it would be a second link to the statement that "本期" is; the links go to the
	// statements, the open one and the one that closed, and say whose they are, which "本期" does not.
	wantNotIn(t, payments, `<a class="row-name"`)
	wantIn(t, payments,
		`<a href="/app/cards/`+card.String()+`?closing=2026-12-05" aria-label="信用卡 本期的帳單">本期</a>`,
		`<a href="/app/cards/`+card.String()+`?closing=2026-11-05" aria-label="信用卡 上一期的帳單">上一期</a>`,
		`href="/app/cards"`)

	// One call for each card that is asked about, for the days around today: the last statement that closed and the one that is open.
	var asked []string
	for _, in := range f.statementIn {
		asked = append(asked, in.AccountID.String())
		if !in.From.Equal(date(2026, 10, 17)) || !in.To.Equal(date(2026, 12, 22)) {
			t.Errorf("the statements were asked for from %v to %v, want 35 days back and 31 days ahead of the 21st of November", in.From, in.To)
		}
	}
	if want := []string{card.String(), second.String()}; !slices.Equal(asked, want) {
		t.Errorf("the statements were asked of %v, want %v", asked, want)
	}
}

// The statement that closed last is listed while it is still to be paid: on the day it is due, and not the day after; one that
// has no due day has none to compare, and is listed. A statement with nothing on it is nothing to pay, and so is one that closed
// with the card owing nothing, or being owed.
func TestThePaymentsCardListsTheLastStatementUntilTheDayAfterItIsDue(t *testing.T) {
	tests := []struct {
		name       string
		closed     usecase.CardStatementSummary
		wantLast   bool
		wantOpenIn string
	}{
		{"due today", statement(date(2026, 10, 6), date(2026, 11, 5), new(date(2026, 11, 21)), true, "100", "-100"), true, "本期消費 3,650.00 TWD"},
		{"due yesterday", statement(date(2026, 10, 6), date(2026, 11, 5), new(date(2026, 11, 20)), true, "100", "-100"), false, "本期消費 3,650.00 TWD"},
		{"with no due day", statement(date(2026, 10, 6), date(2026, 11, 5), nil, true, "100", "-100"), true, "本期消費 3,650.00 TWD"},
		{"due, with nothing on it", statement(date(2026, 10, 6), date(2026, 11, 5), new(date(2026, 11, 28)), true, "", ""), false, "本期消費 3,650.00 TWD"},
		{"due, and the card was owed", statement(date(2026, 10, 6), date(2026, 11, 5), new(date(2026, 11, 28)), true, "100", "50"), false, "本期消費 3,650.00 TWD"},
		{"due, and the card owed nothing", statement(date(2026, 10, 6), date(2026, 11, 5), new(date(2026, 11, 28)), true, "100", "0"), false, "本期消費 3,650.00 TWD"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake()
			f.statements = []usecase.CardStatementSummary{
				statement(date(2026, 11, 6), date(2026, 12, 5), new(date(2026, 12, 20)), false, "3650", "-3650"),
				tt.closed,
			}
			payments := cardOf(t, f.site(t).page("/app/accounts"), "payments-title")

			if got := strings.Contains(payments, "上一期"); got != tt.wantLast {
				t.Errorf("the card lists the statement that closed = %v, want %v:\n%s", got, tt.wantLast, payments)
			}
			if got := strings.Contains(payments, "期末餘額是結帳時欠的"); got != tt.wantLast {
				t.Errorf("the card says what a closing balance is = %v, want %v, as the statement that closed is listed", got, tt.wantLast)
			}
			wantIn(t, textOf(payments), tt.wantOpenIn)
		})
	}
}

// Of a statement that closed, only what the card owed is written: the instrument that the card was owed in is a credit, which is
// not what is to be paid.
func TestThePaymentsCardWritesOfAStatementThatClosedOnlyWhatTheCardOwed(t *testing.T) {
	f := newFake()
	closed := statement(date(2026, 10, 6), date(2026, 11, 5), new(date(2026, 11, 28)), true, "100", "-100")
	closed.Figures = append(closed.Figures, usecase.StatementFigures{InstrumentID: usd, Charges: dec("1"), Closing: dec("25")})
	f.statements = []usecase.CardStatementSummary{statement(date(2026, 11, 6), date(2026, 12, 5), new(date(2026, 12, 20)), false, "", ""), closed}
	payments := cardOf(t, f.site(t).page("/app/accounts"), "payments-title")

	wantAmounts(t, payments, "−100.00 TWD")
	wantNotIn(t, payments, "USD")
}

// An open statement with nothing confirmed on it, as a ledger of drafts has, is a card to be paid with nothing on it: it says
// when it is due, how far off that is, and writes no figure of nothing; the card says once, under all of them, why a row has no amount.
func TestThePaymentsCardOfAStatementWithNothingConfirmedOnIt(t *testing.T) {
	f := newFake()
	second := usecase.Account{ID: seqID(310), Name: "第二張卡", Kind: "card", ClosingDay: new(12), PaymentDueDay: new(28)}
	f.accounts = append(f.accounts, second)
	f.statements = []usecase.CardStatementSummary{statement(date(2026, 11, 6), date(2026, 12, 5), new(date(2026, 12, 28)), false, "", "")}
	payments := cardOf(t, f.site(t).page("/app/accounts"), "payments-title")

	rows := regexp.MustCompile(`(?s)<li>(.*?)</li>`).FindAllStringSubmatch(payments, -1)
	if len(rows) != 2 || textOf(rows[0][1]) != "信用卡 本期 繳款日 2026-12-28 37 天後" || textOf(rows[1][1]) != "第二張卡 本期 繳款日 2026-12-28 37 天後" {
		t.Errorf("the rows say %q, want each card with when it is due and nothing else", rows)
	}
	wantNotIn(t, payments, `class="amt`, "沒有要繳的款項")
	if n := strings.Count(payments, `<p class="stat-sub`); n != 1 {
		t.Errorf("%d notes under the cards, want 1 for all of them", n)
	}
}

// A card that has no day to pay, nothing confirmed on its open statement and nothing owed when it closed has nothing to pay: it is
// counted, once, and is not a tile of nothing. With others that have something, it is "another"; with none, the card says how many.
func TestThePaymentsCardCountsTheCardsThatHaveNothingToSayAndDoesNotListThem(t *testing.T) {
	f := newFake()
	second := usecase.Account{ID: seqID(310), Name: "第二張卡", Kind: "card", ClosingDay: new(12)}
	f.accounts = append(f.accounts, second)
	f.statements = []usecase.CardStatementSummary{statement(date(2026, 11, 6), date(2026, 12, 5), nil, false, "", "")}
	payments := cardOf(t, f.site(t).page("/app/accounts"), "payments-title")

	wantIn(t, payments, "2 張卡目前沒有要繳的款項。", `href="/app/cards"`)
	wantNotIn(t, payments, "<li>", `class="due-name"`, "另有", "帳單只算已確認的款項")

	// One of them has a day to pay.
	f.statementsOf = map[uuid.UUID][]usecase.CardStatementSummary{
		card: {statement(date(2026, 11, 6), date(2026, 12, 5), new(date(2026, 12, 20)), false, "", "")},
	}
	payments = cardOf(t, f.site(t).page("/app/accounts"), "payments-title")
	if n := strings.Count(payments, "<li>"); n != 1 {
		t.Errorf("%d cards listed, want the one that has a day to pay", n)
	}
	wantIn(t, payments, `<p class="due-name">信用卡</p>`, "另有 1 張卡目前沒有要繳的款項。")
	wantNotIn(t, payments, "第二張卡")

	// A card that has something on its statement, and no day to pay, has something to say.
	f.statementsOf = map[uuid.UUID][]usecase.CardStatementSummary{
		card:      {statement(date(2026, 11, 6), date(2026, 12, 5), nil, false, "50", "")},
		second.ID: {statement(date(2026, 11, 6), date(2026, 12, 5), nil, false, "", "")},
	}
	payments = cardOf(t, f.site(t).page("/app/accounts"), "payments-title")
	wantIn(t, textOf(payments), "信用卡 本期 繳款日 — 本期消費 50.00 TWD", "另有 1 張卡目前沒有要繳的款項。")
}

// A card that has no day to pay and nothing spent in the period that is open is not one with nothing to pay when it owed at its
// last closing: that statement is listed, with what the card owed then and a dash for the day, for nothing says when it was due.
// The line that counts the cards with nothing to pay counts only those that owed nothing when they closed, whether that
// statement had a credit on it or no figure at all.
func TestACardThatOwedWhenItClosedIsListedWhateverItsDayToPayAndIsNotOneWithNothingToPay(t *testing.T) {
	f := newFake()
	second := usecase.Account{ID: seqID(310), Name: "第二張卡", Kind: "card", ClosingDay: new(12)}
	third := usecase.Account{ID: seqID(311), Name: "第三張卡", Kind: "card", ClosingDay: new(12)}
	f.accounts = append(f.accounts, second, third)
	nothingYet := statement(date(2026, 11, 6), date(2026, 12, 5), nil, false, "", "")
	f.statementsOf = map[uuid.UUID][]usecase.CardStatementSummary{
		// It owed 50 when it closed.
		card: {nothingYet, statement(date(2026, 10, 6), date(2026, 11, 5), nil, true, "50", "-50")},
		// It closed with a credit, which is nothing to pay.
		second.ID: {nothingYet, statement(date(2026, 10, 6), date(2026, 11, 5), nil, true, "100", "120")},
		// It has no figure at all.
		third.ID: {nothingYet},
	}
	payments := cardOf(t, f.site(t).page("/app/accounts"), "payments-title")

	rows := regexp.MustCompile(`(?s)<li>(.*?)</li>`).FindAllStringSubmatch(payments, -1)
	if len(rows) != 1 || textOf(rows[0][1]) != "信用卡 上一期 繳款日 — 期末餘額 −50.00 TWD 本期 繳款日 —" {
		t.Fatalf("the cards listed say %q, want the one that owed, with what it owed and no day to pay", rows)
	}
	wantAmounts(t, payments, "−50.00 TWD")
	wantIn(t, payments, "另有 2 張卡目前沒有要繳的款項。", "期末餘額是結帳時欠的")
	wantNotIn(t, payments, "第二張卡", "第三張卡", "尚無帳單")
}

// The cards come in the order of the day each is to be paid on, the nearest first: the statement that closed last counts
// as that day when it is listed, and a card that has no day to pay is last. Cards of the same day are in the catalog's order.
// A day that is soon, within three days and today included, is said with weight; no day is the colour of a loss.
func TestThePaymentsCardListsTheCardWhosePaymentComesFirstFirst(t *testing.T) {
	f := newFake()
	open := func(due *time.Time, charges string) usecase.CardStatementSummary {
		return statement(date(2026, 11, 6), date(2026, 12, 5), due, false, charges, "")
	}
	second, third, fourth, fifth := seqID(310), seqID(311), seqID(312), seqID(313)
	f.accounts = append(f.accounts,
		usecase.Account{ID: second, Name: "第二張卡", Kind: "card", ClosingDay: new(12)},
		usecase.Account{ID: third, Name: "第三張卡", Kind: "card", ClosingDay: new(12)},
		usecase.Account{ID: fourth, Name: "第四張卡", Kind: "card", ClosingDay: new(12)},
		usecase.Account{ID: fifth, Name: "第五張卡", Kind: "card", ClosingDay: new(12)},
	)
	f.statementsOf = map[uuid.UUID][]usecase.CardStatementSummary{
		card:   {open(new(date(2026, 12, 20)), "")},
		second: {open(new(date(2026, 11, 24)), "")},
		third:  {open(nil, "50")},
		fourth: {open(new(date(2026, 12, 20)), "")},
		// What closed last is to be paid on the 22nd, and the one that is open on the 5th of January.
		fifth: {open(new(date(2027, 1, 5)), ""), statement(date(2026, 10, 6), date(2026, 11, 5), new(date(2026, 11, 22)), true, "100", "-100")},
	}
	payments := cardOf(t, f.site(t).page("/app/accounts"), "payments-title")

	var names []string
	for _, m := range regexp.MustCompile(`<p class="due-name">([^<]*)</p>`).FindAllStringSubmatch(payments, -1) {
		names = append(names, m[1])
	}
	if want := []string{"第五張卡", "第二張卡", "信用卡", "第四張卡", "第三張卡"}; !slices.Equal(names, want) {
		t.Errorf("the cards are in the order %v, want %v", names, want)
	}
	// 1 day and 3 days are soon, 29 and 45 are not, and nothing is the colour of a loss.
	soon := regexp.MustCompile(`<span class="due-in due-soon">([^<]*)</span>`).FindAllStringSubmatch(payments, -1)
	if len(soon) != 2 || soon[0][1] != "1 天後" || soon[1][1] != "3 天後" {
		t.Errorf("the days that are soon are %q, want 1 天後 and 3 天後", soon)
	}
	wantIn(t, payments, `<span class="due-in">29 天後</span>`, `<span class="due-in">45 天後</span>`)
	wantNotIn(t, payments, `class="amt neg"`, "neg")
}

// How far off a payment due day is: today, in so many days, or gone by; and it is soon from today to the third day after.
// Which day it is is the calendar day that is written, whatever the hour and the zone of either.
func TestHowFarOffAPaymentDueDayIsAndWhetherThatIsSoon(t *testing.T) {
	today := date(2026, 11, 21)
	for _, tt := range []struct {
		due  time.Time
		text string
		soon bool
	}{
		{date(2026, 11, 21), "今天", true},
		{date(2026, 11, 22), "1 天後", true},
		{date(2026, 11, 24), "3 天後", true},
		{date(2026, 11, 25), "4 天後", false},
		{date(2027, 1, 2), "42 天後", false},
		{date(2026, 11, 20), "已過", false},
		{date(2025, 12, 1), "已過", false},
	} {
		if text, soon := dueIn(today, tt.due); text != tt.text || soon != tt.soon {
			t.Errorf("%s from the 21st of November: %q and %v, want %q and %v", tt.due.Format("2006-01-02"), text, soon, tt.text, tt.soon)
		}
	}
	late := time.Date(2026, 11, 21, 23, 30, 0, 0, userZone)
	if text, _ := dueIn(late, date(2026, 11, 22)); text != "1 天後" {
		t.Errorf("at 23:30 the day after is %q, want 1 天後", text)
	}
}

func TestThePaymentsCardIsThereOnlyForCardsThatHaveStatements(t *testing.T) {
	f := newFake()
	f.accounts = slices.DeleteFunc(f.accounts, func(a usecase.Account) bool { return a.ClosingDay != nil })
	f.statements = []usecase.CardStatementSummary{statement(date(2026, 11, 6), date(2026, 12, 5), new(date(2026, 12, 20)), false, "1", "-1")}
	page := f.site(t).page("/app/accounts")

	if hasCard(page, "payments-title") || len(f.statementIn) != 0 {
		t.Errorf("a card of payments, or a call for statements (%d), for a ledger of no card that has a closing day", len(f.statementIn))
	}
}

// The headline and the heads of the groups are what the rows of the accounts add up to, an instrument at a time: the
// page's figures agree with the accounts they are about, for what is held and not what is confirmed of it.
func TestTheHeadlineAndTheHeadsOfTheGroupsAreWhatTheRowsAddUpTo(t *testing.T) {
	f := newFake()
	extra := usecase.Account{ID: seqID(320), Name: "第二個戶頭", Kind: "bank", InstitutionID: &bank}
	f.accounts = append(f.accounts, extra)
	f.balances = []usecase.PreviewBalance{
		{AccountID: cash, InstrumentID: twd, Held: figure("800", "-120"), Unbilled: figure("0", "0")},
		{AccountID: checking, InstrumentID: twd, Held: figure("0", "49000"), Unbilled: figure("0", "0")},
		{AccountID: checking, InstrumentID: usd, Held: figure("10", "-10"), Unbilled: figure("0", "0")},
		{AccountID: extra.ID, InstrumentID: twd, Held: figure("1500.5", "0"), Unbilled: figure("0", "0")},
		{AccountID: extra.ID, InstrumentID: jpy, Held: figure("0", "3000"), Unbilled: figure("0", "0")},
		{AccountID: card, InstrumentID: twd, Held: figure("-500", "-2000"), Unbilled: figure("-11000", "-6000")},
		{AccountID: spareCard, InstrumentID: twd, Held: figure("-40", "0"), Unbilled: figure("0", "0")},
		held(emptyAcct, btc, "0.25"),
	}
	f.drafts = usecase.GetDraftSummaryOutput{Count: 9}
	page := f.site(t).page("/app/accounts")

	// What each instrument is in all the rows, and in the rows of a group.
	sumOf := func(markup string) map[string]decimal.Decimal {
		sums := map[string]decimal.Decimal{}
		for _, line := range balanceLineMarkup.FindAllStringSubmatch(markup, -1) {
			if label, total, unit := line[1], line[2], line[3]; label == "" {
				sums[unit] = sums[unit].Add(numberOf(t, total))
			}
		}
		return sums
	}
	headOf := func(markup string) map[string]decimal.Decimal {
		sums := map[string]decimal.Decimal{}
		for _, line := range balanceLineMarkup.FindAllStringSubmatch(markup, -1) {
			if label, total, unit := line[1], line[2], line[3]; label == "" {
				sums[unit] = numberOf(t, total)
			}
		}
		return sums
	}
	equal := func(what string, got, want map[string]decimal.Decimal) {
		t.Helper()
		if len(got) != len(want) {
			t.Errorf("%s: %v, want %v", what, got, want)
			return
		}
		for unit, n := range want {
			if !got[unit].Equal(n) {
				t.Errorf("%s: %s is %s, want %s", what, unit, got[unit], n)
			}
		}
	}

	rows := rowsOf(accountsOf(page))
	hero := cardOf(t, page, "hero-title")
	all := headOf(hero)
	all["TWD"] = numberOf(t, strings.Fields(paragraph(hero, "hero-figure"))[0])
	equal("the headline and the rows of the accounts", all, sumOf(rows))

	// The heads: a group that lists more than one account says what they add up to, and a group of one says nothing, for its row does.
	for _, kind := range []string{"銀行戶頭", "信用卡"} {
		group := groupOf(page, kind)
		head := between(group, "<ul", "</ul>")
		equal("the head of the group of "+kind, headOf(head), sumOf(rowsOf(strings.Replace(group, head, "", 1))))
	}
	wantNotIn(t, groupOf(page, "現金"), `class="tiles"`)
}

// The overview reads what it shows in a fixed number of calls, and one more for each card that has a closing day, which is how
// many cards there are and not how many transactions: the calls are these, and no others.
func TestTheOverviewReadsInAFixedNumberOfCallsAndOneMoreForEachCardThatHasAClosingDay(t *testing.T) {
	fixed := map[string]int{
		"GetPreviewBalances": 1, "GetDealings": 1, "GetLastReconciled": 1, "ListInstalmentPlans": 1,
		"ListInstruments": 1, "ListAccounts": 1, "ListInstitutions": 1, "ListParties": 1,
	}
	f := newFake() // one card has a closing day
	f.site(t).page("/app/accounts")
	want := map[string]int{"ListCardStatements": 1}
	for use, n := range fixed {
		want[use] = n
	}
	if fmt.Sprint(f.calls) != fmt.Sprint(want) {
		t.Errorf("calls:\n%v\nwant\n%v", f.calls, want)
	}

	// Three more cards that have a closing day are three more calls, and nothing else changes.
	g := newFake()
	for i := range 3 {
		g.accounts = append(g.accounts, usecase.Account{ID: seqID(330 + i), Name: fmt.Sprintf("卡 %d", i), Kind: "card", ClosingDay: new(10 + i)})
	}
	g.site(t).page("/app/accounts")
	want["ListCardStatements"] = 4
	if fmt.Sprint(g.calls) != fmt.Sprint(want) {
		t.Errorf("calls with four cards:\n%v\nwant\n%v", g.calls, want)
	}
}
