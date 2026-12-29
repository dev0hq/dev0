package db

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
)

// Pure-Go Parquet reader/writer subset with SNAPPY/ZSTD page compression and
// PLAIN / RLE_DICTIONARY encoding for flat schemas:
// BOOLEAN, INT32, INT64, FLOAT, DOUBLE, and BYTE_ARRAY (UTF-8 strings / raw bytes),
// with REQUIRED or OPTIONAL (maxDefLevel=1, RLE/bit-packed hybrid) repetition.
// Other compressed codecs (GZIP, LZO, BROTLI, LZ4) and nested schemas fail loudly
// with explicit diagnostic errors.

const (
	parquetMagic              = "PAR1"
	maxParquetFooterBytes     = 16 << 20
	maxParquetPageBytes       = 16 << 20
	parquetRowGroupRows       = 2048
	maxParquetThriftDepth     = 32
	maxParquetThriftListCount = 10000
	maxParquetThriftSkipSteps = 100000
	maxParquetRowGroups       = 10000
	maxParquetColEncodings    = 64
	maxParquetSchemaPathDepth = 64

	pqTypeBool      int32 = 0
	pqTypeInt32     int32 = 1
	pqTypeInt64     int32 = 2
	pqTypeFloat     int32 = 4
	pqTypeDouble    int32 = 5
	pqTypeByteArray int32 = 6

	pqRepRequired int32 = 0
	pqRepOptional int32 = 1

	pqCodecUncompressed int32 = 0
	pqCodecSnappy       int32 = 1
	pqCodecZstd         int32 = 6

	pqEncPlain     int32 = 0
	pqEncPlainDict int32 = 2
	pqEncRLE       int32 = 3
	pqEncRLEDict   int32 = 8

	pqPageData   int32 = 0
	pqPageDict   int32 = 2
	pqPageDataV2 int32 = 3

	pqConvertedUTF8 int32 = 0
)

func parquetCodecName(codec int32) string {
	switch codec {
	case 0:
		return "UNCOMPRESSED"
	case 1:
		return "SNAPPY"
	case 2:
		return "GZIP"
	case 3:
		return "LZO"
	case 4:
		return "BROTLI"
	case 5:
		return "LZ4"
	case 6:
		return "ZSTD"
	case 7:
		return "LZ4_RAW"
	default:
		return fmt.Sprintf("CODEC_%d", codec)
	}
}

// --- Minimal Thrift Compact Protocol Encoder/Decoder ---

const (
	tcBoolTrue  byte = 1
	tcBoolFalse byte = 2
	tcI32       byte = 5
	tcI64       byte = 6
	tcBinary    byte = 8
	tcList      byte = 9
	tcStruct    byte = 12
)

type tcWriter struct {
	buf      bytes.Buffer
	lastFid  int16
	fidStack []int16
}

