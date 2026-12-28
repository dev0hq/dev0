package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestBuildPreviewTableSQLDialectsAndValidation(t *testing.T) {
	stmt, args, err := BuildPreviewTableSQL("postgres", "billing.invoices", TablePreviewOptions{
		SortCol: "created_at",
		SortDir: "desc",
		Filters: []TableFilter{
			{Column: "status", Op: "=", Value: "paid"},
			{Column: "email", Op: "ilike", Value: "%@acme.test"},
			{Column: "deleted_at", Op: "is null"},
		},
		Limit:  50,
		Offset: 100,
	})
	if err != nil {
		t.Fatalf("BuildPreviewTableSQL postgres: %v", err)
	}
	want := `SELECT * FROM "billing"."invoices" WHERE "status" = $1 AND "email" ILIKE $2 AND "deleted_at" IS NULL ORDER BY "created_at" DESC LIMIT 50 OFFSET 100`
	if stmt != want {
		t.Fatalf("got:\n  %s\nwant:\n  %s", stmt, want)
	}
	if len(args) != 2 || args[0] != "paid" || args[1] != "%@acme.test" {
		t.Fatalf("unexpected args: %#v", args)
	}

	mysqlStmt, mysqlArgs, err := BuildPreviewTableSQL("mysql", "users", TablePreviewOptions{
		SortCol: "id",
		SortDir: "ASC",
		Filters: []TableFilter{
			{Column: "name", Op: "ILIKE", Value: "ali%"},
			{Column: "bio", Op: "IS NOT NULL"},
		},
		Limit: 25,
	})
	if err != nil {
		t.Fatalf("BuildPreviewTableSQL mysql: %v", err)
	}
	wantMySQL := "SELECT * FROM `users` WHERE LOWER(`name`) LIKE LOWER(?) AND `bio` IS NOT NULL ORDER BY `id` ASC LIMIT 25 OFFSET 0"
	if mysqlStmt != wantMySQL {
		t.Fatalf("got:\n  %s\nwant:\n  %s", mysqlStmt, wantMySQL)
	}
	if len(mysqlArgs) != 1 || mysqlArgs[0] != "ali%" {
		t.Fatalf("unexpected mysql args: %#v", mysqlArgs)
	}

	// Reject unsafe inputs.
	badCases := []TablePreviewOptions{
		{SortCol: "id; DROP TABLE users"},
		{SortCol: "id", SortDir: "ASC; DROP TABLE users"},
		{Filters: []TableFilter{{Column: "id; --", Op: "=", Value: "1"}}},
		{Filters: []TableFilter{{Column: "id", Op: "REGEXP", Value: ".*"}}},
		{Filters: []TableFilter{{Column: "id", Op: "=", Value: "bad\x00val"}}},
	}
	for i, tc := range badCases {
		if _, _, err := BuildPreviewTableSQL("sqlite", "users", tc); err == nil {
			t.Fatalf("case %d: expected error for unsafe options %+v", i, tc)
		}
	}
}

func TestPreviewTableWithOptionsSQLite(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "filter_preview.sqlite")
	conn := store.DBConnection{
		ID:       "sqlite-filter",
		Label:    "Local Filter SQLite",
		Engine:   "sqlite",
		FilePath: dbPath,
		Env:      "local",
	}
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	setup := []string{
		`CREATE TABLE products (id INTEGER PRIMARY KEY, name TEXT NOT NULL, price INTEGER NOT NULL, note TEXT)`,
		`INSERT INTO products (id, name, price, note) VALUES (1, 'Alpha', 10, NULL)`,
		`INSERT INTO products (id, name, price, note) VALUES (2, 'Beta', 30, 'featured')`,
		`INSERT INTO products (id, name, price, note) VALUES (3, 'Gamma', 20, 'sale')`,
	}
	for _, s := range setup {
		if _, err := mgr.RunQuery("setup", conn, "", s, false, 50, 0); err != nil {
			t.Fatalf("setup %q: %v", s, err)
		}
	}

	res, err := mgr.PreviewTableWithOptions(conn, "", "products", TablePreviewOptions{
		SortCol: "price",
		SortDir: "DESC",
		Filters: []TableFilter{
			{Column: "note", Op: "IS NOT NULL"},
		},
		Limit: 10,
	})
	if err != nil {
		t.Fatalf("PreviewTableWithOptions: %v", err)
	}
	if res.RowCount != 2 || res.Rows[0][1] != "Beta" || res.Rows[1][1] != "Gamma" {
		t.Fatalf("unexpected sorted filtered rows: %+v", res.Rows)
	}

	// Injection payload in value stays strictly parameterized and returns 0 rows safely.
	injRes, err := mgr.PreviewTableWithOptions(conn, "", "products", TablePreviewOptions{
		Filters: []TableFilter{
			{Column: "name", Op: "=", Value: "' OR '1'='1"},
		},
		Limit: 10,
	})
	if err != nil {
		t.Fatalf("parameterized injection filter failed: %v", err)
	}
	if injRes.RowCount != 0 {
		t.Fatalf("expected 0 rows for injection string value, got %d", injRes.RowCount)
	}

	// Multi-column sort + validated RawWhere + IncludeTotalCount.
	advRes, err := mgr.PreviewTableWithOptions(conn, "", "products", TablePreviewOptions{
		Sorts: []TableSortSpec{
			{Column: "price", Dir: "DESC"},
			{Column: "id", Dir: "ASC"},
		},
		RawWhere:          "price >= 15 AND name != 'nonexistent'",
		IncludeTotalCount: true,
		Limit:             1,
		Offset:            0,
	})
	if err != nil {
		t.Fatalf("advanced PreviewTableWithOptions: %v", err)
	}
	if advRes.RowCount != 1 || advRes.Rows[0][1] != "Beta" {
		t.Fatalf("unexpected paged row: %+v", advRes.Rows)
	}
	if advRes.TotalCount == nil || *advRes.TotalCount != 2 {
		t.Fatalf("expected TotalCount=2, got %v", advRes.TotalCount)
	}
}

