package db

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func seedLargeSQLite(t *testing.T, rowCount int) (*Manager, store.DBConnection, string) {
	t.Helper()
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "export.db")
	conn := store.DBConnection{ID: "exp-1", Label: "Export", Engine: "sqlite", FilePath: dbFile}
	mgr := NewManager(nil)
	t.Cleanup(mgr.ClosePools)

	handle, release, err := mgr.acquire(conn, "")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer release()

	if _, err := handle.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT, note TEXT, amount REAL)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	tx, err := handle.Begin()
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	stmt, err := tx.Prepare(`INSERT INTO items (id, name, note, amount) VALUES (?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("prepare: %v", err)
	}
	defer func() { _ = stmt.Close() }()
	for i := 1; i <= rowCount; i++ {
		note := fmt.Sprintf("row %d ok", i)
		switch i {
		case 1:
			note = "=SUM(1,2)"
		case 2:
			note = "quote's & \"double\"\nline2"
		}
		if _, err := stmt.Exec(i, fmt.Sprintf("item-%d", i), note, float64(i)*1.25); err != nil {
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

func TestStreamExportQueryLargeSQLite(t *testing.T) {
	const totalRows = 6500
	mgr, conn, dir := seedLargeSQLite(t, totalRows)

	// 1. CSV streaming export (>5,000 rows) + formula neutralization + progress callbacks.
	csvPath := filepath.Join(dir, "items.csv")
	var csvProgress []ExportProgress
	resCSV, err := mgr.StreamExportQuery(
		context.Background(),
		conn,
		"",
		"SELECT id, name, note, amount FROM items ORDER BY id",
		"csv",
		csvPath,
		func(p ExportProgress) { csvProgress = append(csvProgress, p) },
	)
	if err != nil {
		t.Fatalf("StreamExportQuery csv: %v", err)
	}
	if resCSV.Rows != totalRows || resCSV.Bytes == 0 || resCSV.Format != "csv" {
		t.Fatalf("unexpected CSV export result: %+v", resCSV)
	}
	if len(csvProgress) < 2 || !csvProgress[len(csvProgress)-1].Done || csvProgress[len(csvProgress)-1].Rows != totalRows {
		t.Fatalf("unexpected CSV progress callbacks: count=%d last=%+v", len(csvProgress), csvProgress[len(csvProgress)-1])
	}
	fCSV, err := os.Open(csvPath)
	if err != nil {
		t.Fatalf("open csv: %v", err)
	}
	defer func() { _ = fCSV.Close() }()
	records, err := csv.NewReader(fCSV).ReadAll()
	if err != nil {
		t.Fatalf("parse csv: %v", err)
	}
	if len(records) != totalRows+1 {
		t.Fatalf("expected %d CSV lines (header+rows), got %d", totalRows+1, len(records))
	}
	if records[1][2] != "'=SUM(1,2)" {
		t.Fatalf("expected CSV formula neutralization, got %q", records[1][2])
	}

	// 2. JSON streaming export.
	jsonPath := filepath.Join(dir, "items.json")
	var jsonProgress []ExportProgress
	resJSON, err := mgr.StreamExportQuery(
		context.Background(),
		conn,
		"",
		"SELECT id, name, note, amount FROM items ORDER BY id",
		"json",
		jsonPath,
		func(p ExportProgress) { jsonProgress = append(jsonProgress, p) },
	)
	if err != nil {
		t.Fatalf("StreamExportQuery json: %v", err)
	}
	if resJSON.Rows != totalRows || resJSON.Format != "json" {
		t.Fatalf("unexpected JSON export result: %+v", resJSON)
	}
	if len(jsonProgress) < 2 || !jsonProgress[len(jsonProgress)-1].Done {
		t.Fatalf("unexpected JSON progress callbacks: %+v", jsonProgress)
	}
	rawJSON, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatalf("read json: %v", err)
	}
	var parsed []map[string]any
	if err := json.Unmarshal(rawJSON, &parsed); err != nil {
		t.Fatalf("unmarshal streamed json: %v", err)
	}
	if len(parsed) != totalRows {
		t.Fatalf("expected %d JSON objects, got %d", totalRows, len(parsed))
	}

	// 3. SQL streaming export with safe quote escaping.
	sqlPath := filepath.Join(dir, "items.sql")
	resSQL, err := mgr.StreamExportQuery(
		context.Background(),
		conn,
		"",
		"SELECT id, name, note, amount FROM items ORDER BY id",
		"sql",
		sqlPath,
		nil,
	)
	if err != nil {
		t.Fatalf("StreamExportQuery sql: %v", err)
	}
	if resSQL.Rows != totalRows || resSQL.Format != "sql" {
		t.Fatalf("unexpected SQL export result: %+v", resSQL)
	}
	rawSQL, err := os.ReadFile(sqlPath)
	if err != nil {
		t.Fatalf("read sql: %v", err)
	}
	sqlText := string(rawSQL)
	if got := strings.Count(sqlText, `INSERT INTO "items"`); got != totalRows {
		t.Fatalf("expected %d INSERT statements, got %d", totalRows, got)
	}
	if !strings.Contains(sqlText, `'quote''s & "double"`) {
		t.Fatalf("expected escaped single quote in SQL export")
	}

	// Ensure no leftover temp files remain in dir.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".dev0-export-") {
			t.Fatalf("leftover temp export file found: %s", e.Name())
		}
	}
}