func (w *tcWriter) writeUvarint(v uint64) {
	var tmp [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(tmp[:], v)
	w.buf.Write(tmp[:n])
}

func safeInt32(v int64) (int32, error) {
	if v < math.MinInt32 || v > math.MaxInt32 {
		return 0, fmt.Errorf("parquet integer %d overflows int32", v)
	}
	return int32(v), nil
}

func safeInt16(v int64) (int16, error) {
	if v < math.MinInt16 || v > math.MaxInt16 {
		return 0, fmt.Errorf("parquet integer %d overflows int16", v)
	}
	return int16(v), nil
}

func (r *tcReader) readZigZagI32() (int32, error) {
	v, err := r.readZigZag()
	if err != nil {
		return 0, err
	}
	return safeInt32(v)
}

func (w *tcWriter) writeZigZag(v int64) {
	uv := uint64(v)                           //nolint:gosec // intentional two's-complement zigzag bit encoding
	w.writeUvarint((uv << 1) ^ uint64(v>>63)) //nolint:gosec // intentional arithmetic sign mask
}

func (w *tcWriter) writeFieldHeader(fid int16, tcType byte) {
	delta := fid - w.lastFid
	if delta > 0 && delta <= 15 {
		w.buf.WriteByte((byte(delta) << 4) | tcType)
	} else {
		w.buf.WriteByte(tcType)
		w.writeZigZag(int64(fid))
	}
	w.lastFid = fid
}

func (w *tcWriter) writeI32(fid int16, v int32) {
	w.writeFieldHeader(fid, tcI32)
	w.writeZigZag(int64(v))
}

func (w *tcWriter) writeI64(fid int16, v int64) {
	w.writeFieldHeader(fid, tcI64)
	w.writeZigZag(v)
}

func (w *tcWriter) writeString(fid int16, s string) {
	w.writeFieldHeader(fid, tcBinary)
	w.writeUvarint(uint64(len(s)))
	w.buf.WriteString(s)
}

func (w *tcWriter) beginStruct(fid int16) {
	w.writeFieldHeader(fid, tcStruct)
	w.fidStack = append(w.fidStack, w.lastFid)
	w.lastFid = 0
}

func (w *tcWriter) endStruct() {
	w.buf.WriteByte(0)
	n := len(w.fidStack)
	if n > 0 {
		w.lastFid = w.fidStack[n-1]
		w.fidStack = w.fidStack[:n-1]
	} else {
		w.lastFid = 0
	}
}

func (w *tcWriter) writeListHeader(fid int16, elemType byte, count int) {
	w.writeFieldHeader(fid, tcList)
	if count < 0 {
		count = 0
	}
	if count < 15 {
		w.buf.WriteByte((byte(count) << 4) | elemType)
	} else {
		w.buf.WriteByte(0xF0 | elemType)
		w.writeUvarint(uint64(count)) //nolint:gosec // count >= 0 checked above
	}
}

type tcReader struct {
	data      []byte
	pos       int
	lastFid   int16
	fidStack  []int16
	skipSteps int
}

func (r *tcReader) readByte() (byte, error) {
	if r.pos >= len(r.data) {
		return 0, io.ErrUnexpectedEOF
	}
	b := r.data[r.pos]
	r.pos++
	return b, nil
}

func (r *tcReader) readUvarint() (uint64, error) {
	v, n := binary.Uvarint(r.data[r.pos:])
	if n <= 0 {
		return 0, fmt.Errorf("invalid thrift compact varint")
	}
	r.pos += n
	return v, nil
}

func (r *tcReader) readZigZag() (int64, error) {
	u, err := r.readUvarint()
	if err != nil {
		return 0, err
	}
	return int64(u>>1) ^ -int64(u&1), nil
}

func (r *tcReader) readFieldHeader() (fid int16, tcType byte, stop bool, err error) {
	b, err := r.readByte()
	if err != nil {
		return 0, 0, false, err
	}
	if b == 0 {
		return 0, 0, true, nil
	}
	tcType = b & 0x0F
	delta := int16(b >> 4)
	if delta == 0 {
		raw, zerr := r.readZigZag()
		if zerr != nil {
			return 0, 0, false, zerr
		}
		f16, serr := safeInt16(raw)
		if serr != nil {
			return 0, 0, false, serr
		}
		fid = f16
	} else {
		fid = r.lastFid + delta
	}
	r.lastFid = fid
	return fid, tcType, false, nil
}

func (r *tcReader) pushStruct() {
	r.fidStack = append(r.fidStack, r.lastFid)
	r.lastFid = 0
}

func (r *tcReader) popStruct() {
	n := len(r.fidStack)
	if n > 0 {
		r.lastFid = r.fidStack[n-1]
		r.fidStack = r.fidStack[:n-1]
	} else {
		r.lastFid = 0
	}
}

func (r *tcReader) readString() (string, error) {
	ln, err := r.readUvarint()
	if err != nil {
		return "", err
	}
	rem := r.data[r.pos:]
	if ln > uint64(len(rem)) {
		return "", io.ErrUnexpectedEOF
	}
	n := int(ln) //nolint:gosec // bounded by len(rem)
	s := string(rem[:n])
	r.pos += n
	return s, nil
}

func (r *tcReader) readListHeader() (elemType byte, count int, err error) {
	b, err := r.readByte()
	if err != nil {
		return 0, 0, err
	}
	elemType = b & 0x0F
	sz := int(b >> 4)
	if sz == 15 {
		n, uerr := r.readUvarint()
		if uerr != nil {
			return 0, 0, uerr
		}
		if n > maxParquetThriftListCount {
			return 0, 0, fmt.Errorf("parquet list count %d exceeds limit (%d)", n, maxParquetThriftListCount)
		}
		sz = int(n)
	}
	return elemType, sz, nil
}

func (r *tcReader) skip(tcType byte, depth int) error {
	if depth > maxParquetThriftDepth {
		return fmt.Errorf("parquet thrift nesting exceeds limit")
	}
	r.skipSteps++
	if r.skipSteps > maxParquetThriftSkipSteps {
		return fmt.Errorf("parquet thrift skip budget exceeded")
	}
	switch tcType {
	case tcBoolTrue, tcBoolFalse:
		return nil
	case 3: // byte
		_, err := r.readByte()
		return err
	case 4, tcI32, tcI64: // i16/i32/i64
		_, err := r.readUvarint()
		return err
	case 7: // double
		if len(r.data)-r.pos < 8 {
			return io.ErrUnexpectedEOF
		}
		r.pos += 8
		return nil
	case tcBinary:
		ln, err := r.readUvarint()
		if err != nil {
			return err
		}
		rem := r.data[r.pos:]
		if ln > uint64(len(rem)) {
			return io.ErrUnexpectedEOF
		}
		r.pos += int(ln) //nolint:gosec // bounded by len(rem)
		return nil
	case tcList, 10: // list / set
		et, cnt, err := r.readListHeader()
		if err != nil {
			return err
		}
		if cnt > maxParquetThriftListCount {
			return fmt.Errorf("parquet thrift list count %d exceeds limit (%d)", cnt, maxParquetThriftListCount)
		}
		for range cnt {
			if err := r.skip(et, depth+1); err != nil {
				return err
			}
		}
		return nil
	case 11: // map
		cnt, err := r.readUvarint()
		if err != nil {
			return err
		}
		if cnt > maxParquetThriftListCount {
			return fmt.Errorf("parquet thrift map count %d exceeds limit (%d)", cnt, maxParquetThriftListCount)
		}
		if cnt == 0 {
			return nil
		}
		kv, err := r.readByte()
		if err != nil {
			return err
		}
		kt, vt := kv>>4, kv&0x0F
		for range cnt {
			if err := r.skip(kt, depth+1); err != nil {
				return err
			}
			if err := r.skip(vt, depth+1); err != nil {
				return err
			}
		}
		return nil
	case tcStruct:
		r.pushStruct()
		defer r.popStruct()
		for {
			_, ft, stop, err := r.readFieldHeader()
			if err != nil {
				return err
			}
			if stop {
				return nil
			}
			if err := r.skip(ft, depth+1); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unsupported thrift compact type %d", tcType)
	}
}