func TestValidateWhereClause(t *testing.T) {
	valid := []string{
		"",
		"   ",
		"status = 'active'",
		"(price >= 10 AND price <= 50) OR note IS NULL",
		"name = 'DELETE; -- not SQL'",
		`email = 'o''brien@example.com'`,
		`"update" = 'ok'`,
	}
	for _, expr := range valid {
		if err := ValidateWhereClause(expr); err != nil {
			t.Fatalf("expected valid WHERE %q, got error: %v", expr, err)
		}
	}

	invalid := []string{
		"1=1; DROP TABLE users",
		"1=1 -- comment",
		"1=1 /* block */",
		"1=1 # hash comment",
		"id = 1 AND INSERT INTO x VALUES (1)",
		"UPDATE users SET a = 1",
		"DELETE FROM users",
		"DROP TABLE users",
		"ALTER TABLE users ADD x INT",
		"CREATE TABLE evil (id INT)",
		"TRUNCATE TABLE users",
		"GRANT ALL ON x TO y",
		"REVOKE ALL ON x FROM y",
		"EXEC sp_who",
		"1=1 INTO OUTFILE '/tmp/pwn'",
		"LOAD_FILE('/etc/passwd')",
		"name = 'unclosed",
		`col = "unclosed`,
		"col = `unclosed",
		"(a = 1",
		"a = 1)",
		"a = 'bad\x00val'",
		`a = '\' OR 1=1; DROP TABLE users --'`,
		`a = '\' --'`,
		`a = '\\'`,
		`a = "x\" OR 1=1"`,
		"1=1 INTO DUMPFILE '/tmp/pwn'",
	}
	for _, expr := range invalid {
		if err := ValidateWhereClause(expr); err == nil {
			t.Fatalf("expected error for unsafe WHERE %q", expr)
		}
	}
}

func TestExplainQueryAnalyzeSafetyAndExecution(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "explain_analyze.sqlite")
	localConn := store.DBConnection{
		ID:       "sqlite-local-exp",
		Label:    "Local DB",
		Engine:   "sqlite",
		FilePath: dbPath,
		Env:      "local",
	}
	prodConn := localConn
	prodConn.ID = "sqlite-prod-exp"
	prodConn.Label = "Prod DB"
	prodConn.Env = "production"

	mgr := NewManager(nil)
	defer mgr.ClosePools()

	if _, err := mgr.RunQuery("setup", localConn, "", `CREATE TABLE logs (id INTEGER PRIMARY KEY, msg TEXT); INSERT INTO logs (msg) VALUES ('a'), ('b'), ('c')`, false, 50, 0); err != nil {
		t.Fatalf("setup: %v", err)
	}

	// Production must be blocked without explicit confirmProd=true.
	if _, err := mgr.ExplainQueryAnalyze(context.Background(), prodConn, "", `SELECT * FROM logs`, false); err == nil {
		t.Fatal("expected production EXPLAIN ANALYZE without confirmation to be blocked")
	}

	// Writes are always blocked even on local.
	if _, err := mgr.ExplainQueryAnalyze(context.Background(), localConn, "", `DELETE FROM logs WHERE id = 1`, false); err == nil {
		t.Fatal("expected write query in EXPLAIN ANALYZE to be blocked")
	}

	// Local read-only SELECT runs inside rolled-back tx and reports actual rows & timing.
	plan, err := mgr.ExplainQueryAnalyze(context.Background(), localConn, "", `SELECT * FROM logs`, false)
	if err != nil {
		t.Fatalf("local ExplainQueryAnalyze: %v", err)
	}
	if !plan.Analyzed || !plan.RolledBack {
		t.Fatalf("expected Analyzed=true and RolledBack=true, got %+v", plan)
	}
	if len(plan.Nodes) == 0 || plan.Nodes[0].ActualRows == nil || *plan.Nodes[0].ActualRows != 3 {
		t.Fatalf("expected actual rows = 3 on first node, got %+v", plan.Nodes)
	}

	// Confirm Postgres ANALYZE JSON parser captures Actual Rows, Actual Total Time, and Buffers.
	pgJSON := `[{"Plan":{"Node Type":"Seq Scan","Relation Name":"users","Total Cost":12.5,"Plan Rows":100,"Actual Rows":42,"Actual Total Time":1.25,"Shared Hit Blocks":4,"Shared Read Blocks":1}}]`
	nodes, err := parsePostgresPlanJSON(pgJSON)
	if err != nil {
		t.Fatalf("parsePostgresPlanJSON: %v", err)
	}
	if len(nodes) != 1 || nodes[0].ActualRows == nil || *nodes[0].ActualRows != 42 {
		t.Fatalf("expected ActualRows=42, got %+v", nodes)
	}
	if nodes[0].ActualTimeMs == nil || *nodes[0].ActualTimeMs != 1.25 {
		t.Fatalf("expected ActualTimeMs=1.25, got %+v", nodes[0].ActualTimeMs)
	}
	if !strings.Contains(nodes[0].Detail, "Buffers: hit=4 read=1") {
		t.Fatalf("expected buffer summary in Detail, got %q", nodes[0].Detail)
	}
}
