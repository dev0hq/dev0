package db

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileAnalyticsJoinCSVAndRedisJSONL(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "users.csv")
	if err := os.WriteFile(csvPath, []byte("id,name\n1,Alice\n2,Bob\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	redisPath := filepath.Join(dir, "redis.jsonl")
	redisData := `{"format":"dev0-redis-snapshot/v1","key":"sess:1","type":"string","ttlMs":5000,"sizeBytes":42,"valuePreview":"alice","shard":"127.0.0.1:7000"}` + "\n" +
		`{"format":"dev0-redis-snapshot/v1","key":"sess:2","type":"hash","ttlMs":-1,"sizeBytes":100,"valuePreview":"bob","shard":"127.0.0.1:7001"}` + "\n"
	if err := os.WriteFile(redisPath, []byte(redisData), 0o600); err != nil {
		t.Fatal(err)
	}

	info, err := InspectAnalyticsFile(redisPath, "auto")
	if err != nil {
		t.Fatalf("InspectAnalyticsFile: %v", err)
	}
	if info.Format != "redis_jsonl" || info.RowCount != 2 {
		t.Fatalf("unexpected redis summary: %+v", info)
	}

	res, err := RunFileAnalyticsQuery(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{
			{Table: "users", Path: csvPath, Format: "csv"},
			{Table: "cache", Path: redisPath, Format: "auto"},
		},
		SQL: `SELECT u.name, c.key, c.size_bytes FROM users u JOIN cache c ON c.value_preview = lower(u.name) ORDER BY u.id`,
	})
	if err != nil {
		t.Fatalf("RunFileAnalyticsQuery: %v", err)
	}
	if res.RowCount != 2 || len(res.Columns) != 3 {
		t.Fatalf("unexpected analytics result: %+v", res)
	}
	if res.Rows[0][0] != "Alice" || res.Rows[0][1] != "sess:1" {
		t.Fatalf("unexpected first row: %+v", res.Rows[0])
	}
}

func TestFileAnalyticsRejectsUnsafePathsAndWrites(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "ok.csv")
	if err := os.WriteFile(csvPath, []byte("id\n1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []string{
		`\\server\share\dump.csv`,
		`//server/share/dump.csv`,
		filepath.Join(dir, "..", "escape.csv"),
		"bad\x00path.csv",
	} {
		if _, err := InspectAnalyticsFile(bad, "csv"); err == nil {
			t.Fatalf("expected path %q to be rejected", bad)
		}
	}

	if _, err := RunFileAnalyticsQuery(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "ok", Path: csvPath}},
		SQL:     "DELETE FROM ok",
	}); err == nil {
		t.Fatal("expected write query DELETE to be blocked")
	}
	if _, err := RunFileAnalyticsQuery(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "bad;table", Path: csvPath}},
		SQL:     "SELECT 1",
	}); err == nil {
		t.Fatal("expected invalid table alias to be rejected")
	}
}

func TestFileAnalyticsStreamingBatchesAndCancel(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "big.csv")
	var b strings.Builder
	b.WriteString("id,grp\n")
	for i := 1; i <= 2500; i++ {
		fmt.Fprintf(&b, "%d,g%d\n", i, i%5)
	}
	if err := os.WriteFile(csvPath, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := RunFileAnalyticsQuery(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "big", Path: csvPath, Format: "csv"}},
		SQL:     "SELECT grp, COUNT(*) AS cnt FROM big GROUP BY grp ORDER BY grp",
	})
	if err != nil {
		t.Fatalf("streaming multi-batch query failed: %v", err)
	}
	if res.RowCount != 5 || res.Sources[0].RowCount != 2500 {
		t.Fatalf("unexpected streaming result: %+v", res)
	}
	if res.Rows[0][1] != int64(500) {
		t.Fatalf("expected 500 per group, got %+v", res.Rows[0])
	}

	// Pre-cancelled context must fail immediately.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RunFileAnalyticsQuery(ctx, FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "big", Path: csvPath}},
		SQL:     "SELECT COUNT(*) FROM big",
	}); err == nil {
		t.Fatal("expected cancelled context error")
	}
}

