package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestExplainGuardAllowedAndBlocked(t *testing.T) {
	allowed := []string{
		"EXPLAIN SELECT * FROM users",
		"EXPLAIN FORMAT=JSON SELECT * FROM users",
		"EXPLAIN FORMAT = JSON SELECT * FROM users",
		"EXPLAIN FORMAT=TRADITIONAL SELECT * FROM users",
		"EXPLAIN FORMAT=TREE SELECT * FROM users",
		"EXPLAIN QUERY PLAN SELECT * FROM users",
		"explain query plan select id from orders where total > 10",
		"EXPLAIN (COSTS off, VERBOSE) SELECT * FROM users",
		"EXPLAIN /* comment */ SELECT 'ANALYZE' FROM users",
		"EXPLAIN -- note\nFORMAT=JSON SELECT * FROM users",
		"EXPLAIN WITH cte AS (SELECT 1) SELECT * FROM cte",
	}
	for _, q := range allowed {
		if err := ValidateQuery(q, false, true); err != nil {
			t.Errorf("expected Safe Mode to allow %q, got: %v", q, err)
		}
		if err := ValidateQuery(q, true, true); err != nil {
			t.Errorf("expected Read-Only + Safe Mode to allow %q, got: %v", q, err)
		}
	}

	blocked := []string{
		"EXPLAIN ANALYZE SELECT * FROM users",
		"explain analyze select 1",
		"ExPlAiN AnAlYzE SELECT 1",
		"EXPLAIN ANALYSE SELECT 1",
		"EXPLAIN /* comment */ ANALYZE SELECT 1",
		"EXPLAIN -- line comment\nANALYZE SELECT 1",
		"EXPLAIN (ANALYZE) SELECT 1",
		"EXPLAIN (ANALYZE true) SELECT 1",
		"EXPLAIN (COSTS off, ANALYZE false) SELECT 1",
		"EXPLAIN (FORMAT JSON, ANALYZE) SELECT 1",
		"EXPLAIN (VERBOSE, ANALYSE) SELECT 1",
		"EXPLAIN FORMAT=JSON ANALYZE SELECT 1",
		"EXPLAIN FORMAT = JSON ANALYZE SELECT 1",
		"EXPLAIN FORMAT=ANALYZE SELECT 1",
		"EXPLAIN FORMAT=JSON, ANALYZE SELECT 1",
		"EXPLAIN FORMAT=JSON DELETE FROM users",
		"EXPLAIN FORMAT = TRADITIONAL DROP TABLE users",
		"EXPLAIN QUERY PLAN ANALYZE SELECT 1",
		"EXPLAIN QUERY PLAN DELETE FROM users",
		"EXPLAIN WITH d AS (DELETE FROM users) SELECT * FROM d",
		"SELECT 1; EXPLAIN ANALYZE SELECT 1",
		"EXPLAIN SELECT 1; DROP TABLE users",
		"EXPLAIN ANALYZE",
	}
	for _, q := range blocked {
		if err := ValidateQuery(q, false, true); err == nil {
			t.Errorf("expected Safe Mode to block %q", q)
		}
		if err := ValidateQuery(q, true, false); err == nil {
			t.Errorf("expected Read-Only to block %q", q)
		}
	}

	// Safe Mode (writable) allows EXPLAIN of a scoped DELETE, but Read-Only must still block it.
	if err := ValidateQuery("EXPLAIN DELETE FROM users WHERE id = 1", false, true); err != nil {
		t.Errorf("expected Safe Mode (writable) to allow scoped EXPLAIN DELETE: %v", err)
	}
	if err := ValidateQuery("EXPLAIN DELETE FROM users WHERE id = 1", true, true); err == nil {
		t.Errorf("expected Read-Only to block EXPLAIN DELETE")
	}
}

func TestInjectPaginationSkipsMultiStatement(t *testing.T) {
	multi := "SELECT 1; SELECT 2"
	if got := InjectPagination(multi, 50, 0); got != multi {
		t.Fatalf("expected multi-statement SQL untouched, got %q", got)
	}
}

