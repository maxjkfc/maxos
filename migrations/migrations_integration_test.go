package migrations_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/maxjkfc/maxos/internal/testpg"
	"github.com/maxjkfc/maxos/migrations"
)

func TestMain(m *testing.M) {
	os.Exit(testpg.Run(m))
}

// The two system categories 0005 seeds.
const (
	unrecordedExpense = "00000000-0000-7000-8000-000000000101"
	unrecordedIncome  = "00000000-0000-7000-8000-000000000102"
)

// newProvider returns a goose provider on the pool, which the test database has
// every migration applied to.
func newProvider(t *testing.T, pool *pgxpool.Pool) *goose.Provider {
	t.Helper()
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatalf("goose provider: %v", err)
	}
	return provider
}

func version(t *testing.T, provider *goose.Provider) int64 {
	t.Helper()
	v, err := provider.GetDBVersion(context.Background())
	if err != nil {
		t.Fatalf("get the version: %v", err)
	}
	return v
}

// pgError returns the error of the database that err is made of, and fails the
// test when it is not made of one.
func pgError(t *testing.T, err error) *pgconn.PgError {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("err = %v, want an error of the database", err)
	}
	return pgErr
}

// schema describes the ledger tables as the catalog of the database knows them:
// columns, constraints, indexes and triggers, and the rows the migrations seed.
// Two databases with the same description have the same ledger schema.
func schema(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	queries := []struct{ title, sql string }{
		// The position is the rank among the columns of the table, not the number the
		// database gave the column (ordinal_position): that number is never reused,
		// so a column that is dropped and added again has a higher one, though it is
		// still where it was.
		{"column", `SELECT table_name, rank() OVER (PARTITION BY table_name ORDER BY ordinal_position),
				column_name, data_type, is_nullable,
				COALESCE(column_default, ''), is_generated, COALESCE(generation_expression, '')
			FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name LIKE 'fin\_%'
			ORDER BY table_name, ordinal_position`},
		{"constraint", `SELECT conrelid::regclass::text, conname, pg_get_constraintdef(oid)
			FROM pg_constraint
			WHERE connamespace = 'public'::regnamespace AND conrelid::regclass::text LIKE 'fin\_%'
			ORDER BY 1, 2`},
		{"index", `SELECT tablename, indexname, indexdef FROM pg_indexes
			WHERE schemaname = 'public' AND tablename LIKE 'fin\_%'
			ORDER BY 1, 2`},
		{"trigger", `SELECT tgrelid::regclass::text, tgname, pg_get_triggerdef(oid)
			FROM pg_trigger
			WHERE NOT tgisinternal AND tgrelid::regclass::text LIKE 'fin\_%'
			ORDER BY 1, 2`},
		{"function", `SELECT proname, pg_get_functiondef(oid) FROM pg_proc
			WHERE pronamespace = 'public'::regnamespace AND proname LIKE 'fin\_%'
			ORDER BY 1`},
		{"category", `SELECT id::text, direction, COALESCE(parent_id::text, ''), name, archived_at IS NOT NULL
			FROM fin_category ORDER BY id`},
		{"instrument", `SELECT id::text, code FROM fin_instrument ORDER BY id`},
	}

	var lines []string
	for _, q := range queries {
		rows, err := pool.Query(context.Background(), q.sql)
		if err != nil {
			t.Fatalf("describe the %ss: %v", q.title, err)
		}
		for rows.Next() {
			values, err := rows.Values()
			if err != nil {
				rows.Close()
				t.Fatalf("describe the %ss: %v", q.title, err)
			}
			lines = append(lines, fmt.Sprintf("%s %v", q.title, values))
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatalf("describe the %ss: %v", q.title, err)
		}
	}
	return lines
}

// wantSameSchema fails the test, naming the lines that differ, unless the two
// descriptions are the same.
func wantSameSchema(t *testing.T, name string, got, want []string) {
	t.Helper()
	if slices.Equal(got, want) {
		return
	}
	var diff []string
	for _, line := range got {
		if !slices.Contains(want, line) {
			diff = append(diff, "  only in "+name+": "+line)
		}
	}
	for _, line := range want {
		if !slices.Contains(got, line) {
			diff = append(diff, "  missing from "+name+": "+line)
		}
	}
	t.Fatalf("%s is not the schema it should be:\n%s", name, strings.Join(diff, "\n"))
}

// latestVersion is the version of the newest migration, which the test database is
// at. The tests of an older migration begin at its version, by rolling the newer
// ones back, which an empty database lets them do.
const latestVersion = 24

// atVersion returns a database that has the migrations up to the version applied:
// the template has them all, so the newer ones are rolled back.
func atVersion(t *testing.T, want int64) (*pgxpool.Pool, *goose.Provider) {
	t.Helper()
	pool := testpg.New(t)
	provider := newProvider(t, pool)
	if v := version(t, provider); v != latestVersion {
		t.Fatalf("the test database is at version %d, want %d: the latest, which these tests roll back", v, latestVersion)
	}
	if _, err := provider.DownTo(context.Background(), want); err != nil {
		t.Fatalf("down to %04d: %v", want, err)
	}
	return pool, provider
}

func TestMigration0005GoesDownToTheSchemaOf0004AndUpAgain(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 5)
	atFive := schema(t, pool)

	// What the migrations up to 0004 make, on their own: taken by going all the way
	// down and up again, so that it is a database where 0005 never was.
	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatalf("down to the start: %v", err)
	}
	if _, err := provider.UpTo(ctx, 4); err != nil {
		t.Fatalf("up to 0004: %v", err)
	}
	atFour := schema(t, pool)
	if slices.Equal(atFour, atFive) {
		t.Fatal("the schema at 0004 is the schema at 0005: the test sees nothing of the migration")
	}

	if _, err := provider.UpTo(ctx, 5); err != nil {
		t.Fatalf("up to 0005: %v", err)
	}
	wantSameSchema(t, "the schema after up", schema(t, pool), atFive)

	if _, err := provider.DownTo(ctx, 4); err != nil {
		t.Fatalf("down to 0004: %v", err)
	}
	if v := version(t, provider); v != 4 {
		t.Fatalf("version after down = %d, want 4", v)
	}
	wantSameSchema(t, "the schema after down", schema(t, pool), atFour)

	if _, err := provider.UpTo(ctx, 5); err != nil {
		t.Fatalf("up to 0005 again: %v", err)
	}
	wantSameSchema(t, "the schema after up again", schema(t, pool), atFive)
}

// posting is a posting of the transaction seedLedger stores. A field that is
// left empty is a column that is left NULL; account and category say which of the
// fixtures it is made to, and systemCategory is the id of a system category.
type posting struct {
	book                 string
	account, category    string
	party                bool
	quantity             string
	baseAmount, discount string
	systemCategory       string
}

// seeded is a transaction that seedTransactions stores: of a kind, with postings
// and, when it is in an instalment plan, the place it has in it: "origin" for the
// transaction the plan is named for, and "period" for each of those that follow
// it, in the order they are given.
type seeded struct {
	kind     string
	plan     string
	postings []posting
}

// seedLedger stores, in a database at version 5, an account, a category of
// expenses, and one transaction of the given kind with the given postings, all in
// the base currency. The party of a posting is an id that no table knows.
func seedLedger(t *testing.T, pool *pgxpool.Pool, kind string, postings ...posting) {
	t.Helper()
	seedTransactions(t, pool, seeded{kind: kind, postings: postings})
}

