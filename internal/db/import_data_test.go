package db

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestPreviewAndImportDataCSVAndJSON(t *testing.T) {
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "test.sqlite")
	mgr := NewManager(nil)

	conn := store.DBConnection{ID: "c1", Label: "Local", Engine: "sqlite", FilePath: dbFile}
	defer EvictPool(conn.ID)
	if _, err := mgr.RunQuery("q1", conn, "", "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, email TEXT)", false, 10, 0); err != nil {
		t.Fatalf("create table: %v", err)
	}

	csvPath := filepath.Join(dir, "users.csv")
	if err := os.WriteFile(csvPath, []byte("name,email\nAlice,alice@example.test\nBob,bob@example.test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	preview, err := PreviewDataFile(csvPath, "csv")
	if err != nil {
		t.Fatalf("PreviewDataFile csv: %v", err)
	}
	if len(preview.Columns) != 2 || len(preview.SampleRows) != 2 {
		t.Fatalf("unexpected csv preview: %+v", preview)
	}
	res, err := mgr.ImportDataFile(context.Background(), conn, "", ImportDataRequest{
		ConnectionID: "c1", Table: "users", FilePath: csvPath, Format: "csv", HasHeader: true,
	})
	if err != nil || res.RowsInserted != 2 {
		t.Fatalf("ImportDataFile csv: res=%+v err=%v", res, err)
	}

	jsonPath := filepath.Join(dir, "users.json")
	if err := os.WriteFile(jsonPath, []byte(`[{"name":"Carol","email":"carol@example.test"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = mgr.ImportDataFile(context.Background(), conn, "", ImportDataRequest{
		ConnectionID: "c1", Table: "users", FilePath: jsonPath, Format: "json",
	})
	if err != nil || res.RowsInserted != 1 {
		t.Fatalf("ImportDataFile json: res=%+v err=%v", res, err)
	}

	schema, err := mgr.GetSchemaCompletion(conn, "")
	if err != nil {
		t.Fatalf("GetSchemaCompletion: %v", err)
	}
	if len(schema["users"]) != 3 {
		t.Fatalf("expected 3 columns for users, got %+v", schema["users"])
	}

	// Production / read-only guards must block unconfirmed imports.
	prodConn := conn
	prodConn.Env = "production"
	if _, err := mgr.ImportDataFile(context.Background(), prodConn, "", ImportDataRequest{
		ConnectionID: "c1", Table: "users", FilePath: csvPath, Format: "csv", HasHeader: true, ConfirmProd: false,
	}); err == nil {
		t.Fatalf("expected prod confirmation error")
	}
	roConn := conn
	roConn.ReadOnly = true
	if _, err := mgr.ImportDataFile(context.Background(), roConn, "", ImportDataRequest{
		ConnectionID: "c1", Table: "users", FilePath: csvPath, Format: "csv", HasHeader: true,
	}); err == nil {
		t.Fatalf("expected read-only error")
	}

	// NDJSON streaming import + rollback safety on invalid row inside single transaction.
	ndjsonBad := filepath.Join(dir, "bad.ndjson")
	if err := os.WriteFile(ndjsonBad, []byte("{\"id\":100,\"name\":\"Good\",\"email\":\"g@x.test\"}\n{\"id\":100,\"name\":\"Dup\",\"email\":\"d@x.test\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ImportDataFile(context.Background(), conn, "", ImportDataRequest{
		ConnectionID: "c1", Table: "users", FilePath: ndjsonBad, Format: "json",
	}); err == nil {
		t.Fatal("expected PK constraint error on duplicate NDJSON row")
	}
	after, err := mgr.RunQuery("qcheck", conn, "", "SELECT COUNT(*) FROM users WHERE id = 100", true, 10, 0)
	if err != nil || len(after.Rows) != 1 || after.Rows[0][0] != int64(0) {
		t.Fatalf("expected rollback to leave 0 rows for id=100, got res=%+v err=%v", after, err)
	}
}
