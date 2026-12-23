package cmd

import (
	"path/filepath"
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
	if out := e.must("void", "--yes"); !strings.Contains(out, "沒有要作廢的交易") {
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
	if got := e.statuses(l); got["void"] != 0 || got["confirmed"] != before["confirmed"] {
		t.Fatalf("void without --yes changed the ledger: %v, was %v", got, before)
	}

	if out := e.must("void", "--yes"); !strings.Contains(out, "已作廢 2 筆") {
		t.Fatalf("void --yes printed:\n%s", out)
	}
	got := e.statuses(l)
	if got["void"] != 2 || got["confirmed"] != before["confirmed"]-2 || got["draft"] != before["draft"] {
		t.Fatalf("statuses %v, were %v, want 2 confirmed ones void and the rest as they were", got, before)
	}
	if out := e.must("void", "--yes"); !strings.Contains(out, "沒有要作廢的交易") {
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

	if out := e.must("void", "--yes"); !strings.Contains(out, "已作廢 1 筆") {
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
	if out, err := e.moze("void", "--yes"); err == nil || !strings.Contains(err.Error(), "什麼都沒有動") {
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
	e.must("void", "--before-export", "--yes")
	for _, tx := range e.transactions(l) {
		january := tx.OccurredOn.Format("2006-01") == "2026-01"
		if tx.Kind != "opening" && january && tx.Status != "void" || !january && tx.Status == "void" {
			t.Errorf("%s %s of %s is %s", tx.Kind, tx.IdempotencyKey, tx.OccurredOn.Format("2006-01-02"), tx.Status)
		}
	}

	// A mapping with a guess in it says nothing of what is wrong in the ledger.
	e.override("not-reviewed", "{treatment: skip} # guessed")
	if out, err := e.moze("void", "--yes"); err == nil {
		t.Errorf("void with a guess in the mapping printed:\n%s", out)
	}
}
