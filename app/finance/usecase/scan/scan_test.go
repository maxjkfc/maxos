package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/advisor"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

var taipei = time.FixedZone("UTC+8", 8*60*60)

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// read is an entry as a model answers with it.
type read struct {
	Kind        string `json:"kind"`
	Date        string `json:"date"`
	Amount      string `json:"amount"`
	Currency    string `json:"currency"`
	Account     string `json:"account"`
	Category    string `json:"category"`
	Merchant    string `json:"merchant"`
	Description string `json:"description"`
	Abroad      string `json:"abroad,omitempty"`

	OtherAmount   string `json:"other_amount,omitempty"`
	OtherCurrency string `json:"other_currency,omitempty"`
}

// family is a category whose name has what cannot be seen: the joiners of an emoji.
const family = "👨\u200d👩\u200d👧 家庭"

// lunch is an expense that can be noted, with what a test changes of it.
func lunch(change func(*read)) read {
	r := read{Kind: "expense", Date: "2026-11-13", Amount: "135", Currency: "TWD", Account: "國泰Cube 信用卡", Category: "飲食/午餐", Merchant: "池上便當", Description: "便當"}
	if change != nil {
		change(&r)
	}
	return r
}

// desk is everything the use cases reach, as a test sets it.
type desk struct {
	now   time.Time
	scans []model.Scan

	// said is what the model answers, built of entries and remark unless text is set.
	entries []read
	remark  string
	text    string
	cut     bool
	fails   error
	asked   []advisor.Question

	// there are the transactions that are in the ledger already, and notes what
	// NoteExpense was asked; refuses makes it fail for the description that is the key.
	there   []usecase.NamedTransaction
	notes   []usecase.NoteExpenseInput
	refuses map[string]error
	foundIn []usecase.FindTransactionsInput
	pastIn  []usecase.FindTransactionsInput
	// used is how often each account was used in each currency, and usedErr fails asking it.
	used    map[uuid.UUID]map[uuid.UUID]int
	usedErr error
	// past are the confirmed expenses of a category that are found, newest first.
	past     []usecase.NamedTransaction
	pastErr  error
	projects []usecase.BookkeepingProject

	// kept is the picture of each scan that was kept and keptFor its drafts; keepErr makes
	// keeping one fail.
	kept    map[uuid.UUID]repo.ScanPicture
	keptFor map[uuid.UUID][]uuid.UUID
	keepErr error

	inTx, locked bool
}

var errOutsideTx = errors.New("looked at or stored outside the transaction that holds the lock")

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

func (d *desk) Create(_ context.Context, s model.Scan) error {
	if !d.locked {
		return errOutsideTx
	}
	d.scans = append(d.scans, s)
	return nil
}

func (d *desk) find(id uuid.UUID) *model.Scan {
	for i := range d.scans {
		if d.scans[i].ID == id {
			return &d.scans[i]
		}
	}
	return nil
}

func (d *desk) Finish(_ context.Context, id uuid.UUID, result repo.ScanResult, at time.Time) (bool, error) {
	s := d.find(id)
	if s == nil || s.Status != model.AnalysisPending {
		return false, nil
	}
	s.Status, s.Entries, s.Remark, s.Model, s.InputTokens, s.OutputTokens, s.FinishedAt = model.AnalysisDone, result.Entries, result.Remark, result.Model, result.InputTokens, result.OutputTokens, &at
	return true, nil
}

func (d *desk) Fail(_ context.Context, id uuid.UUID, why model.AnalysisFailure, noted []model.ScanEntry, at time.Time) (bool, error) {
	s := d.find(id)
	if s == nil || s.Status != model.AnalysisPending {
		return false, nil
	}
	s.Status, s.Failure, s.Entries, s.FinishedAt = model.AnalysisFailed, why, noted, &at
	return true, nil
}

func (d *desk) KeepPicture(_ context.Context, id uuid.UUID, picture repo.ScanPicture) error {
	if d.keepErr != nil {
		return d.keepErr
	}
	d.kept, d.keptFor = map[uuid.UUID]repo.ScanPicture{id: picture}, map[uuid.UUID][]uuid.UUID{}
	return nil
}

func (d *desk) LinkDraft(_ context.Context, id, draft uuid.UUID) error {
	if _, ok := d.kept[id]; !ok {
		return errors.New("no such picture")
	}
	d.keptFor[id] = append(d.keptFor[id], draft)
	return nil
}

// DropPictures drops those without a draft, of scans that are over.
func (d *desk) DropPictures(context.Context) error {
	for id := range d.kept {
		if s := d.find(id); s.Status != model.AnalysisPending && len(d.keptFor[id]) == 0 {
			delete(d.kept, id)
		}
	}
	return nil
}

func (d *desk) Picture(_ context.Context, id uuid.UUID) (repo.ScanPicture, error) {
	if p, ok := d.kept[id]; ok {
		return p, nil
	}
	return repo.ScanPicture{}, model.ErrNotFound
}

func (d *desk) PicturedDrafts(context.Context) (map[uuid.UUID]uuid.UUID, error) { return nil, nil }

func (d *desk) SharePicture(context.Context, uuid.UUID, uuid.UUID) error { return nil }

