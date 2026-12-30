package db

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func FuzzParquetRoundTripV2(f *testing.F) {
	f.Add("name", "alice", int64(42), byte(0), false, []byte("hello"))
	f.Add("status", "active", int64(-7), byte(1), true, []byte{0x05, 0x10, 'h', 'e', 'l', 'l', 'o'})
	f.Add("metric", "prod", int64(0), byte(2), true, []byte{0x28, 0xb5, 0x2f, 0xfd})
	f.Add("", "", int64(1<<40), byte(9), false, []byte{0xff, 0xff, 0xff, 0xff})
	f.Add("col\x00bad", "x\ny\rz", int64(-1), byte(1), false, []byte{})

	f.Fuzz(func(t *testing.T, colName, strVal string, intVal int64, codecSel byte, useDict bool, rawBytes []byte) {
		if len(colName) > 64 || len(strVal) > 512 || len(rawBytes) > 4096 {
			return
		}
		codecNames := []string{"uncompressed", "snappy", "zstd", "bogus"}
		codecName := codecNames[int(codecSel)%len(codecNames)]
		codec, cerr := ParseParquetCodec(codecName)
		if codecName == "bogus" {
			if cerr == nil {
				t.Fatalf("ParseParquetCodec accepted bogus codec")
			}
			return
		}
		if cerr != nil {
			t.Fatalf("ParseParquetCodec(%q) failed: %v", codecName, cerr)
		}

		// Exercise raw codec/RLE decoders directly against arbitrary bytes.
		_, _ = decompressParquetPage(codec, rawBytes, 128)
		_, _ = decodeDefLevelsRLE1(rawBytes, 16)
		_, _ = decodeRLEHybridUint32(rawBytes, int(codecSel)%33, 16)

		// Exercise full v2 write/read round-trip.
		cols := []string{"id", "label"}
		if strings.TrimSpace(colName) != "" && colName != "id" && colName != "label" && !strings.ContainsRune(colName, 0) {
			cols = append(cols, colName)
		}
		rows := make([][]any, 3)
		for i := range rows {
			row := []any{intVal + int64(i), strVal}
			if i == 1 {
				row[1] = nil
			}
			if len(cols) == 3 {
				row = append(row, strVal)
			}
			rows[i] = row
		}
		opts := ParquetWriteOptions{Codec: codec, Dictionary: useDict}
		data, err := WriteParquetBytesWithOptions(cols, rows, opts)
		if err != nil {
			return
		}
		p := filepath.Join(t.TempDir(), "fuzz.parquet")
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		gotCols, gotCount, err := InspectParquetFile(p)
		if err != nil {
			t.Fatalf("InspectParquetFile failed on valid output (codec=%s dict=%v): %v", codecName, useDict, err)
		}
		if len(gotCols) != len(cols) || gotCount != int64(len(rows)) {
			t.Fatalf("parquet metadata mismatch: got (%d cols, %d rows), want (%d cols, %d rows)", len(gotCols), gotCount, len(cols), len(rows))
		}
		readRows := 0
		streamed, _, err := StreamParquetRows(context.Background(), p, 100, func(_ []string, batch [][]any) error {
			readRows += len(batch)
			return nil
		})
		if err != nil {
			t.Fatalf("StreamParquetRows failed on valid output (codec=%s dict=%v): %v", codecName, useDict, err)
		}
		if streamed != len(rows) || readRows != len(rows) {
			t.Fatalf("parquet row count mismatch: streamed=%d readRows=%d want=%d", streamed, readRows, len(rows))
		}
	})
}