// seedTransactions stores what seedLedger stores, for several transactions, which
// are in a plan when they say so: that needs a database at version 6.
func seedTransactions(t *testing.T, pool *pgxpool.Pool, transactions ...seeded) {
	t.Helper()
	ctx := context.Background()
	account, food, party, twd := uuid.New(), uuid.New(), uuid.New(), "00000000-0000-7000-8000-000000000001"
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`INSERT INTO fin_account (id, name, kind) VALUES ($1, 'cash', 'cash')`, account)
	exec(`INSERT INTO fin_category (id, direction, name) VALUES ($1, 'expense', 'food')`, food)
	var origin uuid.UUID
	position := 0
	for n, txn := range transactions {
		id, key := uuid.New(), fmt.Sprintf("migration-test-%02d", n+1)
		switch txn.plan {
		case "":
			exec(`INSERT INTO fin_transaction (id, kind, status, occurred_on, idempotency_key)
				VALUES ($1, $2, 'draft', '2026-11-14', $3)`, id, txn.kind, key)
		case "origin":
			origin, position = id, 0
			exec(`INSERT INTO fin_transaction (id, kind, status, occurred_on, idempotency_key, plan_id, plan_seq)
				VALUES ($1, $2, 'draft', '2026-11-14', $3, $1, 0)`, id, txn.kind, key)
		case "period":
			position++
			exec(`INSERT INTO fin_transaction (id, kind, status, occurred_on, idempotency_key, plan_id, plan_seq)
				VALUES ($1, $2, 'draft', '2026-11-14', $3, $4, $5)`, id, txn.kind, key, origin, position)
		default:
			t.Fatalf("plan %q: want none, \"origin\" or \"period\"", txn.plan)
		}
		for i, p := range txn.postings {
			var accountID, categoryID, partyID, base, discount any
			if p.account != "" {
				accountID = account
			}
			switch {
			case p.systemCategory != "":
				categoryID = p.systemCategory
			case p.category != "":
				categoryID = food
			}
			if p.party {
				partyID = party
			}
			if p.baseAmount != "" {
				base = p.baseAmount
			}
			if p.discount != "" {
				discount = p.discount
			}
			exec(`INSERT INTO fin_posting (id, transaction_id, seq, book, account_id, category_id, party_id,
					instrument_id, quantity, base_amount, discount)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::numeric, $10::numeric, $11::numeric)`,
				uuid.New(), id, i+1, p.book, accountID, categoryID, partyID, twd, p.quantity, base, discount)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
}

func TestMigration0005RefusesToGoDownWhileTheLedgerHoldsWhatItAddedAndLeavesTheLedgerAlone(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name     string
		kind     string
		postings []posting
	}{
		{"a dealing", "dealing", []posting{
			{book: "account", account: "cash", quantity: "-100"},
			{book: "dealing", party: true, quantity: "100"},
		}},
		{"a reward", "reward", []posting{
			{book: "account", account: "cash", quantity: "50"},
			{book: "reward", quantity: "-50", baseAmount: "-50"},
		}},
		{"a reconciliation of a quantity", "reconciliation", []posting{
			{book: "account", account: "cash", quantity: "1"},
			{book: "adjustment", quantity: "-1"},
		}},
		{"an expense with a discount", "expense", []posting{
			{book: "account", account: "cash", quantity: "-450"},
			{book: "expense", category: "food", quantity: "450", baseAmount: "450", discount: "50"},
		}},
		{"an expense with a share", "expense", []posting{
			{book: "account", account: "cash", quantity: "-500"},
			{book: "expense", category: "food", quantity: "300", baseAmount: "300"},
			{book: "dealing", party: true, quantity: "200"},
		}},
		{"a transfer with a fee, which is an expense posting that is not in an expense", "transfer", []posting{
			{book: "account", account: "cash", quantity: "-1015"},
			{book: "account", account: "cash", quantity: "1000"},
			{book: "expense", category: "food", quantity: "15", baseAmount: "15"},
		}},
		{"a posting to a system category", "expense", []posting{
			{book: "account", account: "cash", quantity: "-120"},
			{book: "expense", systemCategory: unrecordedExpense, quantity: "120", baseAmount: "120"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool, provider := atVersion(t, 5)
			seedLedger(t, pool, tt.kind, tt.postings...)
			before := schema(t, pool)

			_, err := provider.Down(ctx)

			if err == nil || !strings.Contains(err.Error(), "cannot roll back 0005_fin_dealings") {
				t.Fatalf("err = %v, want it to refuse and say which migration", err)
			}
			if v := version(t, provider); v != 5 {
				t.Errorf("version = %d after the refused Down, want 5", v)
			}
			wantSameSchema(t, "the schema after the refused Down", schema(t, pool), before)
			var transactions, postings int
			if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM fin_transaction), (SELECT count(*) FROM fin_posting)`).
				Scan(&transactions, &postings); err != nil {
				t.Fatalf("count: %v", err)
			}
			if transactions != 1 || postings != len(tt.postings) {
				t.Errorf("%d transactions and %d postings left, want the ledger untouched: 1 and %d", transactions, postings, len(tt.postings))
			}

			// Once the ledger holds none of it, it goes down.
			if _, err := pool.Exec(ctx, `DELETE FROM fin_transaction`); err != nil {
				t.Fatalf("delete the transactions: %v", err)
			}
			if _, err := provider.Down(ctx); err != nil {
				t.Fatalf("Down of an empty ledger: %v", err)
			}
			if v := version(t, provider); v != 4 {
				t.Errorf("version = %d, want 4", v)
			}
		})
	}
}

func TestMigration0005GoesDownOverOrdinaryExpensesAndTransfers(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 5)
	// What 0004 could hold, which the migration must not mistake for its own.
	seedLedger(t, pool, "expense",
		posting{book: "account", account: "cash", quantity: "-120"},
		posting{book: "expense", category: "food", quantity: "120", baseAmount: "120"},
	)

	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down: %v, want it to go down: an ordinary expense is not what 0005 added", err)
	}

	var transactions, postings int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM fin_transaction), (SELECT count(*) FROM fin_posting)`).
		Scan(&transactions, &postings); err != nil {
		t.Fatalf("count: %v", err)
	}
	if transactions != 1 || postings != 2 {
		t.Errorf("%d transactions and %d postings left, want the expense kept: 1 and 2", transactions, postings)
	}
}

// The check that keeps a category out from under a system category has to be
// dropped to put one there. Down must still stop on it, with its own message:
// the foreign key would stop the delete of the system category too, and say
// less.
func TestMigration0005RefusesToGoDownWhileACategoryIsUnderASystemCategoryAndLeavesItAlone(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct{ name, direction, parent string }{
		{"an expense category", "expense", unrecordedExpense},
		{"an income category", "income", unrecordedIncome},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pool, provider := atVersion(t, 5)
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := pool.Exec(ctx, query, args...); err != nil {
					t.Fatalf("%s: %v", query, err)
				}
			}
			// The check is put back, without a look at the rows that are there, so
			// that the database is what Down finds when it was added by hand: the
			// check is there and so is the category it keeps out.
			exec(`ALTER TABLE fin_category DROP CONSTRAINT fin_category_system_parent_check`)
			exec(`INSERT INTO fin_category (id, direction, parent_id, name) VALUES ($1, $2, $3, 'sub')`, uuid.New(), tt.direction, tt.parent)
			exec(fmt.Sprintf(`ALTER TABLE fin_category ADD CONSTRAINT fin_category_system_parent_check
				CHECK (parent_id IS NULL OR parent_id NOT IN ('%s', '%s')) NOT VALID`, unrecordedExpense, unrecordedIncome))
			before := schema(t, pool)

			_, err := provider.Down(ctx)

			pgErr := pgError(t, err)
			if pgErr.Code != "P0001" || !strings.Contains(pgErr.Message, "cannot roll back 0005_fin_dealings") {
				t.Fatalf("err = %v, want the refusal of Down, not the foreign key of the category", err)
			}
			if v := version(t, provider); v != 5 {
				t.Errorf("version = %d after the refused Down, want 5", v)
			}
			wantSameSchema(t, "the schema after the refused Down", schema(t, pool), before)

			// Once the category is gone, it goes down.
			exec(`DELETE FROM fin_category WHERE parent_id = $1`, tt.parent)
			if _, err := provider.Down(ctx); err != nil {
				t.Fatalf("Down once the category is gone: %v", err)
			}
			if v := version(t, provider); v != 4 {
				t.Errorf("version = %d, want 4", v)
			}
		})
	}
}

