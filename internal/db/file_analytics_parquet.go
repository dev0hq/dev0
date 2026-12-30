package db

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
)

// --- Definition Level RLE (bitWidth=1) ---

func encodeDefLevelsRLE1(present []bool) []byte {
	var body bytes.Buffer
	i := 0
	for i < len(present) {
		val := byte(0)
		if present[i] {
			val = 1
		}
		j := i + 1
		for j < len(present) && ((present[j] && val == 1) || (!present[j] && val == 0)) {
			j++
		}
		runLen := uint64(j - i) //nolint:gosec // j > i guaranteed by loop
		var hdr [binary.MaxVarintLen64]byte
		n := binary.PutUvarint(hdr[:], runLen<<1)
		body.Write(hdr[:n])
		body.WriteByte(val)
		i = j
	}
	var out bytes.Buffer
	var sz [4]byte
	binary.LittleEndian.PutUint32(sz[:], uint32(body.Len())) //nolint:gosec // bounded by page size
	out.Write(sz[:])
	out.Write(body.Bytes())
	return out.Bytes()
}

func decodeDefLevelsRLE1(data []byte, count int) ([]bool, error) {
	if count < 0 || count > maxAnalyticsRows {
		return nil, fmt.Errorf("invalid parquet definition level count %d", count)
	}
	out := make([]bool, 0, count)
	pos := 0
	for len(out) < count {
		if pos >= len(data) {
			return nil, fmt.Errorf("truncated parquet definition levels")
		}
		hdr, n := binary.Uvarint(data[pos:])
		if n <= 0 {
			return nil, fmt.Errorf("invalid parquet RLE header")
		}
		pos += n
		if hdr&1 == 0 {
			runLen := hdr >> 1
			if pos >= len(data) {
				return nil, fmt.Errorf("truncated parquet RLE value")
			}
			b := data[pos] != 0
			pos++
			rem := count - len(out)
			if rem < 0 {
				rem = 0
			}
			remU64 := uint64(rem) //nolint:gosec // rem >= 0 guarded above
			if runLen > remU64 {
				runLen = remU64
			}
			for range runLen {
				out = append(out, b)
			}
		} else {
			numBytesU64 := hdr >> 1 // bitWidth=1 => 8 values per byte => hdr>>1 bytes
			avail := len(data) - pos
			if avail < 0 || numBytesU64 > uint64(avail) { //nolint:gosec // avail >= 0 guarded above
				return nil, fmt.Errorf("truncated parquet bit-packed run")
			}
			numBytes := int(numBytesU64) //nolint:gosec // bounded by len(data)-pos
			for bi := range numBytes {
				if len(out) >= count {
					break
				}
				v := data[pos+bi]
				for bit := range 8 {
					if len(out) >= count {
						break
					}
					out = append(out, (v>>bit)&1 == 1)
				}
			}
			pos += numBytes
		}
	}
	return out, nil
}

// --- Public Parquet Writer / Reader ---

func inferParquetColumnTypes(columns []string, rows [][]any) ([]int32, []int32) {
	colTypes := make([]int32, len(columns))
	colConv := make([]int32, len(columns))
	for ci := range columns {
		phys := pqTypeByteArray
		conv := pqConvertedUTF8
		for _, r := range rows {
			if ci >= len(r) || r[ci] == nil {
				continue
			}
			switch r[ci].(type) {
			case bool:
				phys, conv = pqTypeBool, -1
			case int64, int, int32:
				phys, conv = pqTypeInt64, -1
			case float64, float32:
				phys, conv = pqTypeDouble, -1
			default:
				phys, conv = pqTypeByteArray, pqConvertedUTF8
			}
			break
		}
		colTypes[ci] = phys
		colConv[ci] = conv
	}
	return colTypes, colConv
}

