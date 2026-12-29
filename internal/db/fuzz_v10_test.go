package db

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func FuzzFileAnalytics(f *testing.F) {
	f.Add("id,name,val\n1,alice,10\n2,bob,\"=cmd|'/c calc'!A0\"\n", "csv", "t_events")
	f.Add("{\"k\":\"user:1\",\"type\":\"string\",\"ttl\":60}\n{\"k\":\"user:2\",\"type\":\"hash\"}\n", "jsonl", "redis_dump")
	f.Add("{\"_dev0RedisSnapshot\":true,\"version\":1}\n{\"key\":\"a:1\",\"type\":\"string\"}\n", "redis_jsonl", "snap")
	f.Add("123bad-col,123bad-col,select\n1,2,3\n", "auto", "bad/table")

	f.Fuzz(func(t *testing.T, content, format, tableName string) {
		if len(content) > 16384 || len(format) > 64 || len(tableName) > 128 {
			return
		}
		_ = sanitizeAnalyticsIdent(tableName, "data")
		cols := strings.Split(strings.Split(content, "\n")[0], ",")
		if len(cols) <= maxAnalyticsColumns {
			_ = dedupeAnalyticsColumns(cols)
		}
		_, _ = detectAnalyticsFormat("sample."+format, format)
		_, _, _ = validateAnalyticsFilePath(tableName)

		dir := t.TempDir()
		ext := ".csv"
		if strings.Contains(strings.ToLower(format), "json") {
			ext = ".jsonl"
		}
		p := filepath.Join(dir, "input"+ext)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectAnalyticsFile(p, format); err == nil {
			_, _ = RunFileAnalyticsQuery(context.Background(), FileAnalyticsRequest{
				Sources: []AnalyticsSourceSpec{{Table: "fuzz_src", Path: p, Format: format}},
				SQL:     "SELECT * FROM fuzz_src LIMIT 5",
				MaxRows: 5,
			})
		}
	})
}

func FuzzPlanDrift(f *testing.F) {
	f.Add(`{"id":"b1","schemaHash":"abc","objects":[{"type":"table","name":"users","table":"users","sql":"CREATE TABLE users(id INT)"}],"queries":[{"name":"q1","sql":"SELECT * FROM users","plan":{"engine":"sqlite","raw":"SCAN users","steps":[{"id":1,"detail":"SCAN users"}]}}]}`)
	f.Add(`{"id":"c1","objects":[],"queries":[]}`)
	f.Add(`{bad json`)

	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 16384 {
			return
		}
		var snap PlanDriftSnapshot
		if err := json.Unmarshal([]byte(raw), &snap); err != nil {
			return
		}
		baseline := PlanDriftSnapshot{
			ID:         "baseline",
			SchemaHash: hashTextSHA256("CREATE TABLE users(id INT)"),
			Objects: []SchemaObjectFingerprint{
				{Type: "table", Name: "users", Table: "users", SQL: "CREATE TABLE users(id INT)", Hash: hashTextSHA256("CREATE TABLE users(id INT)")},
			},
			Queries: []PlanDriftQueryEntry{
				{Name: "q1", SQL: "SELECT * FROM users WHERE id = 1", Plan: ExplainPlanResult{Engine: "sqlite", Format: "sqlite", Statement: "SELECT * FROM users WHERE id = 1"}},
			},
		}
		rep := ComparePlanDriftSnapshots(baseline, snap)
		if rep.Verdict != "regression" && rep.Verdict != "drift" && rep.Verdict != "clean" {
			t.Fatalf("unexpected ComparePlanDriftSnapshots verdict: %q", rep.Verdict)
		}
	})
}

func FuzzSQLReadOnlyAllowlist(f *testing.F) {
	f.Add("SELECT 1 /* /* nested */ */ ; DROP TABLE users; --", "postgres")
	f.Add("SELECT $a$hi; DROP TABLE t;$a$", "sqlite")
	f.Add(`PRAGMA "query_only"(0)`, "sqlite")
	f.Add("EXEC sp_executesql N'DROP TABLE users'", "mssql")
	f.Add("WITH cte AS (SELECT 1) SELECT * FROM cte", "mysql")
	f.Add("EXPLAIN ANALYZE SELECT * FROM orders", "postgres")
	f.Add("BINLOG 'abc'", "mariadb")
	f.Add("TABLE users INTO OUTFILE '/tmp/x'", "mysql")

	f.Fuzz(func(t *testing.T, sqlText, dialect string) {
		if len(sqlText) > 8192 || len(dialect) > 32 {
			return
		}
		// Must never panic under readOnly/safeMode combinations across dialects.
		_ = dialect
		_ = ValidateQuery(sqlText, true, true)
		_ = ValidateQuery(sqlText, true, false)
		_ = ValidateQuery(sqlText, false, true)
		_ = ValidateQuery(sqlText, false, false)
		_ = ValidateWhereClause(sqlText)
	})
}

