package db

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParquetV2CodecsAndDictionaryRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cols := []string{"id", "status", "active", "score", "note"}
	rows := [][]any{
		{int64(1), "ok", true, 1.5, "alpha"},
		{int64(2), "ok", false, 2.25, "beta"},
		{int64(1), "err", true, 1.5, nil},
		{int64(3), "ok", nil, nil, "alpha"},
		{int64(2), "warn", false, 9.75, "gamma"},
		{int64(1), "ok", true, 1.5, "alpha"},
	}

	cases := []struct {
		name string
		opts ParquetWriteOptions
	}{
		{"plain_snappy", ParquetWriteOptions{Codec: ParquetCodecSnappy, Dictionary: false}},
		{"plain_zstd", ParquetWriteOptions{Codec: ParquetCodecZstd, Dictionary: false}},
		{"dict_uncompressed", ParquetWriteOptions{Codec: ParquetCodecUncompressed, Dictionary: true}},
		{"dict_snappy", ParquetWriteOptions{Codec: ParquetCodecSnappy, Dictionary: true}},
		{"dict_zstd", ParquetWriteOptions{Codec: ParquetCodecZstd, Dictionary: true}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(dir, tc.name+".parquet")
			if err := WriteParquetFileWithOptions(p, cols, rows, tc.opts); err != nil {
				t.Fatalf("WriteParquetFileWithOptions: %v", err)
			}
			var got [][]any
			total, trunc, err := StreamParquetRows(context.Background(), p, maxAnalyticsRows, func(c []string, batch [][]any) error {
				if len(c) != len(cols) {
					t.Fatalf("expected %d cols, got %d", len(cols), len(c))
				}
				got = append(got, batch...)
				return nil
			})
			if err != nil {
				t.Fatalf("StreamParquetRows: %v", err)
			}
			if trunc || total != len(rows) || len(got) != len(rows) {
				t.Fatalf("unexpected row count: total=%d len=%d trunc=%v", total, len(got), trunc)
			}
			for ri := range rows {
				for ci := range cols {
					if got[ri][ci] != rows[ri][ci] {
						t.Fatalf("row %d col %d: got %#v, want %#v", ri, ci, got[ri][ci], rows[ri][ci])
					}
				}
			}
		})
	}
}