func encodePlainColumn(rows [][]any, colIdx int, phys int32) ([]byte, []bool) {
	present := make([]bool, len(rows))
	var valBuf bytes.Buffer
	var boolBit byte
	boolIdx := 0
	flushBool := func() {
		if boolIdx > 0 {
			valBuf.WriteByte(boolBit)
			boolBit = 0
			boolIdx = 0
		}
	}
	for i, r := range rows {
		var v any
		if colIdx < len(r) {
			v = r[colIdx]
		}
		if v == nil {
			continue
		}
		present[i] = true
		switch phys {
		case pqTypeBool:
			bv, _ := v.(bool)
			if bv {
				boolBit |= 1 << boolIdx
			}
			boolIdx++
			if boolIdx == 8 {
				flushBool()
			}
		case pqTypeInt64:
			var iv int64
			switch tv := v.(type) {
			case int64:
				iv = tv
			case int:
				iv = int64(tv)
			case int32:
				iv = int64(tv)
			case float64:
				iv = int64(tv)
			}
			var tmp [8]byte
			binary.LittleEndian.PutUint64(tmp[:], uint64(iv))
			valBuf.Write(tmp[:])
		case pqTypeDouble:
			var fv float64
			switch tv := v.(type) {
			case float64:
				fv = tv
			case float32:
				fv = float64(tv)
			case int64:
				fv = float64(tv)
			case int:
				fv = float64(tv)
			}
			var tmp [8]byte
			binary.LittleEndian.PutUint64(tmp[:], math.Float64bits(fv))
			valBuf.Write(tmp[:])
		default:
			var s string
			switch tv := v.(type) {
			case string:
				s = tv
			case []byte:
				s = string(tv)
			default:
				s = fmt.Sprint(tv)
			}
			var ln [4]byte
			binary.LittleEndian.PutUint32(ln[:], uint32(len(s))) //nolint:gosec // bounded by MaxAnalyticsFileBytes
			valBuf.Write(ln[:])
			valBuf.WriteString(s)
		}
	}
	if phys == pqTypeBool {
		flushBool()
	}
	return valBuf.Bytes(), present
}

// WriteParquetBytes encodes columns and rows into a minimal uncompressed PLAIN-encoded Parquet payload.
func WriteParquetBytes(columns []string, rows [][]any) ([]byte, error) {
	return WriteParquetBytesWithOptions(columns, rows, ParquetWriteOptions{})
}

