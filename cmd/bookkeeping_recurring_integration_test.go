package cmd_test

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

type chargesRead struct {
	Due []struct {
		Name, Amount string
		DueOn        string            `json:"due_on"`
		Maybe        []toolTransaction `json:"maybe_recorded_as"`
	}
	Charges []struct {
		Name     string
		FirstDue string `json:"first_due"`
		NextDue  string `json:"next_due"`
		LastDue  string `json:"last_due"`
	}
	PerMonth []struct{ Currency, Amount string } `json:"per_month"`
}

// due says what is due: "name day", with "?" for each expense that may be it.
func (b *books) due() string {
	b.t.Helper()
	var got chargesRead
	b.ok("get_recurring_charges", map[string]any{}, &got)
	var out []string
	for _, d := range got.Due {
		out = append(out, d.Name+" "+d.DueOn+strings.Repeat("?", len(d.Maybe)))
	}
	return strings.Join(out, ", ")
}

type settledRead struct {
	Name, Problem string
	Transaction   toolTransaction
	Before        toolTransaction `json:"was_recorded_as"`
	Duplicate     bool
	Rates         []string `json:"exchange_rates"`
}

func (b *books) settle(name, due, action string, more map[string]any) settledRead {
	b.t.Helper()
	item := map[string]any{"name": name, "due_on": due, "action": action}
	maps.Copy(item, more)
	var got struct{ Charges []settledRead }
	b.ok("settle_recurring_charges", map[string]any{"charges": []map[string]any{item}}, &got)
	if len(got.Charges) != 1 || got.Charges[0].Name != name {
		b.t.Fatalf("settled %+v", got)
	}
	return got.Charges[0]
}

// charge sets one of 390 TWD a month on the card, for lunch, with the changes given.
func (b *books) charge(name, firstDue string, more map[string]any) {
	b.t.Helper()
	b.ok("set_recurring_charge", chargeOf(name, firstDue, more), &struct{}{})
}

func chargeOf(name, firstDue string, more map[string]any) map[string]any {
	args := map[string]any{"name": name, "account": "國泰Cube 信用卡", "currency": "TWD", "amount": "390", "category": "午餐", "first_due": firstDue}
	maps.Copy(args, more)
	return args
}

func lunchOf(amount string) []map[string]any {
	return []map[string]any{{"category": "午餐", "amount": amount}}
}

