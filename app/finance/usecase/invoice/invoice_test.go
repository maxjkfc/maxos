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

	// terms are the invoices of each term at the source, pageSize to a page, and unread
	// how many more each term has that cannot be read; listFails makes the source fail,
	// and listed are the terms and pages that were asked for.
	terms     map[string][]invoices.Invoice
	unread    map[string]int
	pageSize  int
	listFails error
	listed    []string

	// choose is the category the model chooses for a seller, and silent the sellers it
	// says nothing of; declines are the sellers a list with which it declines to answer.
	// text, when set, is what it answers instead, cut says the answer is cut short, and
	// fails makes it fail.
	choose   map[string]string
	silent   map[string]bool
	declines map[string]bool
	text     string
	cut      bool
	fails    error
	// busyAt, when set, is which time it is asked that it is busy: the first is 1. hangsAt
	// is which time it does not answer for as long as it is waited for.
	busyAt, hangsAt int
	asked           []advisor.Question

	// there are the transactions that are in the ledger already, and notes what
	// NoteExpense was asked; refuses makes it fail for a description. inbox are the words
	// that were kept by each key, as the inbox keeps them whatever comes of the rest.
	there   []usecase.NamedTransaction
	notes   []usecase.NoteExpenseInput
	refuses map[string]error
	inbox   map[string]string
	// paid are the accounts that paid a seller before, by "seller/currency".
	paid map[string][]string
	// putFails makes storing an invoice fail so many times, after so many that go well.
	putsBefore, putFails int

	// projects are those under way, and noAreas makes looking up a category fail.
	projects []usecase.BookkeepingProject
	noAreas  error

	inTx, locked bool
}