// WriteParquetBytesWithOptions encodes columns and rows into a Parquet v2 payload using optional
// SNAPPY/ZSTD page compression and RLE_DICTIONARY encoding.
func WriteParquetBytesWithOptions(columns []string, rows [][]any, opts ParquetWriteOptions) ([]byte, error) {
	if !isSupportedParquetCodec(opts.Codec) {
		return nil, fmt.Errorf("unsupported parquet write codec %s (use uncompressed, snappy, or zstd)", parquetCodecName(opts.Codec))
	}
	if len(columns) == 0 {
		return nil, fmt.Errorf("parquet export requires at least one column")
	}
	if len(columns) > maxAnalyticsColumns {
		return nil, fmt.Errorf("parquet export column count exceeds cap (%d)", maxAnalyticsColumns)
	}
	var out bytes.Buffer
	out.WriteString(parquetMagic)

	colTypes, colConv := inferParquetColumnTypes(columns, rows)
	var rowGroups []pqRowGroup
	if len(rows) > 0 {
		for start := 0; start < len(rows); start += parquetRowGroupRows {
			end := min(start+parquetRowGroupRows, len(rows))
			chunk := rows[start:end]
			rg := pqRowGroup{numRows: int64(len(chunk)), columns: make([]pqColChunk, len(columns))}
			for ci, colName := range columns {
				cc, err := writeParquetColumnChunk(&out, colName, chunk, ci, colTypes[ci], opts)
				if err != nil {
					return nil, err
				}
				rg.totalByteSize += cc.meta.totalCompressedSz
				rg.columns[ci] = cc
			}
			rowGroups = append(rowGroups, rg)
		}
	}

	// Build FileMetaData footer.
	var fw tcWriter
	fw.writeI32(1, 2)
	fw.writeListHeader(2, tcStruct, len(columns)+1)
	// Root schema element.
	fw.fidStack = append(fw.fidStack, fw.lastFid)
	fw.lastFid = 0
	fw.writeString(4, "dev0_schema")
	numColsI32, err := safeInt32(int64(len(columns)))
	if err != nil {
		return nil, err
	}
	fw.writeI32(5, numColsI32)
	fw.endStruct()
	for ci, name := range columns {
		fw.fidStack = append(fw.fidStack, fw.lastFid)
		fw.lastFid = 0
		fw.writeI32(1, colTypes[ci])
		fw.writeI32(3, pqRepOptional)
		fw.writeString(4, name)
		if colConv[ci] >= 0 {
			fw.writeI32(6, colConv[ci])
		}
		fw.endStruct()
	}
	fw.writeI64(3, int64(len(rows)))
	fw.writeListHeader(4, tcStruct, len(rowGroups))
	for _, rg := range rowGroups {
		fw.fidStack = append(fw.fidStack, fw.lastFid)
		fw.lastFid = 0
		fw.writeListHeader(1, tcStruct, len(rg.columns))
		for _, cc := range rg.columns {
			fw.fidStack = append(fw.fidStack, fw.lastFid)
			fw.lastFid = 0
			fw.writeI64(2, cc.fileOffset)
			fw.beginStruct(3)
			fw.writeI32(1, cc.meta.physType)
			fw.writeListHeader(2, tcI32, len(cc.meta.encodings))
			for _, enc := range cc.meta.encodings {
				fw.writeZigZag(int64(enc))
			}
			fw.writeListHeader(3, tcBinary, len(cc.meta.pathInSchema))
			for _, p := range cc.meta.pathInSchema {
				fw.writeUvarint(uint64(len(p)))
				fw.buf.WriteString(p)
			}
			fw.writeI32(4, cc.meta.codec)
			fw.writeI64(5, cc.meta.numValues)
			fw.writeI64(6, cc.meta.totalUncompressedSz)
			fw.writeI64(7, cc.meta.totalCompressedSz)
			fw.writeI64(9, cc.meta.dataPageOffset)
			if cc.meta.dictPageOffset > 0 {
				fw.writeI64(10, cc.meta.dictPageOffset)
			}
			fw.endStruct()
			fw.endStruct()
		}
		fw.writeI64(2, rg.totalByteSize)
		fw.writeI64(3, rg.numRows)
		fw.endStruct()
	}
	fw.writeString(6, "dev0-pure-go")
	fw.buf.WriteByte(0)

	footer := fw.buf.Bytes()
	out.Write(footer)
	var flen [4]byte
	if len(footer) > maxParquetFooterBytes {
		return nil, fmt.Errorf("parquet footer exceeds %d MiB cap", maxParquetFooterBytes>>20)
	}
	binary.LittleEndian.PutUint32(flen[:], uint32(len(footer))) //nolint:gosec // bounded by maxParquetFooterBytes
	out.Write(flen[:])
	out.WriteString(parquetMagic)
	return out.Bytes(), nil
}

// WriteParquetFile writes columns and rows atomically to path via fsutil.WriteAtomicTemp (0600).
func WriteParquetFile(path string, columns []string, rows [][]any) error {
	return WriteParquetFileWithOptions(path, columns, rows, ParquetWriteOptions{})
}

// WriteParquetFileWithOptions writes columns and rows atomically to path with Parquet v2 codec/dictionary options.
func WriteParquetFileWithOptions(path string, columns []string, rows [][]any, opts ParquetWriteOptions) error {
	return writeParquetFileWithOptionsAndCap(path, columns, rows, opts, MaxAnalyticsFileBytes)
}

func writeParquetFileWithOptionsAndCap(path string, columns []string, rows [][]any, opts ParquetWriteOptions, maxBytes int64) error {
	clean, err := validateAnalyticsOutputPath(path)
	if err != nil {
		return err
	}
	data, err := WriteParquetBytesWithOptions(columns, rows, opts)
	if err != nil {
		return err
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return fmt.Errorf("parquet export exceeds %d MiB cap", maxBytes>>20)
	}
	dir := filepath.Dir(clean)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return fsutil.WriteAtomicTemp(dir, "analytics-*.parquet.tmp", clean, data, 0o600)
}

