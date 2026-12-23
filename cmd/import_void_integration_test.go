package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// statuses counts the transactions of the ledger by status.
func (e importEnv) statuses(l ledger) map[string]int {
	e.t.Helper()
	out := map[string]int{}
	for _, tx := range e.transactions(l) {
		out[tx.Status]++
	}
	return out
}

func applied(t *testing.T) (importEnv, ledger) {
	t.Helper()
	e := newImportEnv(t)
	e.must("plan", "--out", filepath.Join(e.dir, "report.md"))
	e.review()
	e.must("apply")
	return e, e.ledger()
}

func TestVoidTakesBackOnlyWhatIsInTheWayOnARealDatabase(t *testing.T) {
	e, l := applied(t)
	e.must("confirm", "--month", "2026-01")
	if out := e.must("void"); !strings.Contains(out, "沒有要作廢的交易") || !strings.Contains(out, "MOZE_20260401_000000.csv（2026-01-05 至 2026-04-15）") {
		t.Fatalf("void with nothing in the way printed:\n%s", out)
	}

	// One row is mapped otherwise, and another is edited in MOZE: both were confirmed.
	paid := e.rowKey("有人付款")
	e.override(paid, "{treatment: dealing, party: Amy}")
	e.editExport(amountOf("2026/01/15", "10:00", "Fake Cash", "-40", "-45"))
	out, err := e.moze("apply")
	if err == nil || !strings.Contains(out, "執行 void") {
		t.Fatalf("apply: err = %v, want it to name the command, printed:\n%s", err, out)
	}
	before := e.statuses(l)

	listed := e.must("void")
	for _, want := range []string{"已確認的內容與對照不同 1 筆", "但已確認的交易 1 筆", "Fake Cash TWD -40", "共 2 筆，還沒有動任何一筆", "--yes"} {
		if !strings.Contains(listed, want) {
			t.Errorf("void does not say %q; it printed:\n%s", want, listed)
		}
	}
	if _, err := e.moze("void", "--yes", "3"); err == nil || !strings.Contains(err.Error(), "是 2 筆，不是 3 筆") {
		t.Errorf("void of another number: err = %v", err)
	}
	if got := e.statuses(l); got["void"] != 0 || got["confirmed"] != before["confirmed"] {
		t.Fatalf("void without the number changed the ledger: %v, was %v", got, before)
	}

	if out := e.must("void", "--yes", "2"); !strings.Contains(out, "已作廢 2 筆") {
		t.Fatalf("void --yes printed:\n%s", out)
	}
	got := e.statuses(l)
	if got["void"] != 2 || got["confirmed"] != before["confirmed"]-2 || got["draft"] != before["draft"] {
		t.Fatalf("statuses %v, were %v, want 2 confirmed ones void and the rest as they were", got, before)
	}
	if out := e.must("void"); !strings.Contains(out, "沒有要作廢的交易") {
		t.Errorf("a second void printed:\n%s", out)
	}

	// And the month is the export's again.
	e.must("apply")
	e.must("confirm", "--month", "2026-01")
	if verify := e.must("verify"); !strings.Contains(verify, "沒有無法解釋的差異") {
		t.Errorf("verify printed:\n%s", verify)
	}
	if owed := e.owed(l, "Amy", "TWD").String(); owed != "-1000" {
		t.Errorf("Amy owes %s, want -1000: 300 lent, 100 and 1200 paid back", owed)
	}
}

func TestVoidOfAPlanOfInstalmentsTakesItBackAsAWholeOnARealDatabase(t *testing.T) {
	e, _ := applied(t)
	e.must("confirm", "--month", "2026-01")
	e.must("confirm", "--month", "2026-02")
	e.editExport(amountOf("2026/03/15", "23:59", "Fake 信用卡分期", "-200", "-190"))

	if out := e.must("void", "--yes", "1"); !strings.Contains(out, "已作廢 1 筆") {
		t.Fatalf("void printed:\n%s", out)
	}
	e.must("apply")
	e.must("confirm", "--month", "2026-02")
	e.must("confirm", "--month", "2026-03")
	if verify := e.must("verify"); !strings.Contains(verify, "沒有無法解釋的差異") {
		t.Errorf("verify printed:\n%s", verify)
	}
}

