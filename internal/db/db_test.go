package db

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestSafeModeGuardAndPagination(t *testing.T) {
	if err := ValidateQuery("DELETE FROM users", false, true); err == nil {
		t.Fatalf("expected DELETE without WHERE blocked by safe mode")
	}
	if err := ValidateQuery("DELETE FROM users WHERE id = 5", true, true); err == nil {
		t.Fatalf("expected DELETE blocked by read-only lock")
	}
	if err := ValidateQuery("DELETE FROM users WHERE id = 5", false, true); err != nil {
		t.Fatalf("expected scoped DELETE allowed when writable: %v", err)
	}
	// Multi-statement SQL must fail closed under safeMode and readOnly.
	for _, q := range []string{
		"SELECT 1; DROP TABLE users",
		"SELECT 1; DELETE FROM users",
		"SELECT 1; TRUNCATE TABLE users",
		"SELECT 'a;b'; DROP TABLE users",
		"SELECT $$a;b$$; DROP TABLE users",
		"DELETE FROM users -- WHERE id = 1",
		"UPDATE users SET bio = 'WHERE id = 1'",
		"UPDATE users SET x = (SELECT y FROM t WHERE id = 1)",
		"WITH d AS (DELETE FROM users) SELECT * FROM d",
		"WITH d AS (SELECT 1) DELETE FROM users",
		"DO $$ BEGIN DROP TABLE users; END $$",
		"PRAGMA writable_schema = ON",
		"PRAGMA main.writable_schema(ON)",
		"PRAGMA wal_checkpoint",
		"EXPLAIN ANALYZE SELECT 1",
		"EXPLAIN (ANALYZE true) SELECT 1",
		"SELECT 'unterminated; DROP TABLE users",
	} {
		if err := ValidateQuery(q, false, true); err == nil {
			t.Fatalf("expected safeMode to block %q", q)
		}
	}
	for _, q := range []string{
		"INSERT INTO users VALUES (1)",
		"REPLACE INTO users VALUES (1)",
		"CREATE TABLE x (id INT)",
		"MERGE INTO x USING y ON x.id = y.id WHEN MATCHED THEN DELETE",
		"CALL proc()",
		"EXEC sp_help",
		"EXECUTE stmt",
		"COPY users FROM '/tmp/x'",
		"LOAD DATA INFILE '/tmp/x' INTO TABLE users",
		"VACUUM",
		"ATTACH DATABASE '/tmp/x' AS x",
		"DETACH DATABASE x",
		"SET search_path = public",
		"BEGIN",
		"START TRANSACTION",
		"COMMIT",
		"ROLLBACK",
		"WITH d AS (DELETE FROM users WHERE id = 1) SELECT * FROM d",
		"WITH d AS (INSERT INTO users VALUES (1) RETURNING id) SELECT * FROM d",
		"SELECT 1; INSERT INTO users VALUES (1)",
		"PRAGMA journal_mode = WAL",
		"EXPLAIN ANALYZE SELECT 1",
	} {
		if err := ValidateQuery(q, true, false); err == nil {
			t.Fatalf("expected readOnly to block %q", q)
		}
	}
	if err := ValidateQuery("PRAGMA table_info('users')", true, true); err != nil {
		t.Fatalf("expected read-only PRAGMA table_info allowed: %v", err)
	}
	got := InjectPagination("SELECT * FROM invoices;", 200, 400)
	if got != "SELECT * FROM invoices LIMIT 200 OFFSET 400" {
		t.Fatalf("unexpected paginated query: %q", got)
	}
	if got := InjectPagination("/* lead */\nSELECT 'LIMIT 1' FROM invoices", 99999, -5); got != "/* lead */\nSELECT 'LIMIT 1' FROM invoices LIMIT 5000 OFFSET 0" {
		t.Fatalf("unexpected clamped/commented pagination: %q", got)
	}
	if got := InjectPagination("SHOW TABLES;", 10, 0); got != "SHOW TABLES;" {
		t.Fatalf("expected SHOW untouched, got %q", got)
	}
	if got := InjectPagination("SELECT * FROM invoices LIMIT 5;", 10, 0); got != "SELECT * FROM invoices LIMIT 5" {
		t.Fatalf("expected existing LIMIT preserved, got %q", got)
	}
	if _, err := ExportJSON(QueryResult{Columns: []string{"a", "b"}, Rows: [][]any{{"only-one"}}}); err != nil {
		t.Fatalf("expected short row ExportJSON safe, got %v", err)
	}
}