func TestMigration0005StopsWhereATopLevelCategoryIsAlreadyCalledUnrecorded(t *testing.T) {
	ctx := context.Background()
	for _, direction := range []string{"expense", "income"} {
		t.Run(direction, func(t *testing.T) {
			pool := testpg.New(t)
			provider := newProvider(t, pool)
			if _, err := provider.DownTo(ctx, 4); err != nil {
				t.Fatalf("down to 0004: %v", err)
			}
			if _, err := pool.Exec(ctx, `INSERT INTO fin_category (id, direction, name) VALUES ($1, $2, '未記錄')`, uuid.New(), direction); err != nil {
				t.Fatalf("insert the category: %v", err)
			}

			_, err := provider.Up(ctx)

			// The migration says what to do, in its own words: the unique index that
			// would have stopped it anyway says less.
			pgErr := pgError(t, err)
			if pgErr.Code != "P0001" || !strings.Contains(pgErr.Message, "cannot apply 0005_fin_dealings") ||
				!strings.Contains(pgErr.Message, "未記錄") || !strings.Contains(pgErr.Hint, "Rename") {
				t.Fatalf("err = %v, hint = %q, want the migration to refuse, name the category and say to rename it", err, pgErr.Hint)
			}
			if v := version(t, provider); v != 4 {
				t.Errorf("version = %d, want 4: the migration is rolled back whole", v)
			}
			var columns int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
				WHERE table_name = 'fin_posting' AND column_name IN ('party_id', 'discount')`).Scan(&columns); err != nil {
				t.Fatalf("count the columns: %v", err)
			}
			if columns != 0 {
				t.Errorf("%d of the new columns exist, want none: nothing of the migration is left", columns)
			}
		})
	}
}

func TestMigration0006GoesDownToTheSchemaOf0005AndUpAgain(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 6)
	atSix := schema(t, pool)

	// What the migrations up to 0005 make, on their own: taken by going all the way
	// down and up again, so that it is a database where 0006 never was.
	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatalf("down to the start: %v", err)
	}
	if _, err := provider.UpTo(ctx, 5); err != nil {
		t.Fatalf("up to 0005: %v", err)
	}
	atFive := schema(t, pool)
	if slices.Equal(atFive, atSix) {
		t.Fatal("the schema at 0005 is the schema at 0006: the test sees nothing of the migration")
	}

	if _, err := provider.UpTo(ctx, 6); err != nil {
		t.Fatalf("up to 0006: %v", err)
	}
	wantSameSchema(t, "the schema after up", schema(t, pool), atSix)

	if _, err := provider.DownTo(ctx, 5); err != nil {
		t.Fatalf("down to 0005: %v", err)
	}
	if v := version(t, provider); v != 5 {
		t.Fatalf("version after down = %d, want 5", v)
	}
	wantSameSchema(t, "the schema after down", schema(t, pool), atFive)

	if _, err := provider.UpTo(ctx, 6); err != nil {
		t.Fatalf("up to 0006 again: %v", err)
	}
	wantSameSchema(t, "the schema after up again", schema(t, pool), atSix)
}

func TestMigration0006RefusesToGoDownWhileTheLedgerHoldsWhatItAddedAndLeavesTheLedgerAlone(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name         string
		transactions []seeded
	}{
		{"a trade", []seeded{{kind: "trade", postings: []posting{
			{book: "account", account: "cash", quantity: "-100"},
			{book: "conversion", quantity: "100"},
		}}}},
		{"an expense paid in instalments, which is the origin of a plan", []seeded{{kind: "expense", plan: "origin", postings: []posting{
			{book: "instalment", account: "cash", quantity: "-1000"},
			{book: "expense", category: "food", quantity: "1000", baseAmount: "1000"},
		}}}},
		{"a bill instalment and its period", []seeded{
			{kind: "instalment", plan: "origin", postings: []posting{
				{book: "account", account: "cash", quantity: "1000"},
				{book: "instalment", account: "cash", quantity: "-1000"},
			}},
			{kind: "instalment", plan: "period", postings: []posting{
				{book: "instalment", account: "cash", quantity: "1000"},
				{book: "account", account: "cash", quantity: "-1000"},
			}},
		}},
		{"an expense that is the origin of a plan, though it posts nothing to the instalment book", []seeded{{kind: "expense", plan: "origin", postings: []posting{
			{book: "account", account: "cash", quantity: "-1000"},
			{book: "expense", category: "food", quantity: "1000", baseAmount: "1000"},
		}}}},
		{"a posting to the instalment book of an expense that is in no plan", []seeded{{kind: "expense", postings: []posting{
			{book: "instalment", account: "cash", quantity: "-1000"},
			{book: "expense", category: "food", quantity: "1000", baseAmount: "1000"},
		}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool, provider := atVersion(t, 6)
			seedTransactions(t, pool, tt.transactions...)
			before := schema(t, pool)

			_, err := provider.Down(ctx)

			pgErr := pgError(t, err)
			if pgErr.Code != "P0001" || !strings.Contains(pgErr.Message, "cannot roll back 0006_fin_instalments") || pgErr.Hint == "" {
				t.Fatalf("err = %v, hint = %q, want the migration to refuse, say which migration, and say what to do", err, pgErr.Hint)
			}
			if v := version(t, provider); v != 6 {
				t.Errorf("version = %d after the refused Down, want 6", v)
			}
			wantSameSchema(t, "the schema after the refused Down", schema(t, pool), before)
			wantPostings := 0
			for _, txn := range tt.transactions {
				wantPostings += len(txn.postings)
			}
			var transactions, postings int
			if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM fin_transaction), (SELECT count(*) FROM fin_posting)`).
				Scan(&transactions, &postings); err != nil {
				t.Fatalf("count: %v", err)
			}
			if transactions != len(tt.transactions) || postings != wantPostings {
				t.Errorf("%d transactions and %d postings left, want the ledger untouched: %d and %d",
					transactions, postings, len(tt.transactions), wantPostings)
			}

			// Once the ledger holds none of it, it goes down: the statement deletes the
			// periods of a plan with their origin, which the foreign key lets it.
			if _, err := pool.Exec(ctx, `DELETE FROM fin_transaction`); err != nil {
				t.Fatalf("delete the transactions: %v", err)
			}
			if _, err := provider.Down(ctx); err != nil {
				t.Fatalf("Down of a ledger that holds none of it: %v", err)
			}
			if v := version(t, provider); v != 5 {
				t.Errorf("version = %d, want 5", v)
			}
		})
	}
}

