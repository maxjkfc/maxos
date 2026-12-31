package cmd_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	financepg "github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// also is what a record tool answers with for an expense on an account that has a rule.
type also struct {
	recorded
	Also []struct {
		What  string
		Draft toolTransaction
	} `json:"also_recorded"`
	NotAlso string `json:"not_also_recorded"`
}

// with writes what came with an expense as "what: postings".
func (a also) with() []string {
	var out []string
	for _, w := range a.Also {
		out = append(out, w.What+": "+strings.Join(moves(w.Draft), ", "))
	}
	return out
}

var (
	ruleRemoval = regexp.MustCompile(`action="(/app/rules/[0-9a-f-]{36}/remove)"`)
	ruleSwitch  = regexp.MustCompile(`action="(/app/rules/[0-9a-f-]{36}/fee)"`)
)

func TestTheRuleOfAnAccountNotesTheRewardAndTheFeeWithAnExpense(t *testing.T) {
	b := newBooksOfAllKinds(t)
	pages := recordPages(t, b)
	ctx := context.Background()
	count := func(where string) int {
		t.Helper()
		var n int
		if err := b.pool.QueryRow(ctx, `SELECT count(*) FROM fin_transaction WHERE `+where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	get := func(path string) string {
		t.Helper()
		rec := served(pages, servedRequest("GET", path))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	send := func(path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		form.Set("token", formToken.FindStringSubmatch(get("/app/rules"))[1])
		return served(pages, sentForm(path, form))
	}
	expense := func(key, amount string, fields map[string]any) also {
		t.Helper()
		args := asked(map[string]any{
			"idempotency_key": key, "account": "國泰Cube 信用卡", "currency": "TWD", "description": "訂房",
			"lines": []map[string]any{{"category": "娛樂/其他", "amount": amount}},
		})
		for name, value := range fields {
			args[name] = value
		}
		var got also
		b.ok("record_expense", args, &got)
		return got
	}

	// No rule: the page says so, the form of an expense does not ask whether it was
	// bought abroad, and nothing comes with an expense.
	if page := get("/app/rules"); !strings.Contains(page, "還沒有設定規則") {
		t.Errorf("the page of the rules with none:\n%s", page)
	}
	if strings.Contains(get("/app/expenses/new"), `name="foreign"`) {
		t.Error("the form asks whether it was bought abroad when no rule has a fee")
	}
	if got := expense("no-rule-0001", "100", map[string]any{"foreign": true}); len(got.Also) != 0 || got.NotAlso != "" {
		t.Errorf("with no rule: %v %s", got.with(), got.NotAlso)
	}

	// A form that is not a rule stores none and comes back saying why, filled as it was.
	rule := url.Values{
		"account": {"國泰Cube 信用卡"}, "reward": {"TWD"}, "above1": {"0"}, "rate1": {"3"}, "above2": {"2,000"}, "rate2": {"1"},
		"fee": {"1.5"}, "fee_category": {"手續費"},
	}
	for name, tt := range map[string]struct{ field, value, want string }{
		"no account":                 {"account", "", "account"},
		"a tier half filled":         {"rate2", "", "number"},
		"a rate that is no number":   {"rate1", "3%", "number"},
		"tiers with no currency":     {"reward", "", "tiers"},
		"two tiers at one amount":    {"above2", "0", "tiers"},
		"a rate above a hundred":     {"rate1", "101", "range"},
		"a fee of nothing":           {"fee", "0", "fee"},
		"a fee with no category":     {"fee_category", "", "fee"},
		"a category that is not one": {"fee_category", "沒有這個類別", "gone"},
	} {
		bad := url.Values{}
		for field, values := range rule {
			bad[field] = values
		}
		bad.Set(tt.field, tt.value)
		rec := send("/app/rules", bad)
		next, err := url.Parse(rec.Header().Get("Location"))
		if rec.Code != http.StatusSeeOther || err != nil || next.Path != "/app/rules" || next.Query().Get("refused") != tt.want || next.Query().Get("above1") != "0" {
			t.Errorf("%s: %d to %q, want refused=%s", name, rec.Code, rec.Header().Get("Location"), tt.want)
		}
	}
	// A form that is refused comes back with its fee still off.
	refusedOff := url.Values{"fee_off": {"1"}, "rate1": {"3%"}}
	for field, values := range rule {
		if field != "rate1" {
			refusedOff[field] = values
		}
	}
	if next, err := url.Parse(send("/app/rules", refusedOff).Header().Get("Location")); err != nil || next.Query().Get("refused") != "number" || next.Query().Get("fee_off") != "1" {
		t.Errorf("a refused form with the fee off goes to %v, %v", next, err)
	}
	if rec := send("/app/rules", url.Values{"account": {"國泰Cube 信用卡"}}); !strings.Contains(rec.Header().Get("Location"), "refused=empty") {
		t.Errorf("a rule of nothing goes to %q", rec.Header().Get("Location"))
	}
	if page := get("/app/rules"); !strings.Contains(page, "還沒有設定規則") {
		t.Error("a form that was refused stored a rule")
	}

	// The rule: three hundredths of the first 2,000 of a month and one of the rest, and
	// 1.5 hundredths for a purchase abroad.
	if rec := send("/app/rules", rule); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/app/rules?done=set" {
		t.Fatalf("the rule: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	page := get("/app/rules")
	for _, want := range []string{"當月的消費回饋 3 %", "當月累計超過 2000 TWD 的部分回饋 1 %", "1.5 %，記到「手續費」"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page of the rules lacks %q", want)
		}
	}
	// Asked for the account, the form is filled with its rule.
	if filled := get("/app/rules?account=" + url.QueryEscape("國泰Cube 信用卡")); !strings.Contains(filled, `name="above2" value="2000"`) ||
		!strings.Contains(filled, `name="fee" value="1.5"`) || !strings.Contains(filled, `<option value="TWD" selected`) {
		t.Errorf("the form is not filled with the rule:\n%s", filled)
	}
	if !strings.Contains(get("/app/expenses/new"), `name="foreign"`) {
		t.Error("the form of an expense does not ask whether it was bought abroad")
	}

	// An expense abroad: its reward and its fee are drafts of their own.
	before := count("true")
	first := expense("abroad-00001", "1000", map[string]any{"foreign": true})
	want := []string{"reward: account(國泰Cube 信用卡) 30 TWD, reward() -30 TWD =-30", "fee: account(國泰Cube 信用卡) -15 TWD, expense(手續費) 15 TWD =15"}
	if got := first.with(); !slices.Equal(got, want) || first.NotAlso != "" {
		t.Errorf("with an expense abroad:\n got %q\nwant %q (%s)", got, want, first.NotAlso)
	}
	// What the rule added is no use of the card, nor of the category of the fee: the two
	// expenses are, and the category they were of.
	use, failed := financepg.NewTransactionRepo(b.pool).Use(ctx, dateOn(2000, time.January, 1), dateOn(2100, time.January, 1))
	if failed != nil {
		t.Fatal(failed)
	}
	spent := 0
	for _, times := range use.Spending {
		spent += times
	}
	if spent != 2 || len(use.Spending) != 1 || len(use.Categories) != 1 {
		t.Errorf("the use after an expense with a reward and a fee: accounts %v, categories %v; want one account twice and one category", use.Spending, use.Categories)
	}
	// Recorded again with its key, nothing more is.
	if again := expense("abroad-00001", "1000", map[string]any{"foreign": true}); !again.Duplicate || len(again.Also) != 2 || count("true") != before+3 {
		t.Errorf("recorded again: duplicate %v, %v, %d transactions more", again.Duplicate, again.with(), count("true")-before)
	}
	// The next one, from the page: what was spent before it counts (100 before the rule
	// and 1,000 with it), the fee does not. 900 more at three hundredths and 600 at one.
	form := get("/app/expenses/new")
	rec := served(pages, sentForm("/app/expenses", url.Values{
		"token": {formToken.FindStringSubmatch(form)[1]}, "key": {formKey.FindStringSubmatch(form)[1]}, "amount": {"1500"}, "currency": {"TWD"},
		"category": {"娛樂/其他"}, "account": {"國泰Cube 信用卡"}, "date": {"2026-11-14"}, "description": {"門票"},
	}))
	if next, err := url.Parse(rec.Header().Get("Location")); err != nil || next.Query().Get("done") != "noted" || next.Query().Get("also") != "reward" {
		t.Fatalf("the expense of the page goes to %q", rec.Header().Get("Location"))
	}
	// The drafts are told with what came with them, which is no draft of its own there.
	drafts := get("/app/expenses/drafts")
	rows := strings.Split(drafts, `<li class="card"`)[1:]
	if len(rows) != 3 || !strings.Contains(rows[0], "門票") || !strings.Contains(rows[0], "照規則的回饋・國泰Cube 信用卡") || !strings.Contains(rows[0], "&#43;33.00") ||
		!strings.Contains(rows[1], "照規則的手續費・國泰Cube 信用卡") || !strings.Contains(rows[1], "−15.00") || !strings.Contains(rows[1], "&#43;30.00") {
		t.Errorf("the drafts:\n%s", drafts)
	}
	// Changing the first is changing a purchase abroad.
	if edit := get("/app/expenses/new?replaces=" + first.Draft.ID); !strings.Contains(edit, `name="foreign" value="1" checked`) {
		t.Error("the form of a draft that has a fee is not one of a purchase abroad")
	}
	// The tools list what came with an expense as that, each with the expense it is of.
	var waiting listed
	b.ok("list_drafts", map[string]any{}, &waiting)
	with := map[string]string{}
	for _, d := range waiting.Drafts {
		if d.RecordedWith != "" {
			with[d.RecordedAs] += d.RecordedWith + " "
		}
	}
	if strings.Count(with["reward"], first.Draft.ID) != 1 || strings.Count(with["fee"], first.Draft.ID) != 1 || len(strings.Fields(with["reward"])) != 2 {
		t.Errorf("list_drafts says what came with what: %v", with)
	}

	// A draft that is changed is noted anew and the old one discarded: the old one is
	// not what the account spent besides it. The one of the page, 1,500 after 1,100,
	// was given 33; with only its description changed it is given 33 again, and not
	// what 1,500 after 2,600 would be given.
	changed := draftForm.FindStringSubmatch(get("/app/expenses/drafts"))
	edit := get("/app/expenses/new?replaces=" + changed[1])
	rec = served(pages, sentForm("/app/expenses", url.Values{
		"token": {formToken.FindStringSubmatch(edit)[1]}, "key": {formKey.FindStringSubmatch(edit)[1]}, "replaces": {changed[1]}, "amount": {"1500"}, "currency": {"TWD"},
		"category": {"娛樂/其他"}, "account": {"國泰Cube 信用卡"}, "date": {"2026-11-14"}, "description": {"門票兩張"},
	}))
	if next, err := url.Parse(rec.Header().Get("Location")); err != nil || next.Query().Get("done") != "replaced" || next.Query().Get("also") != "reward" {
		t.Fatalf("the change goes to %q", rec.Header().Get("Location"))
	}
	if rows := strings.Split(get("/app/expenses/drafts"), `<li class="card"`)[1:]; len(rows) != 3 || !strings.Contains(rows[0], "門票兩張") || !strings.Contains(rows[0], "&#43;33.00") {
		t.Errorf("the drafts after the change:\n%s", strings.Join(rows, "\n"))
	}
	if n := count("kind = 'reward' AND status = 'draft'"); n != 2 {
		t.Errorf("%d rewards are drafts after the change, want that of the first and that of the new one", n)
	}

	// Confirmed, what came with it is confirmed too.
	token := url.Values{"token": {formToken.FindStringSubmatch(get("/app/expenses/new"))[1]}}
	if rec := served(pages, sentForm("/app/expenses/"+first.Draft.ID+"/confirm", token)); rec.Code != http.StatusSeeOther {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	if n := count("status = 'confirmed'"); n != 3 {
		t.Errorf("%d transactions are confirmed, want the expense, its reward and its fee", n)
	}
	// The tools say what was confirmed with a draft: 200 above the first 2,000, at one
	// hundredth.
	solo := expense("solo-0000001", "200", nil)
	var confirmed struct {
		Transactions []toolTransaction
		Also         []toolTransaction `json:"also_confirmed"`
	}
	b.ok("confirm_drafts", map[string]any{"ids": []string{solo.Draft.ID}}, &confirmed)
	if len(confirmed.Transactions) != 1 || len(confirmed.Also) != 1 || confirmed.Also[0].Kind != "reward" || confirmed.Also[0].Status != "confirmed" {
		t.Errorf("confirm_drafts answers %+v", confirmed)
	}
	// Recorded again once it is confirmed, the rule is not looked at again.
	if again := expense("abroad-00001", "1000", map[string]any{"foreign": true}); len(again.Also) != 0 {
		t.Errorf("recorded again after it was confirmed: %v", again.with())
	}
	// Discarded, what came with it goes too: the expense of the page and its reward.
	second := draftForm.FindStringSubmatch(get("/app/expenses/drafts"))
	if second == nil {
		t.Fatal("the expense of the page is not listed")
	}
	if rec := served(pages, sentForm("/app/expenses/"+second[1]+"/discard", token)); rec.Code != http.StatusSeeOther {
		t.Fatalf("discard: %d %s", rec.Code, rec.Body)
	}
	// The one that was noted before there was a rule is left.
	if n := count("status = 'draft'"); n != 1 {
		t.Errorf("%d drafts are left, want the one of before the rule", n)
	}
	// A key that noted an expense on an account with no rule, asked again for the
	// account that has one, notes nothing with it: what counts is what was noted.
	made(b.ledger.CreateAccount.CreateAccount(ctx, usecase.CreateAccountInput{Name: "錢包", Kind: "cash"}))
	if got := expense("cash-0000001", "500", map[string]any{"account": "錢包"}); len(got.Also) != 0 {
		t.Errorf("with an expense in cash: %v", got.with())
	}
	if again := expense("cash-0000001", "500", nil); !again.Duplicate || len(again.Also) != 0 || again.NotAlso != "" || count("kind = 'reward' AND status = 'draft'") != 0 {
		t.Errorf("the key of an expense in cash, asked for the card: %v %s", again.with(), again.NotAlso)
	}

	// A reward that the owner discards by itself is not noted again with the key.
	third := expense("third-000001", "100", nil)
	if got := third.with(); !slices.Equal(got, []string{"reward: account(國泰Cube 信用卡) 3 TWD, reward() -3 TWD =-3"}) {
		t.Errorf("with the third expense: %q", got)
	}
	if rec := served(pages, sentForm("/app/expenses/"+third.Also[0].Draft.ID+"/discard", token)); rec.Code != http.StatusSeeOther {
		t.Fatalf("discard the reward: %d %s", rec.Code, rec.Body)
	}
	if again := expense("third-000001", "100", nil); len(again.Also) != 0 || again.NotAlso != "" || count("kind = 'reward' AND status = 'draft'") != 0 {
		t.Errorf("a reward that was discarded is noted again: %v %s", again.with(), again.NotAlso)
	}
	// An expense in another currency than the reward is given none, and has its fee.
	if got := expense("dollars-0001", "10", map[string]any{"currency": "USD", "foreign": true}).with(); !slices.Equal(got, []string{"fee: account(國泰Cube 信用卡) -0.15 USD, expense(手續費) 0.15 USD =4.97"}) {
		t.Errorf("with an expense in dollars: %q", got)
	}

	// In the base currency both are whole: 3 hundredths of 99 is 2.97, which is cut off
	// to 2, and 1.5 of it 1.485, which is rounded to 1.
	if got := expense("whole-000001", "99", map[string]any{"foreign": true}).with(); !slices.Equal(got, []string{
		"reward: account(國泰Cube 信用卡) 2 TWD, reward() -2 TWD =-2", "fee: account(國泰Cube 信用卡) -1 TWD, expense(手續費) 1 TWD =1",
	}) {
		t.Errorf("with an expense of 99: %q", got)
	}

	// What is recorded with an expense that is gone is not stored at all: there is no
	// such draft left that goes with nothing.
	before = count("true")
	_, err := b.ledger.RecordReward.RecordReward(ctx, usecase.RecordRewardInput{
		RecordDetails: usecase.RecordDetails{
			IdempotencyKey: "with-nothing-1", OccurredOn: day,
			Follows: &usecase.Follow{OriginID: uuid.New(), What: "reward"},
		},
		AccountID: b.cash.ID, InstrumentID: model.BaseCurrencyID, Amount: dec("5"),
	})
	if err == nil || count("true") != before {
		t.Errorf("a reward of an expense that is gone: %v, %d transactions more", err, count("true")-before)
	}

	// The fee switched off: the rule keeps it, the form of an expense no longer asks,
	// and a purchase abroad comes with its reward alone.
	feeSwitch := ruleSwitch.FindStringSubmatch(get("/app/rules"))
	if feeSwitch == nil {
		t.Fatal("the rule has no button to switch its fee")
	}
	if rec := send(feeSwitch[1], url.Values{"fee_off": {"1"}}); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/app/rules?done=fee_off" {
		t.Fatalf("switch the fee off: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if page := get("/app/rules"); !strings.Contains(page, "1.5 %，記到「手續費」（關著，不會加）") || !strings.Contains(page, ">開手續費<") || !strings.Contains(page, "當月的消費回饋 3 %") || !strings.Contains(page, "當月累計超過 2000 TWD") {
		t.Errorf("the page of the rules after the fee was switched off:\n%s", page)
	}
	if filled := get("/app/rules?account=" + url.QueryEscape("國泰Cube 信用卡")); !strings.Contains(filled, `name="fee_off" value="1" checked`) || !strings.Contains(filled, `name="fee" value="1.5"`) {
		t.Error("the form of a rule whose fee is off is not filled with that")
	}
	if strings.Contains(get("/app/expenses/new"), `name="foreign"`) {
		t.Error("the form of an expense asks whether it was bought abroad, with every fee off")
	}
	if got := expense("fee-off-0001", "100", map[string]any{"foreign": true}); len(got.Also) != 1 || got.Also[0].What != "reward" || got.NotAlso != "" {
		t.Errorf("abroad, with the fee off: %v (%s)", got.with(), got.NotAlso)
	}
	// Switching it touches nothing else of the rule, and the form stores the switch too:
	// the rule set again with the fee still off stays off, and set without it is on.
	stillOff := url.Values{"fee_off": {"1"}}
	for field, values := range rule {
		stillOff[field] = values
	}
	if rec := send("/app/rules", stillOff); rec.Header().Get("Location") != "/app/rules?done=set" {
		t.Fatalf("the rule again, its fee off: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if page := get("/app/rules"); !strings.Contains(page, "（關著，不會加）") || !strings.Contains(page, "當月的消費回饋 3 %") {
		t.Errorf("the rule that was set again with its fee off:\n%s", page)
	}
	// On again, it is charged as before.
	if rec := send(feeSwitch[1], url.Values{}); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/app/rules?done=fee_on" {
		t.Fatalf("switch the fee on: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if page := get("/app/rules"); strings.Contains(page, "（關著，不會加）") || !strings.Contains(page, ">關手續費<") {
		t.Errorf("the page of the rules after the fee was switched on:\n%s", page)
	}
	if got := expense("fee-on-00001", "100", map[string]any{"foreign": true}); len(got.Also) != 2 || got.Also[1].What != "fee" {
		t.Errorf("abroad, with the fee on again: %v (%s)", got.with(), got.NotAlso)
	}

	// Removed, nothing comes with an expense any more; what was noted stays.
	removal := ruleRemoval.FindStringSubmatch(get("/app/rules"))
	if removal == nil {
		t.Fatal("the rule has no button to remove it")
	}
	if rec := send(removal[1], url.Values{}); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/app/rules?done=removed" {
		t.Fatalf("remove: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := expense("after-000001", "100", map[string]any{"foreign": true}); len(got.Also) != 0 || count("status = 'confirmed'") != 5 {
		t.Errorf("after the rule was removed: %v", got.with())
	}
	if rec := send(removal[1], url.Values{}); rec.Code != http.StatusSeeOther {
		t.Errorf("removing it again: %d", rec.Code)
	}
	// There is nothing to switch in a rule that is gone.
	if rec := send(feeSwitch[1], url.Values{"fee_off": {"1"}}); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/app/rules?refused=switch" {
		t.Errorf("switching the fee of a rule that is gone: %d to %q", rec.Code, rec.Header().Get("Location"))
	}

	// A reward is cut off at the places of its currency, as a card pays it, and a fee is
	// rounded to them. In dollars: three hundredths of 21.95 is 0.6585.
	if rec := send("/app/rules", url.Values{
		"account": {"錢包"}, "reward": {"USD"}, "above1": {"0"}, "rate1": {"3"}, "above2": {"30"}, "rate2": {"1.5"},
		"fee": {"1.5"}, "fee_category": {"手續費"},
	}); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/app/rules?done=set" {
		t.Fatalf("the rule in dollars: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	inDollars := map[string]any{"account": "錢包", "currency": "USD"}
	if got := expense("cut-off-0001", "21.95", inDollars).with(); len(got) != 1 || !strings.HasPrefix(got[0], "reward: account(錢包) 0.65 USD,") {
		t.Errorf("the reward of 21.95 dollars: %q", got)
	}
	// Across two tiers the parts are added and cut off once: 8.05 at three hundredths is
	// 0.2415 and 2.60 at 1.5 is 0.039, which is 0.28 together and 0.27 when each is cut
	// off. The fee of 10.65 is 0.15975, which is rounded up.
	inDollars["foreign"] = true
	if got := expense("cut-off-0002", "10.65", inDollars).with(); len(got) != 2 ||
		!strings.HasPrefix(got[0], "reward: account(錢包) 0.28 USD,") || !strings.HasPrefix(got[1], "fee: account(錢包) -0.16 USD,") {
		t.Errorf("the reward and the fee of 10.65 dollars across two tiers: %q", got)
	}
}