func newDesk() *desk {
	return &desk{
		now: time.Date(2026, 12, 25, 9, 30, 0, 0, taipei), terms: map[string][]invoices.Invoice{}, unread: map[string]int{}, pageSize: 150,
		choose: map[string]string{}, silent: map[string]bool{}, declines: map[string]bool{}, refuses: map[string]error{}, inbox: map[string]string{},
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
	f.Status, f.Found, f.Unread, f.Model, f.InputTokens, f.OutputTokens, f.FinishedAt = model.AnalysisDone, r.Found, r.Unread, r.Model, r.InputTokens, r.OutputTokens, &at
	return true, nil
}

func (d *desk) FailFetch(_ context.Context, id uuid.UUID, why model.AnalysisFailure, r repo.InvoiceFetchResult, at time.Time) (bool, error) {
	f := d.pending(id)
	if f == nil {
		return false, nil
	}
	f.Status, f.Failure, f.Found, f.Unread, f.Model, f.InputTokens, f.OutputTokens, f.FinishedAt = model.AnalysisFailed, why, r.Found, r.Unread, r.Model, r.InputTokens, r.OutputTokens, &at
	return true, nil
}

func (d *desk) LastFetch(context.Context) (*model.InvoiceFetch, error) {
	if len(d.fetches) == 0 {
		return nil, nil
	}
	last := d.fetches[len(d.fetches)-1]
	return &last, nil
}

func (d *desk) CountFetchesSince(_ context.Context, since time.Time, scheduled bool) (int, error) {
	n := 0
	for _, f := range d.fetches {
		if !f.RequestedAt.Before(since) && f.Scheduled == scheduled {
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

var errPut = errors.New("the database is gone")

func (d *desk) Put(ctx context.Context, inv model.Invoice) error {
	// As a database does: nothing is stored for one who no longer waits.
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.putsBefore > 0 {
		d.putsBefore--
	} else if d.putFails > 0 {
		d.putFails--
		return errPut
	}
	i := slices.IndexFunc(d.stored, func(s model.Invoice) bool { return s.Term == inv.Term && s.Number == inv.Number })
	switch {
	case i < 0:
		d.stored = append(d.stored, inv)
	case d.stored[i].Skipped == model.InvoiceWaiting:
		// When it was first seen stays.
		inv.FirstSeen = d.stored[i].FirstSeen
		d.stored[i] = inv
	}
	return nil
}

func (d *desk) OfTerm(_ context.Context, term string) (map[string]model.Invoice, error) {
	out := map[string]model.Invoice{}
	for _, s := range d.stored {
		if s.Term == term {
			out[s.Number] = s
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

func (d *desk) StandingFor(_ context.Context, day time.Time, currency string, amount decimal.Decimal) (int, error) {
	n := 0
	for _, s := range d.stored {
		stands := s.Skipped == model.ScanSkippedTwice || (s.Skipped == "" && s.TransactionID == nil)
		if stands && s.Day.Equal(day) && s.Currency == currency && s.Amount.Equal(amount) {
			n++
		}
	}
	return n, nil
}

func (d *desk) Recent(_ context.Context, limit int) ([]repo.RecentInvoice, error) {
	stored := slices.Clone(d.stored)
	sort.SliceStable(stored, func(i, j int) bool { return stored[i].Day.After(stored[j].Day) })
	stored = stored[:min(len(stored), limit)]
	out := make([]repo.RecentInvoice, len(stored))
	for i, s := range stored {
		out[i] = repo.RecentInvoice{Invoice: s}
	}
	return out, nil
}

func (d *desk) AccountsThatPaid(_ context.Context, seller, currency string, _, _ time.Time, _ int) ([]string, error) {
	return d.paid[seller+"/"+currency], nil
}

func (d *desk) LikelyTwice(context.Context, int, decimal.Decimal) (map[uuid.UUID]repo.LikeExpense, error) {
	return nil, nil
}

func (d *desk) Move(_ context.Context, from, to uuid.UUID) error {
	for i, s := range d.stored {
		if s.TransactionID != nil && *s.TransactionID == from {
			d.stored[i].TransactionID = &to
		}
	}
	return nil
}

func (d *desk) List(_ context.Context, term string, page int) (invoices.Page, error) {
	d.listed = append(d.listed, fmt.Sprintf("%s/%d", term, page))
	if d.listFails != nil {
		return invoices.Page{}, d.listFails
	}
	all := d.terms[term]
	pages := max(1, (len(all)+d.pageSize-1)/d.pageSize)
	from := min(len(all), (page-1)*d.pageSize)
	out := invoices.Page{Invoices: all[from:min(len(all), from+d.pageSize)], Pages: pages}
	if page == 1 {
		out.Unread = d.unread[term]
	}
	return out, nil
}

// Ask answers as a model would: for each line of the list, the category of its seller.
func (d *desk) Ask(ctx context.Context, q advisor.Question) (advisor.Answer, error) {
	d.asked = append(d.asked, q)
	if d.fails != nil {
		return advisor.Answer{}, d.fails
	}
	if d.hangsAt == len(d.asked) {
		<-ctx.Done()
		return advisor.Answer{}, ctx.Err()
	}
	if d.busyAt == len(d.asked) {
		return advisor.Answer{}, advisor.ErrBusy
	}
	text := d.text
	if text == "" {
		type entry struct {
			N        int    `json:"n"`
			Category string `json:"category"`
		}
		entries := []entry{}
		_, list, _ := strings.Cut(q.Prompt, "## 發票")
		for _, line := range strings.Split(list, "\n") {
			if fields := strings.Split(line, "｜"); len(fields) == 4 {
				if d.declines[fields[1]] {
					return advisor.Answer{Model: "claude-test", InputTokens: 900, OutputTokens: 5}, advisor.ErrRefused
				}
				var n int
				_, _ = fmt.Sscan(fields[0], &n)
				if !d.silent[fields[1]] {
					entries = append(entries, entry{N: n, Category: d.choose[fields[1]]})
				}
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
		Areas:             []string{"生活", "工作", "拒絕的"},
		Projects:          d.projects,
	}, nil
}

// NoteExpense notes as the ledger does: the words are kept by the key before anything
// else, a key that comes again with other words is refused, and one that noted a
// transaction returns it.
func (d *desk) NoteExpense(_ context.Context, in usecase.NoteExpenseInput) (usecase.NoteOutput, error) {
	if words, kept := d.inbox[in.IdempotencyKey]; kept && words != in.Words {
		return usecase.NoteOutput{}, model.ErrWordsDiffer
	}
	d.inbox[in.IdempotencyKey] = in.Words
	id := uuid.NewSHA1(uuid.Nil, []byte(in.IdempotencyKey))
	if i := slices.IndexFunc(d.there, func(t usecase.NamedTransaction) bool { return t.ID == id }); i >= 0 {
		return usecase.NoteOutput{Transaction: d.there[i]}, nil
	}
	if in.Area == "拒絕的" {
		return usecase.NoteOutput{}, &usecase.UnknownNameError{What: "area", Name: in.Area}
	}
	if err := d.refuses[in.Description]; err != nil {
		return usecase.NoteOutput{}, err
	}
	d.notes = append(d.notes, in)
	noted := usecase.NamedTransaction{
		ID: id, Kind: "expense", Status: "draft", OccurredOn: in.OccurredOn,
		Postings: []usecase.NamedPosting{{Book: "account", Name: in.Account, Currency: in.Currency, Quantity: in.Lines[0].Amount.Neg()}},
	}
	d.there = append(d.there, noted)
	return usecase.NoteOutput{Transaction: noted}, nil
}

// FindTransactions returns the transactions of the days a page at a time, as it is asked.
func (d *desk) FindTransactions(_ context.Context, in usecase.FindTransactionsInput) (usecase.FindTransactionsOutput, error) {
	if in.Category != "" && d.noAreas != nil {
		return usecase.FindTransactionsOutput{}, d.noAreas
	}
	var out []usecase.NamedTransaction
	for _, t := range d.there {
		if !t.OccurredOn.Before(*in.From) && !t.OccurredOn.After(*in.To) && (in.Kind == "" || t.Kind == in.Kind) &&
			(in.Status == "" || t.Status == in.Status) &&
			(in.Category == "" || slices.ContainsFunc(t.Postings, func(p usecase.NamedPosting) bool { return p.Name == in.Category })) {
			out = append(out, t)
		}
	}
	from := min(len(out), in.Offset)
	to := min(len(out), from+in.Limit)
	return usecase.FindTransactionsOutput{Transactions: out[from:to], HasMore: to < len(out)}, nil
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
	if want := "（從發票抓下）BB00000001 2026-11-03 池上 便當 招牌便當、味噌湯 135 TWD"; n.Words != want {
		t.Errorf("the inbox keeps %q, want %q", n.Words, want)
	}

	// The model is told the categories and of each invoice the seller, what was bought and
	// the amount: no number, no day and no account.
	if len(d.asked) > 0 && (d.asked[0].For != model.ModelForInvoices || d.asked[0].Subject != d.fetches[0].ID) {
		t.Errorf("the model is asked for %s of %s", d.asked[0].For, d.asked[0].Subject)
	}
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

func TestADraftChargesTheAccountThatPaidItsSellerBefore(t *testing.T) {
	d := newDesk()
	d.terms["11512"] = []invoices.Invoice{
		issued("BB00000001", time.November, 3, "135", "池上"),
		issued("BB00000002", time.November, 4, "99", "沒去過的店"),
		// An account that cannot pay is passed over for the next.
		issued("BB00000003", time.November, 5, "50", "先房貸的店"),
		issued("BB00000004", time.November, 6, "60", "只有房貸的店"),
		issued("BB00000005", time.November, 7, "70", ""),
	}
	d.choose = map[string]string{"池上": "飲食", "沒去過的店": "飲食", "先房貸的店": "飲食", "只有房貸的店": "飲食", "": "飲食"}
	d.paid = map[string][]string{"池上/TWD": {"現金", "聯邦卡"}, "先房貸的店/TWD": {"房貸", "現金"}, "只有房貸的店/TWD": {"房貸"}, "/TWD": {"現金"}}
	fetched(t, d.service())
	var got []string
	for _, n := range d.notes {
		got = append(got, n.Account)
	}
	if want := []string{"現金", "聯邦卡", "現金", "聯邦卡", "聯邦卡"}; !slices.Equal(got, want) {
		t.Errorf("the drafts charge %v, want %v", got, want)
	}
	// What paid is of this machine: the model is told no account.
	if strings.Contains(d.asked[0].Prompt, "現金") {
		t.Errorf("the model is told an account:\n%s", d.asked[0].Prompt)
	}
}

// The draft of a fetch that stopped before it stored that it noted one is found again by
// its key, though the ledger tells another account by then.
func TestADraftThatIsThereKeepsItsAccountWhenTheGuessIsAnotherByThen(t *testing.T) {
	d := newDesk()
	d.terms["11512"] = []invoices.Invoice{issued("BB00000001", time.November, 3, "135", "池上")}
	d.choose = map[string]string{"池上": "飲食"}
	d.paid = map[string][]string{"池上/TWD": {"現金"}}
	// That its noting is begun is stored; that it is noted is not.
	d.putsBefore, d.putFails = 1, 1
	s := d.service()
	if got := fetched(t, s); got.Last.Status != "failed" {
		t.Fatalf("the fetch is %+v, want a failed one", got.Last)
	}
	d.paid = map[string][]string{"池上/TWD": {"聯邦卡"}}
	got := fetched(t, s)
	if want := []string{"BB00000001: noted in 飲食"}; !reflect.DeepEqual(outcomes(got), want) {
		t.Errorf("the invoices are %v, want %v", outcomes(got), want)
	}
	if len(d.notes) != 1 || len(d.there) != 1 || d.there[0].Postings[0].Name != "現金" {
		t.Errorf("noted %d, and the ledger has %+v, want the one draft of 現金", len(d.notes), d.there)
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
	// Of one the model says that nothing tells its category (it chooses none), and of
	// another it names a category that is none, which is a slip.
	d.choose = map[string]string{"編的店": "寵物", "Anthropic": "個人/服務訂閱", "封存的店": "交通", "壞掉的店": "交通", "歐洲的店": "交通", "贈品店": "交通"}
	d.refuses["封存的店"] = model.ErrArchived
	d.refuses["壞掉的店"] = errors.New("boom")
	// No rate of the day yet for what was paid in dollars.
	d.refuses["Anthropic Claude Pro"] = &usecase.RateUnavailableError{Currency: "USD", Day: date(2026, 12, 1), Err: errors.New("none")}
	s := d.service()
	got := fetched(t, s)
	// What may pass waits: a slip of the model, no rate of the day, and what failed for a
	// reason nobody knows.
	want := []string{
		"DD00000001: amount", "DD00000002: category", "DD00000003: waiting", "DD00000004: currency", "DD00000005: waiting",
		"DD00000006: name", "DD00000007: waiting",
	}
	if !reflect.DeepEqual(outcomes(got), want) {
		t.Errorf("the invoices are %v, want %v", outcomes(got), want)
	}
	if got.Last.Status != "done" || got.Last.Found != 7 {
		t.Errorf("the fetch is %+v", got.Last)
	}
	// What is not noted whatever its category was not sent to the model.
	if prompt := d.asked[0].Prompt; strings.Contains(prompt, "贈品店") || strings.Contains(prompt, "歐洲的店") || !strings.Contains(prompt, "Anthropic｜Claude Pro｜14 USD") {
		t.Errorf("the model is told of what is not noted anyway, or not of what is:\n%s", prompt)
	}

	// The one without a rate is noted by the next fetch once there is one, in the
	// category it waited with. The model is asked again only of the one it slipped on,
	// and this time it does not.
	delete(d.refuses, "Anthropic Claude Pro")
	d.choose["編的店"] = "飲食"
	got = fetched(t, s)
	if got.Last.Found != 0 || !slices.Contains(outcomes(got), "DD00000003: noted in 個人/服務訂閱") || !slices.Contains(outcomes(got), "DD00000005: noted in 飲食") || len(got.Entries) != 7 {
		t.Errorf("the next fetch: %+v, %v", got.Last, outcomes(got))
	}
	if last := d.asked[len(d.asked)-1].Prompt; len(d.asked) != 2 || !strings.Contains(last, "1｜編的店｜｜80 TWD") || strings.Contains(last, "Anthropic") || strings.Contains(last, "不知道的店") || strings.Contains(last, "壞掉的店") {
		t.Errorf("the model was asked %d times, last of:\n%s", len(d.asked), last)
	}
	for _, n := range d.notes {
		if n.Description == "Anthropic Claude Pro" && (n.Currency != "USD" || !n.Lines[0].Amount.Equal(dec("14"))) {
			t.Errorf("what was paid in dollars is noted as %+v", n)
		}
	}

	// What keeps failing is tried however often, for as long as an invoice waits: a few
	// days of it lose nothing.
	for range 10 {
		got = fetched(t, s)
	}
	d.now = d.now.Add(usecase.MaxInvoiceWait - time.Hour)
	if got = fetched(t, s); !slices.Contains(outcomes(got), "DD00000007: waiting") {
		t.Errorf("before it waited as long as one does: %v", outcomes(got))
	}
	// Then it is left, with why, and tried no more.
	d.now = d.now.Add(time.Hour)
	if got = fetched(t, s); !slices.Contains(outcomes(got), "DD00000007: other") || len(d.asked) != 2 {
		t.Errorf("after it waited as long as one does: %v, asked %d times", outcomes(got), len(d.asked))
	}
	delete(d.refuses, "壞掉的店")
	if got = fetched(t, s); !slices.Contains(outcomes(got), "DD00000007: other") {
		t.Errorf("after it was left: %v", outcomes(got))
	}
}

// The model says nothing of an invoice, declines a list it is in, or answers what cannot
// be read: that invoice waits and is asked of again, and the others are noted.
func TestAnInvoiceTheModelDoesNotAnswerDoesNotKeepTheOthersBack(t *testing.T) {
	d := newDesk()
	for i := range 9 {
		d.terms["11512"] = append(d.terms["11512"], issued(fmt.Sprintf("JJ%08d", i), time.December, 1+i, fmt.Sprint(100+i), fmt.Sprintf("店%d", i)))
		d.choose[fmt.Sprintf("店%d", i)] = "飲食"
	}
	d.silent["店2"] = true
	d.declines["店6"] = true
	s := d.service()
	got := fetched(t, s)
	noted, waiting := 0, []string{}
	for _, e := range got.Entries {
		switch {
		case e.TransactionID != nil:
			noted++
		case e.Skipped == "waiting":
			waiting = append(waiting, e.Number)
		}
	}
	sort.Strings(waiting)
	if got.Last.Status != "done" || noted != 7 || !reflect.DeepEqual(waiting, []string{"JJ00000002", "JJ00000006"}) {
		t.Fatalf("the fetch is %+v with %d noted and %v waiting, want 7 and the two", got.Last, noted, waiting)
	}
	// The list was asked of in halves until the one that is declined was alone.
	if len(d.asked) < 4 || len(d.asked) > 9 {
		t.Errorf("the model was asked %d times", len(d.asked))
	}

	// Asked again, of the two alone, it answers one.
	d.silent = map[string]bool{}
	before := len(d.asked)
	got = fetched(t, s)
	last := d.asked[len(d.asked)-1].Prompt
	if !slices.Contains(outcomes(got), "JJ00000002: noted in 飲食") || !slices.Contains(outcomes(got), "JJ00000006: waiting") || len(d.asked) == before || strings.Contains(last, "店0") {
		t.Errorf("the next fetch: %v, asked\n%s", outcomes(got), last)
	}
	// Of the other alone it declines again. That is of the invoice, which it declined
	// before, and not a model that is out: the fetch is done, and the invoice waits on.
	if got = fetched(t, s); got.Last.Status != "done" || !slices.Contains(outcomes(got), "JJ00000006: waiting") {
		t.Errorf("a fetch in which only what was declined before is declined: %+v, %v", got.Last, outcomes(got))
	}
	// It is asked of for as long as an invoice waits, and then told as one whose
	// category nothing tells, and asked of no more.
	d.now = d.now.Add(usecase.MaxInvoiceWait)
	if got = fetched(t, s); !slices.Contains(outcomes(got), "JJ00000006: category") {
		t.Errorf("after it waited as long as one does: %v", outcomes(got))
	}
	before = len(d.asked)
	if fetched(t, s); len(d.asked) != before {
		t.Error("the model is asked of an invoice that was left")
	}
}

// A model that is out for some days, answering nothing that can be read, is not asked
// without end in a fetch, each fetch says that it failed, and nothing is lost by it: once
// it answers again, every invoice is noted.
func TestAModelThatIsOutForDaysLosesNothing(t *testing.T) {
	d := newDesk()
	for i := range 120 {
		d.terms["11512"] = append(d.terms["11512"], issued(fmt.Sprintf("KK%08d", i), time.November, 1+i%28, fmt.Sprint(100+i), "店"))
	}
	d.choose = map[string]string{"店": "飲食"}
	d.text = "好的，以下是分類"
	s := d.service()
	got := fetched(t, s)
	if got.Last.Status != "failed" || got.Last.Failure != "unread" || len(d.asked) != 3+moreAsks || len(d.notes) != 0 {
		t.Fatalf("a model that cannot be read: %+v, asked %d times, want %d", got.Last, len(d.asked), 3+moreAsks)
	}
	// Those it was not asked of, having been asked as often as a fetch asks, are not
	// stored as tried: they are as new.
	if len(got.Entries) == 0 || len(got.Entries) >= 120 {
		t.Errorf("%d invoices are stored as waiting, want those that were asked of alone and not the rest", len(got.Entries))
	}
	for range 9 {
		d.now = d.now.Add(6 * time.Hour)
		if got = fetched(t, s); got.Last.Failure != "unread" {
			t.Fatalf("while it is out: %+v", got.Last)
		}
	}
	d.text = ""
	got = fetched(t, s)
	if got.Last.Status != "done" || len(d.notes) != 120 {
		t.Errorf("once it answers again: %+v, %d drafts, want all 120", got.Last, len(d.notes))
	}
}

// The model declines a list, answers the first half of it, and at the second is busy, or
// does not answer for as long as asking may take: what it chose by then is noted before
// the fetch stops, and the next goes on with the rest.
func TestWhatTheModelChoseBeforeItFailedIsNoted(t *testing.T) {
	for name, fail := range map[string]func(*desk){
		"busy":               func(d *desk) { d.busyAt = 3 },
		"asked for too long": func(d *desk) { d.hangsAt = 3 },
	} {
		d := newDesk()
		for i := range 4 {
			d.terms["11512"] = append(d.terms["11512"], issued(fmt.Sprintf("PP%08d", i), time.December, 1+i, fmt.Sprint(100+i), fmt.Sprintf("店%d", i)))
			d.choose[fmt.Sprintf("店%d", i)] = "飲食"
		}
		d.declines["店3"] = true
		fail(d)
		s := d.service()
		s.askTime = 30 * time.Millisecond
		got := fetched(t, s)
		if got.Last.Status != "failed" || got.Last.Failure != "busy" || len(d.asked) != 3 {
			t.Fatalf("%s at the second half: %+v, asked %d times", name, got.Last, len(d.asked))
		}
		if want := []string{"PP00000000: noted in 飲食", "PP00000001: noted in 飲食"}; !reflect.DeepEqual(outcomes(got), want) {
			t.Errorf("what was chosen before it was %s: %v, want %v", name, outcomes(got), want)
		}
	}

	d := newDesk()
	for i := range 4 {
		d.terms["11512"] = append(d.terms["11512"], issued(fmt.Sprintf("PP%08d", i), time.December, 1+i, fmt.Sprint(100+i), fmt.Sprintf("店%d", i)))
		d.choose[fmt.Sprintf("店%d", i)] = "飲食"
	}
	d.declines["店3"] = true
	d.busyAt = 3
	s := d.service()
	fetched(t, s)
	d.busyAt = 0
	got := fetched(t, s)
	if want := []string{"PP00000000: noted in 飲食", "PP00000001: noted in 飲食", "PP00000002: noted in 飲食", "PP00000003: waiting"}; !reflect.DeepEqual(outcomes(got), want) {
		t.Errorf("the next fetch: %v, want %v", outcomes(got), want)
	}
}

// Invoices that the model declines, issued before many it would answer, do not use up what
// a fetch may ask before the others are asked of: those it did not answer before are asked
// of last.
func TestWhatTheModelDoesNotAnswerIsAskedOfLast(t *testing.T) {
	d := newDesk()
	for i := range 8 {
		d.terms["11512"] = append(d.terms["11512"], issued(fmt.Sprintf("RR%08d", i), time.November, 1, fmt.Sprint(100+i), fmt.Sprintf("壞店%d", i)))
		d.declines[fmt.Sprintf("壞店%d", i)] = true
	}
	for i := range 45 {
		d.terms["11512"] = append(d.terms["11512"], issued(fmt.Sprintf("SS%08d", i), time.November, 2+i%20, fmt.Sprint(500+i), "好店"))
	}
	d.choose = map[string]string{"好店": "飲食"}
	s := d.service()
	for range 4 {
		d.now = d.now.Add(6 * time.Hour)
		fetched(t, s)
	}
	if len(d.notes) != 45 {
		t.Errorf("after four fetches %d of the 45 the model answers are noted", len(d.notes))
	}
}

// An invoice that cannot be read among others that can is left out and counted; a source
// of which no invoice at all can be read writes them another way now, and the fetch fails.
func TestInvoicesThatCannotBeReadAreCountedAndNoneAtAllIsAFailure(t *testing.T) {
	d := newDesk()
	d.unread["11512"] = 2
	got := fetched(t, d.service())
	if got.Last.Status != "failed" || got.Last.Failure != "invoices" || got.Last.Unread != 2 {
		t.Errorf("a source of which nothing can be read: %+v", got.Last)
	}

	// One that cannot be read, alone in its term, beside a term that can be read.
	d = newDesk()
	d.unread["11512"] = 1
	d.terms["11510"] = []invoices.Invoice{issued("TT00000001", time.October, 20, "50", "早餐店")}
	d.choose = map[string]string{"早餐店": "飲食"}
	s := d.service()
	s.settings.Since = date(2026, 10, 1)
	got = fetched(t, s)
	if got.Last.Status != "done" || got.Last.Unread != 1 || got.Last.Found != 1 || len(d.notes) != 1 {
		t.Errorf("one that cannot be read beside one that can: %+v, %d drafts", got.Last, len(d.notes))
	}
	// And so when all that can be read were dealt with before.
	if got = fetched(t, s); got.Last.Status != "done" || got.Last.Unread != 1 || got.Last.Found != 0 {
		t.Errorf("fetched again: %+v", got.Last)
	}
}

// An invoice whose noting was begun is noted as it was stored then: what the source says of
// it since, as more of what was bought, changes nothing, and the inbox, which holds the
// words of the first time by its key, takes it. One that the source has no longer is noted
// all the same; one that only waited for the model is left once it waited long enough.
func TestAnInvoiceWhoseNotingWasBegunIsNotedAsItWasThen(t *testing.T) {
	d := newDesk()
	usd := issued("QQ00000001", time.December, 1, "14", "Anthropic")
	usd.Currency = "USD"
	gone := issued("QQ00000002", time.December, 2, "20", "Gone Inc")
	gone.Currency = "USD"
	silent := issued("QQ00000003", time.December, 3, "30", "不回答的店")
	d.terms["11512"] = []invoices.Invoice{usd, gone, silent}
	d.choose = map[string]string{"Anthropic": "個人/服務訂閱", "Gone Inc": "個人/服務訂閱"}
	d.silent["不回答的店"] = true
	noRate := &usecase.RateUnavailableError{Currency: "USD", Day: date(2026, 12, 1), Err: errors.New("none")}
	d.refuses["Anthropic"], d.refuses["Gone Inc"] = noRate, noRate
	s := d.service()
	if got, want := outcomes(fetched(t, s)), []string{"QQ00000001: waiting", "QQ00000002: waiting", "QQ00000003: waiting"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the invoices are %v, want %v", got, want)
	}

	// The source now names what was bought of the first, and has the others no longer.
	usd.Items = []string{"Claude Pro"}
	d.terms["11512"] = []invoices.Invoice{usd}
	d.refuses = map[string]error{}
	got := fetched(t, s)
	if want := []string{"QQ00000001: noted in 個人/服務訂閱", "QQ00000002: noted in 個人/服務訂閱", "QQ00000003: waiting"}; !reflect.DeepEqual(outcomes(got), want) {
		t.Fatalf("the next fetch: %v, want %v", outcomes(got), want)
	}
	if len(d.notes) != 2 || d.notes[0].Description != "Anthropic" || d.notes[1].Description != "Gone Inc" || !d.notes[1].Lines[0].Amount.Equal(dec("20")) || d.notes[1].Currency != "USD" || !d.notes[1].OccurredOn.Equal(date(2026, 12, 2)) {
		t.Errorf("noted as %+v", d.notes)
	}
	d.now = d.now.Add(usecase.MaxInvoiceWait)
	if got = fetched(t, s); !slices.Contains(outcomes(got), "QQ00000003: other") {
		t.Errorf("one that the source has no longer, after it waited as long as one does: %v", outcomes(got))
	}
}

// A draft of an invoice that the owner changes becomes another transaction, and one he
// discards is gone. Either way the invoice stands for it: a later invoice of the same day
// and amount is not told as there by the transaction that came of the change.
func TestALaterInvoiceLikeOneWhoseDraftWasChangedIsStillNoted(t *testing.T) {
	d := newDesk()
	d.terms["11512"] = []invoices.Invoice{issued("LL00000001", time.November, 20, "60", "咖啡店", "拿鐵")}
	d.choose = map[string]string{"咖啡店": "飲食"}
	s := d.service()
	fetched(t, s)
	// The owner changes the account of the draft: it is noted anew, and the old one is gone.
	if len(d.there) != 1 || d.stored[0].TransactionID == nil {
		t.Fatalf("the first invoice is not a draft: %+v", d.stored)
	}
	d.there = []usecase.NamedTransaction{spent(date(2026, 11, 20), "現金", "60")}
	d.stored[0].TransactionID = nil

	d.terms["11512"] = append(d.terms["11512"], issued("LL00000002", time.November, 20, "60", "咖啡店", "美式"))
	if got, want := outcomes(fetched(t, s)), []string{"LL00000001: ", "LL00000002: noted in 飲食"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the invoices are %v, want %v", got, want)
	}
}

// The program stops after a draft was noted and before that was stored. The next fetch
// finds the draft by the key of the invoice, and compares nothing with it: neither the
// invoice itself nor another like it is told as there already.
func TestAnInvoiceWhoseNotingWasCutShortIsNotToldAsThereAlready(t *testing.T) {
	d := newDesk()
	d.terms["11512"] = []invoices.Invoice{issued("MM00000002", time.November, 20, "60", "咖啡店", "拿鐵")}
	d.choose = map[string]string{"咖啡店": "飲食"}
	s := d.service()
	// That its noting is begun is stored; that it is noted is not.
	d.putsBefore, d.putFails = 1, 1
	got := fetched(t, s)
	if got.Last.Status != "failed" || got.Last.Failure != "other" || len(d.notes) != 1 || !reflect.DeepEqual(outcomes(got), []string{"MM00000002: waiting"}) {
		t.Fatalf("cut short: %+v, %d drafts, %v", got.Last, len(d.notes), outcomes(got))
	}
	// One like it, issued earlier, comes in late.
	early := issued("MM00000001", time.November, 20, "60", "咖啡店", "美式")
	early.At = early.At.Add(-time.Hour)
	d.terms["11512"] = append(d.terms["11512"], early)
	got = fetched(t, s)
	if want := []string{"MM00000001: noted in 飲食", "MM00000002: noted in 飲食"}; !reflect.DeepEqual(outcomes(got), want) || len(d.notes) != 2 || len(d.there) != 2 {
		t.Errorf("the next fetch: %v with %d drafts, want %v", outcomes(got), len(d.there), want)
	}
	// The model was not asked of the one that was begun again.
	if last := d.asked[len(d.asked)-1].Prompt; strings.Contains(last, "拿鐵") {
		t.Errorf("the model is asked again of an invoice whose noting was begun:\n%s", last)
	}
}

// The day of an invoice is the day it was where the owner is, whatever zone the source
// writes its time in; and an expense like it is found on any page of the day's.
func TestTheDayOfAnInvoiceIsTheOwnersAndEveryExpenseOfItIsLookedAt(t *testing.T) {
	d := newDesk()
	late := issued("NN00000001", time.November, 20, "60", "咖啡店")
	// Half past five in the afternoon in UTC is half past one the next morning in Taipei.
	late.At = time.Date(2026, 11, 20, 17, 30, 0, 0, time.UTC)
	d.terms["11512"] = []invoices.Invoice{late}
	d.choose = map[string]string{"咖啡店": "飲食"}
	// More expenses of that day than one page has, the one like the invoice last.
	for i := range usecase.MaxListLimit + 5 {
		d.there = append(d.there, spent(date(2026, 11, 21), "現金", fmt.Sprint(1000+i)))
	}
	d.there = append(d.there, spent(date(2026, 11, 21), "現金", "60"))
	got := fetched(t, d.service())
	if len(got.Entries) != 1 || !got.Entries[0].Day.Equal(date(2026, 11, 21)) || got.Entries[0].Skipped != "twice" {
		t.Errorf("the invoice is %+v, want one of 2026-11-21 that is there already", got.Entries)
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
		// A wait for the invoices that ran out is of them, not of a model that is busy.
		"the invoices do not come in time": {func(d *desk) { d.listFails = fmt.Errorf("ask: %w", context.DeadlineExceeded) }, "invoices", 0},
		// A model that tells nothing of the one invoice it is asked of is said to have failed.
		"the answer is cut short": {func(d *desk) { d.cut = true }, "unread", 0},
		"the answer is no JSON":   {func(d *desk) { d.text = "好的，以下是分類" }, "unread", 0},
		"the model declines":      {func(d *desk) { d.fails = advisor.ErrRefused }, "refused", 0},
	} {
		d := newDesk()
		d.terms["11512"] = []invoices.Invoice{issued("EE00000001", time.December, 1, "50", "早餐店")}
		d.choose = map[string]string{"早餐店": "飲食"}
		tt.set(d)
		got := fetched(t, d.service())
		if got.Last.Status != "failed" || got.Last.Failure != tt.want || len(d.notes) != tt.noted {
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
	first, err := s.FetchInvoices(t.Context(), usecase.FetchInvoicesInput{Actor: "schedule", Scheduled: true})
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
	// The owner and the clock have a day's fetches each: neither uses up the other's.
	byTheClock := usecase.FetchInvoicesInput{Actor: "schedule", Scheduled: true}
	for i := range usecase.MaxInvoiceFetchesADay {
		if out, err := s.FetchInvoices(t.Context(), usecase.FetchInvoicesInput{Actor: "max@example.com"}); err != nil || out.Already {
			t.Fatalf("fetch %d of the owner's day: %+v, %v", i+1, out, err)
		}
	}
	if _, err := s.FetchInvoices(t.Context(), usecase.FetchInvoicesInput{Actor: "max@example.com"}); !errors.Is(err, model.ErrInvoiceFetchLimit) {
		t.Errorf("one more than the owner may have in a day: %v, want ErrInvoiceFetchLimit", err)
	}
	// The one that was pending this morning was the clock's first.
	for i := 1; i < usecase.MaxScheduledInvoiceFetchesADay; i++ {
		if out, err := s.FetchInvoices(t.Context(), byTheClock); err != nil || out.Already {
			t.Fatalf("fetch %d of the clock's day: %+v, %v", i+1, out, err)
		}
	}
	if _, err := s.FetchInvoices(t.Context(), byTheClock); !errors.Is(err, model.ErrInvoiceFetchLimit) {
		t.Errorf("one more than the clock may have in a day: %v, want ErrInvoiceFetchLimit", err)
	}
	d.now = d.now.AddDate(0, 0, 1)
	for _, in := range []usecase.FetchInvoicesInput{{Actor: "max@example.com"}, byTheClock} {
		if _, err := s.FetchInvoices(t.Context(), in); err != nil {
			t.Errorf("the next day, by %s: %v", in.Actor, err)
		}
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

// An expense counts in the budget of an area only when it has one: a draft has that of most
// of the last of its category, and is noted without when there is none to be had.
func TestADraftHasTheAreaOfWhatItsCategoryWasBefore(t *testing.T) {
	lunch := func(area string) usecase.NamedTransaction {
		out := spent(date(2026, 10, 1), "現金", "1")
		out.Area = area
		out.Postings = append(out.Postings, usecase.NamedPosting{Book: "expense", Name: "飲食/午餐"})
		return out
	}
	from, to := date(2026, 12, 20), date(2026, 12, 21)
	trip := []usecase.BookkeepingProject{{Name: "東京行", ActiveFrom: &from, ActiveTo: &to, DefaultArea: "工作"}}
	for name, c := range map[string]struct {
		past     []usecase.NamedTransaction
		projects []usecase.BookkeepingProject
		noAreas  error
		want     []string
	}{
		"most of them":              {past: []usecase.NamedTransaction{lunch("生活"), lunch("工作"), lunch("生活")}, want: []string{"生活", "生活"}},
		"none":                      {want: []string{"", ""}},
		"a day of a project":        {past: []usecase.NamedTransaction{lunch("生活")}, projects: trip, want: []string{"", "生活"}},
		"an area that is refused":   {past: []usecase.NamedTransaction{lunch("拒絕的")}, want: []string{"", ""}},
		"one that is not found out": {past: []usecase.NamedTransaction{lunch("生活")}, noAreas: errors.New("no answer"), want: []string{"", ""}},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk()
			d.there, d.projects, d.noAreas = c.past, c.projects, c.noAreas
			d.terms["11512"] = []invoices.Invoice{issued("AA1", 12, 20, "90", "麵店"), issued("AA2", 12, 22, "95", "飯館")}
			d.choose = map[string]string{"麵店": "飲食/午餐", "飯館": "飲食/午餐"}
			fetched(t, d.service())
			var got []string
			for _, n := range d.notes {
				got = append(got, n.Area)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("the drafts have the areas %q, want %q", got, c.want)
			}
		})
	}
}

// What the model declined to answer took something too, and is in what the fetch took.
func TestWhatADeclinedAnswerTookCounts(t *testing.T) {
	d := newDesk()
	d.terms["11512"] = []invoices.Invoice{issued("AA1", 12, 20, "90", "不答的店")}
	d.declines = map[string]bool{"不答的店": true}
	fetched(t, d.service())
	if f := d.fetches[0]; len(d.asked) != 1 || f.Model != "claude-test" || f.InputTokens != 900 || f.OutputTokens != 5 {
		t.Errorf("asked %d times, the fetch took %d and %d of %q", len(d.asked), f.InputTokens, f.OutputTokens, f.Model)
	}
}
