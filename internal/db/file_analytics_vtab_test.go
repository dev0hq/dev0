package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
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

func TestFileAnalyticsVtabRedisJSONLAndParquetV2(t *testing.T) {
	dir := t.TempDir()
	redisPath := filepath.Join(dir, "redis.jsonl")
	redisData := strings.Join([]string{
		`{"format":"dev0-redis-snapshot/v1","key":"sess:1","type":"string","ttlMs":5000,"sizeBytes":42,"valuePreview":"alice","shard":"127.0.0.1:7000"}`,
		`{"format":"dev0-redis-snapshot/v1","key":"sess:2","type":"hash","ttlMs":-1,"sizeBytes":100,"valuePreview":"bob","shard":"127.0.0.1:7001"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(redisPath, []byte(redisData), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, fmtOpt := range []string{"auto", "redis_jsonl"} {
		res, err := RunFileAnalyticsQuery(context.Background(), FileAnalyticsRequest{
			Sources: []AnalyticsSourceSpec{{Table: "cache", Path: redisPath, Format: fmtOpt}},
			SQL:     `SELECT key, type, size_bytes FROM cache ORDER BY key`,
		})
		if err != nil {
			t.Fatalf("redis_jsonl (%s) failed: %v", fmtOpt, err)
		}
		if res.EngineMode != "vtab" || !res.ZeroCopy || res.Spilled || res.RowsScanned != 2 || res.BytesRead == 0 {
			t.Fatalf("unexpected telemetry (%s): %+v", fmtOpt, res)
		}
		if res.Sources[0].Format != "redis_jsonl" || res.Sources[0].RowCount != 2 || len(res.Sources[0].Columns) != 8 {
			t.Fatalf("unexpected source summary (%s): %+v", fmtOpt, res.Sources[0])
		}
	}

	// Multi-row-group Parquet (> 2048 rows) with Snappy, Zstd, and Dictionary pages.
	const numRows = parquetRowGroupRows + 50
	rows := make([][]any, numRows)
	for i := range numRows {
		rows[i] = []any{int64(i + 1), fmt.Sprintf("k%d", i%4), float64(i) * 0.5}
	}
	for _, tc := range []struct {
		name string
		opts ParquetWriteOptions
	}{
		{"snappy_dict", ParquetWriteOptions{Codec: ParquetCodecSnappy, Dictionary: true}},
		{"zstd_dict", ParquetWriteOptions{Codec: ParquetCodecZstd, Dictionary: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pqPath := filepath.Join(dir, tc.name+".parquet")
			if err := WriteParquetFileWithOptions(pqPath, []string{"id", "grp", "val"}, rows, tc.opts); err != nil {
				t.Fatalf("WriteParquetFileWithOptions: %v", err)
			}
			res, err := RunFileAnalyticsVtabQuery(context.Background(), FileAnalyticsRequest{
				Sources: []AnalyticsSourceSpec{{Table: "pq", Path: pqPath, Format: "parquet"}},
				SQL:     `SELECT grp, COUNT(*) AS cnt FROM pq GROUP BY grp ORDER BY grp`,
			})
			if err != nil {
				t.Fatalf("vtab %s failed: %v", tc.name, err)
			}
			if res.RowCount != 4 || res.RowsScanned != numRows || res.BytesRead == 0 || res.Sources[0].RowCount != numRows {
				t.Fatalf("unexpected parquet vtab result (%s): %+v", tc.name, res)
			}
		})
	}
}

func TestFileAnalyticsVtabCancelAndModes(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "small.csv")
	if err := os.WriteFile(csvPath, []byte("id,val\n1,a\n2,b\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ingRes, err := RunFileAnalyticsQuery(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "s", Path: csvPath}},
		SQL:     `SELECT COUNT(*) FROM s`,
		Mode:    "ingest",
	})
	if err != nil {
		t.Fatalf("ingest mode failed: %v", err)
	}
	if ingRes.EngineMode != "ingest" || ingRes.ZeroCopy || ingRes.Spilled || ingRes.RowsScanned != 2 || ingRes.BytesRead == 0 {
		t.Fatalf("unexpected ingest telemetry: %+v", ingRes)
	}

	if _, err := RunFileAnalyticsQuery(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "s", Path: csvPath}},
		SQL:     `SELECT 1`,
		Mode:    "bogus",
	}); err == nil {
		t.Fatal("expected error for unsupported analytics mode")
	}

	// Pre-cancelled context on vtab returns context.Canceled cleanly.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RunFileAnalyticsVtabQuery(ctx, FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "s", Path: csvPath}},
		SQL:     `SELECT * FROM s`,
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	// Mid-scan cancellation on a large CSV must abort promptly.
	bigCSV := filepath.Join(dir, "cancel.csv")
	generateLargeCSVFixture(t, bigCSV, 12<<20)
	midCtx, midCancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(15 * time.Millisecond)
		midCancel()
	}()
	_, midErr := RunFileAnalyticsVtabQuery(midCtx, FileAnalyticsRequest{
		Sources:    []AnalyticsSourceSpec{{Table: "big", Path: bigCSV, Format: "csv"}},
		SQL:        `SELECT grp, COUNT(*) FROM big GROUP BY grp`,
		TimeoutSec: 20,
	})
	if midErr != nil && !errors.Is(midErr, context.Canceled) {
		t.Fatalf("expected nil or context.Canceled on mid-scan cancel, got %v", midErr)
	}
}

func TestFileAnalyticsVtabLargeFilesBoundedHeap(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping > 64 MiB vtab test in short mode")
	}
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "big66.csv")
	wantCSVRows := generateLargeCSVFixture(t, csvPath, 65<<20)
	jsonlPath := filepath.Join(dir, "big66.jsonl")
	wantJSONLRows := generateLargeJSONLFixture(t, jsonlPath, 65<<20)

	for _, tc := range []struct {
		name     string
		path     string
		format   string
		wantRows int64
	}{
		{"csv_65mib", csvPath, "csv", wantCSVRows},
		{"jsonl_65mib", jsonlPath, "jsonl", wantJSONLRows},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			res, err := RunFileAnalyticsQuery(context.Background(), FileAnalyticsRequest{
				Sources:    []AnalyticsSourceSpec{{Table: "t", Path: tc.path, Format: tc.format}},
				SQL:        `SELECT grp, COUNT(*) AS cnt FROM t GROUP BY grp ORDER BY grp`,
				TimeoutSec: 30,
			})
			runtime.GC()
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatalf("large %s vtab query failed: %v", tc.name, err)
			}
			if res.EngineMode != "vtab" || !res.ZeroCopy || res.BytesRead < 65<<20 || res.RowsScanned != tc.wantRows || res.RowCount != 8 {
				t.Fatalf("unexpected large %s result: mode=%s zero=%v bytes=%d scanned=%d wantRows=%d rowCount=%d",
					tc.name, res.EngineMode, res.ZeroCopy, res.BytesRead, res.RowsScanned, tc.wantRows, res.RowCount)
			}
			var growth int64
			if after.HeapAlloc > before.HeapAlloc {
				growth = int64(after.HeapAlloc - before.HeapAlloc)
			}
			if growth >= 48<<20 {
				t.Fatalf("heap growth %d MiB exceeded 48 MiB cap on %s", growth>>20, tc.name)
			}
		})
	}
}
