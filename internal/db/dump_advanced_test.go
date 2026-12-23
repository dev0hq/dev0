package db

import (
	"compress/gzip"
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func seedDumpSQLite(t *testing.T, rowCount int) (*Manager, store.DBConnection, string) {
	t.Helper()
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "source.db")
	conn := store.DBConnection{ID: "dump-src", Label: "DumpSrc", Engine: "sqlite", FilePath: dbFile}
	mgr := NewManager(nil)
	t.Cleanup(mgr.ClosePools)

	handle, release, err := mgr.acquire(conn, "")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer release()

	ddl := []string{
		`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT, note TEXT, data BLOB, amount REAL, active INTEGER)`,
		`CREATE INDEX idx_items_name ON items (name)`,
		`CREATE TABLE tags (id INTEGER PRIMARY KEY, label TEXT)`,
		`CREATE VIEW items_view AS SELECT id, name FROM items`,
		`INSERT INTO tags (id, label) VALUES (1, 'alpha'), (2, 'o''reilly')`,
	}
	for _, s := range ddl {
		if _, err := handle.Exec(s); err != nil {
			t.Fatalf("exec %q: %v", s, err)
		}
	}

	tx, err := handle.Begin()
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	stmt, err := tx.Prepare(`INSERT INTO items (id, name, note, data, amount, active) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("prepare: %v", err)
	}
	defer func() { _ = stmt.Close() }()
	for i := 1; i <= rowCount; i++ {
		var note any = "row ok"
		var blob any = []byte{0xff, 0x00, byte(i)}
		switch i {
		case 1:
			note = "it's a \"test\""
		case 2:
			note = nil
			blob = nil
		}
		if _, err := stmt.Exec(i, "item", note, blob, float64(i)*0.5, i%2); err != nil {
			_ = tx.Rollback()
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	if err := stmt.Close(); err != nil {
		_ = tx.Rollback()
		t.Fatalf("close stmt: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	return mgr, conn, dir
}

func TestExportSQLAdvancedSQLiteRoundTrip(t *testing.T) {
	const itemRows = 260
	mgr, conn, dir := seedDumpSQLite(t, itemRows)
	outPath := filepath.Join(dir, "dump.sql")

	var progressCalls []ExportProgress
	res, err := mgr.ExportSQLAdvanced(context.Background(), conn, "", SQLExportOptions{
		IncludeDropTable:   true,
		IncludeCreateTable: true,
		IncludeTruncate:    true,
		IncludeData:        true,
		InsertBatchSize:    100,
		OutPath:            outPath,
	}, func(p ExportProgress) {
		progressCalls = append(progressCalls, p)
	})
	if err != nil {
		t.Fatalf("ExportSQLAdvanced: %v", err)
	}
	expectedRows := int64(itemRows + 2)
	if res.Rows != expectedRows {
		t.Fatalf("expected %d rows exported, got %d", expectedRows, res.Rows)
	}
	if res.Format != "sql" || res.Bytes <= 0 || res.OutPath != outPath {
		t.Fatalf("unexpected export result: %+v", res)
	}
	if len(progressCalls) < 2 || !progressCalls[len(progressCalls)-1].Done || progressCalls[len(progressCalls)-1].Rows != expectedRows {
		t.Fatalf("unexpected progress callbacks: count=%d last=%+v", len(progressCalls), progressCalls[len(progressCalls)-1])
	}

	rawSQL, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read dump: %v", err)
	}
	text := string(rawSQL)
	if !strings.Contains(text, `DROP TABLE IF EXISTS "items";`) {
		t.Fatalf("missing DROP TABLE statement")
	}
	if !strings.Contains(text, `CREATE INDEX idx_items_name ON items (name);`) {
		t.Fatalf("missing CREATE INDEX statement")
	}
	if !strings.Contains(text, `DELETE FROM "items";`) {
		t.Fatalf("missing SQLite truncate (DELETE FROM) statement")
	}
	if strings.Contains(text, `items_view`) {
		t.Fatalf("expected view items_view to be skipped in base table dump")
	}
	if strings.Count(text, `INSERT INTO "items"`) != 3 {
		t.Fatalf("expected 3 batched INSERTs for 260 rows at batchSize=100, got %d", strings.Count(text, `INSERT INTO "items"`))
	}
	if !strings.Contains(text, `X'ff0001'`) || !strings.Contains(text, `'it''s a "test"'`) || !strings.Contains(text, "NULL") {
		t.Fatalf("missing expected SQL literal escaping in dump")
	}

	// Restore into a fresh SQLite DB and verify row counts match exactly.
	dstFile := filepath.Join(dir, "restored.db")
	dstURI, err := buildSQLiteURI(dstFile, false)
	if err != nil {
		t.Fatalf("buildSQLiteURI: %v", err)
	}
	dst, err := sql.Open("sqlite", dstURI)
	if err != nil {
		t.Fatalf("open dst: %v", err)
	}
	defer func() { _ = dst.Close() }()
	if _, err := dst.Exec(text); err != nil {
		t.Fatalf("restore dump failed: %v", err)
	}
	var gotItems, gotTags int
	if err := dst.QueryRow(`SELECT count(*) FROM items`).Scan(&gotItems); err != nil {
		t.Fatalf("count items: %v", err)
	}
	if err := dst.QueryRow(`SELECT count(*) FROM tags`).Scan(&gotTags); err != nil {
		t.Fatalf("count tags: %v", err)
	}
	if gotItems != itemRows || gotTags != 2 {
		t.Fatalf("restored counts mismatch: items=%d tags=%d", gotItems, gotTags)
	}
}

func TestExportSQLAdvancedGzipAndTableFilter(t *testing.T) {
	mgr, conn, dir := seedDumpSQLite(t, 12)
	outPath := filepath.Join(dir, "tags.sql.gz")

	res, err := mgr.ExportSQLAdvanced(context.Background(), conn, "", SQLExportOptions{
		Tables:             []string{"tags"},
		IncludeCreateTable: true,
		IncludeData:        true,
		InsertBatchSize:    9999, // clamped to 1000
		Gzip:               true,
		OutPath:            outPath,
	}, nil)
	if err != nil {
		t.Fatalf("ExportSQLAdvanced gzip: %v", err)
	}
	if res.Format != "sql.gz" || res.Rows != 2 {
		t.Fatalf("unexpected gzip result: %+v", res)
	}
	stat, err := os.Stat(outPath)
	if err != nil {
		t.Fatalf("stat gz: %v", err)
	}
	if res.Bytes != stat.Size() {
		t.Fatalf("expected result Bytes (%d) == disk size (%d)", res.Bytes, stat.Size())
	}

	f, err := os.Open(outPath)
	if err != nil {
		t.Fatalf("open gz: %v", err)
	}
	defer func() { _ = f.Close() }()
	gr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer func() { _ = gr.Close() }()
	data, err := io.ReadAll(gr)
	if err != nil {
		t.Fatalf("read gz: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, `"tags"`) || strings.Contains(text, `"items"`) {
		t.Fatalf("expected only tags table in filtered dump, got:\n%s", text)
	}
}

func TestExportSQLAdvancedValidation(t *testing.T) {
	mgr, conn, dir := seedDumpSQLite(t, 1)

	if _, err := mgr.ExportSQLAdvanced(context.Background(), conn, "", SQLExportOptions{OutPath: ""}, nil); err == nil {
		t.Fatalf("expected error for empty OutPath")
	}
	if _, err := mgr.ExportSQLAdvanced(context.Background(), conn, "", SQLExportOptions{
		Tables:  []string{"users; DROP TABLE users"},
		OutPath: filepath.Join(dir, "bad.sql"),
	}, nil); err == nil {
		t.Fatalf("expected error for unsafe table name")
	}
	if _, err := mgr.ExportSQLAdvanced(context.Background(), store.DBConnection{Engine: "oracle"}, "", SQLExportOptions{
		OutPath: filepath.Join(dir, "bad.sql"),
	}, nil); err == nil {
		t.Fatalf("expected error for unsupported engine")
	}
	if _, err := mgr.ExportSQLAdvanced(context.Background(), conn, "", SQLExportOptions{
		OutPath: filepath.Join(dir, "missing-dir", "out.sql"),
	}, nil); err == nil {
		t.Fatalf("expected error for missing parent dir")
	}

	if got := normalizeInsertBatchSize(0); got != 100 {
		t.Fatalf("expected default batch size 100, got %d", got)
	}
	if got := normalizeInsertBatchSize(-5); got != 100 {
		t.Fatalf("expected default batch size 100 for negative, got %d", got)
	}
	if got := normalizeInsertBatchSize(5000); got != 1000 {
		t.Fatalf("expected clamped max batch size 1000, got %d", got)
	}
}
