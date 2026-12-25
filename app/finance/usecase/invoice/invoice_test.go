package invoice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/advisor"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/invoices"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

var taipei = time.FixedZone("UTC+8", 8*60*60)

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// issued is an invoice of 2026 as the source has it, issued at noon of a day in Taipei.
func issued(number string, m time.Month, d int, amount, seller string, items ...string) invoices.Invoice {
	return invoices.Invoice{
		Number: number, At: time.Date(2026, m, d, 12, 0, 0, 0, taipei), Amount: dec(amount), Currency: "TWD", Seller: seller, Items: items,
	}
}

var errOutsideTx = errors.New("looked at or stored outside the transaction that holds the lock")

// desk is everything the use cases reach, as a test sets it.
type desk struct {
	now     time.Time
	fetches []model.InvoiceFetch
	stored  []model.Invoice

	// terms are the invoices of each term at the source, pageSize to a page; listFails
	// makes the source fail, and listed are the terms and pages that were asked for.
	terms     map[string][]invoices.Invoice
	pageSize  int
	listFails error
	listed    []string

	// choose is the category the model chooses for a seller; text, when set, is what it
	// answers instead, cut says the answer is cut short, and fails makes it fail.
	choose map[string]string
	text   string
	cut    bool
	fails  error
	asked  []advisor.Question

	// there are the transactions that are in the ledger already, and notes what
	// NoteExpense was asked; refuses makes it fail for a description.
	there   []usecase.NamedTransaction
	notes   []usecase.NoteExpenseInput
	refuses map[string]error

	inTx, locked bool
}

func newDesk() *desk {
	return &desk{
		now: time.Date(2026, 12, 25, 9, 30, 0, 0, taipei), terms: map[string][]invoices.Invoice{}, pageSize: 150,
		choose: map[string]string{}, refuses: map[string]error{},
	}
}

var settings = Settings{Account: "聯邦卡", Since: date(2026, 11, 1)}

func (d *desk) service() *Service {
	s := New(d, d, d, d, Books{Context: d, Note: d, Find: d}, settings, d, slog.New(slog.DiscardHandler))
	s.spawn = func(f func()) { f() }
	return s
}

func (d *desk) Now() time.Time { return d.now }

func (d *desk) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	d.inTx = true
	defer func() { d.inTx, d.locked = false, false }()
	return fn(ctx)
}

func (d *desk) Lock(context.Context) error {
	if !d.inTx {
		return errOutsideTx
	}
	d.locked = true
	return nil
}

func (d *desk) CreateFetch(_ context.Context, f model.InvoiceFetch) error {
	if !d.locked {
		return errOutsideTx
	}
	d.fetches = append(d.fetches, f)
	return nil
}

func (d *desk) pending(id uuid.UUID) *model.InvoiceFetch {
	for i := range d.fetches {
		if d.fetches[i].ID == id && d.fetches[i].Status == model.AnalysisPending {
			return &d.fetches[i]
		}
	}
	return nil
}

func (d *desk) FinishFetch(_ context.Context, id uuid.UUID, r repo.InvoiceFetchResult, at time.Time) (bool, error) {
	f := d.pending(id)
	if f == nil {
		return false, nil
	}
	f.Status, f.Found, f.Model, f.InputTokens, f.OutputTokens, f.FinishedAt = model.AnalysisDone, r.Found, r.Model, r.InputTokens, r.OutputTokens, &at
	return true, nil
}

func (d *desk) FailFetch(_ context.Context, id uuid.UUID, why model.AnalysisFailure, r repo.InvoiceFetchResult, at time.Time) (bool, error) {
	f := d.pending(id)
	if f == nil {
		return false, nil
	}
	f.Status, f.Failure, f.Found, f.Model, f.InputTokens, f.OutputTokens, f.FinishedAt = model.AnalysisFailed, why, r.Found, r.Model, r.InputTokens, r.OutputTokens, &at
	return true, nil
}

