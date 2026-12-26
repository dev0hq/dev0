package db

import (
	"context"
	"os"
	"path/filepath"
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
