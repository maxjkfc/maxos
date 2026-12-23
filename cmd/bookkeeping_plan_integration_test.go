package cmd_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type reconciled struct {
	Draft      *toolTransaction
	Duplicate  bool
	Recorded   string   `json:"recorded_balance"`
	Difference string   `json:"difference"`
	Rates      []string `json:"exchange_rates"`
}

func (b *books) confirm(ids ...string) {
	b.t.Helper()
	b.ok("confirm_drafts", map[string]any{"ids": ids}, &struct{}{})
}

// spend records and confirms an expense of the amount, with the changes given.
func (b *books) spend(amount string, changes map[string]any) {
	b.t.Helper()
	args := map[string]any{"lines": []map[string]any{{"category": "午餐", "amount": amount}}}
	for k, v := range changes {
		args[k] = v
	}
	var got recorded
	b.ok("record_expense", expense(args), &got)
	b.confirm(got.Draft.ID)
}

func TestReconcilingRecordsWhatIsMissing(t *testing.T) {
	b := newBooksOfAllKinds(t)
	count := func(balance, currency string, more map[string]any) map[string]any {
		args := asked(map[string]any{"account": "國泰銀行", "currency": currency, "actual_balance": balance, "no_project": false})
		for k, v := range more {
			args[k] = v
		}
		return args
	}
	b.spend("100", map[string]any{"account": "國泰銀行"})

	// Nothing is missing, and nothing is recorded, however often it is asked.
	same := count("-100", "TWD", nil)
	for n := range 2 {
		var got reconciled
		b.ok("reconcile_account", same, &got)
		if got.Draft != nil || got.Difference != "0" || got.Recorded != "-100" || got.Duplicate != (n == 1) {
			t.Fatalf("reconciled %+v, want no draft and no difference", got)
		}
	}

	// It is kept that it was done, and a late repeat is answered with it, whatever happened since.
	last := func() string {
		t.Helper()
		var got struct {
			Balances []struct {
				Last string `json:"last_reconciled"`
			}
		}
		b.ok("get_balances", map[string]any{"account": "國泰銀行"}, &got)
		return got.Balances[0].Last
	}
	if day := last(); day != "2026-11-14" {
		t.Errorf("last reconciled on %q, want today", day)
	}
	b.spend("1", map[string]any{"account": "國泰銀行"})
	var late reconciled
	b.ok("reconcile_account", same, &late)
	if late.Draft != nil || !late.Duplicate || late.Recorded != "-100" {
		t.Errorf("a late repeat gave %+v, want what came of it then", late)
	}
	for field, value := range map[string]any{"actual_balance": "-500", "account": "國泰Cube 信用卡", "currency": "USD", "date": "2026-11-13"} {
		other := maps.Clone(same)
		other[field] = value
		b.refused("reconcile_account", other, "refused", "has reconciled another balance", "new idempotency_key")
	}
	spent := expense(map[string]any{"original_text": same["original_text"], "idempotency_key": same["idempotency_key"]})
	b.refused("record_expense", spent, "refused", "another kind")
	if _, err := b.pool.Exec(t.Context(), `UPDATE fin_matched_balance SET observed_on = '2026-11-01'`); err != nil {
		t.Fatal(err)
	}

	args := count("-130.5", "TWD", nil)
	var got reconciled
	b.ok("reconcile_account", args, &got)
	if got.Draft == nil || got.Draft.Kind != "reconciliation" || got.Recorded != "-101" || got.Difference != "-29.5" {
		t.Fatalf("reconciled %+v, want a draft of the 29.5 that are missing", got)
	}
	if m := moves(*got.Draft); !slices.Equal(m, []string{"account(國泰銀行) -29.5 TWD", "expense(未記錄) 29.5 TWD =29.5"}) {
		t.Errorf("postings %q", m)
	}
	// What was missed since the last time is not of the trip that is under way.
	if got.Draft.Project != "" || got.Draft.Area != "" {
		t.Errorf("the difference went to %q and %q", got.Draft.Project, got.Draft.Area)
	}
	var again reconciled
	b.ok("reconcile_account", args, &again)
	if !again.Duplicate || again.Draft == nil || again.Draft.ID != got.Draft.ID {
		t.Errorf("a repeated call gave %+v", again)
	}

	// While it waits, what the account holds is not known.
	b.refused("reconcile_account", count("-140", "TWD", nil), "refused", "1 draft(s)", "No draft was made", "find_transactions")

	// Discarded, it does not come back.
	b.ok("discard_draft", map[string]any{"id": got.Draft.ID}, &struct{}{})
	b.refused("reconcile_account", args, "then discarded", "new idempotency_key")

	var once reconciled
	b.ok("reconcile_account", count("-130.5", "TWD", nil), &once)
	if day := last(); day != "2026-11-01" {
		t.Errorf("last reconciled on %q, want the day before: the difference is a draft", day)
	}
	b.confirm(once.Draft.ID)
	if day := last(); day != "2026-11-14" {
		t.Errorf("last reconciled on %q, want the day of the one that is confirmed", day)
	}
	if held := b.balances(); !slices.Equal(held, []string{"國泰銀行 -130.5 TWD"}) {
		t.Errorf("balances %q", held)
	}

	b.refused("reconcile_account", count("x", "TWD", nil), "actual_balance must be", "No draft was made")
	b.refused("reconcile_account", count("1.234", "TWD", nil), "refused", "decimal places")
}