func (d *desk) LastFetch(context.Context) (*model.InvoiceFetch, error) {
	if len(d.fetches) == 0 {
		return nil, nil
	}
	last := d.fetches[len(d.fetches)-1]
	return &last, nil
}

func (d *desk) CountFetchesSince(_ context.Context, since time.Time) (int, error) {
	n := 0
	for _, f := range d.fetches {
		if !f.RequestedAt.Before(since) {
			n++
		}
	}
	return n, nil
}

func (d *desk) PendingFetchSince(_ context.Context, since time.Time) (*uuid.UUID, error) {
	if !d.locked {
		return nil, errOutsideTx
	}
	for i := len(d.fetches) - 1; i >= 0; i-- {
		if f := d.fetches[i]; f.Status == model.AnalysisPending && !f.RequestedAt.Before(since) {
			return &f.ID, nil
		}
	}
	return nil, nil
}

func (d *desk) Add(_ context.Context, inv model.Invoice) error {
	if !slices.ContainsFunc(d.stored, func(s model.Invoice) bool { return s.Term == inv.Term && s.Number == inv.Number }) {
		d.stored = append(d.stored, inv)
	}
	return nil
}

func (d *desk) Numbers(_ context.Context, term string) ([]string, error) {
	var out []string
	for _, s := range d.stored {
		if s.Term == term {
			out = append(out, s.Number)
		}
	}
	return out, nil
}

func (d *desk) DraftsSince(_ context.Context, since time.Time) ([]uuid.UUID, error) {
	var out []uuid.UUID
	for _, s := range d.stored {
		if s.TransactionID != nil && !s.Day.Before(since) {
			out = append(out, *s.TransactionID)
		}
	}
	return out, nil
}

func (d *desk) ToldAsThere(_ context.Context, day time.Time, currency string, amount decimal.Decimal) (int, error) {
	n := 0
	for _, s := range d.stored {
		if s.Skipped == model.ScanSkippedTwice && s.Day.Equal(day) && s.Currency == currency && s.Amount.Equal(amount) {
			n++
		}
	}
	return n, nil
}

func (d *desk) Recent(_ context.Context, limit int) ([]model.Invoice, error) {
	out := slices.Clone(d.stored)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Day.After(out[j].Day) })
	return out[:min(len(out), limit)], nil
}

func (d *desk) List(_ context.Context, term string, page int) (invoices.Page, error) {
	d.listed = append(d.listed, fmt.Sprintf("%s/%d", term, page))
	if d.listFails != nil {
		return invoices.Page{}, d.listFails
	}
	all := d.terms[term]
	pages := max(1, (len(all)+d.pageSize-1)/d.pageSize)
	from := min(len(all), (page-1)*d.pageSize)
	return invoices.Page{Invoices: all[from:min(len(all), from+d.pageSize)], Pages: pages}, nil
}

// Ask answers as a model would: for each line of the list, the category of its seller.
func (d *desk) Ask(_ context.Context, q advisor.Question) (advisor.Answer, error) {
	d.asked = append(d.asked, q)
	if d.fails != nil {
		return advisor.Answer{}, d.fails
	}
	text := d.text
	if text == "" {
		type entry struct {
			N        int    `json:"n"`
			Category string `json:"category"`
		}
		var entries []entry
		_, list, _ := strings.Cut(q.Prompt, "## 發票")
		for _, line := range strings.Split(list, "\n") {
			if fields := strings.Split(line, "｜"); len(fields) == 4 {
				var n int
				_, _ = fmt.Sscan(fields[0], &n)
				entries = append(entries, entry{N: n, Category: d.choose[fields[1]]})
			}
		}
		raw, _ := json.Marshal(map[string]any{"entries": entries})
		text = string(raw)
	}
	return advisor.Answer{Text: text, Truncated: d.cut, Model: "claude-test", InputTokens: 900, OutputTokens: 80}, nil
}