func readPlainColumnValues(valBytes []byte, physType int32, present []bool) ([]any, error) {
	out := make([]any, len(present))
	pos := 0
	boolIdx := 0
	for i, ok := range present {
		if !ok {
			out[i] = nil
			continue
		}
		switch physType {
		case pqTypeBool:
			if pos >= len(valBytes) {
				return nil, io.ErrUnexpectedEOF
			}
			out[i] = (valBytes[pos]>>boolIdx)&1 == 1
			boolIdx++
			if boolIdx == 8 {
				boolIdx = 0
				pos++
			}
		case pqTypeInt32:
			if pos+4 > len(valBytes) {
				return nil, io.ErrUnexpectedEOF
			}
			out[i] = int64(int32(binary.LittleEndian.Uint32(valBytes[pos : pos+4]))) //nolint:gosec // intentional two's-complement int32 decode
			pos += 4
		case pqTypeInt64:
			if pos+8 > len(valBytes) {
				return nil, io.ErrUnexpectedEOF
			}
			out[i] = int64(binary.LittleEndian.Uint64(valBytes[pos : pos+8])) //nolint:gosec // intentional two's-complement int64 decode
			pos += 8
		case pqTypeFloat:
			if pos+4 > len(valBytes) {
				return nil, io.ErrUnexpectedEOF
			}
			out[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(valBytes[pos : pos+4])))
			pos += 4
		case pqTypeDouble:
			if pos+8 > len(valBytes) {
				return nil, io.ErrUnexpectedEOF
			}
			out[i] = math.Float64frombits(binary.LittleEndian.Uint64(valBytes[pos : pos+8]))
			pos += 8
		case pqTypeByteArray:
			if pos+4 > len(valBytes) {
				return nil, io.ErrUnexpectedEOF
			}
			lnU64 := uint64(binary.LittleEndian.Uint32(valBytes[pos : pos+4]))
			pos += 4
			avail := len(valBytes) - pos
			if avail < 0 || lnU64 > uint64(avail) { //nolint:gosec // avail >= 0 guarded above
				return nil, io.ErrUnexpectedEOF
			}
			ln := int(lnU64) //nolint:gosec // bounded by len(valBytes)-pos
			out[i] = string(valBytes[pos : pos+ln])
			pos += ln
		default:
			return nil, fmt.Errorf("unsupported parquet physical type %d", physType)
		}
	}
	return out, nil
}