func TestStreamExportGuardsAndQuoting(t *testing.T) {
	mgr, conn, dir := seedLargeSQLite(t, 3)

	// Guard: reject unsupported format, mutating query, EXPLAIN ANALYZE.
	if _, err := mgr.StreamExportQuery(context.Background(), conn, "", "SELECT * FROM items", "xml", filepath.Join(dir, "x.xml"), nil); err == nil {
		t.Fatal("expected unsupported format rejected")
	}
	if _, err := mgr.StreamExportQuery(context.Background(), conn, "", "DELETE FROM items WHERE id = 1", "csv", filepath.Join(dir, "x.csv"), nil); err == nil {
		t.Fatal("expected DELETE query rejected by export guard")
	}
	if _, err := mgr.StreamExportQuery(context.Background(), conn, "", "EXPLAIN ANALYZE SELECT * FROM items", "csv", filepath.Join(dir, "x.csv"), nil); err == nil {
		t.Fatal("expected EXPLAIN ANALYZE rejected by export guard")
	}

	// Context cancellation stops export cleanly and removes temp file.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := mgr.StreamExportQuery(ctx, conn, "", "SELECT * FROM items", "csv", filepath.Join(dir, "cancel.csv"), nil); err == nil {
		t.Fatal("expected cancelled context error")
	}
	if _, err := os.Stat(filepath.Join(dir, "cancel.csv")); !os.IsNotExist(err) {
		t.Fatal("cancelled export must not create destination file")
	}

	// Engine-specific quoting checks.
	if got := quoteExportIdent("mysql", "a`b"); got != "`a``b`" {
		t.Fatalf("unexpected mysql ident quote: %s", got)
	}
	if got := formatSQLLiteral("mysql", "a\\b'c\nd"); got != `'a\\b''c\nd'` {
		t.Fatalf("unexpected mysql string literal: %s", got)
	}
	if got := formatSQLLiteral("postgres", "a\\b'c"); got != `E'a\\b''c'` {
		t.Fatalf("unexpected postgres string literal: %s", got)
	}
	if got := formatSQLLiteral("sqlite", "O'Brien"); got != `'O''Brien'` {
		t.Fatalf("unexpected sqlite string literal: %s", got)
	}
	if got := formatSQLLiteral("sqlite", nil); got != "NULL" {
		t.Fatalf("unexpected NULL literal: %s", got)
	}
}