func (d *desk) GetBookkeepingContext(context.Context) (usecase.BookkeepingContext, error) {
	return usecase.BookkeepingContext{
		Today: model.DateOf(d.now),
		Accounts: []usecase.BookkeepingAccount{
			{Name: "聯邦卡", Kind: "card"}, {Name: "現金", Kind: "cash"}, {Name: "房貸", Kind: "loan"},
		},
		ExpenseCategories: []string{"交通", "飲食", "飲食/午餐", "個人/服務訂閱"},
		Currencies:        []string{"TWD", "USD"},
	}, nil
}

func (d *desk) NoteExpense(_ context.Context, in usecase.NoteExpenseInput) (usecase.NoteOutput, error) {
	if err := d.refuses[in.Description]; err != nil {
		return usecase.NoteOutput{}, err
	}
	d.notes = append(d.notes, in)
	noted := usecase.NamedTransaction{
		ID: uuid.NewSHA1(uuid.Nil, []byte(in.IdempotencyKey)), Kind: "expense", Status: "draft", OccurredOn: in.OccurredOn,
		Postings: []usecase.NamedPosting{{Book: "account", Name: in.Account, Currency: in.Currency, Quantity: in.Lines[0].Amount.Neg()}},
	}
	d.there = append(d.there, noted)
	return usecase.NoteOutput{Transaction: noted}, nil
}

func (d *desk) FindTransactions(_ context.Context, in usecase.FindTransactionsInput) (usecase.FindTransactionsOutput, error) {
	var out []usecase.NamedTransaction
	for _, t := range d.there {
		if t.OccurredOn.Equal(*in.From) && t.OccurredOn.Equal(*in.To) && (in.Kind == "" || t.Kind == in.Kind) {
			out = append(out, t)
		}
	}
	return usecase.FindTransactionsOutput{Transactions: out}, nil
}

// spent is an expense that is in the ledger already, charging an account.
func spent(day time.Time, account, amount string) usecase.NamedTransaction {
	return usecase.NamedTransaction{
		ID: uuid.New(), Kind: "expense", Status: "confirmed", OccurredOn: day,
		Postings: []usecase.NamedPosting{{Book: "account", Name: account, Currency: "TWD", Quantity: dec(amount).Neg()}},
	}
}