func TestExplainQuerySQLite(t *testing.T) {
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "plan.db")
	conn := store.DBConnection{ID: "plan-1", Label: "Plan", Engine: "sqlite", FilePath: dbFile}
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	if _, err := mgr.RunQuery("p1", conn, "", "CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT)", false, 10, 0); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := mgr.RunQuery("p2", conn, "", "CREATE INDEX idx_users_email ON users(email)", false, 10, 0); err != nil {
		t.Fatalf("create index: %v", err)
	}

	plan, err := mgr.ExplainQuery(context.Background(), conn, "", "SELECT id, email FROM users WHERE email = 'a@b.test'")
	if err != nil {
		t.Fatalf("ExplainQuery: %v", err)
	}
	if plan.Engine != "sqlite" || plan.Format != "sqlite" {
		t.Fatalf("unexpected plan metadata: %+v", plan)
	}
	if len(plan.Nodes) == 0 {
		t.Fatalf("expected normalized plan nodes, got empty: %+v", plan)
	}
	if !strings.Contains(strings.ToUpper(plan.Nodes[0].Detail), "USERS") {
		t.Fatalf("expected plan detail to reference users table, got %+v", plan.Nodes[0])
	}
	if len(plan.RawRows) == 0 || len(plan.Columns) < 4 {
		t.Fatalf("expected raw sqlite EXPLAIN QUERY PLAN rows, got cols=%v rows=%v", plan.Columns, plan.RawRows)
	}

	// Already-EXPLAIN query passes cleanly.
	plan2, err := mgr.ExplainQuery(context.Background(), conn, "", "EXPLAIN QUERY PLAN SELECT * FROM users")
	if err != nil {
		t.Fatalf("ExplainQuery with explicit EXPLAIN QUERY PLAN: %v", err)
	}
	if len(plan2.Nodes) == 0 {
		t.Fatalf("expected plan nodes for explicit EXPLAIN QUERY PLAN")
	}

	// EXPLAIN ANALYZE, writes, and multi-statement queries are strictly rejected.
	for _, bad := range []string{
		"EXPLAIN ANALYZE SELECT * FROM users",
		"EXPLAIN (ANALYZE true) SELECT * FROM users",
		"DELETE FROM users WHERE id = 1",
		"SELECT 1; SELECT 2",
	} {
		if _, err := mgr.ExplainQuery(context.Background(), conn, "", bad); err == nil {
			t.Errorf("expected ExplainQuery to reject %q", bad)
		}
	}
}