func TestReconcilingAnotherCurrencyWorksTheDifferenceOut(t *testing.T) {
	b := newBooksOfAllKinds(t)
	args := func(currency, balance, twd string) map[string]any {
		a := asked(map[string]any{"account": "海妖", "currency": currency, "actual_balance": balance})
		if twd != "" {
			a["difference_twd"] = twd
		}
		return a
	}

	var got reconciled
	b.ok("reconcile_account", args("USD", "10", ""), &got)
	if m := moves(*got.Draft); !slices.Equal(m, []string{"account(海妖) 10 USD", "income(未記錄) -10 USD =-331.05"}) || len(got.Rates) != 1 {
		t.Errorf("reconciled %q with %q, want 10 USD at the rate of the day", m, got.Rates)
	}
	b.ok("reconcile_account", args("USDT", "10", "300"), &got)
	if m := moves(*got.Draft); !strings.HasSuffix(m[1], "=-300") {
		t.Errorf("reconciled %q, want the 300 of the owner", m)
	}
	var btc reconciled // no amount in TWD: the quantity is put right, and nothing is earned
	b.ok("reconcile_account", args("BTC", "0.05", ""), &btc)
	if m := moves(*btc.Draft); !slices.Equal(m, []string{"account(海妖) 0.05 BTC", "adjustment() -0.05 BTC"}) {
		t.Errorf("reconciled %q", m)
	}

	b.ok("discard_draft", map[string]any{"id": b.drafts()[2].ID}, &struct{}{}) // the USD
	rate := b.rates.rate
	b.rates.rate.Value = dec("0.0001")
	b.refused("reconcile_account", args("USD", "0.01", ""), "refused", "worth less than the ledger can hold")
	b.rates.rate, b.rates.err = rate, errors.New("connection refused")
	b.refused("reconcile_account", args("USD", "20", ""), "the difference is 20", "no exchange rate of USD", "difference_twd")
	named := args("TWD", "-7", "")
	named["project"], named["no_project"] = "沖繩", false
	b.ok("reconcile_account", named, &got)
	if got.Draft.Project != "沖繩" {
		t.Errorf("the difference went to %q, want the project that was named", got.Draft.Project)
	}
}

func TestTheDifferenceIsWorthWhatItIsWhenItIsRecorded(t *testing.T) {
	b := newBooksOfAllKinds(t)
	b.rates.meanwhile = func() {
		b.rates.meanwhile = nil
		var other reconciled
		b.ok("reconcile_account", asked(map[string]any{"account": "海妖", "currency": "USD", "actual_balance": "4", "difference_twd": "100"}), &other)
		b.confirm(other.Draft.ID)
	}
	var got reconciled
	b.ok("reconcile_account", asked(map[string]any{"account": "海妖", "currency": "USD", "actual_balance": "10"}), &got)
	if m := moves(*got.Draft); !slices.Equal(m, []string{"account(海妖) 6 USD", "income(未記錄) -6 USD =-198.63"}) {
		t.Errorf("reconciled %q, want the 6 USD that are left at the rate", m)
	}
}