func TestSQLiteRoundTripDiffExportAndBackup(t *testing.T) {
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "app.db")
	conn := store.DBConnection{ID: "c1", Label: "Local SQLite", Engine: "sqlite", FilePath: dbFile, Env: "local"}
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	if _, err := mgr.RunQuery("q1", conn, "", `CREATE TABLE invoices (id INTEGER PRIMARY KEY, account TEXT, total INTEGER)`, true, 200, 0); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := mgr.RunQuery("q2", conn, "", `INSERT INTO invoices (account, total) VALUES ('northwind', 2400), ('kestrel', 890)`, true, 200, 0); err != nil {
		t.Fatalf("insert: %v", err)
	}

	tables, err := mgr.ListTables(conn, "")
	if err != nil || len(tables) != 1 || tables[0] != "invoices" {
		t.Fatalf("ListTables unexpected: %v err=%v", tables, err)
	}

	res, err := mgr.RunQuery("q3", conn, "", `SELECT id, account, total FROM invoices ORDER BY id`, true, 1, 0)
	if err != nil || res.RowCount != 1 {
		t.Fatalf("expected 1 paginated row, got %#v err=%v", res, err)
	}
	csvText, err := ExportCSV(res)
	if err != nil || !strings.Contains(csvText, "northwind") {
		t.Fatalf("ExportCSV unexpected: %q err=%v", csvText, err)
	}
	jsonText, err := ExportJSON(res)
	if err != nil || !strings.Contains(jsonText, `"northwind"`) {
		t.Fatalf("ExportJSON unexpected: %q err=%v", jsonText, err)
	}

	srcSchema, _ := mgr.LoadSchemaMap(conn, "")
	tgtSchema := map[string][]ColumnInfo{
		"invoices": {{Name: "id", Type: "INTEGER", Nullable: true, PrimaryKey: true}, {Name: "account", Type: "TEXT", Nullable: true}},
	}
	diff := CompareSchemas(srcSchema, tgtSchema)
	if len(diff.ColumnDiffs) != 1 || !strings.Contains(diff.PatchPreview, `ADD COLUMN "total"`) {
		t.Fatalf("unexpected diff: %#v", diff)
	}

	// CSV formula neutralization.
	csvFormula, err := ExportCSV(QueryResult{
		Columns: []string{"name", "bal"},
		Rows:    [][]any{{"=CMD|' /C calc'!A0", -123.45}, {"+1+1", "@SUM(A1)"}, {"-cmd", " \t=1"}},
	})
	if err != nil {
		t.Fatalf("ExportCSV formula: %v", err)
	}
	if !strings.Contains(csvFormula, "'=CMD") || !strings.Contains(csvFormula, "'+1+1") || !strings.Contains(csvFormula, "'@SUM") || !strings.Contains(csvFormula, "'-cmd") {
		t.Fatalf("expected formula cells prefixed with single quote, got %q", csvFormula)
	}
	if strings.Contains(csvFormula, "'-123.45") || !strings.Contains(csvFormula, "-123.45") {
		t.Fatalf("expected plain negative number preserved, got %q", csvFormula)
	}

	// SQLite file: URI rejection & PreviewTable quoting.
	if _, err := buildSQLiteURI("file:///etc/passwd", true); err == nil {
		t.Fatal("expected file: URI rejected")
	}
	if _, err := buildSQLiteURI(filepath.Join(dir, "a#b.db"), true); err == nil {
		t.Fatal("expected # in SQLite path rejected")
	}
	prev, err := mgr.PreviewTable(conn, "", "invoices", 10, 0)
	if err != nil || prev.RowCount != 2 {
		t.Fatalf("PreviewTable unexpected: %#v err=%v", prev, err)
	}
	if _, err := mgr.PreviewTable(conn, "", "invoices; DROP TABLE invoices", 10, 0); err == nil {
		t.Fatal("expected unsafe table name rejected in PreviewTable")
	}

	bakDir := filepath.Join(dir, "backups")
	snap, err := SnapshotSQLite(conn, bakDir)
	if err != nil {
		t.Fatalf("SnapshotSQLite: %v", err)
	}
	_, _ = mgr.RunQuery("q4", conn, "", `DELETE FROM invoices WHERE id > 0`, true, 200, 0)
	// RestoreSQLiteFromDir must reject paths outside backupsDir and read-only connections.
	outside := filepath.Join(dir, "outside.bak")
	if err := copyFile(snap.Path, outside); err != nil {
		t.Fatal(err)
	}
	if err := RestoreSQLiteFromDir(conn, outside, bakDir); err == nil {
		t.Fatal("expected RestoreSQLiteFromDir to reject backup outside backupsDir")
	}
	roConn := conn
	roConn.ReadOnly = true
	if err := RestoreSQLiteFromDir(roConn, snap.Path, bakDir); err == nil {
		t.Fatal("expected RestoreSQLiteFromDir to reject read-only connection")
	}
	EvictPool(conn.ID)
	if err := RestoreSQLiteFromDir(conn, snap.Path, bakDir); err != nil {
		t.Fatalf("RestoreSQLiteFromDir: %v", err)
	}
	after, _ := mgr.RunQuery("q5", conn, "", `SELECT COUNT(*) FROM invoices`, true, 10, 0)
	if after.Rows[0][0].(int64) != 2 {
		t.Fatalf("expected 2 restored rows, got %#v", after.Rows)
	}
}