func TestARecurringChargeIsRecordedOnceForEachDay(t *testing.T) {
	b := newBooks(t) // the 14th of November, in a project
	b.charge("Apple One", "2026-10-14", map[string]any{"area": "旅遊"})
	if got, want := b.due(), "Apple One 2026-10-14, Apple One 2026-11-14"; got != want {
		t.Fatalf("due %q, want %q", got, want)
	}
	var known struct {
		Due []struct {
			Name  string
			DueOn string `json:"due_on"`
		} `json:"recurring_charges_due"`
	}
	b.ok("bookkeeping_context", map[string]any{}, &known)
	if len(known.Due) != 2 || known.Due[0].DueOn != "2026-10-14" {
		t.Errorf("the context says %+v", known)
	}

	first := b.settle("apple one", "2026-11-14", "record", nil)
	d := first.Transaction
	if first.Problem != "" || first.Duplicate || d.Status != "draft" || d.Date != "2026-11-14" || d.Project != "" || d.Area != "旅遊" ||
		!slices.Equal(moves(d), []string{"account(國泰Cube 信用卡) -390 TWD", "expense(飲食/午餐) 390 TWD =390"}) {
		t.Errorf("recorded %+v", first)
	}
	if again := b.settle("Apple One", "2026-11-14", "record", nil); !again.Duplicate || again.Transaction.ID != d.ID {
		t.Errorf("again: %+v", again)
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != 1 || b.due() != "Apple One 2026-10-14" {
		t.Errorf("%d transactions, due %q", n, b.due())
	}
	// One that was voided is due again, and can be recorded again.
	b.confirm(d.ID)
	b.ok("void_transaction", map[string]any{"id": d.ID}, &struct{}{})
	if got := b.due(); got != "Apple One 2026-10-14, Apple One 2026-11-14" {
		t.Errorf("after it was voided: %q", got)
	}
	second := b.settle("Apple One", "2026-11-14", "record", map[string]any{"amount": "420", "charged_on": "2026-11-13"})
	if second.Duplicate || second.Transaction.ID == d.ID || second.Transaction.Date != "2026-11-13" || second.Transaction.Postings[0].Amount != "-420" {
		t.Errorf("recorded again: %+v", second)
	}
	// So is one whose draft was discarded.
	b.ok("discard_draft", map[string]any{"id": second.Transaction.ID}, &struct{}{})
	third := b.settle("Apple One", "2026-11-14", "record", nil)
	if third.Problem != "" || third.Duplicate || third.Transaction.Status != "draft" || b.count(`SELECT count(*) FROM fin_transaction`) != 2 {
		t.Errorf("after it was discarded: %+v", third)
	}
	// Skipping it says that the draft is still there.
	if got := b.settle("Apple One", "2026-11-14", "skip", nil); got.Problem != "" || got.Before.ID != third.Transaction.ID || b.due() != "Apple One 2026-10-14" {
		t.Errorf("skipped after it was recorded: %+v, due %q", got, b.due())
	}
	if got := b.settle("Apple One", "2026-11-14", "record", nil); !strings.Contains(got.Problem, "record_expense") {
		t.Errorf("recorded after it was skipped: %+v", got)
	}
	if got := b.settle("Apple One", "2026-10-14", "skip", nil); got.Problem != "" || b.due() != "" {
		t.Errorf("skipped: %+v, due %q", got, b.due())
	}
}

func TestWhatIsRecordedAlreadyIsNotDue(t *testing.T) {
	b := newBooksOfAllKinds(t)
	spend := func(date, amount string, more map[string]any) string {
		t.Helper()
		args := map[string]any{"date": date, "lines": lunchOf(amount)}
		maps.Copy(args, more)
		var got recorded
		b.ok("record_expense", expense(args), &got)
		return got.Draft.ID
	}
	spend("2026-08-12", "390", nil) // two days before
	b.charge("One", "2026-08-14", nil)
	if got := b.due(); got != "One 2026-09-14, One 2026-10-14, One 2026-11-14" {
		t.Fatalf("due %q", got)
	}
	spend("2026-09-20", "390", nil)                                        // six days after
	spend("2026-10-14", "400", nil)                                        // another amount
	other := spend("2026-11-14", "390", map[string]any{"account": "國泰銀行"}) // of another account
	if got := b.due(); got != "One 2026-09-14?, One 2026-10-14?, One 2026-11-14" {
		t.Errorf("due %q", got)
	}
	if got := b.settle("One", "2026-09-14", "record", nil); !strings.Contains(got.Problem, "may be recorded already") {
		t.Errorf("recorded what may be there: %+v", got)
	}
	if got := b.settle("One", "2026-10-14", "record", map[string]any{"not_recorded_yet": true}); got.Problem != "" {
		t.Errorf("none of them is it: %+v", got)
	}
	if got := b.settle("One", "2026-11-14", "link", map[string]any{"transaction_id": other}); got.Problem != "" {
		t.Errorf("link: %+v", got)
	}
	if got := b.due(); got != "One 2026-09-14?" {
		t.Errorf("then due %q", got)
	}
	if got := b.settle("One", "2026-09-14", "link", map[string]any{"transaction_id": other}); !strings.Contains(got.Problem, "another recurring charge") {
		t.Errorf("one expense for two days: %+v", got)
	}

	// With the name, neither the account nor the category nor a small difference matters.
	b.charge("GPT", "2026-10-02", map[string]any{"amount": "20", "currency": "USD"})
	spend("2026-10-01", "21.5", map[string]any{"description": "gpt", "currency": "USD", "account": "國泰銀行"})
	spend("2026-11-03", "700", map[string]any{"description": "GPT"})
	if got := b.due(); got != "One 2026-09-14?, GPT 2026-11-02?" {
		t.Errorf("by the name: due %q", got)
	}
	b.settle("GPT", "2026-11-02", "skip", nil)

	// An amount that differs every time goes by the name.
	b.charge("網路費", "2026-11-10", map[string]any{"amount": "", "every_months": 2})
	spend("2026-11-11", "1399", nil)
	if got := b.settle("網路費", "2026-11-10", "record", map[string]any{"not_recorded_yet": true}); !strings.Contains(got.Problem, "Ask the owner what was charged") {
		t.Errorf("no amount: %+v", got)
	}
	spend("2026-11-12", "1450", map[string]any{"description": "網路費\n十一月"})
	if got := b.due(); got != "One 2026-09-14?" {
		t.Errorf("the one of the name is it: due %q", got)
	}
}

func TestChargesAreChangedAndStopped(t *testing.T) {
	b := newBooksOfAllKinds(t)
	b.charge("Apple One", "2026-11-14", nil)
	b.charge("保險", "2026-12-01", map[string]any{"amount": "1200", "every_months": 12})
	b.charge("GPT", "2026-11-13", map[string]any{"amount": "20", "currency": "USD"})
	var got chargesRead
	b.ok("get_recurring_charges", map[string]any{}, &got)
	if fmt.Sprint(got.PerMonth) != "[{TWD 490} {USD 20}]" && fmt.Sprint(got.PerMonth) != "[{USD 20} {TWD 490}]" {
		t.Errorf("a month comes to %+v", got.PerMonth)
	}
	if r := b.settle("GPT", "2026-11-13", "record", nil); r.Problem != "" || len(r.Rates) != 1 || r.Transaction.Postings[1].AmountTWD != "662.1" {
		t.Errorf("in dollars: %+v", r)
	}
	b.refused("set_recurring_charge", chargeOf("APPLE one", "2026-12-14", map[string]any{"amount": "450"}), "2026-11-14", "settle_recurring_charges first")
	b.settle("Apple One", "2026-11-14", "skip", nil)
	b.charge("APPLE one", "2026-12-14", map[string]any{"amount": "450"})
	b.ok("stop_recurring_charge", map[string]any{"name": "gpt"}, &struct{}{})
	got = chargesRead{}
	b.ok("get_recurring_charges", map[string]any{}, &got)
	if len(got.Charges) != 3 || got.Charges[0].Name != "APPLE one" || got.Charges[0].FirstDue != "2026-12-14" ||
		got.Charges[2].Name != "GPT" || got.Charges[2].NextDue != "" || got.Charges[2].LastDue != "2026-11-13" || len(got.Due) != 0 {
		t.Errorf("then %+v", got)
	}

	b.refused("stop_recurring_charge", map[string]any{"name": "Netflix"}, "refused", "no recurring charge")
	for want, more := range map[string]map[string]any{
		"every 1 to 12 months":      {"every_months": 13},
		"must be greater than zero": {"amount": "0"},
		"more than a year ago":      {"first_due": "2025-11-13"},
		"before its start":          {"last_due": "2026-11-01"},
		`no account is called "無"`:  {"account": "無"},
		"first_due must be a date":  {"first_due": "11/14"},
	} {
		b.refused("set_recurring_charge", chargeOf("x", "2026-11-14", more), want)
	}
	for want, r := range map[string]settledRead{
		"does not fall due":      b.settle("APPLE one", "2026-12-14", "record", nil),
		"no recurring charge":    b.settle("Netflix", "2026-11-14", "skip", nil),
		"want record, link":      b.settle("APPLE one", "2026-12-14", "pay", nil),
		"transaction_id is for":  b.settle("APPLE one", "2026-12-14", "link", nil),
		"must be a date written": b.settle("APPLE one", "12-14", "skip", nil),
	} {
		if !strings.Contains(r.Problem, want) {
			t.Errorf("problem %q lacks %q", r.Problem, want)
		}
	}
}

// TestALinkNeedsAnExpenseThatCounts: a transfer is none, and neither is one that is void.
func TestALinkNeedsAnExpenseThatCounts(t *testing.T) {
	b := newBooksOfAllKinds(t)
	b.charge("One", "2026-11-14", nil)
	var moved recorded
	b.ok("record_transfer", asked(map[string]any{"from_account": "國泰銀行", "to_account": "國泰Cube 信用卡", "currency": "TWD", "amount": "390"}), &moved)
	void := func() string {
		var got recorded
		b.ok("record_expense", expense(map[string]any{"lines": lunchOf("390")}), &got)
		b.confirm(got.Draft.ID)
		b.ok("void_transaction", map[string]any{"id": got.Draft.ID}, &struct{}{})
		return got.Draft.ID
	}()
	for _, id := range []string{moved.Draft.ID, void, uuid.NewString()} {
		if got := b.settle("One", "2026-11-14", "link", map[string]any{"transaction_id": id}); got.Problem == "" {
			t.Errorf("linked to %s", id)
		}
	}
	all := made(b.ledger.ListTransactions.ListTransactions(context.Background(), usecase.ListTransactionsInput{}))
	if len(all.Transactions) != 2 || b.due() != "One 2026-11-14" {
		t.Errorf("%d transactions, due %q", len(all.Transactions), b.due())
	}
}

func TestAnExpenseIsTheChargeOfItsName(t *testing.T) {
	b := newBooks(t)
	b.charge("Disney", "2026-11-14", nil)
	b.charge("Netflix", "2026-11-14", nil)
	b.ok("record_expense", expense(map[string]any{"lines": lunchOf("390"), "description": "Netflix"}), &struct{}{})
	if got := b.due(); got != "Disney 2026-11-14" {
		t.Errorf("due %q", got)
	}
	// Even when it is too far from the day of that charge to be sure.
	b.charge("Hulu", "2026-11-04", nil)
	b.ok("record_expense", expense(map[string]any{"date": "2026-11-13", "lines": lunchOf("390"), "description": "Hulu"}), &struct{}{})
	if got := b.due(); got != "Hulu 2026-11-04?, Disney 2026-11-14?" {
		t.Errorf("then due %q", got)
	}
}

func TestAChangeKeepsWhatIsDueAndWhatIsRecorded(t *testing.T) {
	b := newBooks(t)
	b.charge("Rent", "2026-08-31", nil)
	var got chargesRead
	b.ok("get_recurring_charges", map[string]any{}, &got)
	if got.Charges[0].FirstDue != "2026-08-31" || got.Charges[0].NextDue != "2026-11-30" {
		t.Fatalf("the charge is %+v", got.Charges[0])
	}
	b.refused("set_recurring_charge", chargeOf("rent", got.Charges[0].NextDue, nil), "2026-08-31, 2026-09-30, 2026-10-31")
	b.charge("rent", got.Charges[0].FirstDue, map[string]any{"amount": "400"})
	if due := b.due(); due != "rent 2026-08-31, rent 2026-09-30, rent 2026-10-31" {
		t.Errorf("due %q", due)
	}

	// The day was wrong: what was recorded for it is the charge of the right one.
	b.charge("One", "2026-11-12", nil)
	was := b.settle("One", "2026-11-12", "record", nil)
	b.charge("One", "2026-11-13", nil)
	b.charge("One", "2026-11-13", nil) // again, as after a timeout
	if due := b.due(); strings.Contains(due, "One") {
		t.Errorf("due %q", due)
	}
	if r := b.settle("One", "2026-11-13", "link", map[string]any{"transaction_id": was.Transaction.ID}); r.Problem != "" {
		t.Errorf("moved: %+v", r)
	}
	if r := b.settle("One", "2026-11-13", "record", nil); !r.Duplicate || r.Transaction.ID != was.Transaction.ID {
		t.Errorf("recorded again: %+v", r)
	}
}

// TestAChargeThatWasLeftHalfRecorded: the first call kept the words, or made the draft, and
// did not get to say that it is the charge.
func TestAChargeThatWasLeftHalfRecorded(t *testing.T) {
	b := newBooks(t)
	b.charge("Claude", "2026-11-14", map[string]any{"amount": "10", "currency": "USD"})
	rate := b.rates.rate
	b.rates.err = fmt.Errorf("down")
	if r := b.settle("Claude", "2026-11-14", "record", nil); !strings.Contains(r.Problem, "amount_twd") {
		t.Errorf("without a rate: %+v", r)
	}
	b.charge("CLAUDE", "2026-11-14", map[string]any{"amount": "10", "currency": "USD"})
	b.rates.rate, b.rates.err = rate, nil
	first := b.settle("claude", "2026-11-14", "record", nil)
	if first.Problem != "" {
		t.Fatalf("with a rate: %+v", first)
	}
	// The description of the draft and its amount would find it, so they are changed.
	for _, sql := range []string{`DELETE FROM fin_recurring_settled`, `UPDATE fin_transaction SET description = 'x'`} {
		if _, err := b.pool.Exec(context.Background(), sql); err != nil {
			t.Fatal(err)
		}
	}
	b.charge("claude", "2026-11-14", map[string]any{"amount": "50", "currency": "USD"})
	if r := b.settle("claude", "2026-11-14", "record", nil); !r.Duplicate || r.Transaction.ID != first.Transaction.ID {
		t.Errorf("again: %+v", r)
	}
}

func TestRecordingAChargeTwiceAtOnceMakesOneDraft(t *testing.T) {
	b := newBooks(t)
	b.charge("One", "2026-11-14", nil)
	args := map[string]any{"charges": []map[string]any{{"name": "One", "due_on": "2026-11-14", "action": "record"}}}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if _, err := b.session.CallTool(context.Background(), &mcp.CallToolParams{Name: "settle_recurring_charges", Arguments: args}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != 1 || b.due() != "" {
		t.Errorf("%d drafts, due %q", n, b.due())
	}
}

// The page of the charges notes what the owner says was charged and confirms it, once
// however many times the form is sent, and not beside an expense that the page did not have.
func TestAChargeIsAnsweredOnceOnThePage(t *testing.T) {
	b := newBooks(t)
	pages := recordPages(t, b)
	b.charge("One", "2026-11-14", nil)
	form := func(name string) (string, url.Values) {
		t.Helper()
		page := served(pages, servedRequest("GET", "/app/recurring")).Body.String()
		_, card, ok := strings.Cut(page, `-name">`+name+`</strong>`)
		if !ok {
			t.Fatalf("%s is not asked about:\n%s", name, page)
		}
		card, _, _ = strings.Cut(card, "</li>")
		fields := url.Values{"token": {formToken.FindStringSubmatch(card)[1]}, "terms": {regexp.MustCompile(`name="terms" value="([^"]+)"`).FindStringSubmatch(card)[1]}}
		for _, m := range regexp.MustCompile(`name="seen" value="([^"]+)"`).FindAllStringSubmatch(card, -1) {
			fields.Add("seen", m[1])
		}
		return regexp.MustCompile(`action="([^"]+)/charged"`).FindStringSubmatch(card)[1], fields
	}
	send := func(path string, fields url.Values, amount string) string {
		fields = maps.Clone(fields)
		fields.Set("amount", amount)
		return served(pages, sentForm(path, fields)).Header().Get("Location")
	}

	at, fields := form("One")
	var wg sync.WaitGroup
	said := make([]string, 6)
	for i := range said {
		wg.Go(func() {
			// One in two says that it was not charged: whichever is first is what it stays.
			said[i] = send(at+[]string{"/charged", "/skip"}[i%2], fields, "401")
		})
	}
	wg.Wait()
	recorded := strings.Contains(strings.Join(said, " "), "done=recorded")
	if n, confirmed := b.count(`SELECT count(*) FROM fin_transaction`), b.count(`SELECT count(*) FROM fin_transaction WHERE status = 'confirmed'`); n != confirmed || (n == 1) != recorded || n > 1 || b.due() != "" {
		t.Errorf("%d transactions, %d confirmed, due %q, said %q", n, confirmed, b.due(), said)
	}
	before := b.count(`SELECT count(*) FROM fin_transaction`)

	// An expense that may be the charge comes after the page was opened.
	b.charge("Two", "2026-11-13", map[string]any{"amount": "500"})
	at, stale := form("Two")
	b.ok("record_expense", asked(map[string]any{
		"idempotency_key": "may-be-two-1", "account": "國泰Cube 信用卡", "currency": "TWD", "date": "2026-11-05", "description": "Two", "lines": lunchOf("500"),
	}), &struct{}{})
	if next := send(at+"/charged", stale, "520"); !strings.Contains(next, "refused=maybe") || !strings.Contains(next, "amount=520") {
		t.Errorf("beside an expense that the page did not have it goes to %q", next)
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != before+1 {
		t.Errorf("%d transactions, want the %d and the one that may be it", n, before)
	}
	// Seen, and said not to be it.
	at, seen := form("Two")
	if next := send(at+"/charged", seen, "520"); !strings.Contains(next, "done=recorded") {
		t.Errorf("having seen it, it goes to %q", next)
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction WHERE status = 'confirmed'`); n != before+1 || b.due() != "" {
		t.Errorf("%d confirmed, due %q", n, b.due())
	}
}

func TestAChargeFromAbroadHasItsFeeConfirmedWithIt(t *testing.T) {
	b := newBooksOfAllKinds(t)
	pages := recordPages(t, b)
	b.ok("set_recurring_charge", chargeOf("Abroad", "2026-11-14", map[string]any{"amount": "1000", "category": "娛樂/其他"}), &struct{}{})
	send := func(from, path string, form url.Values) string {
		t.Helper()
		form.Set("token", formToken.FindStringSubmatch(served(pages, servedRequest("GET", from)).Body.String())[1])
		return served(pages, sentForm(path, form)).Header().Get("Location")
	}
	if next := send("/app/rules", "/app/rules", url.Values{"account": {"國泰Cube 信用卡"}, "fee": {"1.5"}, "fee_category": {"手續費"}}); !strings.Contains(next, "done=set") {
		t.Fatalf("the rule goes to %q", next)
	}
	page := served(pages, servedRequest("GET", "/app/recurring")).Body.String()
	form := url.Values{"amount": {"1000"}, "foreign": {"1"}, "terms": {regexp.MustCompile(`name="terms" value="([^"]+)"`).FindStringSubmatch(page)[1]}}
	at := regexp.MustCompile(`action="([^"]+/charged)"`).FindStringSubmatch(page)[1]
	if next := send("/app/recurring", at, form); !strings.Contains(next, "done=recorded") {
		t.Fatalf("goes to %q", next)
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction t JOIN fin_posting p ON p.transaction_id = t.id WHERE t.status = 'confirmed' AND p.book = 'expense' AND p.quantity IN (1000, 15)`); n != 2 {
		t.Errorf("%d expenses are confirmed, want the charge and its fee", n)
	}
}

func TestAChargeOfWhatIsNoLongerInUse(t *testing.T) {
	b := newBooks(t)
	b.charge("One", "2026-11-14", nil)
	made(b.ledger.ArchiveCat.ArchiveCategory(context.Background(), b.lunch.ID))
	if r := b.settle("One", "2026-11-14", "record", nil); !strings.Contains(r.Problem, "no longer in use") || !strings.Contains(r.Problem, "set_recurring_charge") {
		t.Errorf("recorded %+v", r)
	}
}

// TestAChangeDoesNotForgetWhatWasRecorded: the expenses have other names, so that only their
// amount and account say that they are the charge.
func TestAChangeDoesNotForgetWhatWasRecorded(t *testing.T) {
	b := newBooksOfAllKinds(t)
	for _, day := range []string{"2026-08-10", "2026-09-10", "2026-10-10", "2026-11-10"} {
		b.ok("record_expense", expense(map[string]any{"date": day, "lines": lunchOf("390"), "description": "媽媽"}), &struct{}{})
	}
	b.charge("孝親費", "2026-08-10", nil)
	for _, more := range []map[string]any{{"amount": "500"}, {"amount": "500", "account": "國泰銀行"}} {
		b.charge("孝親費", "2026-08-10", more)
		if got := b.due(); got != "" {
			t.Errorf("after %v, due %q", more, got)
		}
	}
}

func TestAStoppedChargeKeepsItsDaysAndItsExpenses(t *testing.T) {
	b := newBooks(t)
	b.charge("One", "2026-11-14", nil)
	b.ok("stop_recurring_charge", map[string]any{"name": "One"}, &struct{}{})
	if got := b.due(); got != "One 2026-11-14" {
		t.Fatalf("stopped on the day it is due: %q", got)
	}
	// Only the owner knows that it is One.
	var got recorded
	b.ok("record_expense", expense(map[string]any{"date": "2026-11-10", "lines": lunchOf("390"), "description": "訂閱甲"}), &got)
	was := got.Draft.ID
	b.settle("One", "2026-11-14", "link", map[string]any{"transaction_id": was})
	b.charge("Two", "2026-11-12", nil)
	if got := b.due(); got != "Two 2026-11-12" {
		t.Errorf("the expense of One is not Two: due %q", got)
	}
	// Even when One is on other days now; but then it may be.
	b.charge("One", "2026-12-14", nil)
	if got := b.due(); got != "Two 2026-11-12?" {
		t.Errorf("then due %q", got)
	}
	if r := b.settle("Two", "2026-11-12", "link", map[string]any{"transaction_id": was}); r.Problem != "" || b.due() != "" {
		t.Errorf("linked to what One was: %+v, due %q", r, b.due())
	}
}

func TestAChargeOfManyYears(t *testing.T) {
	b := newBooks(t)
	b.charge("Rent", "2025-11-14", nil)
	if _, err := b.pool.Exec(context.Background(), `UPDATE fin_recurring_charge SET starts_on = '2023-01-13'`); err != nil {
		t.Fatal(err)
	}
	b.charge("Rent", "2023-01-13", map[string]any{"amount": "500"}) // it has that first day already
	if got := strings.Split(b.due(), ", "); len(got) != 12 || got[0] != "Rent 2025-12-13" {
		t.Errorf("due %q, want those of a year", got)
	}
}