// fetched fetches once and returns what GetInvoices then has.
func fetched(t *testing.T, s *Service) usecase.Invoices {
	t.Helper()
	if out, err := s.FetchInvoices(t.Context(), usecase.FetchInvoicesInput{Actor: "max@example.com"}); err != nil || out.Already {
		t.Fatalf("FetchInvoices: %+v, %v", out, err)
	}
	got, err := s.GetInvoices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// outcomes are the invoices as "number: noted in a category, or why not", by number.
func outcomes(got usecase.Invoices) []string {
	out := make([]string, len(got.Entries))
	for i, e := range got.Entries {
		what := e.Skipped
		if e.TransactionID != nil {
			what = "noted in " + e.Category
		}
		out[i] = e.Number + ": " + what
	}
	sort.Strings(out)
	return out
}

func TestTheNewInvoicesSinceTheDayAreNotedAsDrafts(t *testing.T) {
	d := newDesk()
	d.terms["11510"] = []invoices.Invoice{issued("AA00000001", time.October, 31, "500", "舊的店")}
	d.terms["11512"] = []invoices.Invoice{
		issued("BB00000002", time.December, 24, "99", "Google", "YouTube Premium"),
		issued("BB00000001", time.November, 3, "135", " 池上\n便當 ", "招牌便當", "", "味噌湯"),
		// The source lists some invoices twice.
		issued("BB00000001", time.November, 3, "135", "池上 便當", "招牌便當"),
		// One of a day that has not come is none of today's.
		issued("BB00000009", time.December, 26, "10", "明天的店"),
	}
	d.choose = map[string]string{"池上 便當": "飲食/午餐", "Google": "個人/服務訂閱"}
	s := d.service()
	got := fetched(t, s)

	// Only the term of the day to begin at and later ones are read: October is in the
	// term before it.
	if !reflect.DeepEqual(d.listed, []string{"11512/1"}) {
		t.Errorf("the source was asked for %v, want the one term from November", d.listed)
	}
	if got.Last == nil || got.Last.Status != "done" || got.Last.Found != 2 || got.Last.Model != "claude-test" || got.Last.InputTokens != 900 || got.Last.FinishedAt == nil || got.Account != "聯邦卡" || !got.Since.Equal(settings.Since) {
		t.Errorf("the fetch is %+v, of %+v", got.Last, got)
	}
	if want := []string{"BB00000001: noted in 飲食/午餐", "BB00000002: noted in 個人/服務訂閱"}; !reflect.DeepEqual(outcomes(got), want) {
		t.Errorf("the invoices are %v, want %v", outcomes(got), want)
	}
	// The latest first.
	if got.Entries[0].Number != "BB00000002" {
		t.Errorf("the first is %s, want the latest", got.Entries[0].Number)
	}
	if len(d.notes) != 2 {
		t.Fatalf("%d drafts were noted, want 2", len(d.notes))
	}
	// The earliest is noted first, as a draft of the account that was told, by a key of
	// the invoice, with the seller and what was bought as what it is.
	n := d.notes[0]
	if n.Account != "聯邦卡" || n.Currency != "TWD" || !n.OccurredOn.Equal(date(2026, 11, 3)) || n.Description != "池上 便當 招牌便當、味噌湯" || n.Merchant != "" ||
		n.IdempotencyKey != "invoice:11512:BB00000001" || n.Source != "invoice" || n.Actor != "max@example.com" ||
		len(n.Lines) != 1 || n.Lines[0].Category != "飲食/午餐" || !n.Lines[0].Amount.Equal(dec("135")) {
		t.Errorf("the first draft is %+v", n)
	}
	if want := "（從發票抓下）BB00000001 2026-11-03 池上 便當 招牌便當、味噌湯 135 TWD，聯邦卡，飲食/午餐"; n.Words != want {
		t.Errorf("the inbox keeps %q, want %q", n.Words, want)
	}

	// The model is told the categories and of each invoice the seller, what was bought and
	// the amount: no number, no day and no account.
	if len(d.asked) != 1 || len(d.asked[0].Schema) == 0 || d.asked[0].Picture != nil {
		t.Fatalf("the model was asked %d times", len(d.asked))
	}
	prompt := d.asked[0].Prompt
	for _, want := range []string{"- 飲食/午餐\n", "1｜池上 便當｜招牌便當、味噌湯｜135 TWD\n", "2｜Google｜YouTube Premium｜99 TWD\n"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the model is not told %q:\n%s", want, prompt)
		}
	}
	for _, not := range []string{"BB0000", "2026", "聯邦卡", "現金", "房貸", "舊的店", "明天的店"} {
		if strings.Contains(prompt, not) {
			t.Errorf("the model is told %q:\n%s", not, prompt)
		}
	}

	// Fetched again, what was dealt with is not asked of the model or noted again.
	again := fetched(t, s)
	if again.Last.Found != 0 || again.Last.Model != "" || len(d.asked) != 1 || len(d.notes) != 2 || len(again.Entries) != 2 {
		t.Errorf("fetched again: %+v, asked %d, noted %d", again.Last, len(d.asked), len(d.notes))
	}
}