func TestValidateQueryDialectsExecCommentsAndVerbs(t *testing.T) {
	blockedBoth := []string{
		// MySQL executable comments
		"/*! DROP TABLE users */",
		"/*!50000 DROP TABLE users */",
		"SELECT 1 /*!50000 ; DROP TABLE users */",
		"SELECT * /*!50000 INTO OUTFILE '/tmp/x' */ FROM users",
		"/*!50000 SELECT 1",
		// Backslash single-quote dialect desync (MySQL vs Postgres/SQLite/MSSQL)
		`SELECT '\'; DROP TABLE users; --'`,
		`SELECT '\''; DROP TABLE users; --'`,
		// Hash comment dialect desync
		"SELECT 1 # ; DROP TABLE users",
		"SELECT 1 # '\n; DROP TABLE users -- '",
		"SELECT 1 WHERE 1=1 # comment\n; DELETE FROM users",
		// MSSQL bracket identifier quoting desync
		"SELECT ['] FROM users; DROP TABLE users; --']",
		"SELECT ARRAY[']; DROP TABLE users; --']",
		"SELECT [users",
		// Newly blocked verbs
		"SHUTDOWN",
		"KILL 42",
		"FLUSH PRIVILEGES",
		"RESET MASTER",
		"PURGE BINARY LOGS BEFORE '2026-01-01'",
		"BACKUP DATABASE app TO DISK = 'x.bak'",
		"RESTORE DATABASE app FROM DISK = 'x.bak'",
		"DBCC CHECKDB(app)",
		"BULK INSERT users FROM 'x.csv'",
		"OPTIMIZE TABLE users",
		"REPAIR TABLE users",
		"CHECKPOINT",
		"DISCARD ALL",
		"PREPARE stmt FROM 'SELECT 1'",
		"DEALLOCATE stmt",
		// SELECT ... INTO
		"SELECT * INTO #temp FROM users",
		"SELECT * INTO new_users FROM users",
		"SELECT * FROM users INTO OUTFILE '/tmp/x'",
		"SELECT * FROM users INTO DUMPFILE '/tmp/x'",
		"WITH c AS (SELECT 1) SELECT * INTO new_tbl FROM c",
		"EXPLAIN SELECT * INTO new_tbl FROM users",
		"SELECT * FROM (SELECT id INTO t2 FROM users) x",
	}
	for _, q := range blockedBoth {
		if err := ValidateQuery(q, false, true); err == nil {
			t.Errorf("expected Safe Mode to block %q", q)
		}
		if err := ValidateQuery(q, true, false); err == nil {
			t.Errorf("expected Read-Only to block %q", q)
		}
	}

	allowedBoth := []string{
		"SELECT [id], [email] FROM [users] WHERE [id] = 1",
		"SELECT 'merge into main' FROM notes",
		"SELECT '#tag' FROM posts",
		"SELECT 1 /* normal comment with DROP */",
	}
	for _, q := range allowedBoth {
		if err := ValidateQuery(q, true, true); err != nil {
			t.Errorf("expected Read-Only + Safe Mode to allow %q, got: %v", q, err)
		}
	}

	// INSERT INTO is allowed in Safe Mode (writable), blocked in Read-Only.
	if err := ValidateQuery("INSERT INTO users (name) VALUES ('alice')", false, true); err != nil {
		t.Errorf("expected Safe Mode to allow INSERT INTO, got: %v", err)
	}
	if err := ValidateQuery("INSERT INTO users (name) VALUES ('alice')", true, true); err == nil {
		t.Errorf("expected Read-Only to block INSERT INTO")
	}

	// Wave 0 bypass regressions: nested block comments, dollar-quote desync,
	// quoted PRAGMAs, bare stored procs, newly blocked verbs, and TABLE/VALUES INTO.
	wave0BlockedBoth := []string{
		"SELECT 1 /* /* */ ' */ ; DROP TABLE users; -- '",
		"SELECT $a$ ; DROP TABLE users; -- $a$",
		`PRAGMA "query_only"(0)`,
		"PRAGMA `writable_schema`(1)",
		"PRAGMA [wal_checkpoint](TRUNCATE)",
		"BINLOG 'abc'",
		"RESTART",
		"CLONE LOCAL DATA DIRECTORY = '/tmp/x'",
		"INSTALL PLUGIN foo SONAME 'foo.so'",
		"UNINSTALL PLUGIN foo",
		"DENY SELECT ON users TO public",
		"RECONFIGURE",
		"WRITETEXT users.bio 0x1 'x'",
		"UPDATETEXT users.bio 0x1 0 0 'x'",
		"ENABLE TRIGGER ALL ON users",
		"DISABLE TRIGGER ALL ON users",
		"RECEIVE TOP(1) * FROM q",
		"SECURITY LABEL ON TABLE users IS 'x'",
		"REASSIGN OWNED BY a TO b",
		"TABLE users INTO OUTFILE '/tmp/x'",
		"VALUES (1) INTO OUTFILE '/tmp/x'",
	}
	for _, q := range wave0BlockedBoth {
		if err := ValidateQuery(q, false, true); err == nil {
			t.Errorf("Wave 0: expected Safe Mode to block %q", q)
		}
		if err := ValidateQuery(q, true, false); err == nil {
			t.Errorf("Wave 0: expected Read-Only to block %q", q)
		}
	}
	for _, q := range []string{"sp_executesql N'DROP TABLE users'", "xp_cmdshell 'whoami'"} {
		if err := ValidateQuery(q, true, false); err == nil {
			t.Errorf("Wave 0: expected Read-Only allowlist to block %q", q)
		}
	}
	if err := ValidateQuery(`WITH "delete" AS (SELECT 1) SELECT * FROM "delete"`, true, true); err != nil {
		t.Errorf("Wave 0: expected quoted CTE name allowed, got: %v", err)
	}
}

func TestExportCSVNeutralizesNewlineFormula(t *testing.T) {
	csvText, err := ExportCSV(QueryResult{
		Columns: []string{"\n=col"},
		Rows:    [][]any{{"\n=CMD()"}, {"  \n+1+1"}, {"safe"}},
	})
	if err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	if !strings.Contains(csvText, "'\n=col") || !strings.Contains(csvText, "'\n=CMD()") || !strings.Contains(csvText, "'  \n+1+1") {
		t.Fatalf("expected newline-prefixed formula cells neutralized, got %q", csvText)
	}
}