func FuzzGuardDialect(f *testing.F) {
	f.Add("mssql", "SELECT * FROM [dbo].[users]", 25, 0)
	f.Add("mssql", "SELECT TOP 5 id FROM orders ORDER BY id", 10, 5)
	f.Add("postgres", "WITH c AS (SELECT 1) SELECT * FROM c /* /* nested */ */", 50, -3)
	f.Add("mysql", "SELECT * FROM `users` WHERE name = 'a\\'b' # comment\n", 0, 10)
	f.Add("mariadb", "SELECT /*!40101 1 */ FROM t", 99999, 1)
	f.Add("sqlite", "PRAGMA writable_schema(ON); SELECT 1", 10, 0)
	f.Add("unknown", "DELETE FROM users", 10, 0)

	f.Fuzz(func(t *testing.T, engine, sqlText string, limit, offset int) {
		if len(engine) > 64 || len(sqlText) > 8192 {
			return
		}
		dialect := NormalizeSQLDialect(engine)
		mode := sqlScanModeForDialect(dialect)
		_, _, _ = LexSQL(sqlText, mode)
		_ = firstSQLVerbWithNesting(sqlText, mode.nestedComments)
		_ = hasTopLevelLimitWithMode(sqlText, mode)
		_ = hasTopLevelOrderBy(sqlText, mode)
		if dialect == DialectMSSQL {
			_ = hasTopLevelMSSQLBound(sqlText)
		}
		_ = InjectPaginationForEngine(engine, sqlText, limit, offset)
		_ = ValidateQuery(sqlText, true, true)
		_ = ValidateQuery(sqlText, true, false)
		_ = ValidateQuery(sqlText, false, true)
	})
}

func FuzzCDCPayload(f *testing.F) {
	f.Add("postgres", "public.users", "id", "updated_at", "password", "s3cr3t", `{"op":"insert","table":"users","row":{"id":1,"api_key":"tok_123"}}`)
	f.Add("mysql", "orders", "id", "", "user_token", "abc", `{"op":"update","pk":"7","before":{"s":"a"},"row":{"s":"b"}}`)
	f.Add("sqlite", "items", "id", "id", "name", "widget", `{"op":"delete","pk":"9"}`)
	f.Add("mssql", "dbo.bad;table", "id", "ts", "client_secret", "xyz", `{bad json`)
	f.Add("redis", "events:stream", "", "", "dsn", "postgres://u:p@h/d", `{"op":"stream","source":"redis_stream"}`)
	f.Add("unknown", "", "", "", "normal", "val", `{}`)

	f.Fuzz(func(t *testing.T, engine, table, pk, cursor, key, val, rawEvent string) {
		if len(engine) > 64 || len(table) > 256 || len(pk) > 128 || len(cursor) > 128 || len(key) > 128 || len(val) > 1024 || len(rawEvent) > 8192 {
			return
		}
		spec := CDCSourceSpec{
			Engine:       engine,
			Table:        table,
			PKColumn:     pk,
			CursorColumn: cursor,
		}
		// Must fail cleanly with nil handle/hook without panicking.
		if _, err := NewCDCFeed(spec, nil, nil); err == nil {
			t.Fatalf("NewCDCFeed accepted nil handle and nil hook for engine %q", engine)
		}
		_, _ = quoteTableIdent(engine, table)
		_, _ = quoteIdent(engine, pk)
		_, _ = quoteIdent(engine, cursor)

		row := map[string]any{key: val}
		redacted := redactCDCRow(row)
		if isCDCSecretKey(key) && redacted[key] != "[REDACTED]" {
			t.Fatalf("redactCDCRow failed to redact secret key %q: got %#v", key, redacted[key])
		}
		_ = hashCDCRow(redacted)

		var ev CDCEvent
		if json.Unmarshal([]byte(rawEvent), &ev) == nil && ev.Row != nil {
			clean := redactCDCRow(ev.Row)
			for k, v := range clean {
				if isCDCSecretKey(k) && v != "[REDACTED]" {
					t.Fatalf("redactCDCRow leaked secret key %q from event payload", k)
				}
			}
		}
		var parsedSpec CDCSourceSpec
		_ = json.Unmarshal([]byte(rawEvent), &parsedSpec)
	})
}