func TestAnInvoiceThatAnExpenseIsThereForIsNotNotedAgain(t *testing.T) {
	d := newDesk()
	day := date(2026, 11, 20)
	// One coffee of 60 is in the ledger, paid with cash, and one transfer of 60, which is
	// no expense. A void one is not there.
	void := spent(day, "現金", "60")
	void.Status = "void"
	moved := spent(day, "現金", "60")
	moved.Kind = "transfer"
	d.there = []usecase.NamedTransaction{spent(day, "現金", "60"), void, moved}
	d.terms["11512"] = []invoices.Invoice{
		issued("CC00000001", time.November, 20, "60", "咖啡店", "拿鐵"),
		issued("CC00000002", time.November, 20, "60", "咖啡店", "拿鐵"),
	}
	d.choose = map[string]string{"咖啡店": "飲食"}
	s := d.service()
	// Whatever account paid it: an invoice does not say.
	if got, want := outcomes(fetched(t, s)), []string{"CC00000001: twice", "CC00000002: noted in 飲食"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the invoices are %v, want %v", got, want)
	}

	// A third coffee of the day comes in later. The one expense that was there stands for
	// the first invoice already, and the draft of the second is an invoice of its own:
	// the third is noted.
	d.terms["11512"] = append(d.terms["11512"], issued("CC00000003", time.November, 20, "60", "咖啡店", "美式"))
	if got, want := outcomes(fetched(t, s)), []string{"CC00000001: twice", "CC00000002: noted in 飲食", "CC00000003: noted in 飲食"}; !reflect.DeepEqual(got, want) {
		t.Errorf("after one more: %v, want %v", got, want)
	}
}

func TestWhatCannotBeNotedSaysWhyAndIsNotAskedAgain(t *testing.T) {
	d := newDesk()
	usd := issued("DD00000003", time.December, 1, "14", "Anthropic", "Claude Pro")
	usd.Currency = "USD"
	eur := issued("DD00000004", time.December, 1, "9", "歐洲的店")
	eur.Currency = "EUR"
	d.terms["11512"] = []invoices.Invoice{
		issued("DD00000001", time.December, 1, "0", "贈品店"),
		// The model chooses nothing, or a name that is none of the categories.
		issued("DD00000002", time.December, 1, "70", "不知道的店"),
		issued("DD00000005", time.December, 1, "80", "編的店"),
		usd, eur,
		issued("DD00000006", time.December, 2, "90", "封存的店"),
		issued("DD00000007", time.December, 2, "95", "壞掉的店"),
	}
	d.choose = map[string]string{"編的店": "寵物", "Anthropic": "個人/服務訂閱", "封存的店": "交通", "壞掉的店": "交通", "歐洲的店": "交通", "贈品店": "交通"}
	d.refuses["封存的店"] = model.ErrArchived
	d.refuses["壞掉的店"] = errors.New("boom")
	// No rate of the day yet for what was paid in dollars.
	d.refuses["Anthropic Claude Pro"] = &usecase.RateUnavailableError{Currency: "USD", Day: date(2026, 12, 1), Err: errors.New("none")}
	s := d.service()
	got := fetched(t, s)
	want := []string{
		"DD00000001: amount", "DD00000002: category", "DD00000004: currency", "DD00000005: category",
		"DD00000006: name", "DD00000007: other",
	}
	if !reflect.DeepEqual(outcomes(got), want) {
		t.Errorf("the invoices are %v, want %v", outcomes(got), want)
	}
	if got.Last.Status != "done" || got.Last.Found != 7 {
		t.Errorf("the fetch is %+v", got.Last)
	}

	// The one without a rate was left, and is noted by the next fetch once there is one.
	// The others are dealt with: only it is asked of the model again.
	delete(d.refuses, "Anthropic Claude Pro")
	got = fetched(t, s)
	if got.Last.Found != 1 || !slices.Contains(outcomes(got), "DD00000003: noted in 個人/服務訂閱") || len(got.Entries) != 7 {
		t.Errorf("the next fetch: %+v, %v", got.Last, outcomes(got))
	}
	if n := d.notes[len(d.notes)-1]; n.Currency != "USD" || !n.Lines[0].Amount.Equal(dec("14")) {
		t.Errorf("what was paid in dollars is noted as %+v", n)
	}
	if last := d.asked[len(d.asked)-1].Prompt; strings.Contains(last, "不知道的店") || !strings.Contains(last, "1｜Anthropic｜Claude Pro｜14 USD") {
		t.Errorf("the model is asked again of what was dealt with:\n%s", last)
	}
}

