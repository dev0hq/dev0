package db

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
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
	cc.meta.codec = 2 // GZIP (still unsupported)
	_, cerr := readColumnChunkValues(f, sz, cc, leaves[0], 1)
	if cerr == nil || !strings.Contains(cerr.Error(), "GZIP") {
		t.Fatalf("expected explicit GZIP unsupported error, got: %v", cerr)
	}
}

func TestFileAnalyticsParquetHardening(t *testing.T) {
	// 1. decodeDefLevelsRLE1 bounds and overflow checks.
	if _, err := decodeDefLevelsRLE1([]byte{0x02, 0x01}, -1); err == nil {
		t.Fatal("expected error for negative def-level count")
	}
	if _, err := decodeDefLevelsRLE1([]byte{0x02, 0x01}, maxAnalyticsRows+1); err == nil {
		t.Fatal("expected error for def-level count > maxAnalyticsRows")
	}
	var overflowHdr [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(overflowHdr[:], (uint64(math.MaxUint64)&^1)|1)
	if _, err := decodeDefLevelsRLE1(overflowHdr[:n], 1); err == nil {
		t.Fatal("expected error for overflowing bit-packed run header")
	}
	// RLE run claiming massive length caps to count without hanging/overflowing.
	var rleHdr [binary.MaxVarintLen64 + 1]byte
	rn := binary.PutUvarint(rleHdr[:], uint64(1)<<60)
	rleHdr[rn] = 1
	got, err := decodeDefLevelsRLE1(rleHdr[:rn+1], 3)
	if err != nil || len(got) != 3 || !got[0] || !got[1] || !got[2] {
		t.Fatalf("unexpected capped RLE result: got=%v err=%v", got, err)
	}

	// 2. Thrift skip caps (list count, map count, depth, and step budget).
	var bigList tcWriter
	bigList.writeListHeader(1, tcBoolTrue, maxParquetThriftListCount+1)
	r := &tcReader{data: bigList.buf.Bytes()[1:]}
	if err := r.skip(tcList, 1); err == nil {
		t.Fatal("expected skip to reject oversized list count")
	}
	var bigMap tcWriter
	bigMap.writeUvarint(maxParquetThriftListCount + 1)
	rm := &tcReader{data: bigMap.buf.Bytes()}
	if err := rm.skip(11, 1); err == nil {
		t.Fatal("expected skip to reject oversized map count")
	}
	if err := (&tcReader{data: []byte{0}}).skip(tcStruct, maxParquetThriftDepth+1); err == nil {
		t.Fatal("expected skip to reject excessive nesting depth")
	}
	// 11 lists of 10,000 zero-byte bools must hit skipSteps budget (110,000 > 100,000).
	var bomb tcWriter
	bomb.writeListHeader(1, tcList, 11)
	for range 11 {
		bomb.buf.WriteByte(0xF0 | tcBoolTrue)
		bomb.writeUvarint(maxParquetThriftListCount)
	}
	rb := &tcReader{data: bomb.buf.Bytes()[1:]}
	if err := rb.skip(tcList, 1); err == nil || !strings.Contains(err.Error(), "skip budget") {
		t.Fatalf("expected skip budget exceeded error, got: %v", err)
	}

	// 3. Metadata loop caps.
	var encMeta tcWriter
	encMeta.writeListHeader(2, tcI32, maxParquetColEncodings+1)
	encMeta.buf.WriteByte(0)
	if _, err := readPQColMeta(&tcReader{data: encMeta.buf.Bytes()}); err == nil {
		t.Fatal("expected readPQColMeta to reject oversized encodings list")
	}
	var pathMeta tcWriter
	pathMeta.writeListHeader(3, tcBinary, maxParquetSchemaPathDepth+1)
	pathMeta.buf.WriteByte(0)
	if _, err := readPQColMeta(&tcReader{data: pathMeta.buf.Bytes()}); err == nil {
		t.Fatal("expected readPQColMeta to reject oversized path_in_schema list")
	}
	var rgMeta tcWriter
	rgMeta.writeListHeader(4, tcStruct, maxParquetRowGroups+1)
	rgMeta.buf.WriteByte(0)
	if _, err := readPQFileMeta(rgMeta.buf.Bytes()); err == nil {
		t.Fatal("expected readPQFileMeta to reject oversized rowGroups list")
	}
	var colMeta tcWriter
	colMeta.writeListHeader(1, tcStruct, maxAnalyticsColumns+1)
	colMeta.buf.WriteByte(0)
	if _, err := readPQRowGroup(&tcReader{data: colMeta.buf.Bytes()}); err == nil {
		t.Fatal("expected readPQRowGroup to reject oversized columns list")
	}

	// 4. nVals and rg.numRows bounds + overflow check in chunk reader.
	dir := t.TempDir()
	buildOneChunk := func(name string, pageType, nVals int32) string {
		var ph tcWriter
		ph.writeI32(1, pageType)
		ph.writeI32(2, 4)
		ph.writeI32(3, 4)
		if pageType == pqPageData {
			ph.beginStruct(5)
			ph.writeI32(1, nVals)
			ph.writeI32(2, pqEncPlain)
			ph.endStruct()
		} else {
			ph.beginStruct(8)
			ph.writeI32(1, nVals)
			ph.writeI32(4, pqEncPlain)
			ph.writeI32(5, 0)
			ph.writeI32(6, 0)
			ph.buf.WriteByte((0 << 4) | tcBoolFalse)
			ph.endStruct()
		}
		ph.buf.WriteByte(0)
		var out []byte
		out = append(out, parquetMagic...)
		out = append(out, ph.buf.Bytes()...)
		out = append(out, 0, 0, 0, 0)
		chunkSz := int64(ph.buf.Len() + 4)

		var fw tcWriter
		fw.writeI32(1, 2)
		fw.writeListHeader(2, tcStruct, 2)
		fw.fidStack = append(fw.fidStack, fw.lastFid)
		fw.lastFid = 0
		fw.writeString(4, "root")
		fw.writeI32(5, 1)
		fw.endStruct()
		fw.fidStack = append(fw.fidStack, fw.lastFid)
		fw.lastFid = 0
		fw.writeI32(1, pqTypeInt64)
		fw.writeI32(3, pqRepOptional)
		fw.writeString(4, "c")
		fw.endStruct()
		fw.writeI64(3, 1)
		fw.writeListHeader(4, tcStruct, 1)
		fw.fidStack = append(fw.fidStack, fw.lastFid)
		fw.lastFid = 0
		fw.writeListHeader(1, tcStruct, 1)
		fw.fidStack = append(fw.fidStack, fw.lastFid)
		fw.lastFid = 0
		fw.writeI64(2, 4)
		fw.beginStruct(3)
		fw.writeI32(1, pqTypeInt64)
		fw.writeI32(4, pqCodecUncompressed)
		fw.writeI64(5, 1)
		fw.writeI64(6, chunkSz)
		fw.writeI64(7, chunkSz)
		fw.writeI64(9, 4)
		fw.endStruct()
		fw.endStruct()
		fw.writeI64(3, 1)
		fw.endStruct()
		fw.buf.WriteByte(0)
		footer := fw.buf.Bytes()
		out = append(out, footer...)
		var flen [4]byte
		binary.LittleEndian.PutUint32(flen[:], uint32(len(footer)))
		out = append(out, flen[:]...)
		out = append(out, parquetMagic...)
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, out, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, tc := range []struct {
		name  string
		ptype int32
		nvals int32
	}{
		{"v1_over.parquet", pqPageData, maxAnalyticsRows + 1},
		{"v2_neg.parquet", pqPageDataV2, -1},
		{"v2_over.parquet", pqPageDataV2, maxAnalyticsRows + 1},
	} {
		p := buildOneChunk(tc.name, tc.ptype, tc.nvals)
		if _, _, err := StreamParquetRows(context.Background(), p, 10, func([]string, [][]any) error { return nil }); err == nil {
			t.Fatalf("%s: expected error for nVals=%d", tc.name, tc.nvals)
		}
	}
	if _, _, err := StreamParquetRows(context.Background(), buildOneChunk("ok.parquet", pqPageData, 1), maxAnalyticsRows+1, func([]string, [][]any) error { return nil }); err == nil {
		t.Fatal("expected error for maxRows > maxAnalyticsRows")
	}
	// Forged rg.numRows > maxAnalyticsRows.
	{
		var fw tcWriter
		fw.writeI32(1, 2)
		fw.writeListHeader(2, tcStruct, 2)
		fw.fidStack = append(fw.fidStack, fw.lastFid)
		fw.lastFid = 0
		fw.writeString(4, "root")
		fw.writeI32(5, 1)
		fw.endStruct()
		fw.fidStack = append(fw.fidStack, fw.lastFid)
		fw.lastFid = 0
		fw.writeI32(1, pqTypeInt64)
		fw.writeI32(3, pqRepOptional)
		fw.writeString(4, "c")
		fw.endStruct()
		fw.writeI64(3, maxAnalyticsRows+1)
		fw.writeListHeader(4, tcStruct, 1)
		fw.fidStack = append(fw.fidStack, fw.lastFid)
		fw.lastFid = 0
		fw.writeListHeader(1, tcStruct, 1)
		fw.fidStack = append(fw.fidStack, fw.lastFid)
		fw.lastFid = 0
		fw.endStruct()
		fw.writeI64(3, maxAnalyticsRows+1)
		fw.endStruct()
		fw.buf.WriteByte(0)
		footer := fw.buf.Bytes()
		var out []byte
		out = append(out, parquetMagic...)
		out = append(out, footer...)
		var flen [4]byte
		binary.LittleEndian.PutUint32(flen[:], uint32(len(footer)))
		out = append(out, flen[:]...)
		out = append(out, parquetMagic...)
		p := filepath.Join(dir, "bad_rg.parquet")
		if err := os.WriteFile(p, out, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := StreamParquetRows(context.Background(), p, 10, func([]string, [][]any) error { return nil }); err == nil {
			t.Fatal("expected error for rg.numRows > maxAnalyticsRows")
		}
	}

	// 5. Global colTypes inference: all-NULL first row group must not corrupt later INT64/BOOL/DOUBLE chunks.
	rows := make([][]any, parquetRowGroupRows+2)
	for i := range parquetRowGroupRows {
		rows[i] = []any{nil, nil, nil}
	}
	rows[parquetRowGroupRows] = []any{int64(42), true, 3.5}
	rows[parquetRowGroupRows+1] = []any{int64(99), false, nil}
	nullFirstPath := filepath.Join(dir, "null_first.parquet")
	if err := WriteParquetFile(nullFirstPath, []string{"i", "b", "d"}, rows); err != nil {
		t.Fatalf("WriteParquetFile null_first: %v", err)
	}
	f, _, leaves, _, err := openParquetMeta(nullFirstPath)
	if err != nil {
		t.Fatalf("openParquetMeta null_first: %v", err)
	}
	_ = f.Close()
	if leaves[0].physType != pqTypeInt64 || leaves[1].physType != pqTypeBool || leaves[2].physType != pqTypeDouble {
		t.Fatalf("expected globally inferred types INT64/BOOL/DOUBLE, got %d/%d/%d", leaves[0].physType, leaves[1].physType, leaves[2].physType)
	}
	var allRows [][]any
	total, _, err := StreamParquetRows(context.Background(), nullFirstPath, maxAnalyticsRows, func(_ []string, batch [][]any) error {
		allRows = append(allRows, batch...)
		return nil
	})
	if err != nil || total != len(rows) || len(allRows) != len(rows) {
		t.Fatalf("StreamParquetRows null_first: total=%d len=%d err=%v", total, len(allRows), err)
	}
	if allRows[0][0] != nil || allRows[parquetRowGroupRows][0] != int64(42) || allRows[parquetRowGroupRows][1] != true || allRows[parquetRowGroupRows][2] != 3.5 || allRows[parquetRowGroupRows+1][0] != int64(99) || allRows[parquetRowGroupRows+1][2] != nil {
		t.Fatalf("unexpected decoded rows across row groups: first=%v r2048=%v r2049=%v", allRows[0], allRows[parquetRowGroupRows], allRows[parquetRowGroupRows+1])
	}
}

func TestFileAnalyticsZeroRowColumnsAndStreamingExportCap(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "empty_query.csv")
	if err := os.WriteFile(csvPath, []byte("id,name,score\n1,Alice,9.5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "items", Path: csvPath}},
		SQL:     "SELECT id, name FROM items WHERE 1 = 0",
	}
	res, err := RunFileAnalyticsQuery(context.Background(), req)
	if err != nil {
		t.Fatalf("RunFileAnalyticsQuery 0-row: %v", err)
	}
	if res.RowCount != 0 || len(res.Columns) != 2 || res.Columns[0] != "id" || res.Columns[1] != "name" {
		t.Fatalf("expected 0-row column metadata [id name], got %+v", res)
	}
	pqOut := filepath.Join(dir, "zero.parquet")
	saved, count, err := ExportFileAnalyticsParquet(context.Background(), req, pqOut)
	if err != nil || count != 0 || saved == "" {
		t.Fatalf("ExportFileAnalyticsParquet 0-row: saved=%q count=%d err=%v", saved, count, err)
	}
	info, err := InspectAnalyticsFile(pqOut, "parquet")
	if err != nil || len(info.Columns) != 2 || info.RowCount != 0 {
		t.Fatalf("InspectAnalyticsFile 0-row parquet: info=%+v err=%v", info, err)
	}
	var cwBuf strings.Builder
	cw := &cappedExportWriter{w: &cwBuf, limit: 5}
	if _, err := cw.Write([]byte("123456")); err == nil {
		t.Fatal("expected cappedExportWriter to reject write exceeding limit")
	}
}