func TestBalancesAndDealingsCountWhatIsConfirmed(t *testing.T) {
	b := newBooksOfAllKinds(t)
	b.spend("120", map[string]any{"shares": []map[string]any{{"party": "Joyce", "amount": "80"}}})
	b.spend("50", map[string]any{"account": "國泰銀行", "date": "2026-11-13"})
	b.ok("record_expense", expense(nil), &struct{}{}) // waits, and does not count

	type row struct{ Account, Party, Currency, Amount string }
	var got struct {
		Date     string
		Balances []row
		Dealings []row
	}
	b.ok("get_balances", map[string]any{}, &got)
	if want := []row{{"國泰Cube 信用卡", "", "TWD", "-200"}, {"國泰銀行", "", "TWD", "-50"}}; got.Date != "2026-11-14" || !slices.Equal(got.Balances, want) {
		t.Errorf("balances %+v, want %+v", got, want)
	}
	b.ok("get_balances", map[string]any{"account": "國泰銀行", "date": "2026-11-12"}, &got)
	if len(got.Balances) != 0 {
		t.Errorf("balances before anything happened: %+v", got.Balances)
	}
	b.ok("get_dealings", map[string]any{"party": "joyce"}, &got)
	if want := []row{{"", "Joyce", "TWD", "80"}}; !slices.Equal(got.Dealings, want) {
		t.Errorf("dealings %+v, want %+v", got.Dealings, want)
	}
	b.ok("get_dealings", map[string]any{"date": "2026-11-13"}, &got)
	if len(got.Dealings) != 0 {
		t.Errorf("dealings before anything happened: %+v", got.Dealings)
	}
	b.refused("get_balances", map[string]any{"account": "國泰"}, `no account is called "國泰"`)
	b.refused("get_dealings", map[string]any{"date": "昨天"}, "YYYY-MM-DD")
}

type budgetRow struct {
	Name, Budget, Spent string
	WithProjects        string `json:"spent_with_projects"`
	Over                bool
	Unallocated         string `json:"spent_unallocated"`
	Allocations         []struct {
		Category, Amount, Spent string
		Over                    bool
	}
}

type budgets struct {
	Month           string
	Areas, Projects []budgetRow
}