func TestAFetchThatFailsSaysWhyAndKeepsWhatWasNoted(t *testing.T) {
	for name, tt := range map[string]struct {
		set  func(*desk)
		want string
		// noted is how many drafts were noted before it failed.
		noted int
	}{
		"the key of the invoices is refused": {func(d *desk) { d.listFails = fmt.Errorf("list: %w", invoices.ErrKey) }, "invoice-key", 0},
		"the invoices cannot be read":        {func(d *desk) { d.listFails = errors.New("status 500") }, "invoices", 0},
		"the model refuses its key":          {func(d *desk) { d.fails = advisor.ErrKey }, "key", 0},
		"the model has no credit":            {func(d *desk) { d.fails = advisor.ErrCredit }, "credit", 0},
		"the answer is cut short":            {func(d *desk) { d.cut = true }, "unread", 0},
		"the answer is no JSON":              {func(d *desk) { d.text = "好的，以下是分類" }, "unread", 0},
	} {
		d := newDesk()
		d.terms["11512"] = []invoices.Invoice{issued("EE00000001", time.December, 1, "50", "早餐店")}
		d.choose = map[string]string{"早餐店": "飲食"}
		tt.set(d)
		got := fetched(t, d.service())
		if got.Last.Status != "failed" || got.Last.Failure != tt.want || len(d.notes) != tt.noted || len(got.Entries) != tt.noted {
			t.Errorf("%s: the fetch is %+v with %d drafts, want failed as %q", name, got.Last, len(d.notes), tt.want)
		}
	}

	// An account that cannot pay is found before anything is asked of anyone.
	d := newDesk()
	s := d.service()
	s.settings.Account = "房貸"
	if got := fetched(t, s); got.Last.Failure != "account" || len(d.listed) != 0 || len(d.asked) != 0 {
		t.Errorf("a loan as the account: %+v, listed %v", got.Last, d.listed)
	}

	// The model answers the first fifty and not the rest: the fifty stay noted, and the
	// next fetch goes on with the rest.
	d = newDesk()
	for i := range 60 {
		d.terms["11512"] = append(d.terms["11512"], issued(fmt.Sprintf("FF%08d", i), time.November, 1+i%28, fmt.Sprint(100+i), "店"))
	}
	d.choose = map[string]string{"店": "飲食"}
	s = d.service()
	s.advisor = &failsAfter{d: d, good: 1}
	got := fetched(t, s)
	if got.Last.Failure != "busy" || got.Last.Found != 60 || len(d.notes) != 50 || len(got.Entries) != 50 || got.Last.InputTokens != 900 {
		t.Errorf("failed after the first batch: %+v, noted %d", got.Last, len(d.notes))
	}
	s.advisor = d
	if got = fetched(t, s); got.Last.Status != "done" || got.Last.Found != 10 || len(d.notes) != 60 {
		t.Errorf("the next fetch: %+v, noted %d", got.Last, len(d.notes))
	}
}

// failsAfter is a model that answers so many times and is then busy.
type failsAfter struct {
	d    *desk
	good int
}

func (f *failsAfter) Ask(ctx context.Context, q advisor.Question) (advisor.Answer, error) {
	if f.good == 0 {
		return advisor.Answer{}, advisor.ErrBusy
	}
	f.good--
	return f.d.Ask(ctx, q)
}