func TestFileAnalyticsNDJSONAndParquetRoundTrip(t *testing.T) {
	dir := t.TempDir()
	srcCSV := filepath.Join(dir, "items.csv")
	if err := os.WriteFile(srcCSV, []byte("id,name,score\n1,Alpha,10.5\n2,Beta,20.0\n3,,30.25\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ndjsonPath := filepath.Join(dir, "out.ndjson")
	saved, count, err := ExportFileAnalyticsNDJSON(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "items", Path: srcCSV}},
		SQL:     "SELECT id, name, CAST(score AS REAL) AS score FROM items ORDER BY CAST(id AS INTEGER)",
	}, ndjsonPath)
	if err != nil || count != 3 || saved == "" {
		t.Fatalf("ExportFileAnalyticsNDJSON: saved=%q count=%d err=%v", saved, count, err)
	}

	pqPath := filepath.Join(dir, "out.parquet")
	if err := WriteParquetFile(pqPath,
		[]string{"id", "name", "active", "score"},
		[][]any{
			{int64(1), "Alpha", true, 10.5},
			{int64(2), nil, false, 20.25},
			{int64(3), "Gamma", nil, nil},
		},
	); err != nil {
		t.Fatalf("WriteParquetFile: %v", err)
	}

	info, err := InspectAnalyticsFile(pqPath, "auto")
	if err != nil {
		t.Fatalf("InspectAnalyticsFile parquet: %v", err)
	}
	if info.Format != "parquet" || info.RowCount != 3 || len(info.Columns) != 4 {
		t.Fatalf("unexpected parquet summary: %+v", info)
	}

	pqRes, err := RunFileAnalyticsQuery(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{
			{Table: "pq", Path: pqPath, Format: "parquet"},
			{Table: "nj", Path: ndjsonPath, Format: "jsonl"},
		},
		SQL: "SELECT pq.id, pq.name, nj.score FROM pq JOIN nj ON CAST(pq.id AS INTEGER) = CAST(nj.id AS INTEGER) ORDER BY CAST(pq.id AS INTEGER)",
	})
	if err != nil {
		t.Fatalf("parquet+ndjson join failed: %v", err)
	}
	if pqRes.RowCount != 3 || pqRes.Rows[0][1] != "Alpha" || pqRes.Rows[1][1] != nil {
		t.Fatalf("unexpected parquet join rows: %+v", pqRes.Rows)
	}
}

func TestFileAnalyticsParquetRejectsCompressedCodecAndBadMagic(t *testing.T) {
	dir := t.TempDir()
	badMagic := filepath.Join(dir, "bad.parquet")
	if err := os.WriteFile(badMagic, []byte("NOT_PARQUET_DATA_1234"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectAnalyticsFile(badMagic, "parquet"); err == nil {
		t.Fatal("expected bad magic error")
	}

	// Build a valid Parquet payload and flip codec field (4) to SNAPPY (1) in metadata.
	raw, err := WriteParquetBytes([]string{"a"}, [][]any{{"hello"}})
	if err != nil {
		t.Fatal(err)
	}
	// Verify valid bytes decode first, then test explicit unsupported codec error via chunk reader.
	if err := os.WriteFile(filepath.Join(dir, "ok.parquet"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	f, fm, leaves, sz, err := openParquetMeta(filepath.Join(dir, "ok.parquet"))
	if err != nil {
		t.Fatalf("openParquetMeta: %v", err)
	}
	defer func() { _ = f.Close() }()
	cc := fm.rowGroups[0].columns[0]
	cc.meta.codec = 1 // SNAPPY
	_, cerr := readColumnChunkValues(f, sz, cc, leaves[0], 1)
	if cerr == nil || !strings.Contains(cerr.Error(), "SNAPPY") {
		t.Fatalf("expected explicit SNAPPY unsupported error, got: %v", cerr)
	}
}