func TestMigration0006GoesDownOverWhatTheEarlierMigrationsHold(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 6)
	// What 0005 could hold, which the migration must not mistake for its own.
	seedTransactions(t, pool,
		seeded{kind: "expense", postings: []posting{
			{book: "account", account: "cash", quantity: "-450"},
			{book: "expense", category: "food", quantity: "450", baseAmount: "450", discount: "50"},
		}},
		seeded{kind: "dealing", postings: []posting{
			{book: "account", account: "cash", quantity: "-100"},
			{book: "dealing", party: true, quantity: "100"},
		}},
		seeded{kind: "exchange", postings: []posting{
			{book: "account", account: "cash", quantity: "-100"},
			{book: "conversion", quantity: "100"},
		}},
	)

	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down: %v, want it to go down: an expense, a dealing and an exchange are not what 0006 added", err)
	}

	var transactions, postings int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM fin_transaction), (SELECT count(*) FROM fin_posting)`).
		Scan(&transactions, &postings); err != nil {
		t.Fatalf("count: %v", err)
	}
	if transactions != 3 || postings != 6 {
		t.Errorf("%d transactions and %d postings left, want them kept: 3 and 6", transactions, postings)
	}
}

func TestMigration0007GoesDownToTheSchemaOf0006AndUpAgain(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 7)
	atSeven := schema(t, pool)

	// What the migrations up to 0006 make, on their own: taken by going all the way
	// down and up again, so that it is a database where 0007 never was.
	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatalf("down to the start: %v", err)
	}
	if _, err := provider.UpTo(ctx, 6); err != nil {
		t.Fatalf("up to 0006: %v", err)
	}
	atSix := schema(t, pool)
	if slices.Equal(atSix, atSeven) {
		t.Fatal("the schema at 0006 is the schema at 0007: the test sees nothing of the migration")
	}

	if _, err := provider.UpTo(ctx, 7); err != nil {
		t.Fatalf("up to 0007: %v", err)
	}
	wantSameSchema(t, "the schema after up", schema(t, pool), atSeven)

	if _, err := provider.DownTo(ctx, 6); err != nil {
		t.Fatalf("down to 0006: %v", err)
	}
	if v := version(t, provider); v != 6 {
		t.Fatalf("version after down = %d, want 6", v)
	}
	wantSameSchema(t, "the schema after down", schema(t, pool), atSix)

	if _, err := provider.UpTo(ctx, 7); err != nil {
		t.Fatalf("up to 0007 again: %v", err)
	}
	wantSameSchema(t, "the schema after up again", schema(t, pool), atSeven)
}

// seedBudgets stores, in a database at version 7, an expense category and the
// budget of an area with an allocation, and the budget of a project. The area and
// the project are ids that no table knows.
func seedBudgets(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	food, area, project, areaBudget, projectBudget := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO fin_category (id, direction, name) VALUES ($1, 'expense', 'food')`, []any{food}},
		{`INSERT INTO fin_budget (id, scope, area_id, effective_from, amount) VALUES ($1, 'area', $2, '2026-11-01', 5000)`, []any{areaBudget, area}},
		{`INSERT INTO fin_budget_allocation (budget_id, category_id, amount) VALUES ($1, $2, 2000)`, []any{areaBudget, food}},
		{`INSERT INTO fin_budget (id, scope, project_id, amount) VALUES ($1, 'project', $2, 80000)`, []any{projectBudget, project}},
	} {
		if _, err := pool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("%s: %v", stmt.sql, err)
		}
	}
}

func TestMigration0007RefusesToGoDownWhileTheDatabaseHoldsBudgetsAndLeavesThemAlone(t *testing.T) {
	ctx := context.Background()
	// A case for each scope on its own, and one for both with an allocation: a guard
	// that looks at one of the scopes only lets the budgets of the other go.
	tests := []struct {
		name string
		seed func(t *testing.T, pool *pgxpool.Pool)
	}{
		{"the budgets of an area and a project, with an allocation", seedBudgets},
		{"the budget of an area alone", func(t *testing.T, pool *pgxpool.Pool) {
			t.Helper()
			if _, err := pool.Exec(ctx, `INSERT INTO fin_budget (id, scope, area_id, effective_from, amount) VALUES ($1, 'area', $2, '2026-11-01', 5000)`, uuid.New(), uuid.New()); err != nil {
				t.Fatalf("insert the budget: %v", err)
			}
		}},
		{"the budget of a project alone", func(t *testing.T, pool *pgxpool.Pool) {
			t.Helper()
			if _, err := pool.Exec(ctx, `INSERT INTO fin_budget (id, scope, project_id, amount) VALUES ($1, 'project', $2, 0)`, uuid.New(), uuid.New()); err != nil {
				t.Fatalf("insert the budget: %v", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool, provider := atVersion(t, 7)
			tt.seed(t, pool)
			before := schema(t, pool)
			var budgets, allocations int
			if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM fin_budget), (SELECT count(*) FROM fin_budget_allocation)`).Scan(&budgets, &allocations); err != nil {
				t.Fatalf("count: %v", err)
			}

			_, err := provider.Down(ctx)

			pgErr := pgError(t, err)
			if pgErr.Code != "P0001" || !strings.Contains(pgErr.Message, "cannot roll back 0007_fin_budgets") || pgErr.Hint == "" {
				t.Fatalf("err = %v, hint = %q, want the migration to refuse, say which migration, and say what to do", err, pgErr.Hint)
			}
			if v := version(t, provider); v != 7 {
				t.Errorf("version = %d after the refused Down, want 7", v)
			}
			wantSameSchema(t, "the schema after the refused Down", schema(t, pool), before)
			var budgetsLeft, allocationsLeft int
			if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM fin_budget), (SELECT count(*) FROM fin_budget_allocation)`).Scan(&budgetsLeft, &allocationsLeft); err != nil {
				t.Fatalf("count: %v", err)
			}
			if budgetsLeft != budgets || allocationsLeft != allocations {
				t.Errorf("%d budgets and %d allocations left, want the budgets untouched: %d and %d", budgetsLeft, allocationsLeft, budgets, allocations)
			}

			// Once there is no budget, it goes down: the allocations went with theirs.
			if _, err := pool.Exec(ctx, `DELETE FROM fin_budget`); err != nil {
				t.Fatalf("delete the budgets: %v", err)
			}
			if _, err := provider.Down(ctx); err != nil {
				t.Fatalf("Down of a database with no budget: %v", err)
			}
			if v := version(t, provider); v != 6 {
				t.Errorf("version = %d, want 6", v)
			}
		})
	}
}

func TestMigration0007GoesDownOverWhatTheEarlierMigrationsHold(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 7)
	// The ledger, which the migration must not mistake for budgets: it does not touch it.
	seedTransactions(t, pool,
		seeded{kind: "expense", postings: []posting{
			{book: "account", account: "cash", quantity: "-450"},
			{book: "expense", category: "food", quantity: "450", baseAmount: "450"},
		}},
		seeded{kind: "exchange", postings: []posting{
			{book: "account", account: "cash", quantity: "-100"},
			{book: "conversion", quantity: "100"},
		}},
	)

	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down: %v, want it to go down: a ledger without budgets is not what 0007 added", err)
	}

	var transactions, postings int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM fin_transaction), (SELECT count(*) FROM fin_posting)`).
		Scan(&transactions, &postings); err != nil {
		t.Fatalf("count: %v", err)
	}
	if transactions != 2 || postings != 4 {
		t.Errorf("%d transactions and %d postings left, want them kept: 2 and 4", transactions, postings)
	}
}

func TestMigration0008GoesDownToTheSchemaOf0007AndUpAgain(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 8)
	atEight := schema(t, pool)

	// What the migrations up to 0007 make, on their own: taken by going all the way
	// down and up again, so that it is a database where 0008 never was.
	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatalf("down to the start: %v", err)
	}
	if _, err := provider.UpTo(ctx, 7); err != nil {
		t.Fatalf("up to 0007: %v", err)
	}
	atSeven := schema(t, pool)
	if slices.Equal(atSeven, atEight) {
		t.Fatal("the schema at 0007 is the schema at 0008: the test sees nothing of the migration")
	}

	if _, err := provider.UpTo(ctx, 8); err != nil {
		t.Fatalf("up to 0008: %v", err)
	}
	wantSameSchema(t, "the schema after up", schema(t, pool), atEight)

	if _, err := provider.DownTo(ctx, 7); err != nil {
		t.Fatalf("down to 0007: %v", err)
	}
	if v := version(t, provider); v != 7 {
		t.Fatalf("version after down = %d, want 7", v)
	}
	wantSameSchema(t, "the schema after down", schema(t, pool), atSeven)

	if _, err := provider.UpTo(ctx, 8); err != nil {
		t.Fatalf("up to 0008 again: %v", err)
	}
	wantSameSchema(t, "the schema after up again", schema(t, pool), atEight)
}

// statementsHeld counts what 0008 added that a database holds: the accounts that
// have a closing day or a payment due day, and the transactions that have a
// posting date.
func statementsHeld(t *testing.T, pool *pgxpool.Pool) (accounts, transactions int) {
	t.Helper()
	err := pool.QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM fin_account WHERE closing_day IS NOT NULL OR payment_due_day IS NOT NULL),
		(SELECT count(*) FROM fin_transaction WHERE posted_on IS NOT NULL)`).Scan(&accounts, &transactions)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	return accounts, transactions
}