func TestOneFetchAtATimeAndSoManyADay(t *testing.T) {
	d := newDesk()
	s := d.service()
	// A fetch that is still at it is the one that is returned.
	s.spawn = func(func()) {}
	first, err := s.FetchInvoices(t.Context(), usecase.FetchInvoicesInput{Actor: "schedule"})
	if err != nil || first.Already {
		t.Fatalf("the first: %+v, %v", first, err)
	}
	second, err := s.FetchInvoices(t.Context(), usecase.FetchInvoicesInput{Actor: "max@example.com"})
	if err != nil || !second.Already || second.ID != first.ID || len(d.fetches) != 1 {
		t.Errorf("while one is pending: %+v, %v", second, err)
	}
	if got, _ := s.GetInvoices(t.Context()); got.Last.Status != "pending" || got.Last.Actor != "schedule" {
		t.Errorf("the fetch reads as %+v", got.Last)
	}
	// One that never ended is read as interrupted once it is old, and is in no one's way.
	d.now = d.now.Add(lostAfter + time.Second)
	if got, _ := s.GetInvoices(t.Context()); got.Last.Status != "failed" || got.Last.Failure != "interrupted" {
		t.Errorf("an old pending fetch reads as %+v", got.Last)
	}
	s.spawn = func(f func()) { f() }
	for i := 1; i < usecase.MaxInvoiceFetchesADay; i++ {
		if out, err := s.FetchInvoices(t.Context(), usecase.FetchInvoicesInput{}); err != nil || out.Already {
			t.Fatalf("fetch %d of the day: %+v, %v", i+1, out, err)
		}
	}
	if _, err := s.FetchInvoices(t.Context(), usecase.FetchInvoicesInput{}); !errors.Is(err, model.ErrInvoiceFetchLimit) {
		t.Errorf("one more than a day may have: %v, want ErrInvoiceFetchLimit", err)
	}
	d.now = d.now.AddDate(0, 0, 1)
	if _, err := s.FetchInvoices(t.Context(), usecase.FetchInvoicesInput{}); err != nil {
		t.Errorf("the next day: %v", err)
	}
}

func TestEveryPageOfEveryTermIsRead(t *testing.T) {
	d := newDesk()
	d.pageSize = 2
	d.now = time.Date(2027, 1, 5, 9, 0, 0, 0, taipei)
	for i := range 5 {
		d.terms["11512"] = append(d.terms["11512"], issued(fmt.Sprintf("GG%08d", i), time.December, 1+i, fmt.Sprint(10+i), "店"))
	}
	late := issued("HH00000001", time.January, 2, "77", "店")
	late.At = late.At.AddDate(1, 0, 0)
	d.terms["11602"] = []invoices.Invoice{late}
	d.choose = map[string]string{"店": "飲食"}
	got := fetched(t, d.service())
	if want := []string{"11512/1", "11512/2", "11512/3", "11602/1"}; !reflect.DeepEqual(d.listed, want) {
		t.Errorf("the source was asked for %v, want %v", d.listed, want)
	}
	if got.Last.Found != 6 || len(d.notes) != 6 {
		t.Errorf("found %d and noted %d, want 6", got.Last.Found, len(d.notes))
	}
}

func TestTheTermsFromADayToToday(t *testing.T) {
	for _, tt := range []struct {
		since, today time.Time
		want         []string
	}{
		{date(2026, 11, 1), date(2026, 12, 25), []string{"11512"}},
		{date(2026, 10, 31), date(2026, 11, 1), []string{"11510", "11512"}},
		{date(2026, 11, 1), date(2027, 3, 1), []string{"11512", "11602", "11604"}},
		// At most a year of them, the latest.
		{date(2020, 1, 1), date(2026, 12, 25), []string{"11502", "11504", "11506", "11508", "11510", "11512"}},
		{date(2027, 1, 1), date(2026, 12, 25), nil},
	} {
		if got := termsBetween(tt.since, tt.today); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("from %s to %s: %v, want %v", tt.since.Format(time.DateOnly), tt.today.Format(time.DateOnly), got, tt.want)
		}
	}
}