func TestBudgetsAreSetComparedAndTakenAway(t *testing.T) {
	b := newBooksOfAllKinds(t)
	b.spend("300", nil)                                              // goes to the trip and its area
	b.spend("700", map[string]any{"no_project": true, "area": "旅遊"}) // the area alone
	b.spend("50", map[string]any{"no_project": true, "area": "旅遊", "lines": []map[string]any{{"category": "娛樂", "amount": "50"}}})
	set := func(tool string, args map[string]any) {
		t.Helper()
		var out struct{ Done bool }
		for range 2 { // it can be said twice
			b.ok(tool, args, &out)
			if !out.Done {
				t.Errorf("%s is not done", tool)
			}
		}
	}
	read := func() budgets {
		t.Helper()
		var got budgets
		b.ok("get_budgets", map[string]any{}, &got)
		if got.Month != "2026-11" || len(got.Areas) != 1 || len(got.Projects) != 1 {
			t.Fatalf("budgets %+v, want one area and one project in 2026-11", got)
		}
		return got
	}

	set("set_area_budget", map[string]any{"area": "旅遊", "from_month": "2026-11", "amount": "1000", "allocations": []map[string]any{{"category": "飲食", "amount": "600"}}})
	set("set_project_budget", map[string]any{"project": "沖繩", "amount": "0"})
	got := read()
	area, trip := got.Areas[0], got.Projects[0]
	if area.Budget != "1000" || area.Spent != "750" || area.WithProjects != "1050" || area.Over || area.Unallocated != "50" ||
		len(area.Allocations) != 1 || area.Allocations[0].Spent != "700" || !area.Allocations[0].Over {
		t.Errorf("area %+v", area)
	}
	if trip.Budget != "0" || trip.Spent != "300" || !trip.Over {
		t.Errorf("project %+v, want a budget of nothing, exceeded", trip)
	}

	set("set_project_budget", map[string]any{"project": "沖繩", "remove": true})
	set("set_area_budget", map[string]any{"area": "旅遊", "from_month": "2026-11", "amount": "0"})
	got = read()
	if got.Areas[0].Budget != "" || got.Projects[0].Budget != "" || got.Projects[0].Over {
		t.Errorf("budgets %+v, want none left", got)
	}

	// A month to come has a budget already, which this one does not touch.
	set("set_area_budget", map[string]any{"area": "旅遊", "from_month": "2027-01", "amount": "9000"})
	var out struct {
		Later []string `json:"later_months"`
	}
	b.ok("set_area_budget", map[string]any{"area": "旅遊", "from_month": "2026-11", "amount": "0"}, &out)
	if !slices.Equal(out.Later, []string{"2027-01"}) {
		t.Errorf("later months %q, want the one that takes over", out.Later)
	}
	var january budgets
	b.ok("get_budgets", map[string]any{"month": "2027-01"}, &january)
	if january.Month != "2027-01" || len(january.Areas) != 1 || january.Areas[0].Budget != "9000" || january.Areas[0].Spent != "0" {
		t.Errorf("January %+v", january)
	}

	b.refused("set_area_budget", map[string]any{"area": "旅遊", "from_month": "11 月", "amount": "x"}, "from_month must be", "amount must be")
	b.refused("set_area_budget", map[string]any{"area": "旅行", "from_month": "2026-11", "amount": "1"}, `no area is called "旅行"`, "旅遊", "Nothing was changed")
	b.refused("set_project_budget", map[string]any{"project": "沖繩", "amount": "100", "allocations": []map[string]any{{"category": "飲食", "amount": "101"}}}, "refused", "more than the budget")
	b.refused("set_project_budget", map[string]any{"project": "沖繩", "amount": "100", "allocations": []map[string]any{{"category": "飲食", "amount": "1"}, {"category": "午餐", "amount": "1"}}}, "refused", "parent")
	b.refused("set_project_budget", map[string]any{"project": "沖繩", "amount": "1", "remove": true}, "not both")
	b.refused("set_project_budget", map[string]any{"project": "沖繩"}, "amount must be")

	// What is archived can lose its budget, and not get one.
	set("set_project_budget", map[string]any{"project": "沖繩", "amount": "100"})
	for _, table := range []string{"catalog_project", "catalog_area"} {
		if _, err := b.pool.Exec(t.Context(), `UPDATE `+table+` SET archived_at = now()`); err != nil {
			t.Fatal(err)
		}
	}
	b.refused("set_project_budget", map[string]any{"project": "沖繩", "amount": "200"}, "no project")
	set("set_project_budget", map[string]any{"project": "沖繩", "remove": true})
	b.refused("set_project_budget", map[string]any{"remove": true, "project": " "}, "no project")
	// One in use that is called the same goes before the archived one.
	b.ok("set_active_project", map[string]any{"name": "東京", "create": true}, &struct{}{})
	set("set_project_budget", map[string]any{"project": "東京", "amount": "5"})
	if _, err := b.pool.Exec(t.Context(), `UPDATE catalog_project SET name = ' 東京' WHERE name = '沖繩'`); err != nil {
		t.Fatal(err)
	}
	set("set_project_budget", map[string]any{"project": "東京", "remove": true})
	b.refused("set_area_budget", map[string]any{"area": "旅遊", "from_month": "2027-01", "amount": "1"}, "no area")
	set("set_area_budget", map[string]any{"area": "旅遊", "from_month": "2027-01", "amount": "0"})
}

type project struct {
	Name        string
	Created     bool
	DefaultArea string   `json:"default_area"`
	From        string   `json:"active_from"`
	To          string   `json:"active_to"`
	Overlapping []string `json:"overlapping_projects"`
}