func TestParquetV2SingleValueDictBitWidthZeroAndBitPackedDecode(t *testing.T) {
	dir := t.TempDir()
	rows := [][]any{
		{"constant", int64(7)},
		{nil, nil},
		{"constant", int64(7)},
		{"constant", int64(7)},
	}
	p := filepath.Join(dir, "single_dict.parquet")
	if err := WriteParquetFileWithOptions(p, []string{"s", "n"}, rows, ParquetWriteOptions{
		Codec:      ParquetCodecZstd,
		Dictionary: true,
	}); err != nil {
		t.Fatalf("WriteParquetFileWithOptions: %v", err)
	}
	var got [][]any
	_, _, err := StreamParquetRows(context.Background(), p, 100, func(_ []string, batch [][]any) error {
		got = append(got, batch...)
		return nil
	})
	if err != nil {
		t.Fatalf("StreamParquetRows: %v", err)
	}
	if got[0][0] != "constant" || got[1][0] != nil || got[2][1] != int64(7) || got[3][0] != "constant" {
		t.Fatalf("unexpected single-value dict decode: %#v", got)
	}

	// Verify bit-packed hybrid RLE decoder (bitWidth=2, 8 values = [0,1,2,3,2,1,0,3]).
	var packed [2]byte
	vals := []uint32{0, 1, 2, 3, 2, 1, 0, 3}
	for i, v := range vals {
		byteIdx := (i * 2) / 8
		bitOff := (i * 2) % 8
		packed[byteIdx] |= byte(v << bitOff)
	}
	buf := append([]byte{0x03}, packed[:]...) // header: (1 group << 1) | 1
	decoded, err := decodeRLEHybridUint32(buf, 2, len(vals))
	if err != nil {
		t.Fatalf("decodeRLEHybridUint32 bit-packed: %v", err)
	}
	for i, want := range vals {
		if decoded[i] != want {
			t.Fatalf("bit-packed idx %d: got %d, want %d", i, decoded[i], want)
		}
	}

	// Out-of-range dictionary index must fail loudly.
	if _, err := decodeDictColumnValues([]any{"only"}, []byte{0x01, 0x02, 0x01}, []bool{true}); err == nil {
		t.Fatal("expected out-of-range dictionary index error")
	}

	// Overflowing bit-packed header must fail loudly.
	var badHdr [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(badHdr[:], (uint64(1)<<60)|1)
	if _, err := decodeRLEHybridUint32(badHdr[:n], 4, 8); err == nil {
		t.Fatal("expected overflow error for huge bit-packed group count")
	}
}

func TestParquetV2CodecErrorsAndCompressedDataPageV2(t *testing.T) {
	if _, err := ParseParquetCodec("gzip"); err == nil {
		t.Fatal("expected unsupported write codec error")
	}
	if _, err := decompressParquetPage(ParquetCodecSnappy, []byte{0xff, 0xff}, 16); err == nil {
		t.Fatal("expected error for corrupt SNAPPY block")
	}
	if _, err := decompressParquetPage(ParquetCodecZstd, []byte{0x00, 0x01, 0x02}, 16); err == nil {
		t.Fatal("expected error for corrupt ZSTD frame")
	}
	raw := []byte(strings.Repeat("dev0-parquet-zstd-", 40))
	comp, err := compressParquetPage(ParquetCodecZstd, raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decompressParquetPage(ParquetCodecZstd, comp, 10); err == nil {
		t.Fatal("expected error when ZSTD output exceeds expected uncompressed size")
	}

	// Multi-row-group ZSTD + RLE_DICTIONARY with compressed DataPageV2 reader check.
	dir := t.TempDir()
	rows := make([][]any, parquetRowGroupRows+5)
	for i := range rows {
		rows[i] = []any{int64(i % 7), "bucket-" + string(rune('A'+(i%4)))}
	}
	p := filepath.Join(dir, "multi_rg.parquet")
	if err := WriteParquetFileWithOptions(p, []string{"k", "b"}, rows, ParquetWriteOptions{
		Codec:      ParquetCodecSnappy,
		Dictionary: true,
	}); err != nil {
		t.Fatal(err)
	}
	var count int
	if _, _, err := StreamParquetRows(context.Background(), p, maxAnalyticsRows, func(_ []string, batch [][]any) error {
		count += len(batch)
		return nil
	}); err != nil || count != len(rows) {
		t.Fatalf("multi-rg snappy dict read: count=%d err=%v", count, err)
	}

	// Build a single DataPageV2 compressed with ZSTD and verify readColumnChunkValues decodes it.
	// DataPageV2 omits the 4-byte length prefix on definition levels (length is stored in the page header).
	defBytes := encodeDefLevelsRLE1([]bool{true, false, true})[4:]
	plainVals, _ := encodePlainColumn([][]any{{"x"}, {"z"}}, 0, pqTypeByteArray)
	compVals, err := compressParquetPage(ParquetCodecZstd, plainVals)
	if err != nil {
		t.Fatal(err)
	}
	var ph tcWriter
	ph.writeI32(1, pqPageDataV2)
	ph.writeI32(2, int32(len(defBytes)+len(plainVals)))
	ph.writeI32(3, int32(len(defBytes)+len(compVals)))
	ph.beginStruct(8)
	ph.writeI32(1, 3) // numValues
	ph.writeI32(2, 1) // numNulls
	ph.writeI32(4, pqEncPlain)
	ph.writeI32(5, int32(len(defBytes)))
	ph.writeI32(6, 0)
	ph.buf.WriteByte((1 << 4) | tcBoolTrue) // isCompressed = true
	ph.endStruct()
	ph.buf.WriteByte(0)

	var rawFile []byte
	rawFile = append(rawFile, parquetMagic...)
	rawFile = append(rawFile, ph.buf.Bytes()...)
	rawFile = append(rawFile, defBytes...)
	rawFile = append(rawFile, compVals...)
	chunkSz := int64(ph.buf.Len() + len(defBytes) + len(compVals))
	rawFile = append(rawFile, 0, 0, 0, 0, 0, 0, 0, 0)
	v2Path := filepath.Join(dir, "v2_zstd.parquet")
	if err := os.WriteFile(v2Path, rawFile, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(v2Path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	got, err := readColumnChunkValues(f, int64(len(rawFile)), pqColChunk{
		fileOffset: 4,
		meta: pqColMeta{
			physType:          pqTypeByteArray,
			codec:             ParquetCodecZstd,
			totalCompressedSz: chunkSz,
			dataPageOffset:    4,
		},
	}, pqSchemaElem{hasRep: true, repType: pqRepOptional, name: "c"}, 3)
	if err != nil {
		t.Fatalf("DataPageV2 ZSTD decode failed: %v", err)
	}
	if got[0] != "x" || got[1] != nil || got[2] != "z" {
		t.Fatalf("unexpected DataPageV2 values: %#v", got)
	}
}