func TestMigration0008RefusesToGoDownWhileTheDatabaseHoldsClosingDaysDueDaysOrPostingDatesAndLeavesThemAlone(t *testing.T) {
	ctx := context.Background()
	exec := func(t *testing.T, pool *pgxpool.Pool, query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	// A case for each thing the migration added that the guard has to look at, and
	// what takes it away again. A guard that looks at the closing day only lets the
	// posting dates go, and the other way round.
	tests := []struct {
		name  string
		seed  func(t *testing.T, pool *pgxpool.Pool)
		clear string
	}{
		{"a closing day", func(t *testing.T, pool *pgxpool.Pool) {
			t.Helper()
			exec(t, pool, `INSERT INTO fin_account (id, name, kind, closing_day) VALUES ($1, 'card', 'card', 5)`, uuid.New())
		}, `UPDATE fin_account SET closing_day = NULL`},
		{"a closing day and a payment due day", func(t *testing.T, pool *pgxpool.Pool) {
			t.Helper()
			exec(t, pool, `INSERT INTO fin_account (id, name, kind, closing_day, payment_due_day) VALUES ($1, 'card', 'card', 5, 20)`, uuid.New())
		}, `UPDATE fin_account SET closing_day = NULL, payment_due_day = NULL`},
		// The check that a due day needs a closing day has to be dropped to put one
		// here, and is put back without a look at the rows, so that the database is what
		// Down finds when it was added by hand. The guard still has to stop on it.
		{"a payment due day that no closing day goes with", func(t *testing.T, pool *pgxpool.Pool) {
			t.Helper()
			exec(t, pool, `ALTER TABLE fin_account DROP CONSTRAINT fin_account_payment_due_day_closing_day_check`)
			exec(t, pool, `INSERT INTO fin_account (id, name, kind, payment_due_day) VALUES ($1, 'card', 'card', 20)`, uuid.New())
			exec(t, pool, `ALTER TABLE fin_account ADD CONSTRAINT fin_account_payment_due_day_closing_day_check
				CHECK (payment_due_day IS NULL OR closing_day IS NOT NULL) NOT VALID`)
		}, `UPDATE fin_account SET payment_due_day = NULL`},
		{"a posting date", func(t *testing.T, pool *pgxpool.Pool) {
			t.Helper()
			seedLedger(t, pool, "expense",
				posting{book: "account", account: "cash", quantity: "-120"},
				posting{book: "expense", category: "food", quantity: "120", baseAmount: "120"},
			)
			exec(t, pool, `UPDATE fin_transaction SET posted_on = '2026-11-20'`)
		}, `UPDATE fin_transaction SET posted_on = NULL`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool, provider := atVersion(t, 8)
			tt.seed(t, pool)
			before := schema(t, pool)
			accounts, transactions := statementsHeld(t, pool)
			if accounts+transactions == 0 {
				t.Fatal("the case holds nothing of what 0008 added: it tests nothing")
			}

			_, err := provider.Down(ctx)

			pgErr := pgError(t, err)
			if pgErr.Code != "P0001" || !strings.Contains(pgErr.Message, "cannot roll back 0008_fin_card_statements") || pgErr.Hint == "" {
				t.Fatalf("err = %v, hint = %q, want the migration to refuse, say which migration, and say what to do", err, pgErr.Hint)
			}
			if v := version(t, provider); v != 8 {
				t.Errorf("version = %d after the refused Down, want 8", v)
			}
			wantSameSchema(t, "the schema after the refused Down", schema(t, pool), before)
			if a, tx := statementsHeld(t, pool); a != accounts || tx != transactions {
				t.Errorf("%d accounts and %d transactions hold them after the refused Down, want them untouched: %d and %d", a, tx, accounts, transactions)
			}

			// Once nothing holds them, it goes down.
			exec(t, pool, tt.clear)
			if _, err := provider.Down(ctx); err != nil {
				t.Fatalf("Down of a database that holds none of them: %v", err)
			}
			if v := version(t, provider); v != 7 {
				t.Errorf("version = %d, want 7", v)
			}
		})
	}
}

func TestMigration0009GoesDownUnlessATransactionIsLinkedToTheInbox(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 9)
	seedLedger(t, pool, "expense",
		posting{book: "account", account: "cash", quantity: "-120"},
		posting{book: "expense", category: "food", quantity: "120", baseAmount: "120"},
	)
	atNine := schema(t, pool) // with the category just seeded, which it lists too

	if _, err := pool.Exec(ctx, `UPDATE fin_transaction SET inbox_item_id = $1`, uuid.New()); err != nil {
		t.Fatalf("link the transaction: %v", err)
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("Down succeeded and dropped the link of a transaction")
	}
	var linked int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM fin_transaction WHERE inbox_item_id IS NOT NULL`).Scan(&linked); err != nil || linked != 1 {
		t.Fatalf("%d linked transactions after the refusal (err %v), want 1", linked, err)
	}

	if _, err := pool.Exec(ctx, `UPDATE fin_transaction SET inbox_item_id = NULL`); err != nil {
		t.Fatalf("clear the link: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with no link: %v", err)
	}
	if _, err := provider.UpTo(ctx, 9); err != nil {
		t.Fatalf("up to 0009 again: %v", err)
	}
	wantSameSchema(t, "the schema after up again", schema(t, pool), atNine)
}

func TestMigration0008GoesDownOverWhatTheEarlierMigrationsHold(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 8)
	// A card with no closing day, and a ledger with no posting date: what 0007 could
	// hold, which the migration must not mistake for its own.
	if _, err := pool.Exec(ctx, `INSERT INTO fin_account (id, name, kind) VALUES ($1, 'card', 'card')`, uuid.New()); err != nil {
		t.Fatalf("insert the card: %v", err)
	}
	seedLedger(t, pool, "expense",
		posting{book: "account", account: "cash", quantity: "-120"},
		posting{book: "expense", category: "food", quantity: "120", baseAmount: "120"},
	)

	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down: %v, want it to go down: a card with no days and a transaction with no posting date are not what 0008 added", err)
	}

	var accounts, transactions int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM fin_account), (SELECT count(*) FROM fin_transaction)`).Scan(&accounts, &transactions); err != nil {
		t.Fatalf("count: %v", err)
	}
	if accounts != 2 || transactions != 1 {
		t.Errorf("%d accounts and %d transactions left, want them kept: 2 and 1", accounts, transactions)
	}
}