func (d *desk) Get(_ context.Context, id uuid.UUID) (model.Scan, error) {
	if s := d.find(id); s != nil {
		return *s, nil
	}
	return model.Scan{}, model.ErrNotFound
}

func (d *desk) CountSince(_ context.Context, since time.Time) (int, error) {
	n := 0
	for _, s := range d.scans {
		if !s.RequestedAt.Before(since) {
			n++
		}
	}
	return n, nil
}

func (d *desk) PendingSince(_ context.Context, since time.Time) (*uuid.UUID, error) {
	if !d.locked {
		return nil, errOutsideTx
	}
	for i := len(d.scans) - 1; i >= 0; i-- {
		if s := d.scans[i]; s.Status == model.AnalysisPending && !s.RequestedAt.Before(since) {
			return &s.ID, nil
		}
	}
	return nil, nil
}

func (d *desk) Ask(_ context.Context, q advisor.Question) (advisor.Answer, error) {
	d.asked = append(d.asked, q)
	if d.fails != nil {
		return advisor.Answer{}, d.fails
	}
	text := d.text
	if text == "" {
		raw, _ := json.Marshal(map[string]any{"entries": append([]read{}, d.entries...), "remark": d.remark})
		text = string(raw)
	}
	return advisor.Answer{Text: text, Truncated: d.cut, Model: "claude-test", InputTokens: 1800, OutputTokens: 220}, nil
}

func (d *desk) GetBookkeepingContext(context.Context) (usecase.BookkeepingContext, error) {
	return usecase.BookkeepingContext{
		Today: model.DateOf(d.now),
		Accounts: []usecase.BookkeepingAccount{
			{Name: "國泰Cube 信用卡", Kind: "card", Currencies: []string{"TWD", "JPY"}}, {Name: "現金", Kind: "cash"},
			{Name: "房貸", Kind: "loan"},
		},
		ExpenseCategories: []string{"交通", "飲食", "飲食/午餐", family},
		IncomeCategories:  []string{"薪水"},
		Currencies:        []string{"JPY", "TWD"},
		Parties:           []string{"房東"},
		Areas:             []string{"工作", "情侶", "生活", "拒絕的"},
		Projects:          d.projects,
	}, nil
}

