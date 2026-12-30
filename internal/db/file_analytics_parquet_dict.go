package db

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
)

func dictBitWidth(dictLen int) int {
	if dictLen <= 1 {
		return 0
	}
	return bits.Len(uint(dictLen - 1)) //nolint:gosec // dictLen > 1 guarded above
}

func encodeRLEHybridUint32(indices []uint32, bitWidth int) ([]byte, error) {
	if bitWidth < 0 || bitWidth > 32 {
		return nil, fmt.Errorf("invalid parquet RLE bitWidth %d", bitWidth)
	}
	var out bytes.Buffer
	out.WriteByte(byte(bitWidth))
	if bitWidth == 0 || len(indices) == 0 {
		return out.Bytes(), nil
	}
	byteWidth := (bitWidth + 7) / 8
	i := 0
	for i < len(indices) {
		val := indices[i]
		j := i + 1
		for j < len(indices) && indices[j] == val {
			j++
		}
		runLen := uint64(j - i) //nolint:gosec // j > i guaranteed
		var hdr [binary.MaxVarintLen64]byte
		n := binary.PutUvarint(hdr[:], runLen<<1)
		out.Write(hdr[:n])
		var raw [4]byte
		binary.LittleEndian.PutUint32(raw[:], val)
		out.Write(raw[:byteWidth])
		i = j
	}
	return out.Bytes(), nil
}

func decodeRLEHybridUint32(data []byte, bitWidth, count int) ([]uint32, error) {
	if bitWidth < 0 || bitWidth > 32 {
		return nil, fmt.Errorf("invalid parquet RLE bitWidth %d", bitWidth)
	}
	if count < 0 || count > maxAnalyticsRows {
		return nil, fmt.Errorf("invalid parquet RLE value count %d", count)
	}
	out := make([]uint32, 0, count)
	if bitWidth == 0 || count == 0 {
		for range count {
			out = append(out, 0)
		}
		return out, nil
	}
	byteWidth := (bitWidth + 7) / 8
	mask := uint64(math.MaxUint32)
	if bitWidth < 32 {
		mask = (uint64(1) << uint(bitWidth)) - 1 //nolint:gosec // 1 <= bitWidth < 32
	}
	pos := 0
	for len(out) < count {
		if pos >= len(data) {
			return nil, fmt.Errorf("truncated parquet RLE dictionary indices")
		}
		hdr, n := binary.Uvarint(data[pos:])
		if n <= 0 {
			return nil, fmt.Errorf("invalid parquet RLE dictionary header")
		}
		pos += n
		if hdr&1 == 0 {
			runLen := hdr >> 1
			if byteWidth > len(data)-pos {
				return nil, fmt.Errorf("truncated parquet RLE dictionary value")
			}
			var val uint64
			for b := range byteWidth {
				val |= uint64(data[pos+b]) << uint(b*8) //nolint:gosec // b in 0..3
			}
			pos += byteWidth
			val &= mask
			rem := uint64(count - len(out)) //nolint:gosec // len(out) < count guaranteed
			if runLen > rem {
				runLen = rem
			}
			v32 := uint32(val) //nolint:gosec // masked to <= 32 bits
			for range runLen {
				out = append(out, v32)
			}
		} else {
			groups := hdr >> 1
			// Guard multiplication overflow: groups * bitWidth bytes per 8-value group.
			avail := uint64(len(data) - pos) //nolint:gosec // pos <= len(data) guaranteed
			if bitWidth > 0 && groups > avail/uint64(bitWidth) {
				return nil, fmt.Errorf("truncated parquet bit-packed dictionary run")
			}
			numBytes := int(groups) * bitWidth //nolint:gosec // bounded by len(data)-pos
			numVals := groups * 8
			rem := uint64(count - len(out)) //nolint:gosec // len(out) < count guaranteed
			if numVals > rem {
				numVals = rem
			}
			bitPos := 0
			for range numVals {
				var val uint64
				bitsRead := 0
				for bitsRead < bitWidth {
					byteIdx := pos + (bitPos >> 3)
					bitOff := bitPos & 7
					take := min(8-bitOff, bitWidth-bitsRead)
					chunk := uint64((data[byteIdx] >> uint(bitOff)) & ((1 << uint(take)) - 1)) //nolint:gosec // bitOff in 0..7, take in 1..8
					val |= chunk << uint(bitsRead)                                             //nolint:gosec // bitsRead < 32
					bitsRead += take
					bitPos += take
				}
				out = append(out, uint32(val&mask)) //nolint:gosec // masked to <= 32 bits
			}
			pos += numBytes
		}
	}
	return out, nil
}