func readColumnChunkValues(f *os.File, fileSz int64, cc pqColChunk, schemaElem pqSchemaElem, maxValues int) ([]any, error) {
	if maxValues < 0 || maxValues > maxAnalyticsRows {
		return nil, fmt.Errorf("invalid parquet maxValues (%d)", maxValues)
	}
	if !isSupportedParquetCodec(cc.meta.codec) {
		return nil, fmt.Errorf("parquet compression codec %s is not supported by pure-Go minimal reader (supported: UNCOMPRESSED, SNAPPY, ZSTD)", parquetCodecName(cc.meta.codec))
	}
	offset := cc.meta.dataPageOffset
	if cc.meta.dictPageOffset > 0 && (offset <= 0 || cc.meta.dictPageOffset < offset) {
		offset = cc.meta.dictPageOffset
	}
	if offset <= 0 {
		offset = cc.fileOffset
	}
	if offset < 4 || cc.meta.totalCompressedSz <= 0 || offset > fileSz-8 || cc.meta.totalCompressedSz > (fileSz-8)-offset {
		return nil, fmt.Errorf("invalid parquet column chunk bounds")
	}
	if cc.meta.totalCompressedSz > maxParquetPageBytes {
		return nil, fmt.Errorf("parquet column chunk exceeds %d MiB cap", maxParquetPageBytes>>20)
	}
	buf := make([]byte, cc.meta.totalCompressedSz)
	if _, err := f.ReadAt(buf, offset); err != nil {
		return nil, err
	}
	isOptional := schemaElem.hasRep && schemaElem.repType == pqRepOptional
	var (
		out      []any
		dictVals []any
		hasDict  bool
	)
	pos := 0
	for pos < len(buf) && len(out) < maxValues {
		ph, hdrLen, err := readPQPageHeader(buf[pos:])
		if err != nil {
			return nil, fmt.Errorf("read parquet page header: %w", err)
		}
		pos += hdrLen
		if ph.compressedSz < 0 || int64(ph.compressedSz) > int64(len(buf)-pos) {
			return nil, fmt.Errorf("invalid parquet page size (%d)", ph.compressedSz)
		}
		pageData := buf[pos : pos+int(ph.compressedSz)]
		pos += int(ph.compressedSz)

		switch ph.pageType {
		case pqPageDict:
			if hasDict {
				return nil, fmt.Errorf("duplicate parquet dictionary page in column chunk")
			}
			if ph.dict.encoding != pqEncPlain && ph.dict.encoding != pqEncPlainDict {
				return nil, fmt.Errorf("unsupported parquet dictionary page encoding %d", ph.dict.encoding)
			}
			nDict := int(ph.dict.numValues)
			if nDict < 0 || nDict > maxAnalyticsRows {
				return nil, fmt.Errorf("invalid parquet dictionary numValues (%d)", ph.dict.numValues)
			}
			rawDict, derr := decompressParquetPage(cc.meta.codec, pageData, int(ph.uncompressedSz))
			if derr != nil {
				return nil, derr
			}
			allPresent := make([]bool, nDict)
			for i := range allPresent {
				allPresent[i] = true
			}
			dictVals, err = readPlainColumnValues(rawDict, cc.meta.physType, allPresent)
			if err != nil {
				return nil, fmt.Errorf("decode parquet dictionary values: %w", err)
			}
			hasDict = true
		case pqPageData:
			enc := ph.dataV1.encoding
			if enc != pqEncPlain && enc != pqEncRLEDict && enc != pqEncPlainDict {
				return nil, fmt.Errorf("unsupported parquet data page encoding %d (supported: PLAIN, RLE_DICTIONARY)", enc)
			}
			nVals := int(ph.dataV1.numValues)
			if nVals < 0 || nVals > maxAnalyticsRows {
				return nil, fmt.Errorf("invalid parquet page numValues (%d)", ph.dataV1.numValues)
			}
			pageData, err = decompressParquetPage(cc.meta.codec, pageData, int(ph.uncompressedSz))
			if err != nil {
				return nil, err
			}
			var present []bool
			valStart := 0
			if isOptional {
				if len(pageData) < 4 {
					return nil, fmt.Errorf("truncated parquet definition level length")
				}
				defLenU64 := uint64(binary.LittleEndian.Uint32(pageData[:4]))
				avail := len(pageData) - 4
				if avail < 0 || defLenU64 > uint64(avail) { //nolint:gosec // avail >= 0 guarded above
					return nil, fmt.Errorf("invalid parquet definition level length")
				}
				defLen := int(defLenU64) //nolint:gosec // bounded by len(pageData)-4
				present, err = decodeDefLevelsRLE1(pageData[4:4+defLen], nVals)
				if err != nil {
					return nil, err
				}
				valStart = 4 + defLen
			} else {
				present = make([]bool, nVals)
				for i := range present {
					present[i] = true
				}
			}
			var vals []any
			if enc == pqEncPlain {
				vals, err = readPlainColumnValues(pageData[valStart:], cc.meta.physType, present)
			} else {
				vals, err = decodeDictColumnValues(dictVals, pageData[valStart:], present)
			}
			if err != nil {
				return nil, err
			}
			out = append(out, vals...)
		case pqPageDataV2:
			enc := ph.dataV2.encoding
			if enc != pqEncPlain && enc != pqEncRLEDict && enc != pqEncPlainDict {
				return nil, fmt.Errorf("unsupported parquet data page v2 encoding %d (supported: PLAIN, RLE_DICTIONARY)", enc)
			}
			nVals := int(ph.dataV2.numValues)
			if nVals < 0 || nVals > maxAnalyticsRows {
				return nil, fmt.Errorf("invalid parquet page v2 numValues (%d)", ph.dataV2.numValues)
			}
			repLen64 := int64(ph.dataV2.repByteLength)
			defLen64 := int64(ph.dataV2.defByteLength)
			if repLen64 < 0 || defLen64 < 0 || repLen64 > int64(len(pageData)) || defLen64 > int64(len(pageData))-repLen64 {
				return nil, fmt.Errorf("invalid parquet v2 level lengths")
			}
			repLen, defLen := int(repLen64), int(defLen64)
			var present []bool
			if isOptional {
				present, err = decodeDefLevelsRLE1(pageData[repLen:repLen+defLen], nVals)
				if err != nil {
					return nil, err
				}
			} else {
				present = make([]bool, nVals)
				for i := range present {
					present[i] = true
				}
			}
			rawVals := pageData[repLen+defLen:]
			if ph.dataV2.isCompressed && cc.meta.codec != pqCodecUncompressed {
				expected := int(ph.uncompressedSz) - repLen - defLen
				if expected < 0 {
					return nil, fmt.Errorf("invalid parquet v2 uncompressed size (%d)", ph.uncompressedSz)
				}
				rawVals, err = decompressParquetPage(cc.meta.codec, rawVals, expected)
				if err != nil {
					return nil, err
				}
			}
			var vals []any
			if enc == pqEncPlain {
				vals, err = readPlainColumnValues(rawVals, cc.meta.physType, present)
			} else {
				vals, err = decodeDictColumnValues(dictVals, rawVals, present)
			}
			if err != nil {
				return nil, err
			}
			out = append(out, vals...)
		default:
			return nil, fmt.Errorf("unsupported parquet page type %d", ph.pageType)
		}
	}
	if len(out) > maxValues {
		out = out[:maxValues]
	}
	return out, nil
}