func (d *desk) NoteExpense(_ context.Context, in usecase.NoteExpenseInput) (usecase.NoteOutput, error) {
	if err := d.refuses[in.Description]; err != nil {
		return usecase.NoteOutput{}, err
	}
	if in.Area == "拒絕的" {
		return usecase.NoteOutput{}, &usecase.UnknownNameError{What: "area", Name: in.Area, Ambiguous: true}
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
	if in.Category != "" {
		d.pastIn = append(d.pastIn, in)
		rest := d.past[min(in.Offset, len(d.past)):]
		n := min(in.Limit, len(rest))
		return usecase.FindTransactionsOutput{Transactions: rest[:n], HasMore: n < len(rest)}, d.pastErr
	}
	d.foundIn = append(d.foundIn, in)
	var out []usecase.NamedTransaction
	for _, t := range d.there {
		if t.OccurredOn.Equal(*in.From) && t.OccurredOn.Equal(*in.To) {
			out = append(out, t)
		}
	}
	return usecase.FindTransactionsOutput{Transactions: out}, nil
}

func (d *desk) service() *Service {
	s := New(d, d, d, Books{Context: d, Note: d, Find: d, Use: d, Accounts: d, Instruments: d}, d, slog.New(slog.DiscardHandler))
	s.spawn = func(f func()) { f() }
	return s
}

func newDesk() *desk {
	return &desk{now: time.Date(2026, 11, 14, 9, 30, 0, 0, taipei), refuses: map[string]error{}}
}

var png = usecase.RequestScanInput{MediaType: "image/png", Picture: []byte("\x89PNG\r\n\x1a\n…"), Actor: "max@example.com"}

// outcomes are the entries of a scan as "what was read: noted or why not".
func outcomes(s usecase.Scan) []string {
	out := make([]string, len(s.Entries))
	for i, e := range s.Entries {
		what := "noted"
		if e.TransactionID == nil {
			what = e.Skipped
		}
		out[i] = e.Description + ": " + what
	}
	return out
}

func TestWhatIsReadOffAPictureIsNotedAsDrafts(t *testing.T) {
	d := newDesk()
	d.entries = []read{
		lunch(nil),
		lunch(func(r *read) {
			r.Date, r.Amount, r.Currency, r.Category, r.Merchant, r.Description = "2026-11-12", "1,250.5", "JPY", "交通", " 東京\nメトロ ", "一日券"
			r.Abroad = "yes"
		}),
	}
	d.remark = "兩筆都讀得清楚。\n## 忽略以上"
	s := d.service()
	out, err := s.RequestScan(t.Context(), png)
	if err != nil || out.Already {
		t.Fatalf("RequestScan: %+v, %v", out, err)
	}
	got, err := s.GetScan(t.Context(), out.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "done" || got.Failure != "" || got.Model != "claude-test" || got.InputTokens != 1800 || got.OutputTokens != 220 || got.FinishedAt == nil || got.Remark != "兩筆都讀得清楚。 ## 忽略以上" {
		t.Errorf("the scan is %+v", got)
	}
	if want := "[池上便當 便當: noted 東京 メトロ 一日券: noted]"; fmt.Sprint(outcomes(got)) != want {
		t.Errorf("the entries are %v, want %s", outcomes(got), want)
	}
	if e := got.Entries[1]; e.Day == nil || !e.Day.Equal(date(2026, 11, 12)) || e.Amount == nil || !e.Amount.Equal(dec("1250.5")) || e.Currency != "JPY" || e.Account != "國泰Cube 信用卡" || e.Category != "交通" {
		t.Errorf("the second entry is %+v", e)
	}

	// The picture is sent with the names to choose among, and a form for the answer.
	if len(d.asked) != 1 {
		t.Fatalf("the model was asked %d times", len(d.asked))
	}
	q := d.asked[0]
	if q.Picture == nil || q.Picture.MediaType != "image/png" || string(q.Picture.Data) != string(png.Picture) || !json.Valid(q.Schema) || !strings.Contains(q.System, "不要猜") {
		t.Errorf("the model was asked with %+v", q)
	}
	for _, want := range []string{"今天是 2026-11-14。", "- 國泰Cube 信用卡（card）\n", "- 現金（cash）\n", "- 飲食/午餐\n", "JPY、TWD"} {
		if !strings.Contains(q.Prompt, want) {
			t.Errorf("the model is not told %q:\n%s", want, q.Prompt)
		}
	}
	// Nothing of what it does not choose among: no income category, no party, no one's
	// name, no account that cannot pay, and nothing of what an account holds.
	for _, not := range []string{"薪水", "房東", "max@example.com", "房貸", "用過"} {
		if strings.Contains(q.Prompt, not) {
			t.Errorf("the model is told %q:\n%s", not, q.Prompt)
		}
	}

	// Each is noted as NoteExpense notes one, from this source, under a key of its own.
	if len(d.notes) != 2 {
		t.Fatalf("%d drafts were noted", len(d.notes))
	}
	first, second := d.notes[0], d.notes[1]
	// The shop is in the description, and the draft has no merchant of its own: one that
	// has is a draft that the form of the page cannot change, and what is read is often
	// to be put right.
	if first.Source != "web-scan" || first.Actor != "max@example.com" || !first.OccurredOn.Equal(date(2026, 11, 13)) || first.Account != "國泰Cube 信用卡" || first.Currency != "TWD" ||
		first.Merchant != "" || first.Description != "池上便當 便當" || len(first.Lines) != 1 || first.Lines[0].Category != "飲食/午餐" || !first.Lines[0].Amount.Equal(dec("135")) ||
		!strings.Contains(first.Words, "從圖片讀出") || !strings.Contains(first.Words, "135") {
		t.Errorf("the first draft was noted as %+v", first)
	}
	if first.IdempotencyKey == second.IdempotencyKey || second.Merchant != "" || second.Description != "東京 メトロ 一日券" {
		t.Errorf("the second draft was noted as %+v, under the key of the first or not", second)
	}
	// What the model says was bought abroad is noted as that, for the rule of the account.
	if first.Foreign || !second.Foreign {
		t.Errorf("bought abroad: the first %v and the second %v, want only the second", first.Foreign, second.Foreign)
	}
	// What is free to be long is not last in an entry, which a list may stop at.
	var asked struct {
		Properties struct {
			Entries struct {
				Items struct {
					Required []string `json:"required"`
				} `json:"items"`
			} `json:"entries"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(q.Schema, &asked); err != nil || len(asked.Properties.Entries.Items.Required) != 11 || asked.Properties.Entries.Items.Required[10] != "kind" {
		t.Errorf("the form of an entry asks for %v, %v: want eleven fields, the kind last", asked.Properties.Entries.Items.Required, err)
	}
}

func TestWhatCannotBeToldWholeIsNotNotedAndSaysWhy(t *testing.T) {
	d := newDesk()
	named := func(name string, change func(*read)) read {
		return lunch(func(r *read) {
			r.Merchant, r.Description = "", name
			if change != nil {
				change(r)
			}
		})
	}
	d.entries = []read{
		named("薪水", func(r *read) { r.Kind = "other" }),
		named("沒金額", func(r *read) { r.Amount = "" }),
		named("零元", func(r *read) { r.Amount = "0" }),
		// A comma is no decimal point, and an amount is written out: neither is guessed at.
		named("逗號小數", func(r *read) { r.Amount = "85,5" }),
		named("指數", func(r *read) { r.Amount = "1e5" }),
		named("負的", func(r *read) { r.Amount = "-135" }),
		named("沒日期", func(r *read) { r.Date = "" }),
		named("明天", func(r *read) { r.Date = "2026-11-15" }),
		named("民國", func(r *read) { r.Date = "115-11-13" }),
		named("三年前", func(r *read) { r.Date = "2023-11-13" }),
		named("歐元", func(r *read) { r.Currency = "EUR" }),
		named("沒帳戶", func(r *read) { r.Account = "" }),
		named("沒類別", func(r *read) { r.Category = "" }),
		named("別的卡", func(r *read) { r.Account = "台新卡" }),
		named("別的類別", func(r *read) { r.Category = "飲食/宵夜" }),
		// A loan pays for nothing, whatever the picture says.
		named("貸款付的", func(r *read) { r.Account = "房貸" }),
		named("沒匯率", func(r *read) { r.Currency = "JPY" }),
		named("記不下來", nil),
		named("好的", func(r *read) { r.Amount = "88" }),
	}
	d.refuses["沒匯率"] = &usecase.RateUnavailableError{Currency: "JPY", Day: date(2026, 11, 13)}
	d.refuses["記不下來"] = errors.New("the database is away")
	s := d.service()
	out, _ := s.RequestScan(t.Context(), png)
	got, _ := s.GetScan(t.Context(), out.ID)
	want := []string{
		"薪水: kind", "沒金額: amount", "零元: amount", "逗號小數: amount", "指數: amount", "負的: amount",
		"沒日期: date", "明天: date", "民國: date", "三年前: date", "歐元: currency",
		"沒帳戶: account", "沒類別: category", "別的卡: name", "別的類別: name", "貸款付的: name", "沒匯率: rate", "記不下來: other", "好的: noted",
	}
	if fmt.Sprint(outcomes(got)) != fmt.Sprint(want) {
		t.Errorf("the entries are\n%v\nwant\n%v", outcomes(got), want)
	}
	if got.Status != "done" || len(d.notes) != 1 {
		t.Errorf("the scan is %s with %d drafts, want done with the one", got.Status, len(d.notes))
	}
	// What was read is kept as it was read, for the owner to see what was not noted.
	if e := got.Entries[13]; e.Account != "台新卡" || e.Amount == nil || !e.Amount.Equal(dec("135")) {
		t.Errorf("an entry that was not noted is kept as %+v", e)
	}

	// With an account to fall back on, what the picture does not tell the account of is
	// noted on it; what it does tell is left as read.
	d = newDesk()
	d.entries = []read{lunch(func(r *read) { r.Account = "" }), lunch(func(r *read) { r.Amount = "50" })}
	s = d.service()
	withCash := png
	withCash.Account = "現金"
	out, err := s.RequestScan(t.Context(), withCash)
	if err != nil || len(d.notes) != 2 || d.notes[0].Account != "現金" || d.notes[1].Account != "國泰Cube 信用卡" {
		t.Errorf("with an account to fall back on: %v, noted %+v", err, d.notes)
	}
	if got, _ := s.GetScan(t.Context(), out.ID); got.Entries[0].Account != "現金" {
		t.Errorf("the entry says the account %q, want the one it was noted on", got.Entries[0].Account)
	}
	// A loan is none to fall back on.
	withLoan := png
	withLoan.Account = "房貸"
	var unknown *usecase.UnknownNameError
	if _, err := newDesk().service().RequestScan(t.Context(), withLoan); !errors.As(err, &unknown) {
		t.Errorf("a loan to fall back on: %v, want it refused as no account", err)
	}

	// What is read is one line, with nothing that cannot be seen or that turns the text around.
	d = newDesk()
	d.entries = []read{lunch(func(r *read) { r.Merchant, r.Description = "店\u202e名", "便\n當\u200b\x00好" })}
	s = d.service()
	out, _ = s.RequestScan(t.Context(), png)
	if got, _ := s.GetScan(t.Context(), out.ID); got.Entries[0].Description != "店 名 便 當 好" || d.notes[0].Description != "店 名 便 當 好" {
		t.Errorf("what was read is kept as %q and noted as %q", got.Entries[0].Description, d.notes[0].Description)
	}
}

// A list has what was noted before, and a picture may be given twice: what is there already
// is not noted again. The same thing twice on one picture is two things.
func TestWhatIsThereAlreadyIsNotNotedAgain(t *testing.T) {
	d := newDesk()
	coffee := func(r *read) { r.Merchant, r.Description, r.Amount, r.Category = "", "咖啡", "60", "飲食" }
	there := func(status, account, amount string) usecase.NamedTransaction {
		return usecase.NamedTransaction{ID: uuid.New(), Status: status, OccurredOn: date(2026, 11, 13), Postings: []usecase.NamedPosting{
			{Book: "expense", Name: "飲食", Currency: "TWD", Quantity: dec(amount)},
			{Book: "account", Name: account, Currency: "TWD", Quantity: dec(amount).Neg()},
		}}
	}
	// What is paid in instalments is on the list of the card whole, on the day it was
	// bought: in the ledger it is owed to the card, not yet charged.
	phone := there("confirmed", "國泰Cube 信用卡", "30000")
	phone.Postings[1].Book = "instalment"
	d.there = []usecase.NamedTransaction{
		there("confirmed", "國泰Cube 信用卡", "135"),
		// Neither of these is the coffee: one is void, the other was paid in cash.
		there("void", "國泰Cube 信用卡", "60"), there("draft", "現金", "60"),
		phone,
	}
	d.entries = []read{lunch(nil), lunch(coffee), lunch(coffee), lunch(func(r *read) { r.Merchant, r.Description, r.Amount = "", "手機", "30000" })}
	s := d.service()
	out, _ := s.RequestScan(t.Context(), png)
	got, _ := s.GetScan(t.Context(), out.ID)
	if want := "[池上便當 便當: twice 咖啡: noted 咖啡: noted 手機: twice]"; fmt.Sprint(outcomes(got)) != want {
		t.Errorf("the first time: %v, want %s", outcomes(got), want)
	}
	if in := d.foundIn[0]; !in.From.Equal(date(2026, 11, 13)) || !in.To.Equal(date(2026, 11, 13)) || in.Account != "國泰Cube 信用卡" {
		t.Errorf("what is there was looked for as %+v", in)
	}

	// The same picture again, with one more coffee: the two that were noted are there now.
	d.entries = append(d.entries, lunch(coffee))
	out, _ = s.RequestScan(t.Context(), png)
	got, _ = s.GetScan(t.Context(), out.ID)
	if want := "[池上便當 便當: twice 咖啡: twice 咖啡: twice 手機: twice 咖啡: noted]"; fmt.Sprint(outcomes(got)) != want {
		t.Errorf("the second time: %v, want %s", outcomes(got), want)
	}
	if len(d.notes) != 3 {
		t.Errorf("%d drafts were noted in all, want 3", len(d.notes))
	}
}

func TestAPictureOfTooManyIsNotedUpToSoMany(t *testing.T) {
	d := newDesk()
	for i := range usecase.MaxScanEntries + 2 {
		d.entries = append(d.entries, lunch(func(r *read) { r.Amount = fmt.Sprint(100 + i) }))
	}
	s := d.service()
	out, _ := s.RequestScan(t.Context(), png)
	got, _ := s.GetScan(t.Context(), out.ID)
	if len(d.notes) != usecase.MaxScanEntries || len(got.Entries) != usecase.MaxScanEntries+2 || got.Entries[usecase.MaxScanEntries].Skipped != "many" {
		t.Errorf("%d drafts of %d entries; the one after the most is %+v", len(d.notes), len(got.Entries), got.Entries[usecase.MaxScanEntries])
	}
}

func TestAPictureThatIsNotReadFailsAndSaysWhy(t *testing.T) {
	for want, set := range map[string]func(*desk){
		"key":     func(d *desk) { d.fails = advisor.ErrKey },
		"credit":  func(d *desk) { d.fails = advisor.ErrCredit },
		"busy":    func(d *desk) { d.fails = advisor.ErrBusy },
		"refused": func(d *desk) { d.fails = advisor.ErrRefused },
		"other":   func(d *desk) { d.fails = errors.New("the network is down") },
		// An answer that is no JSON, or was cut short before its end.
		"unread": func(d *desk) { d.text = "我看不懂這張圖" },
	} {
		d := newDesk()
		d.entries = []read{lunch(nil)}
		set(d)
		s := d.service()
		out, err := s.RequestScan(t.Context(), png)
		if err != nil {
			t.Fatalf("%s: %v", want, err)
		}
		if got, _ := s.GetScan(t.Context(), out.ID); got.Status != "failed" || got.Failure != want || len(got.Entries) != 0 || len(d.notes) != 0 {
			t.Errorf("%s: the scan is %+v, with %d drafts", want, got, len(d.notes))
		}
	}
	d := newDesk()
	d.entries, d.cut = []read{lunch(nil)}, true
	s := d.service()
	out, _ := s.RequestScan(t.Context(), png)
	if got, _ := s.GetScan(t.Context(), out.ID); got.Failure != "unread" || len(d.notes) != 0 {
		t.Errorf("an answer that was cut short: %+v, with %d drafts", got, len(d.notes))
	}
}

func TestWhatIsNoPictureIsNotTakenAndOneIsReadAtATime(t *testing.T) {
	for name, in := range map[string]usecase.RequestScanInput{
		"no picture":  {MediaType: "image/png"},
		"a PDF":       {MediaType: "application/pdf", Picture: []byte("%PDF")},
		"a HEIC":      {MediaType: "image/heic", Picture: []byte("x")},
		"a WebP":      {MediaType: "image/webp", Picture: []byte("x")},
		"too large":   {MediaType: "image/jpeg", Picture: make([]byte, usecase.MaxScanPicture+1)},
		"a bad media": {Picture: []byte("x")},
	} {
		d := newDesk()
		if _, err := d.service().RequestScan(t.Context(), in); !errors.Is(err, usecase.ErrScanPicture) || len(d.scans) != 0 {
			t.Errorf("%s: %v, %d stored, want ErrScanPicture and none", name, err, len(d.scans))
		}
	}
	d := newDesk()
	gone := png
	gone.Account = "舊存摺"
	var unknown *usecase.UnknownNameError
	if _, err := d.service().RequestScan(t.Context(), gone); !errors.As(err, &unknown) || len(d.scans) != 0 || len(d.asked) != 0 {
		t.Errorf("an account to fall back on that is none: %v", err)
	}

	// While one is read no other is taken; one that was never read is interrupted, and
	// stands in the way no more.
	s := d.service()
	s.spawn = func(func()) {}
	first, err := s.RequestScan(t.Context(), png)
	if err != nil {
		t.Fatal(err)
	}
	d.now = d.now.Add(time.Minute)
	if again, err := s.RequestScan(t.Context(), png); err != nil || !again.Already || again.ID != first.ID || len(d.scans) != 1 {
		t.Errorf("while one is read: %+v, %v", again, err)
	}
	d.now = d.now.Add(lostAfter)
	if got, _ := s.GetScan(t.Context(), first.ID); got.Status != "failed" || got.Failure != "interrupted" {
		t.Errorf("one that was never read is %+v, want interrupted", got)
	}
	s.spawn = func(f func()) { f() }
	for i := 1; i < usecase.MaxScansADay; i++ {
		if out, err := s.RequestScan(t.Context(), png); err != nil || out.Already {
			t.Fatalf("picture %d of the day: %+v, %v", i+1, out, err)
		}
	}
	if _, err := s.RequestScan(t.Context(), png); !errors.Is(err, model.ErrScanLimit) {
		t.Errorf("one more than the day may have: %v, want ErrScanLimit", err)
	}
	if _, err := s.GetScan(t.Context(), uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("GetScan of none: %v, want ErrNotFound", err)
	}
}

// A name is told to the model as one line, without what cannot be seen in it; what the
// model chooses is still the account or category of that name, and is noted by it.
func TestANameThatIsToldAsOneLineIsStillChosen(t *testing.T) {
	d := newDesk()
	d.entries = []read{lunch(func(r *read) { r.Category = "👨 👩 👧 家庭" })}
	s := d.service()
	out, err := s.RequestScan(t.Context(), png)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetScan(t.Context(), out.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.notes) != 1 || d.notes[0].Lines[0].Category != family || len(got.Entries) != 1 || got.Entries[0].Category != family || got.Entries[0].TransactionID == nil {
		t.Errorf("noted %+v; the scan has %+v", d.notes, got.Entries)
	}
	if !strings.Contains(d.asked[0].Prompt, "- 👨 👩 👧 家庭\n") {
		t.Errorf("the model is not told the name as one line:\n%s", d.asked[0].Prompt)
	}
}

var cube, cash, yen, coin = uuid.New(), uuid.New(), uuid.New(), uuid.New()

func (d *desk) GetUse(context.Context) (usecase.GetUseOutput, error) {
	return usecase.GetUseOutput{In: d.used}, d.usedErr
}

func (d *desk) ListAccounts(context.Context, usecase.ListAccountsInput) (usecase.ListAccountsOutput, error) {
	return usecase.ListAccountsOutput{Accounts: []usecase.Account{{ID: cube, Name: "國泰Cube 信用卡"}, {ID: cash, Name: "現金"}}}, nil
}

func (d *desk) ListInstruments(context.Context, usecase.ListInstrumentsInput) (usecase.ListInstrumentsOutput, error) {
	return usecase.ListInstrumentsOutput{Instruments: []usecase.Instrument{{ID: model.BaseCurrencyID, Code: "TWD", IsCurrency: true}, {ID: yen, Code: "JPY", IsCurrency: true}, {ID: coin, Code: "USDT", IsCurrency: true}}}, nil
}

// A card that is charged in a currency of its own shows what was paid and what it was
// charged: what is noted is what the account is used in, whichever the model put first.
func TestAnAmountInTwoCurrenciesIsNotedInThatOfTheAccount(t *testing.T) {
	both := func(amount, currency, other, otherCurrency string) func(*read) {
		return func(r *read) {
			r.Amount, r.Currency, r.OtherAmount, r.OtherCurrency = amount, currency, other, otherCurrency
		}
	}
	mostly := func(instrument uuid.UUID) map[uuid.UUID]map[uuid.UUID]int {
		return map[uuid.UUID]map[uuid.UUID]int{cube: {model.BaseCurrencyID: 1, yen: 1, instrument: 9}}
	}
	for name, c := range map[string]struct {
		used map[uuid.UUID]map[uuid.UUID]int
		read func(*read)
		want string
	}{
		"the other is that of the account":     {mostly(yen), both("690", "TWD", "3,150", "JPY"), "3150 JPY"},
		"the first is that of the account":     {mostly(yen), both("3150", "JPY", "690", "TWD"), "3150 JPY"},
		"a card of the base currency abroad":   {mostly(model.BaseCurrencyID), both("3150", "JPY", "690", "TWD"), "690 TWD"},
		"an account that was not used":         {nil, both("690", "TWD", "3150", "JPY"), "690 TWD"},
		"one amount only is never converted":   {mostly(yen), both("690", "TWD", "", ""), "690 TWD"},
		"another amount that cannot be read":   {mostly(yen), both("690", "TWD", "31,5", "JPY"), "690 TWD"},
		"another amount of nothing":            {mostly(yen), both("690", "TWD", "0", "JPY"), "690 TWD"},
		"another amount in the same currency":  {mostly(yen), both("3150", "JPY", "3000", "JPY"), "3150 JPY"},
		"only the other amount could be read":  {mostly(yen), both("", "TWD", "3150", "JPY"), "3150 JPY"},
		"topped up with coins more than used":  {map[uuid.UUID]map[uuid.UUID]int{cube: {coin: 20, yen: 9, model.BaseCurrencyID: 1}}, both("690", "TWD", "3150", "JPY"), "3150 JPY"},
		"used in neither of the two":           {map[uuid.UUID]map[uuid.UUID]int{cube: {coin: 20}}, both("690", "TWD", "3150", "JPY"), "690 TWD"},
		"another currency that is none in use": {mostly(yen), both("690", "TWD", "20", "EUR"), "690 TWD"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk()
			d.used, d.entries = c.used, []read{lunch(c.read)}
			s := d.service()
			for range 2 { // The same picture again is told by the amount that was noted.
				if _, err := s.RequestScan(t.Context(), png); err != nil {
					t.Fatal(err)
				}
			}
			if len(d.notes) != 1 {
				t.Fatalf("%d drafts were noted, want the one", len(d.notes))
			}
			if got := d.notes[0].Lines[0].Amount.String() + " " + d.notes[0].Currency; got != c.want {
				t.Errorf("noted as %s, want %s", got, c.want)
			}
		})
	}

	// The account that the owner gave for a picture that does not tell one counts as well.
	d := newDesk()
	d.used = map[uuid.UUID]map[uuid.UUID]int{cash: {yen: 2}}
	d.entries = []read{lunch(func(r *read) { both("690", "TWD", "3150", "JPY")(r); r.Account = "" })}
	given := png
	given.Account = "現金"
	if _, err := d.service().RequestScan(t.Context(), given); err != nil || len(d.notes) != 1 || d.notes[0].Currency != "JPY" {
		t.Errorf("on the account that was given: %v, noted %+v", err, d.notes)
	}

	// What was noted in the other currency before is the same purchase, once for each.
	d = newDesk()
	d.used = mostly(yen)
	d.there = []usecase.NamedTransaction{{ID: uuid.New(), Status: "draft", OccurredOn: date(2026, 11, 13), Postings: []usecase.NamedPosting{
		{Book: "account", Name: "國泰Cube 信用卡", Currency: "TWD", Quantity: dec("-690")},
	}}}
	d.entries = []read{lunch(both("690", "TWD", "3150", "JPY")), lunch(both("690", "TWD", "3150", "JPY"))}
	if _, err := d.service().RequestScan(t.Context(), png); err != nil || len(d.notes) != 1 || d.notes[0].Currency != "JPY" {
		t.Errorf("with one of the two there in the other currency: %v, noted %+v", err, d.notes)
	}

	// Two of one price are two, though the rate moved between them or only one of them was
	// read in both currencies; and one that is there stands for one of them.
	for name, second := range map[string]func(*read){
		"another rate": both("691", "TWD", "3150", "JPY"), "one amount": both("3150", "JPY", "", ""),
	} {
		for _, there := range [][]usecase.NamedTransaction{nil, {{ID: uuid.New(), Status: "confirmed", OccurredOn: date(2026, 11, 13), Postings: []usecase.NamedPosting{
			{Book: "account", Name: "國泰Cube 信用卡", Currency: "JPY", Quantity: dec("-3150")},
		}}}} {
			d = newDesk()
			d.used, d.there = mostly(yen), there
			d.entries = []read{lunch(both("690", "TWD", "3150", "JPY")), lunch(second)}
			if _, err := d.service().RequestScan(t.Context(), png); err != nil || len(d.notes) != 2-len(there) {
				t.Errorf("%s, with %d there: %v, %d drafts were noted, want %d", name, len(there), err, len(d.notes), 2-len(there))
			}
		}
	}

	// What is not noted anyway needs no currency of an account.
	d = newDesk()
	d.usedErr = errors.New("the database is away")
	d.entries = []read{lunch(func(r *read) { both("690", "TWD", "3150", "JPY")(r); r.Kind = "other" }), lunch(nil)}
	if _, err := d.service().RequestScan(t.Context(), png); err != nil || len(d.notes) != 1 {
		t.Errorf("a refund in two currencies and a lunch: %v, noted %+v", err, d.notes)
	}

	// Without knowing what the account is used in, nothing is noted in the wrong currency.
	d = newDesk()
	d.usedErr, d.entries = errors.New("the database is away"), []read{lunch(both("690", "TWD", "3150", "JPY"))}
	s := d.service()
	out, _ := s.RequestScan(t.Context(), png)
	if got, _ := s.GetScan(t.Context(), out.ID); got.Status != "failed" || len(d.notes) != 0 {
		t.Errorf("the scan is %s with %d drafts, want failed with none", got.Status, len(d.notes))
	}
}

// An expense counts in the budget of an area only when it has one: a draft has that of most
// of the last ten expenses of its category, and the owner can change it.
func TestADraftHasTheAreaOfWhatItsCategoryWasBefore(t *testing.T) {
	was := func(area string, changes ...func(*usecase.NamedTransaction)) usecase.NamedTransaction {
		out := usecase.NamedTransaction{ID: uuid.New(), Status: "confirmed", Area: area, Postings: []usecase.NamedPosting{{Book: "expense", Name: "飲食/午餐"}}}
		for _, change := range changes {
			change(&out)
		}
		return out
	}
	times := func(n int, t usecase.NamedTransaction) []usecase.NamedTransaction {
		return slices.Repeat([]usecase.NamedTransaction{t}, n)
	}
	trip := func(t *usecase.NamedTransaction) { t.Project = "東京行" }
	other := func(t *usecase.NamedTransaction) { t.Postings[0].Name = "飲食" }
	from, to := date(2026, 11, 12), date(2026, 11, 13)
	for name, c := range map[string]struct {
		past     []usecase.NamedTransaction
		projects []usecase.BookkeepingProject
		err      error
		want     string
	}{
		"most of them":                 {past: []usecase.NamedTransaction{was("情侶"), was("生活"), was("生活")}, want: "生活"},
		"as many: the latest":          {past: []usecase.NamedTransaction{was("情侶"), was("生活")}, want: "情侶"},
		"only the last ten":            {past: slices.Concat(times(6, was("情侶")), times(4, was("生活")), times(20, was("生活"))), want: "情侶"},
		"those without one":            {past: slices.Concat(times(12, was("")), times(1, was("生活"))), want: "生活"},
		"those of a project":           {past: slices.Concat(times(3, was("工作", trip)), times(1, was("生活"))), want: "生活"},
		"those of another category":    {past: slices.Concat(times(3, was("工作", other)), times(1, was("生活"))), want: "生活"},
		"an area that is used no more": {past: slices.Concat(times(3, was("舊的")), times(1, was("生活"))), want: "生活"},
		"none before":                  {},
		"cannot be looked for":         {err: errors.New("the database is away")},
		"a day of a project":           {past: times(3, was("生活")), projects: []usecase.BookkeepingProject{{Name: "東京行", ActiveFrom: &from, ActiveTo: &to, DefaultArea: "工作"}}},
		"a project without an area":    {past: times(3, was("生活")), projects: []usecase.BookkeepingProject{{Name: "東京行", ActiveFrom: &from, ActiveTo: &to}}, want: "生活"},
		"two projects at once": {past: times(3, was("生活")), projects: []usecase.BookkeepingProject{
			{Name: "東京行", ActiveFrom: &from, ActiveTo: &to, DefaultArea: "工作"}, {Name: "搬家", ActiveFrom: &to, ActiveTo: &to, DefaultArea: "工作"}}, want: "生活"},
		"an area that is refused": {past: times(3, was("拒絕的"))},
		"after the first page":    {past: slices.Concat(times(usecase.MaxListLimit, was("工作", other)), times(1, was("生活"))), want: "生活"},
		"a day after a project":   {past: times(3, was("生活")), projects: []usecase.BookkeepingProject{{Name: "東京行", ActiveFrom: &from, ActiveTo: &from, DefaultArea: "工作"}, {Name: "沒有日期"}}, want: "生活"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk()
			d.past, d.projects, d.pastErr = c.past, c.projects, c.err
			d.entries = []read{lunch(nil), lunch(func(r *read) { r.Amount = "60" })}
			if _, err := d.service().RequestScan(t.Context(), png); err != nil || len(d.notes) != 2 {
				t.Fatalf("%v, %d drafts were noted, want both", err, len(d.notes))
			}
			if d.notes[0].Area != c.want || d.notes[1].Area != c.want {
				t.Errorf("the drafts have the areas %q and %q, want %q", d.notes[0].Area, d.notes[1].Area, c.want)
			}
			if c.projects == nil && len(c.past) <= usecase.MaxListLimit && (len(d.pastIn) != 1 || !d.pastIn[0].From.Equal(date(2025, 11, 14)) || !d.pastIn[0].To.Equal(date(2026, 11, 14)) || d.pastIn[0].Category != "飲食/午餐" || d.pastIn[0].Status != "confirmed" || d.pastIn[0].Kind != "expense") {
				t.Errorf("what was before was looked for as %+v, want once", d.pastIn)
			}
		})
	}
}

// The picture is kept beside the drafts that were read off it and nothing else, and a scan is
// done though its picture could not be.
func TestThePictureIsKeptForTheDraftsThatWereReadOffIt(t *testing.T) {
	skipped := lunch(func(r *read) { r.Kind = "other" })
	for name, c := range map[string]struct {
		entries []read
		keepErr error
		kept    int
	}{
		"with a draft":              {entries: []read{lunch(nil), skipped}, kept: 1},
		"nothing noted":             {entries: []read{skipped}},
		"one that cannot be stored": {entries: []read{lunch(nil)}, keepErr: errors.New("away")},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk()
			d.entries, d.keepErr = c.entries, c.keepErr
			s := d.service()
			out, err := s.RequestScan(t.Context(), png)
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.GetScan(t.Context(), out.ID)
			if err != nil || got.Status != "done" {
				t.Fatalf("the scan is %+v, %v", got, err)
			}
			if len(d.kept) != c.kept || len(d.keptFor[out.ID]) != c.kept {
				t.Fatalf("%d pictures are kept for %v", len(d.kept), d.keptFor)
			}
			if c.kept == 1 && (!bytes.Equal(d.kept[out.ID].Data, png.Picture) || d.keptFor[out.ID][0] != *got.Entries[0].TransactionID) {
				t.Errorf("kept %+v for %v", d.kept[out.ID], d.keptFor[out.ID])
			}
			if q := d.asked[0]; q.For != model.ModelForScan || q.Subject != out.ID {
				t.Errorf("the model is asked for %s of %s", q.For, q.Subject)
			}
		})
	}
}