func TestGuardNestedCommentsQuotedKeywordsAndStoredProcs(t *testing.T) {
	// Nested block comment smuggling blocked in both Safe Mode and Read-Only.
	for _, q := range []string{
		"SELECT 1 /* /* */ ; DROP TABLE users -- */",
		"SELECT 1 /* /* */ ' */ ; DROP TABLE users; -- '",
		"SELECT 1 /* /* */",
		`SELECT '\' /* /* */ ; DROP TABLE users -- */`,
	} {
		if err := ValidateQuery(q, false, true); err == nil {
			t.Errorf("expected Safe Mode to block %q", q)
		}
		if err := ValidateQuery(q, true, false); err == nil {
			t.Errorf("expected Read-Only to block %q", q)
		}
	}
	if got := firstSQLVerbWithNesting("/* /* */ DELETE FROM users", false); got != "DELETE" {
		t.Errorf("non-nesting verb mismatch: got %q want DELETE", got)
	}
	if got := firstSQLVerbWithNesting("/* /* */ DELETE FROM users", true); got != "" {
		t.Errorf("nesting verb mismatch: got %q want empty", got)
	}

	// Quoted keywords must not satisfy hasWhereAtDepth.
	for _, q := range []string{
		`DELETE FROM "where"`,
		"UPDATE users SET name = 'a' `where`",
		`DELETE FROM [where]`,
	} {
		if err := ValidateQuery(q, false, true); err == nil {
			t.Errorf("expected Safe Mode to block missing WHERE in %q", q)
		}
	}
	if err := ValidateQuery("DELETE FROM users WHERE id = 1", false, true); err != nil {
		t.Errorf("expected Safe Mode to allow DELETE with WHERE: %v", err)
	}

	// Quoted pagination keywords and nested Postgres comments must not bypass pagination.
	if got := InjectPagination(`SELECT "limit" FROM users`, 50, 0); !strings.Contains(got, "LIMIT 50 OFFSET 0") {
		t.Errorf("expected LIMIT injected for quoted \"limit\", got %q", got)
	}
	if got := InjectPaginationForEngine("sqlite", `SELECT [limit] FROM users`, 50, 0); !strings.Contains(got, "LIMIT 50 OFFSET 0") {
		t.Errorf("expected LIMIT injected for sqlite [limit], got %q", got)
	}
	if got := InjectPaginationForEngine("mssql", `SELECT [top] FROM users`, 50, 0); !strings.Contains(got, "ORDER BY (SELECT NULL) OFFSET 0 ROWS FETCH NEXT 50 ROWS ONLY") {
		t.Errorf("expected MSSQL OFFSET/FETCH injected for [top], got %q", got)
	}
	if got := InjectPaginationForEngine("mssql", `SELECT "order" "by" FROM users`, 50, 0); !strings.Contains(got, "ORDER BY (SELECT NULL) OFFSET 0 ROWS FETCH NEXT 50 ROWS ONLY") {
		t.Errorf("expected MSSQL ORDER BY fallback for quoted \"order\" \"by\", got %q", got)
	}
	if got := InjectPaginationForEngine("postgres", `SELECT /* /* */ LIMIT 10 */ * FROM users`, 50, 0); !strings.Contains(got, "LIMIT 50 OFFSET 0") {
		t.Errorf("expected LIMIT injected when LIMIT is inside nested Postgres comment, got %q", got)
	}
	if got := InjectPagination("SELECT * FROM users LIMIT 10", 50, 0); strings.Count(strings.ToUpper(got), "LIMIT") != 1 {
		t.Errorf("expected existing LIMIT preserved, got %q", got)
	}

	// SP_*, XP_*, EXEC, EXECUTE blocked under Safe Mode even on writable connections.
	for _, q := range []string{
		"SP_EXECUTESQL N'DROP TABLE users'",
		"sp_configure 'xp_cmdshell', 1",
		"XP_CMDSHELL 'whoami'",
		"EXEC dbo.run_job",
		"EXECUTE dbo.run_job",
		"dbo.sp_executesql N'SELECT 1'",
		"master.dbo.xp_cmdshell 'dir'",
		"EXPLAIN sp_who2",
	} {
		if err := ValidateQuery(q, false, true); err == nil {
			t.Errorf("expected Safe Mode (writable) to block %q", q)
		}
	}
}