func TestVoidDoesNotTrustAGuessNorAnExportThatIsCutShortOnARealDatabase(t *testing.T) {
	e, l := applied(t)
	e.must("confirm", "--month", "2026-01")
	before := e.statuses(l)

	// The export lost January, and nobody says why.
	e.editExport(func(rows [][]string) [][]string {
		kept := rows[:1:1]
		for _, row := range rows[1:] {
			if !strings.HasPrefix(row[column("日期")], "2026/01") {
				kept = append(kept, row)
			}
		}
		return kept
	})
	if out, err := e.moze("void", "--yes", "1"); err == nil || !strings.Contains(err.Error(), "什麼都沒有動") {
		t.Fatalf("void of an export that begins later: err = %v, printed:\n%s", err, out)
	}
	if got := e.statuses(l); got["void"] != 0 || got["confirmed"] != before["confirmed"] {
		t.Fatalf("the refused void changed the ledger: %v, was %v", got, before)
	}

	// The user says that the rows were deleted: a list first, and then those only.
	if out := e.must("void", "--before-export"); !strings.Contains(out, "日期早於這份匯出第一列的交易") || !strings.Contains(out, "還沒有動任何一筆") {
		t.Errorf("void --before-export printed:\n%s", out)
	}
	if got := e.statuses(l); got["void"] != 0 {
		t.Fatalf("the list changed the ledger: %v", got)
	}
	e.voidAll("--before-export")
	for _, tx := range e.transactions(l) {
		january := tx.OccurredOn.Format("2006-01") == "2026-01"
		if tx.Kind != "opening" && january && tx.Status != "void" || !january && tx.Status == "void" {
			t.Errorf("%s %s of %s is %s", tx.Kind, tx.IdempotencyKey, tx.OccurredOn.Format("2006-01-02"), tx.Status)
		}
	}

	// A mapping with a guess in it says nothing of what is wrong in the ledger.
	e.override("not-reviewed", "{treatment: skip} # guessed")
	if out, err := e.moze("void"); err == nil {
		t.Errorf("void with a guess in the mapping printed:\n%s", out)
	}
}

// voidAll lists what is to be voided and voids that many, as the list says to.
func (e importEnv) voidAll(flags ...string) string {
	e.t.Helper()
	listed := e.must(append([]string{"void"}, flags...)...)
	m := regexp.MustCompile(`--yes (\d+)`).FindStringSubmatch(listed)
	if m == nil {
		e.t.Fatalf("void lists nothing:\n%s", listed)
	}
	return e.must(append([]string{"void", "--yes", m[1]}, flags...)...)
}

// settle records and confirms January, and checks that the ledger is the export's.
func (e importEnv) settle() {
	e.t.Helper()
	e.must("apply")
	e.must("confirm", "--month", "2026-01")
	if verify := e.must("verify"); !strings.Contains(verify, "沒有無法解釋的差異") {
		e.t.Errorf("verify printed:\n%s", verify)
	}
}