func TestCompareSchemasSanitizesCommentsAndQuotesIdents(t *testing.T) {
	diff := CompareSchemas(
		map[string][]ColumnInfo{"tbl\nDROP TABLE x": {{Name: `col"1`, Type: "TEXT\n-- evil"}}},
		map[string][]ColumnInfo{"tbl\nDROP TABLE x": {}},
	)
	if strings.Contains(diff.PatchPreview, "\nDROP TABLE") || strings.Contains(diff.PatchPreview, "\n-- evil") {
		t.Fatalf("expected newlines stripped from PatchPreview, got %q", diff.PatchPreview)
	}
	if !strings.Contains(diff.PatchPreview, `""1"`) {
		t.Fatalf("expected double-quotes escaped in PatchPreview, got %q", diff.PatchPreview)
	}
}

func TestDBPoolReuseEvictAndConfigChange(t *testing.T) {
	dir := t.TempDir()
	db1 := filepath.Join(dir, "one.db")
	db2 := filepath.Join(dir, "two.db")
	conn := store.DBConnection{ID: "pool-c1", Label: "One", Engine: "sqlite", FilePath: db1}
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	h1, rel1, err := mgr.acquire(conn, "")
	if err != nil {
		t.Fatalf("acquire 1: %v", err)
	}
	rel1()
	h2, rel2, err := mgr.acquire(conn, "")
	if err != nil {
		t.Fatalf("acquire 2: %v", err)
	}
	rel2()
	if h1 != h2 {
		t.Fatalf("expected pooled *sql.DB reused for identical (connID, configHash)")
	}
	if h1.Stats().MaxOpenConnections != 1 {
		t.Fatalf("expected SQLite MaxOpenConns=1, got %d", h1.Stats().MaxOpenConnections)
	}

	// Changing FilePath changes configHash and replaces the pooled handle.
	conn2 := conn
	conn2.FilePath = db2
	h3, rel3, err := mgr.acquire(conn2, "")
	if err != nil {
		t.Fatalf("acquire changed config: %v", err)
	}
	rel3()
	if h3 == h1 {
		t.Fatalf("expected new *sql.DB after config change")
	}

	EvictPool(conn.ID)
	h4, rel4, err := mgr.acquire(conn2, "")
	if err != nil {
		t.Fatalf("acquire after EvictPool: %v", err)
	}
	rel4()
	if h4 == h3 {
		t.Fatalf("expected new *sql.DB after EvictPool")
	}
}

func TestValidateQueryBlocksMySQLBackslashEscapeBypass(t *testing.T) {
	sql := `SELECT 'x\' /* '; DROP TABLE users; -- */`
	if err := ValidateQuery(sql, true, true); err == nil {
		t.Fatal("expected ValidateQuery to fail closed on backslash-escaped quote bypass")
	}
}

func TestSnapshotSQLiteOnlineWALBackup(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "live.db")
	bakDir := filepath.Join(dir, "backups")

	conn := store.DBConnection{ID: "wal-test", Label: "Live WAL", Engine: "sqlite", FilePath: dbPath}
	mgr := NewManager(nil)
	if _, err := mgr.RunQuery("wal1", conn, "", "PRAGMA journal_mode=WAL", false, 10, 0); err != nil {
		t.Fatalf("enable WAL: %v", err)
	}
	if _, err := mgr.RunQuery("wal2", conn, "", "CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT)", true, 10, 0); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := mgr.RunQuery("wal3", conn, "", "INSERT INTO notes (body) VALUES ('uncheckpointed')", true, 10, 0); err != nil {
		t.Fatalf("insert row: %v", err)
	}

	snap, err := SnapshotSQLiteWithRetention(conn, bakDir, 3)
	if err != nil {
		t.Fatalf("SnapshotSQLiteWithRetention: %v", err)
	}
	snapConn := store.DBConnection{ID: "wal-snap", Label: "Snap", Engine: "sqlite", FilePath: snap.Path, ReadOnly: true}
	res, err := mgr.RunQuery("wal4", snapConn, "", "SELECT body FROM notes", true, 10, 0)
	if err != nil {
		t.Fatalf("query snapshot: %v", err)
	}
	if res.RowCount != 1 || res.Rows[0][0] != "uncheckpointed" {
		t.Fatalf("expected WAL row in online snapshot, got %#v", res.Rows)
	}
	EvictPool(conn.ID)
	EvictPool(snapConn.ID)
}