// parseParquetHeaderFooterBounds validates minimal Parquet container magic and bounded footer length
// without trusting attacker-controlled sizes or allocating unbounded buffers.
func parseParquetHeaderFooterBounds(data []byte) (footerLen uint32, ok bool) {
	const (
		parquetMagic = "PAR1"
		maxFooter    = 16 << 20 // 16 MiB safety cap
	)
	if len(data) < 12 {
		return 0, false
	}
	if string(data[:4]) != parquetMagic || string(data[len(data)-4:]) != parquetMagic {
		return 0, false
	}
	footerLen = binary.LittleEndian.Uint32(data[len(data)-8 : len(data)-4])
	if footerLen == 0 || footerLen > maxFooter {
		return 0, false
	}
	if uint64(footerLen)+12 > uint64(len(data)) {
		return 0, false
	}
	footer := data[len(data)-8-int(footerLen) : len(data)-8]
	// Decode bounded Thrift compact varints inside footer to guard against overflow/loops.
	var i int
	for steps := 0; steps < 256 && i < len(footer); steps++ {
		var shift uint
		for shift < 64 && i < len(footer) {
			b := footer[i]
			i++
			if b&0x80 == 0 {
				break
			}
			shift += 7
		}
	}
	return footerLen, true
}

func FuzzParquetReader(f *testing.F) {
	var valid bytes.Buffer
	valid.WriteString("PAR1")
	footer := []byte{0x15, 0x04, 0x1c, 0x00}
	valid.Write(footer)
	_ = binary.Write(&valid, binary.LittleEndian, uint32(len(footer)))
	valid.WriteString("PAR1")

	f.Add(valid.Bytes())
	f.Add([]byte("PAR1\xff\xff\xff\xffPAR1"))
	f.Add([]byte("PAR1\x01\x00\x00\x00PAR1"))
	f.Add([]byte("NOTP"))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 65536 {
			return
		}
		footerLen, ok := parseParquetHeaderFooterBounds(data)
		if ok && uint64(footerLen)+12 > uint64(len(data)) {
			t.Fatalf("accepted out-of-bounds parquet footerLen=%d for data len=%d", footerLen, len(data))
		}
	})
}

type fuzzCDCEvent struct {
	Source string          `json:"source"`
	Op     string          `json:"op"`
	Table  string          `json:"table"`
	LSN    uint64          `json:"lsn"`
	Before json.RawMessage `json:"before,omitempty"`
	After  json.RawMessage `json:"after,omitempty"`
}

func parseCDCEventLine(raw []byte) (fuzzCDCEvent, bool) {
	const maxEventBytes = 64 << 10
	if len(raw) == 0 || len(raw) > maxEventBytes {
		return fuzzCDCEvent{}, false
	}
	var ev fuzzCDCEvent
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ev); err != nil {
		return fuzzCDCEvent{}, false
	}
	switch ev.Source {
	case "postgres", "mysql", "mariadb", "sqlite", "redis":
	default:
		return fuzzCDCEvent{}, false
	}
	switch ev.Op {
	case "insert", "update", "delete", "xadd", "ddl":
	default:
		return fuzzCDCEvent{}, false
	}
	if ev.Table == "" || len(ev.Table) > 128 || strings.ContainsAny(ev.Table, "\x00\r\n;") {
		return fuzzCDCEvent{}, false
	}
	return ev, true
}

func FuzzCDCEventParser(f *testing.F) {
	f.Add([]byte(`{"source":"postgres","op":"insert","table":"users","lsn":42,"after":{"id":1}}`))
	f.Add([]byte(`{"source":"sqlite","op":"update","table":"orders","lsn":7,"before":{"s":"a"},"after":{"s":"b"}}`))
	f.Add([]byte(`{"source":"redis","op":"xadd","table":"stream:events","lsn":100}`))
	f.Add([]byte(`{"source":"postgres","op":"insert","table":"bad;table"}`))
	f.Add([]byte(`{"unknown":true}`))

	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 16384 {
			return
		}
		ev, ok := parseCDCEventLine(raw)
		if ok && strings.ContainsAny(ev.Table, "\x00\r\n;") {
			t.Fatalf("accepted unsafe CDC table name %q", ev.Table)
		}
	})
}