func TestATripIsStartedEndedAndTakenAway(t *testing.T) {
	b := newBooksOfAllKinds(t)
	set := func(args map[string]any) project {
		t.Helper()
		var got project
		b.ok("set_active_project", args, &got)
		return got
	}
	projectOf := func(date string) string {
		t.Helper()
		var got recorded
		b.ok("record_expense", expense(map[string]any{"date": date}), &got)
		return got.Draft.Project
	}
	trip := map[string]any{"name": "福岡", "active_from": "2026-12-01", "active_to": "2026-12-05"}

	b.refused("set_active_project", trip, `no project is called "福岡"`)
	trip["create"], trip["default_area"] = true, "旅遊"
	if got := set(trip); !got.Created || got.DefaultArea != "旅遊" || got.From != "2026-12-01" || got.To != "2026-12-05" || got.Overlapping != nil {
		t.Errorf("created %+v", got)
	}
	if got := set(trip); got.Created || got.To != "2026-12-05" {
		t.Errorf("a repeated call gave %+v, want the project that is there", got)
	}
	if p := projectOf("2026-12-05"); p != "福岡" {
		t.Errorf("an expense of the last day went to %q", p)
	}

	// Ended early, and created again without days: the days it has stay.
	set(map[string]any{"name": "福岡", "active_from": "2026-12-01", "active_to": "2026-12-03"})
	if got := set(map[string]any{"name": "福岡", "create": true}); got.Created || got.To != "2026-12-03" {
		t.Errorf("created again without days: %+v", got)
	}
	if p := projectOf("2026-12-05"); p != "" {
		t.Errorf("an expense after the trip went to %q", p)
	}

	// It overlaps the other trip, so that neither applies.
	if got := set(map[string]any{"name": "福岡", "active_from": "2026-11-14", "active_to": "2026-11-15"}); !slices.Equal(got.Overlapping, []string{"沖繩"}) {
		t.Errorf("overlapping %+v", got)
	}
	if p := projectOf("2026-11-14"); p != "" {
		t.Errorf("an expense of a day of two trips went to %q", p)
	}
	if got := set(map[string]any{"name": "福岡", "clear_active_days": true}); got.From != "" {
		t.Errorf("cleared %+v", got)
	}
	if p := projectOf("2026-11-14"); p != "沖繩" {
		t.Errorf("an expense went to %q, want the trip that is left", p)
	}

	b.refused("set_active_project", map[string]any{"name": "福岡", "active_from": "2026-12-05", "active_to": "2026-12-01"}, "refused", "before the first")
	b.refused("set_active_project", map[string]any{"name": "福岡", "active_from": "2026-12-05"}, "refused", "first and its last day")
	b.refused("set_active_project", map[string]any{"name": "福岡"}, "clear_active_days")
	b.refused("set_active_project", map[string]any{"name": "福岡", "active_from": "2026-12-05", "active_to": "2026-12-06", "clear_active_days": true}, "not both")
	b.refused("set_active_project", map[string]any{"name": " ", "create": true}, "no project")
	b.refused("set_active_project", map[string]any{"name": "東\x00京", "create": true}, "refused", "NUL")
	b.refused("set_active_project", map[string]any{"name": "福岡", "clear_active_days": true, "default_area": "旅行"}, `no area is called "旅行"`)
	other := set(map[string]any{"name": "台中", "create": true})
	if !other.Created || other.DefaultArea != "" {
		t.Errorf("created %+v", other)
	}
	b.refused("set_active_project", map[string]any{"name": "台中", "clear_active_days": true, "default_area": "旅遊"}, "refused", "leave default_area out")
	b.refused("set_active_project", map[string]any{"name": "東京", "create": true, "default_area": "旅行"}, `no area is called "旅行"`)

	// Within the period of the project, when it has one; and an archived one is not made again.
	id := uuid.MustParse(b.trip.ID.String())
	if _, err := b.pool.Exec(t.Context(), `UPDATE catalog_project SET starts_on = '2026-11-14', ends_on = '2026-11-20' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	b.refused("set_active_project", map[string]any{"name": "沖繩", "active_from": "2026-11-14", "active_to": "2026-11-21"}, "refused", "2026-11-14 to 2026-11-20")
	if _, err := b.pool.Exec(t.Context(), `UPDATE catalog_project SET archived_at = now() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	b.refused("set_active_project", map[string]any{"name": "沖繩", "create": true}, "refused", "archived")
}