// InspectParquetFile validates a local .parquet file and reports schema and row count without loading rows.
func InspectParquetFile(path string) ([]string, int64, error) {
	f, fm, leaves, _, err := openParquetMeta(path)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = f.Close() }()
	rawCols := make([]string, 0, len(leaves))
	for _, col := range leaves {
		rawCols = append(rawCols, col.name)
	}
	return dedupeAnalyticsColumns(rawCols), fm.numRows, nil
}

// StreamParquetRows reads a minimal uncompressed Parquet file row-group by row-group, checking ctx between groups.
func StreamParquetRows(ctx context.Context, path string, maxRows int, onBatch func(cols []string, batch [][]any) error) (int, bool, error) {
	if maxRows < 0 || maxRows > maxAnalyticsRows {
		return 0, false, fmt.Errorf("invalid parquet maxRows (%d)", maxRows)
	}
	f, fm, leaves, fileSz, err := openParquetMeta(path)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = f.Close() }()

	rawCols := make([]string, 0, len(leaves))
	for _, col := range leaves {
		rawCols = append(rawCols, col.name)
	}
	cols := dedupeAnalyticsColumns(rawCols)
	if len(fm.rowGroups) == 0 {
		return 0, false, onBatch(cols, nil)
	}

	total := 0
	truncated := false
	for _, rg := range fm.rowGroups {
		if ctx != nil && ctx.Err() != nil {
			return total, truncated, ctx.Err()
		}
		if len(rg.columns) != len(leaves) {
			return total, truncated, fmt.Errorf("parquet row group column count mismatch (%d vs %d)", len(rg.columns), len(leaves))
		}
		if rg.numRows < 0 || rg.numRows > maxAnalyticsRows {
			return total, truncated, fmt.Errorf("invalid parquet row group row count (%d)", rg.numRows)
		}
		want := int(rg.numRows)
		remaining := maxRows - total
		if remaining <= 0 {
			truncated = true
			break
		}
		if want > remaining {
			want = remaining
			truncated = true
		}
		colVals := make([][]any, len(leaves))
		for ci := range leaves {
			vals, cerr := readColumnChunkValues(f, fileSz, rg.columns[ci], leaves[ci], want)
			if cerr != nil {
				return total, truncated, fmt.Errorf("column %q: %w", leaves[ci].name, cerr)
			}
			colVals[ci] = vals
		}
		batch := make([][]any, want)
		for r := range want {
			row := make([]any, len(cols))
			for ci := range cols {
				if r < len(colVals[ci]) {
					row[ci] = colVals[ci][r]
				}
			}
			batch[r] = row
		}
		if err := onBatch(cols, batch); err != nil {
			return total, truncated, err
		}
		total += len(batch)
		if truncated {
			break
		}
	}
	return total, truncated, nil
}

func validateAnalyticsOutputPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", fmt.Errorf("output file path is required")
	}
	if strings.ContainsAny(p, "\x00\r\n") {
		return "", fmt.Errorf("output file path contains invalid control characters")
	}
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, `//`) {
		return "", fmt.Errorf("UNC and network share paths are refused for local analytics export")
	}
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", fmt.Errorf("path traversal ('..') is refused for local analytics export")
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("invalid output path: %w", err)
	}
	if err := rejectSymlinkAncestors(filepath.Dir(abs)); err != nil {
		return "", fmt.Errorf("symlinks are refused for local analytics export: %w", err)
	}
	if fi, lerr := os.Lstat(abs); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("output path must not be a symlink")
	}
	return abs, nil
}