func encodeDictColumn(rows [][]any, colIdx int, phys int32) (dictBytes []byte, dictCount int, idxBytes []byte, present []bool, err error) {
	present = make([]bool, len(rows))
	var (
		dictRows [][]any
		indices  []uint32
		seenBool = make(map[bool]uint32)
		seenI64  = make(map[int64]uint32)
		seenF64  = make(map[uint64]uint32)
		seenStr  = make(map[string]uint32)
	)
	for i, r := range rows {
		var v any
		if colIdx < len(r) {
			v = r[colIdx]
		}
		if v == nil {
			continue
		}
		present[i] = true
		var idx uint32
		switch phys {
		case pqTypeBool:
			bv, _ := v.(bool)
			if existing, ok := seenBool[bv]; ok {
				idx = existing
			} else {
				idx = uint32(len(dictRows)) //nolint:gosec // bounded by maxAnalyticsRows
				seenBool[bv] = idx
				dictRows = append(dictRows, []any{bv})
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
			if existing, ok := seenI64[iv]; ok {
				idx = existing
			} else {
				idx = uint32(len(dictRows)) //nolint:gosec // bounded by maxAnalyticsRows
				seenI64[iv] = idx
				dictRows = append(dictRows, []any{iv})
			}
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
			bitsKey := math.Float64bits(fv)
			if existing, ok := seenF64[bitsKey]; ok {
				idx = existing
			} else {
				idx = uint32(len(dictRows)) //nolint:gosec // bounded by maxAnalyticsRows
				seenF64[bitsKey] = idx
				dictRows = append(dictRows, []any{fv})
			}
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
			if existing, ok := seenStr[s]; ok {
				idx = existing
			} else {
				idx = uint32(len(dictRows)) //nolint:gosec // bounded by maxAnalyticsRows
				seenStr[s] = idx
				dictRows = append(dictRows, []any{s})
			}
		}
		indices = append(indices, idx)
	}
	dictBytes, _ = encodePlainColumn(dictRows, 0, phys)
	dictCount = len(dictRows)
	bw := dictBitWidth(dictCount)
	idxBytes, err = encodeRLEHybridUint32(indices, bw)
	if err != nil {
		return nil, 0, nil, nil, err
	}
	return dictBytes, dictCount, idxBytes, present, nil
}

func decodeDictColumnValues(dictVals []any, pagePayload []byte, present []bool) ([]any, error) {
	nonNull := 0
	for _, ok := range present {
		if ok {
			nonNull++
		}
	}
	out := make([]any, len(present))
	if nonNull == 0 {
		return out, nil
	}
	if len(pagePayload) < 1 {
		return nil, fmt.Errorf("truncated parquet dictionary bitWidth byte")
	}
	if len(dictVals) == 0 {
		return nil, fmt.Errorf("parquet RLE_DICTIONARY data page missing dictionary values")
	}
	bitWidth := int(pagePayload[0])
	indices, err := decodeRLEHybridUint32(pagePayload[1:], bitWidth, nonNull)
	if err != nil {
		return nil, err
	}
	ii := 0
	for i, ok := range present {
		if !ok {
			out[i] = nil
			continue
		}
		idx := indices[ii]
		ii++
		if uint64(idx) >= uint64(len(dictVals)) {
			return nil, fmt.Errorf("parquet dictionary index %d out of range (dict len %d)", idx, len(dictVals))
		}
		out[i] = dictVals[idx]
	}
	return out, nil
}