func TestWhatWasVoidedIsRecordedAgainWhenThePlanWantsItOnARealDatabase(t *testing.T) {
	adjusted := func(from, to string) func([][]string) [][]string {
		return amountOf("2026/01/15", "12:00", "Fake Cash", from, to)
	}
	spent := func(from, to string) func([][]string) [][]string {
		return amountOf("2026/01/15", "10:00", "Fake Cash", from, to)
	}
	t.Run("the mapping goes back before apply", func(t *testing.T) {
		e, _ := applied(t)
		e.settle()
		paid := e.rowKey("有人付款")
		e.override(paid, "{treatment: dealing, party: Amy}")
		e.voidAll()
		e.withoutOverride(paid)
		e.settle()
	})
	t.Run("a row goes back to what it was", func(t *testing.T) {
		e, _ := applied(t)
		e.settle()
		e.editExport(spent("-40", "-45"))
		e.voidAll()
		e.settle()
		e.editExport(spent("-45", "-40"))
		e.voidAll()
		e.settle()
	})
	t.Run("an adjustment goes back to what it was, twice", func(t *testing.T) {
		e, _ := applied(t)
		e.settle()
		for range 2 {
			e.editExport(adjusted("-20", "-25"))
			e.voidAll()
			e.settle()
			e.editExport(adjusted("-25", "-20"))
			e.voidAll()
			e.settle()
		}
	})
}