func TestMigration0010GoesDownUnlessAReconciliationIsKept(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 10)
	seedLedger(t, pool, "expense",
		posting{book: "account", account: "cash", quantity: "-120"},
		posting{book: "expense", category: "food", quantity: "120", baseAmount: "120"},
	)
	atTen := schema(t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO fin_matched_balance (idempotency_key, account_id, instrument_id, observed_on, quantity)
		SELECT 'a-key-of-it', account_id, instrument_id, '2026-11-14', -120 FROM fin_posting WHERE book = 'account'`); err != nil {
		t.Fatalf("keep a reconciliation: %v", err)
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("Down succeeded and dropped a reconciliation")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_matched_balance`); err != nil {
		t.Fatalf("clear it, which the refusal has to have left: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with none: %v", err)
	}
	if _, err := provider.UpTo(ctx, 10); err != nil {
		t.Fatalf("up to 0010 again: %v", err)
	}
	wantSameSchema(t, "the schema after up again", schema(t, pool), atTen)
}

func TestMigration0011GoesDownUnlessAChargeIsKept(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 11)
	seedLedger(t, pool, "expense",
		posting{book: "account", account: "cash", quantity: "-120"},
		posting{book: "expense", category: "food", quantity: "120", baseAmount: "120"},
	)
	atEleven := schema(t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO fin_recurring_charge (id, name, account_id, instrument_id, category_id, amount, every_months, starts_on)
		SELECT gen_random_uuid(), 'rent', a.account_id, a.instrument_id, e.category_id, 120, 1, '2026-11-14'
		FROM fin_posting a, fin_posting e WHERE a.book = 'account' AND e.book = 'expense'`); err != nil {
		t.Fatalf("keep a charge: %v", err)
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("Down succeeded and dropped a recurring charge")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_recurring_charge`); err != nil {
		t.Fatalf("clear it, which the refusal has to have left: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with none: %v", err)
	}
	if _, err := provider.UpTo(ctx, 11); err != nil {
		t.Fatalf("up to 0011 again: %v", err)
	}
	wantSameSchema(t, "the schema after up again", schema(t, pool), atEleven)
}

func TestMigration0012GoesDownUnlessACostIsKept(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 12)
	atTwelve := schema(t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO fin_cost_basis (instrument_id, as_of, unit_cost) SELECT id, '2026-11-14', 0 FROM fin_instrument LIMIT 1`); err != nil {
		t.Fatalf("keep a cost: %v", err)
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("Down succeeded and dropped a cost that the owner gave")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_cost_basis`); err != nil {
		t.Fatalf("clear it, which the refusal has to have left: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with none: %v", err)
	}
	if _, err := provider.UpTo(ctx, 12); err != nil {
		t.Fatalf("up to 0012 again: %v", err)
	}
	wantSameSchema(t, "the schema after up again", schema(t, pool), atTwelve)
}

func TestMigration0013GoesDownUnlessAChangeOfSharesOrADividendIsKept(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 13)
	atThirteen := schema(t, pool)
	exec := func(sql string) error {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, sql); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if err := exec(`INSERT INTO fin_transaction (id, kind, status, occurred_on, idempotency_key, dividend_of)
		SELECT gen_random_uuid(), 'expense', 'draft', '2026-11-14', 'not-a-dividend', id FROM fin_instrument LIMIT 1`); err == nil || pgError(t, err).ConstraintName != "fin_transaction_dividend_of_check" {
		t.Errorf("an expense that is a dividend: %v", err)
	}
	for _, kept := range []struct{ kind, dividend string }{{"share_change", "NULL"}, {"income", "id"}} {
		if err := exec(`WITH t AS (INSERT INTO fin_transaction (id, kind, status, occurred_on, idempotency_key, dividend_of)
				SELECT gen_random_uuid(), '` + kept.kind + `', 'draft', '2026-11-14', 'kept-` + kept.kind + `', ` + kept.dividend + ` FROM fin_instrument LIMIT 1 RETURNING id)
			INSERT INTO fin_posting (id, transaction_id, seq, book, instrument_id, quantity)
				SELECT gen_random_uuid(), t.id, s.seq, 'conversion', (SELECT id FROM fin_instrument LIMIT 1), s.quantity FROM t, (VALUES (1, 1), (2, -1)) AS s(seq, quantity)`); err != nil {
			t.Fatalf("keep one: %v", err)
		}
		if _, err := provider.Down(ctx); err == nil {
			t.Fatalf("Down succeeded with a %s", kept.kind)
		}
		if err := exec(`DELETE FROM fin_transaction`); err != nil {
			t.Fatalf("clear it, which the refusal has to have left: %v", err)
		}
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with none: %v", err)
	}
	if _, err := provider.UpTo(ctx, 13); err != nil {
		t.Fatalf("up to 0013 again: %v", err)
	}
	wantSameSchema(t, "the schema after up again", schema(t, pool), atThirteen)
}

func TestMigration0014GoesDownUnlessAPriceIsKept(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 14)
	atFourteen := schema(t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO fin_price (instrument_id, on_day, price) SELECT id, '2026-11-14', 1 FROM fin_instrument LIMIT 1`); err != nil {
		t.Fatalf("keep a price: %v", err)
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("Down succeeded and dropped a price that was kept")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_price`); err != nil {
		t.Fatalf("clear it, which the refusal has to have left: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with none: %v", err)
	}
	if _, err := provider.UpTo(ctx, 14); err != nil {
		t.Fatalf("up to 0014 again: %v", err)
	}
	wantSameSchema(t, "the schema after up again", schema(t, pool), atFourteen)
}

func TestMigration0015GoesDownUnlessAGoalIsSet(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 15)
	atFifteen := schema(t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO fin_goal (amount) VALUES (1000000)`); err != nil {
		t.Fatalf("set a goal: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO fin_goal (single, amount) VALUES (false, 1)`); err == nil || pgError(t, err).ConstraintName != "fin_goal_single_check" {
		t.Errorf("a second goal: %v", err)
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("Down succeeded and dropped the goal that the owner set")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_goal`); err != nil {
		t.Fatalf("clear it, which the refusal has to have left: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with none: %v", err)
	}
	if _, err := provider.UpTo(ctx, 15); err != nil {
		t.Fatalf("up to 0015 again: %v", err)
	}
	wantSameSchema(t, "the schema after up again", schema(t, pool), atFifteen)
}

// What was asked of a model before 0024 is taken over with what it cost, and 0024 goes down
// only when nothing is kept in what it made.
func TestMigration0024TakesOverWhatWasAskedAndGoesDownUnlessSomethingIsKept(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 24)
	if _, err := provider.DownTo(ctx, 23); err != nil {
		t.Fatalf("down with nothing kept: %v", err)
	}
	for _, sql := range []string{
		`INSERT INTO fin_scan (id, actor, requested_at, status, finished_at, model, input_tokens, output_tokens) VALUES
			('018f0000-0000-7000-8000-000000000241', 'x', '2026-12-31 15:00Z', 'done', now(), 'claude-sonnet-5-6', 6750, 467),
			('018f0000-0000-7000-8000-000000000242', 'x', now(), 'failed', now(), '', 0, 0)`,
		`INSERT INTO fin_invoice_fetch (id, actor, requested_at, status, finished_at, model, input_tokens, output_tokens) VALUES
			('018f0000-0000-7000-8000-000000000243', 'x', now(), 'done', now(), 'another', 100, 10)`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := provider.UpTo(ctx, 24); err != nil {
		t.Fatalf("up to 0024: %v", err)
	}
	var got []string
	rows, err := pool.Query(ctx, `SELECT concat_ws(' ', purpose, right(subject_id::text, 3), model, input_tokens, output_tokens, COALESCE(trim_scale(cost_usd)::text, '?')) FROM fin_model_call ORDER BY purpose`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var row string
		if err := rows.Scan(&row); err != nil {
			t.Fatal(err)
		}
		got = append(got, row)
	}
	if want := []string{"invoices 243 another 100 10 ?", "scan 241 claude-sonnet-5-6 6750 467 0.01817"}; rows.Err() != nil || !slices.Equal(got, want) {
		t.Errorf("taken over: %q, %v, want %q", got, rows.Err(), want)
	}
	if _, err := provider.DownTo(ctx, 23); err == nil {
		t.Error("0024 went down with calls kept")
	}
	if v := version(t, provider); v != 24 {
		t.Errorf("the version after the refusal is %d", v)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_model_call`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO fin_scan_picture (scan_id, media_type, data) VALUES ('018f0000-0000-7000-8000-000000000241', 'image/jpeg', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 23); err == nil {
		t.Error("0024 went down with a picture kept")
	}
}

