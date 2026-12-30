package db

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileAnalyticsVtabCSVNDJSONParquet(t *testing.T) {
	dir := t.TempDir()

	// 1. CSV source
	csvPath := filepath.Join(dir, "orders.csv")
	if err := os.WriteFile(csvPath, []byte("id,customer,amount\n1,alice,100\n2,bob,250\n3,alice,75\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	resCSV, err := RunFileAnalyticsVtabQuery(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "orders", Path: csvPath, Format: "csv"}},
		SQL:     `SELECT customer, SUM(CAST(amount AS INTEGER)) AS total FROM orders GROUP BY customer ORDER BY total DESC`,
	})
	if err != nil {
		t.Fatalf("vtab CSV query failed: %v", err)
	}
	if len(resCSV.Rows) != 2 || resCSV.Rows[0][0] != "bob" || resCSV.Rows[0][1] != int64(250) {
		t.Fatalf("unexpected vtab CSV result: %+v", resCSV)
	}

	// 2. NDJSON source
	ndjsonPath := filepath.Join(dir, "events.ndjson")
	ndjson := strings.Join([]string{
		`{"id":1,"kind":"click","ok":true}`,
		`{"id":2,"kind":"view","ok":false}`,
		`{"id":3,"kind":"click","ok":true}`,
	}, "\n") + "\n"
	if err := os.WriteFile(ndjsonPath, []byte(ndjson), 0o600); err != nil {
		t.Fatal(err)
	}
	resNDJSON, err := RunFileAnalyticsVtabQuery(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "events", Path: ndjsonPath}},
		SQL:     `SELECT kind, COUNT(*) AS cnt FROM events WHERE ok = 1 GROUP BY kind`,
	})
	if err != nil {
		t.Fatalf("vtab NDJSON query failed: %v", err)
	}
	if len(resNDJSON.Rows) != 1 || resNDJSON.Rows[0][0] != "click" || resNDJSON.Rows[0][1] != int64(2) {
		t.Fatalf("unexpected vtab NDJSON result: %+v", resNDJSON)
	}

	// 3. Parquet source (multi-row / cross-source join)
	pqPath := filepath.Join(dir, "users.parquet")
	if err := WriteParquetFile(pqPath, []string{"id", "name", "active"}, [][]any{
		{int64(1), "alice", true},
		{int64(2), "bob", false},
	}); err != nil {
		t.Fatalf("WriteParquetFile: %v", err)
	}
	resJoin, err := RunFileAnalyticsVtabQuery(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{
			{Table: "users", Path: pqPath, Format: "parquet"},
			{Table: "orders", Path: csvPath, Format: "csv"},
		},
		SQL: `SELECT u.name, COUNT(*) AS orders FROM users u JOIN orders o ON CAST(u.id AS TEXT) = o.id WHERE u.active = 1 GROUP BY u.name`,
	})
	if err != nil {
		t.Fatalf("vtab Parquet+CSV join failed: %v", err)
	}
	if len(resJoin.Rows) != 1 || resJoin.Rows[0][0] != "alice" || resJoin.Rows[0][1] != int64(1) {
		t.Fatalf("unexpected vtab join result: %+v", resJoin)
	}
}

func TestFileAnalyticsVtabSecurityAndCleanup(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "safe.csv")
	if err := os.WriteFile(csvPath, []byte("id,val\n1,a\n2,b\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Mutating SQL must be rejected by ValidateQuery.
	if _, err := RunFileAnalyticsVtabQuery(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "safe", Path: csvPath}},
		SQL:     `DELETE FROM safe WHERE id = 1`,
	}); err == nil {
		t.Fatal("expected mutating SQL rejected")
	}

	// Path traversal refused.
	if _, err := RunFileAnalyticsVtabQuery(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "bad", Path: filepath.Join(dir, "..", "safe.csv")}},
		SQL:     `SELECT * FROM bad`,
	}); err == nil {
		t.Fatal("expected traversal path rejected")
	}

	// Verify cursor Close releases file handle cleanly (even before EOF).
	mod := &fileAnalyticsVtabModule{}
	_ = mod
	cur := &fileAnalyticsVtabCursor{
		table: &fileAnalyticsVtabTable{path: csvPath, format: "csv", cols: []string{"id", "val"}},
	}
	if err := cur.Filter(0, "", nil); err != nil {
		t.Fatalf("Filter: %v", err)
	}
	if cur.Eof() || cur.file == nil {
		t.Fatalf("expected open cursor at first row")
	}
	if err := cur.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if cur.file != nil || !cur.Eof() {
		t.Fatalf("expected closed cursor with nil file and EOF=true")
	}
}
