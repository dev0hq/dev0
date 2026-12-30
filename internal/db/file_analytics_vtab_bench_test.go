package db

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func generateLargeCSVFixture(tb testing.TB, path string, targetBytes int64) int64 {
	tb.Helper()
	f, err := os.Create(path)
	if err != nil {
		tb.Fatal(err)
	}
	bw := bufio.NewWriterSize(f, 256<<10)
	_, _ = bw.WriteString("id,grp,payload\n")
	payload := "abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789"
	var written, rows int64
	for written < targetBytes {
		rows++
		n, err := fmt.Fprintf(bw, "%d,g%d,%s\n", rows, rows%8, payload)
		if err != nil {
			_ = f.Close()
			tb.Fatal(err)
		}
		written += int64(n)
	}
	if err := bw.Flush(); err != nil {
		_ = f.Close()
		tb.Fatal(err)
	}
	if err := f.Close(); err != nil {
		tb.Fatal(err)
	}
	return rows
}

func generateLargeJSONLFixture(tb testing.TB, path string, targetBytes int64) int64 {
	tb.Helper()
	f, err := os.Create(path)
	if err != nil {
		tb.Fatal(err)
	}
	bw := bufio.NewWriterSize(f, 256<<10)
	payload := "abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789"
	var written, rows int64
	for written < targetBytes {
		rows++
		n, err := fmt.Fprintf(bw, `{"id":%d,"grp":"g%d","payload":"%s"}`+"\n", rows, rows%8, payload)
		if err != nil {
			_ = f.Close()
			tb.Fatal(err)
		}
		written += int64(n)
	}
	if err := bw.Flush(); err != nil {
		_ = f.Close()
		tb.Fatal(err)
	}
	if err := f.Close(); err != nil {
		tb.Fatal(err)
	}
	return rows
}

func BenchmarkFileAnalyticsVtab_LargeCSV(b *testing.B) {
	path := filepath.Join(b.TempDir(), "large.csv")
	generateLargeCSVFixture(b, path, 66<<20)
	req := FileAnalyticsRequest{
		Sources:    []AnalyticsSourceSpec{{Table: "t", Path: path, Format: "csv"}},
		SQL:        "SELECT grp, COUNT(*) AS cnt FROM t GROUP BY grp ORDER BY grp",
		TimeoutSec: 30,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := RunFileAnalyticsVtabQuery(context.Background(), req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFileAnalyticsVtab_LargeJSONL(b *testing.B) {
	path := filepath.Join(b.TempDir(), "large.jsonl")
	generateLargeJSONLFixture(b, path, 66<<20)
	req := FileAnalyticsRequest{
		Sources:    []AnalyticsSourceSpec{{Table: "t", Path: path, Format: "jsonl"}},
		SQL:        "SELECT grp, COUNT(*) AS cnt FROM t GROUP BY grp ORDER BY grp",
		TimeoutSec: 30,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := RunFileAnalyticsVtabQuery(context.Background(), req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFileAnalyticsVtab_LargeParquet(b *testing.B) {
	path := filepath.Join(b.TempDir(), "large.parquet")
	// Generate > 64 MiB uncompressed Parquet across multiple row groups.
	const numRows = 65000
	pad := make([]byte, 1024)
	for i := range pad {
		pad[i] = byte('a' + (i % 26))
	}
	padStr := string(pad)
	rows := make([][]any, numRows)
	for i := range numRows {
		rows[i] = []any{int64(i + 1), fmt.Sprintf("g%d", i%8), padStr}
	}
	if err := writeParquetFileWithOptionsAndCap(path, []string{"id", "grp", "payload"}, rows, ParquetWriteOptions{
		Codec:      ParquetCodecUncompressed,
		Dictionary: false,
	}, 0); err != nil {
		b.Fatal(err)
	}
	req := FileAnalyticsRequest{
		Sources:    []AnalyticsSourceSpec{{Table: "t", Path: path, Format: "parquet"}},
		SQL:        "SELECT grp, COUNT(*) AS cnt FROM t GROUP BY grp ORDER BY grp",
		TimeoutSec: 30,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := RunFileAnalyticsVtabQuery(context.Background(), req); err != nil {
			b.Fatal(err)
		}
	}
}