func TestMigration0023GoesDownUnlessAFeeWasSwitchedOff(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 23)
	atTwentyThree := schema(t, pool)
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("down to 0022: %v", err)
	}
	account, fees := "018f0000-0000-7000-8000-000000000023", "018f0000-0000-7000-8000-000000000123"
	if _, err := pool.Exec(ctx, `INSERT INTO fin_account (id, name, kind) VALUES ($1, 'card', 'card')`, account); err != nil {
		t.Fatalf("an account: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO fin_category (id, direction, name) VALUES ($1, 'expense', 'fees')`, fees); err != nil {
		t.Fatalf("a category: %v", err)
	}
	// A rule that was set before the switch was there keeps its fee, and has it on.
	if _, err := pool.Exec(ctx, `INSERT INTO fin_account_rule (account_id, fee_pct, fee_category_id) VALUES ($1, 1.5, $2)`, account, fees); err != nil {
		t.Fatalf("set a rule at 0022: %v", err)
	}
	if _, err := provider.UpTo(ctx, 23); err != nil {
		t.Fatalf("up to 0023 with a rule: %v", err)
	}
	var off bool
	var pct, category string
	if err := pool.QueryRow(ctx, `SELECT fee_off, fee_pct::text, fee_category_id::text FROM fin_account_rule`).Scan(&off, &pct, &category); err != nil || off || pct != "1.5" || category != fees {
		t.Errorf("the rule after 0023: off %v, fee %s of %s, %v", off, pct, category, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE fin_account_rule SET fee_off = true`); err != nil {
		t.Fatalf("switch it off: %v", err)
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("Down succeeded and forgot that the owner switched a fee off")
	}
	if _, err := pool.Exec(ctx, `UPDATE fin_account_rule SET fee_off = false`); err != nil {
		t.Fatalf("switch it on, which the refusal has to have left: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with none off: %v", err)
	}
	var kept int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM fin_account_rule`).Scan(&kept); err != nil || kept != 1 {
		t.Errorf("%d rules are left after Down, want the one that was set, %v", kept, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_account_rule; DELETE FROM fin_account WHERE id = '`+account+`'; DELETE FROM fin_category WHERE id = '`+fees+`'`); err != nil {
		t.Fatalf("clear it: %v", err)
	}
	if _, err := provider.UpTo(ctx, 23); err != nil {
		t.Fatalf("up to 0023 again: %v", err)
	}
	wantSameSchema(t, "the schema after down and up again", schema(t, pool), atTwentyThree)
}

func TestMigration0022GoesDownUnlessARuleWasSet(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 22)
	account := "018f0000-0000-7000-8000-000000000022"
	if _, err := pool.Exec(ctx, `INSERT INTO fin_account (id, name, kind) VALUES ($1, 'card', 'card')`, account); err != nil {
		t.Fatalf("an account: %v", err)
	}
	rule := `INSERT INTO fin_account_rule (account_id, reward_instrument_id, fee_pct, fee_category_id) VALUES ($1, (SELECT id FROM fin_instrument LIMIT 1), $2, $3)`
	if _, err := pool.Exec(ctx, rule, account, nil, nil); err != nil {
		t.Fatalf("set a rule: %v", err)
	}
	// An account has one rule.
	if _, err := pool.Exec(ctx, rule, account, nil, nil); err == nil || pgError(t, err).ConstraintName != "fin_account_rule_pkey" {
		t.Errorf("a second rule of the account: %v", err)
	}
	// A fee has no category of its own here, and there is no category without a fee.
	if _, err := pool.Exec(ctx, `UPDATE fin_account_rule SET fee_pct = 1.5`); err == nil || pgError(t, err).ConstraintName != "fin_account_rule_fee_check" {
		t.Errorf("a fee with no category: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE fin_account_rule SET reward_instrument_id = NULL`); err == nil || pgError(t, err).ConstraintName != "fin_account_rule_some_check" {
		t.Errorf("a rule of nothing: %v", err)
	}
	tier := `INSERT INTO fin_reward_tier (account_id, above, rate_pct) VALUES ($1, $2, $3)`
	if _, err := pool.Exec(ctx, tier, account, 0, 3); err != nil {
		t.Fatalf("a tier: %v", err)
	}
	for name, row := range map[string][2]any{
		"fin_reward_tier_pkey":        {0, 1},
		"fin_reward_tier_above_check": {-1, 1},
		"fin_reward_tier_rate_check":  {5, 100.5},
	} {
		if _, err := pool.Exec(ctx, tier, account, row[0], row[1]); err == nil || pgError(t, err).ConstraintName != name {
			t.Errorf("a tier that %s refuses: %v", name, err)
		}
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("Down succeeded and dropped the rule that the owner set")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_account_rule; DELETE FROM fin_account WHERE id = '`+account+`'`); err != nil {
		t.Fatalf("clear it, which the refusal has to have left: %v", err)
	}
	var tiers int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM fin_reward_tier`).Scan(&tiers); err != nil || tiers != 0 {
		t.Errorf("%d tiers are left of a rule that is gone, %v", tiers, err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with none: %v", err)
	}
	atTwentyOne := schema(t, pool)
	if _, err := provider.UpTo(ctx, 22); err != nil {
		t.Fatalf("up to 0022 again: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down again: %v", err)
	}
	wantSameSchema(t, "the schema after up and down again", schema(t, pool), atTwentyOne)
}

func TestMigration0021GoesDownUnlessInvoicesWereFetched(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 21)
	fetch := `INSERT INTO fin_invoice_fetch (id, actor, requested_at, status, finished_at, found) VALUES ($1, 'schedule', now(), $2, $3, $4)`
	id := "018f0000-0000-7000-8000-000000000001"
	if _, err := pool.Exec(ctx, fetch, id, "pending", nil, 0); err != nil {
		t.Fatalf("begin a fetch: %v", err)
	}
	for name, row := range map[string][3]any{
		"fin_invoice_fetch_status_check":   {"fetched", "2026-12-25T00:00:00Z", 0},
		"fin_invoice_fetch_finished_check": {"done", nil, 0},
		"fin_invoice_fetch_counts_check":   {"pending", nil, -1},
	} {
		if _, err := pool.Exec(ctx, fetch, "018f0000-0000-7000-8000-000000000002", row[0], row[1], row[2]); err == nil || pgError(t, err).ConstraintName != name {
			t.Errorf("a row that %s refuses: %v", name, err)
		}
	}
	invoice := `INSERT INTO fin_invoice (term, number, day, amount, currency, fetch_id, first_seen_at) VALUES ($1, 'AB12345678', '2026-12-01', 100, 'TWD', $2, now())`
	if _, err := pool.Exec(ctx, invoice, "11512", id); err != nil {
		t.Fatalf("keep an invoice: %v", err)
	}
	// A number is kept once in a term, and again in another.
	if _, err := pool.Exec(ctx, invoice, "11512", id); err == nil || pgError(t, err).ConstraintName != "fin_invoice_pkey" {
		t.Errorf("the same invoice twice: %v", err)
	}
	if _, err := pool.Exec(ctx, invoice, "11612", id); err != nil {
		t.Errorf("the same number in another term: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE fin_invoice SET attempts = -1 WHERE term = '11612'`); err == nil || pgError(t, err).ConstraintName != "fin_invoice_attempts_check" {
		t.Errorf("fewer attempts than none: %v", err)
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("Down succeeded and dropped what was fetched")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_invoice; DELETE FROM fin_invoice_fetch`); err != nil {
		t.Fatalf("clear it, which the refusal has to have left: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with none: %v", err)
	}
	atTwenty := schema(t, pool)
	if _, err := provider.UpTo(ctx, 21); err != nil {
		t.Fatalf("up to 0021 again: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down again: %v", err)
	}
	wantSameSchema(t, "the schema after up and down again", schema(t, pool), atTwenty)
}

func TestMigration0020GoesDownUnlessAPictureWasGiven(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 20)
	insert := `INSERT INTO fin_scan (id, actor, requested_at, status, finished_at, entries) VALUES (gen_random_uuid(), 'me', now(), $1, $2, $3)`
	if _, err := pool.Exec(ctx, insert, "pending", nil, "[]"); err != nil {
		t.Fatalf("give a picture: %v", err)
	}
	for name, row := range map[string][3]any{
		"fin_scan_status_check":   {"read", "2026-11-14T00:00:00Z", "[]"},
		"fin_scan_finished_check": {"done", nil, "[]"},
		"fin_scan_entries_check":  {"pending", nil, `{"entries": []}`},
	} {
		if _, err := pool.Exec(ctx, insert, row[0], row[1], row[2]); err == nil || pgError(t, err).ConstraintName != name {
			t.Errorf("a row that %s refuses: %v", name, err)
		}
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("Down succeeded and dropped what was read")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_scan`); err != nil {
		t.Fatalf("clear it, which the refusal has to have left: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with none: %v", err)
	}
	atNineteen := schema(t, pool)
	if _, err := provider.UpTo(ctx, 20); err != nil {
		t.Fatalf("up to 0020 again: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down again: %v", err)
	}
	wantSameSchema(t, "the schema after up and down again", schema(t, pool), atNineteen)
}

func TestMigration0019GoesDownUnlessSomethingWasAsked(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 19)
	insert := `INSERT INTO fin_analysis (id, month, actor, requested_at, status, finished_at) VALUES (gen_random_uuid(), $1, 'me', now(), $2, $3)`
	if _, err := pool.Exec(ctx, insert, "2026-10-01", "pending", nil); err != nil {
		t.Fatalf("ask for an analysis: %v", err)
	}
	for name, row := range map[string][3]any{
		"fin_analysis_month_check":    {"2026-10-02", "pending", nil},
		"fin_analysis_status_check":   {"2026-10-01", "asked", "2026-11-14T00:00:00Z"},
		"fin_analysis_finished_check": {"2026-10-01", "done", nil},
	} {
		if _, err := pool.Exec(ctx, insert, row[0], row[1], row[2]); err == nil || pgError(t, err).ConstraintName != name {
			t.Errorf("a row that %s refuses: %v", name, err)
		}
	}
	if _, err := pool.Exec(ctx, insert, "2026-10-01", "pending", "2026-11-14T00:00:00Z"); err == nil || pgError(t, err).ConstraintName != "fin_analysis_finished_check" {
		t.Errorf("a pending one that is finished: %v", err)
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("Down succeeded and dropped what was asked")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_analysis`); err != nil {
		t.Fatalf("clear it, which the refusal has to have left: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with none: %v", err)
	}
	atEighteen := schema(t, pool)
	if _, err := provider.UpTo(ctx, 19); err != nil {
		t.Fatalf("up to 0019 again: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down again: %v", err)
	}
	wantSameSchema(t, "the schema after up and down again", schema(t, pool), atEighteen)
}

func TestMigration0018GoesDownUnlessTheImportIsRetired(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 18)
	if _, err := pool.Exec(ctx, `INSERT INTO fin_import_retired DEFAULT VALUES`); err != nil {
		t.Fatalf("retire the import: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO fin_import_retired (single) VALUES (false)`); err == nil || pgError(t, err).ConstraintName != "fin_import_retired_single_check" {
		t.Errorf("a second row: %v", err)
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("Down succeeded and dropped that the owner retired the import")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_import_retired`); err != nil {
		t.Fatalf("clear it, which the refusal has to have left: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with none: %v", err)
	}
	atSeventeen := schema(t, pool)
	if _, err := provider.UpTo(ctx, 18); err != nil {
		t.Fatalf("up to 0018 again: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down again: %v", err)
	}
	wantSameSchema(t, "the schema after up and down again", schema(t, pool), atSeventeen)
}

func TestMigration0017GoesDownUnlessABandIsSet(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 16)
	atSixteen := schema(t, pool)
	// The mix that was set before there was a band has the band that every mix had.
	if _, err := pool.Exec(ctx, `INSERT INTO fin_target_mix (base_pct, stock_pct) VALUES (40, 60)`); err != nil {
		t.Fatalf("set a mix: %v", err)
	}
	if _, err := provider.UpTo(ctx, 17); err != nil {
		t.Fatalf("up to 0017: %v", err)
	}
	var band string
	if err := pool.QueryRow(ctx, `SELECT band_pct::text FROM fin_target_mix`).Scan(&band); err != nil || band != "5" {
		t.Errorf("the band of the mix there was: %q, %v", band, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE fin_target_mix SET band_pct = 0`); err == nil || pgError(t, err).ConstraintName != "fin_target_mix_band_check" {
		t.Errorf("a band of nothing: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE fin_target_mix SET band_pct = 2.5`); err != nil {
		t.Fatalf("set a band: %v", err)
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("Down succeeded and dropped the band that the owner set")
	}
	if _, err := pool.Exec(ctx, `UPDATE fin_target_mix SET band_pct = 5`); err != nil {
		t.Fatalf("set it to five, which the refusal has to have left possible: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with a band of five: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_target_mix`); err != nil {
		t.Fatal(err)
	}
	wantSameSchema(t, "the schema after down", schema(t, pool), atSixteen)
}

func TestMigration0016GoesDownUnlessAMixIsSet(t *testing.T) {
	ctx := context.Background()
	pool, provider := atVersion(t, 16)
	atSixteen := schema(t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO fin_target_mix (base_pct, stock_pct) VALUES (40, 60)`); err != nil {
		t.Fatalf("set a mix: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO fin_target_mix (single, base_pct) VALUES (false, 100)`); err == nil || pgError(t, err).ConstraintName != "fin_target_mix_single_check" {
		t.Errorf("a second mix: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE fin_target_mix SET stock_pct = 50`); err == nil || pgError(t, err).ConstraintName != "fin_target_mix_whole_check" {
		t.Errorf("a mix of ninety: %v", err)
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("Down succeeded and dropped the mix that the owner set")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fin_target_mix`); err != nil {
		t.Fatalf("clear it, which the refusal has to have left: %v", err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down with none: %v", err)
	}
	if _, err := provider.UpTo(ctx, 16); err != nil {
		t.Fatalf("up to 0016 again: %v", err)
	}
	wantSameSchema(t, "the schema after up again", schema(t, pool), atSixteen)
}