func TestVoidOfAnAccountThatIsMappedToAnotherTakesItsReconciliationsTooOnARealDatabase(t *testing.T) {
	e, l := applied(t)
	e.settle()
	path := filepath.Join(e.dir, "mapping.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	renamed := strings.Replace(string(data), "Fake Cash: {name: Fake Cash,", "Fake Cash: {name: Fake Wallet,", 1)
	if renamed == string(data) {
		t.Fatalf("the mapping has no account to change:\n%s", data)
	}
	if err := os.WriteFile(path, []byte(renamed), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := e.must("void"); !strings.Contains(out, "Fake Cash TWD -20") {
		t.Errorf("void does not list the reconciliation:\n%s", out)
	}
	e.voidAll()
	e.settle()
	for _, tx := range e.transactions(l) {
		if tx.Kind == "reconciliation" && tx.Status == "confirmed" && strings.HasSuffix(tx.IdempotencyKey, "~2") {
			return
		}
	}
	t.Error("the ledger has no reconciliation of a second attempt")
}

func TestVoidRefusesAnExportOlderThanTheLedgerOnARealDatabase(t *testing.T) {
	e, l := applied(t)
	e.must("confirm", "--month", "2026-01")
	e.must("confirm", "--month", "2026-02")
	before := e.statuses(l)
	// An export made at the end of January, before the row of 40 was added to it.
	e.editExport(func(rows [][]string) [][]string {
		return slices.DeleteFunc(rows, func(row []string) bool {
			return row[column("日期")] > "2026/02" && row[column("日期")] < "3" || row[column("金額")] == "-40"
		})
	})
	for _, args := range [][]string{{"void"}, {"void", "--yes", "1"}, {"void", "--before-export", "--yes", "1"}} {
		if out, err := e.moze(args...); err == nil || !strings.Contains(err.Error(), "比帳本舊") || !strings.Contains(err.Error(), "2026-01-27") {
			t.Errorf("%v: err = %v, printed:\n%s", args, err, out)
		}
	}
	if got := e.statuses(l); got["void"] != 0 || got["confirmed"] != before["confirmed"] {
		t.Errorf("the refused void changed the ledger: %v, was %v", got, before)
	}

	// The user says that it is the newest one: what is after it goes, except the opening
	// balances, which are of accounts and not of days; and then void does what it does.
	if out := e.must("void", "--after-export"); !strings.Contains(out, "日期晚於這份匯出最後一列的交易") || strings.Contains(out, "Fake Cash TWD -40") {
		t.Errorf("void --after-export printed:\n%s", out)
	}
	e.voidAll("--after-export")
	openings := 0
	for _, tx := range e.transactions(l) {
		later := tx.OccurredOn.Format("2006-01-02") > "2026-01-27"
		if tx.Kind == "opening" && later {
			openings++
		}
		if gone := tx.Status == "void"; gone != (later && tx.Kind != "opening") {
			t.Errorf("%s of %s is %s", tx.Kind, tx.OccurredOn.Format("2006-01-02"), tx.Status)
		}
	}
	if openings == 0 {
		t.Error("the opening balances after the export are gone")
	}
	if out := e.voidAll(); !strings.Contains(out, "已作廢 1 筆。") {
		t.Errorf("void printed:\n%s", out)
	}
	e.settle()
}

func TestVoidOfAReconciliationAtAnotherRateOnARealDatabase(t *testing.T) {
	e, _ := applied(t)
	e.settle()
	if err := os.WriteFile(filepath.Join(e.dir, "rates.csv"), []byte(strings.Replace(mozeRates, "USD,30", "USD,31", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := e.must("void"); !strings.Contains(out, "對帳 Fake Bank USD USD -2.5") {
		t.Errorf("void does not list the reconciliation:\n%s", out)
	}
	e.voidAll()
	e.settle()
}

func TestVoidLeavesTheDraftsThatHaveNoRowToApplyOnARealDatabase(t *testing.T) {
	e, l := applied(t)
	e.must("confirm", "--month", "2026-01")
	before := e.statuses(l)
	e.editExport(amountOf("2026/01/15", "10:00", "Fake Cash", "-40", "-45"))
	e.editExport(func(rows [][]string) [][]string {
		return slices.DeleteFunc(rows, func(row []string) bool { return row[column("日期")] == "2026/02/25" })
	})
	if out := e.must("void", "--yes", "1"); !strings.Contains(out, "已作廢 1 筆。") {
		t.Errorf("void printed:\n%s", out)
	}
	if got := e.statuses(l); got["void"] != 1 || got["draft"] != before["draft"] || got["confirmed"] != before["confirmed"]-1 {
		t.Errorf("statuses %v, were %v", got, before)
	}
}

func TestVoidBeforeTheExportDiscardsDraftsOnARealDatabase(t *testing.T) {
	e, l := applied(t)
	before := e.statuses(l)
	e.editExport(func(rows [][]string) [][]string {
		return slices.DeleteFunc(rows, func(row []string) bool { return row[column("日期")] == "2026/01/05" })
	})
	if out := e.voidAll("--before-export"); !strings.Contains(out, "已作廢 0 筆，已捨棄草稿 2 筆") {
		t.Errorf("void printed:\n%s", out)
	}
	if got := e.statuses(l); got["draft"] != before["draft"]-2 || got["void"] != 0 {
		t.Errorf("statuses %v, were %v, want two drafts gone", got, before)
	}
}

func TestVoidThatStopsHalfWaySaysHowFarItCameOnARealDatabase(t *testing.T) {
	e, l := applied(t)
	e.must("confirm", "--month", "2026-01")
	e.editExport(amountOf("2026/01/15", "10:00", "Fake Cash", "-40", "-45"))
	e.editExport(amountOf("2026/01/15", "18:00", "Fake Cash", "-10", "-15"))
	exec := func(sql string) {
		t.Helper()
		if _, err := e.pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE FUNCTION one_void() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		IF NEW.voided_at IS NOT NULL AND EXISTS (SELECT 1 FROM fin_transaction WHERE voided_at IS NOT NULL) THEN RAISE EXCEPTION 'no more'; END IF;
		RETURN NEW; END $$`)
	exec(`CREATE TRIGGER one_void BEFORE UPDATE ON fin_transaction FOR EACH ROW EXECUTE FUNCTION one_void()`)
	if out, err := e.moze("void", "--yes", "2"); err == nil || !strings.Contains(out, "已作廢 1 筆，還有 1 筆沒有處理") {
		t.Errorf("void: err = %v, printed:\n%s", err, out)
	}
	exec(`DROP TRIGGER one_void ON fin_transaction`)
	if out := e.voidAll(); !strings.Contains(out, "已作廢 1 筆。") {
		t.Errorf("the next void printed:\n%s", out)
	}
	if got := e.statuses(l); got["void"] != 2 {
		t.Errorf("statuses %v, want both void", got)
	}
}
