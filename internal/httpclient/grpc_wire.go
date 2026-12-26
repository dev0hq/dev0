package httpclient

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

func encodeProtoVarint(v uint64) []byte {
	var buf [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(buf[:], v)
	return buf[:n]
}

func encodeProtoBytesField(fieldNum uint64, data []byte) []byte {
	tag := encodeProtoVarint((fieldNum << 3) | 2)
	ln := encodeProtoVarint(uint64(len(data)))
	out := make([]byte, 0, len(tag)+len(ln)+len(data))
	out = append(out, tag...)
	out = append(out, ln...)
	out = append(out, data...)
	return out
}

func encodeProtoVarintField(fieldNum, val uint64) []byte {
	tag := encodeProtoVarint((fieldNum << 3) | 0)
	v := encodeProtoVarint(val)
	return append(tag, v...)
}

func encodeProtoFixed64Field(fieldNum, bits uint64) []byte {
	tag := encodeProtoVarint((fieldNum << 3) | 1)
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], bits)
	return append(tag, b[:]...)
}

func encodeJSONWireObject(obj map[string]any, depth int) ([]byte, error) {
	if depth > maxGRPCWireDepth {
		return nil, fmt.Errorf("JSON protobuf payload exceeds max nesting depth %d", maxGRPCWireDepth)
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, e1 := strconv.ParseUint(keys[i], 10, 64)
		b, e2 := strconv.ParseUint(keys[j], 10, 64)
		if e1 == nil && e2 == nil {
			return a < b
		}
		return keys[i] < keys[j]
	})
	var out []byte
	for _, k := range keys {
		fnum, err := strconv.ParseUint(strings.TrimSpace(k), 10, 64)
		if err != nil || fnum == 0 {
			return nil, fmt.Errorf("JSON wire payload key %q must be a positive protobuf field number", k)
		}
		enc, err := encodeJSONWireValue(fnum, obj[k], depth)
		if err != nil {
			return nil, err
		}
		out = append(out, enc...)
		if len(out) > MaxGRPCMessageBytes {
			return nil, fmt.Errorf("encoded gRPC payload exceeds %d bytes", MaxGRPCMessageBytes)
		}
	}
	return out, nil
}

func encodeJSONWireValue(fnum uint64, v any, depth int) ([]byte, error) {
	switch tv := v.(type) {
	case nil:
		return nil, nil
	case bool:
		if tv {
			return encodeProtoVarintField(fnum, 1), nil
		}
		return encodeProtoVarintField(fnum, 0), nil
	case float64:
		if math.IsNaN(tv) || math.IsInf(tv, 0) || math.Trunc(tv) != tv {
			return encodeProtoFixed64Field(fnum, math.Float64bits(tv)), nil
		}
		return encodeProtoVarintField(fnum, uint64(int64(tv))), nil
	case string:
		return encodeProtoBytesField(fnum, []byte(tv)), nil
	case map[string]any:
		sub, err := encodeJSONWireObject(tv, depth+1)
		if err != nil {
			return nil, err
		}
		return encodeProtoBytesField(fnum, sub), nil
	case []any:
		var out []byte
		for _, item := range tv {
			part, err := encodeJSONWireValue(fnum, item, depth)
			if err != nil {
				return nil, err
			}
			out = append(out, part...)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported JSON wire value type %T for field %d", v, fnum)
	}
}

func encodeGRPCPayload(format, payload string) ([]byte, error) {
	trimmed := strings.TrimSpace(payload)
	if trimmed == "" {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "base64":
		b, err := base64.StdEncoding.DecodeString(trimmed)
		if err != nil {
			return nil, fmt.Errorf("invalid base64 payload: %w", err)
		}
		return b, nil
	case "hex":
		b, err := hex.DecodeString(trimmed)
		if err != nil {
			return nil, fmt.Errorf("invalid hex payload: %w", err)
		}
		return b, nil
	case "json":
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
			return nil, fmt.Errorf("invalid JSON wire payload: %w", err)
		}
		return encodeJSONWireObject(obj, 0)
	default:
		return nil, fmt.Errorf("unsupported payloadFmt %q (use base64, hex, or json)", format)
	}
}

// DecodeProtoWireFields parses arbitrary protobuf wire bytes without requiring compiled descriptors.
func DecodeProtoWireFields(data []byte, depth int) ([]GRPCWireField, error) {
	if depth > maxGRPCWireDepth || len(data) == 0 {
		return nil, nil
	}
	var fields []GRPCWireField
	for len(data) > 0 && len(fields) < 256 {
		tag, n := binary.Uvarint(data)
		if n <= 0 {
			return nil, fmt.Errorf("invalid protobuf tag varint")
		}
		data = data[n:]
		fnum := tag >> 3
		wtype := tag & 0x7
		if fnum == 0 {
			return nil, fmt.Errorf("invalid protobuf field number 0")
		}
		switch wtype {
		case 0:
			val, vn := binary.Uvarint(data)
			if vn <= 0 {
				return nil, fmt.Errorf("invalid protobuf varint value")
			}
			data = data[vn:]
			v := val
			fields = append(fields, GRPCWireField{FieldNumber: fnum, WireType: "varint", Uint64: &v})
		case 1:
			if len(data) < 8 {
				return nil, fmt.Errorf("truncated fixed64 field")
			}
			v := binary.LittleEndian.Uint64(data[:8])
			data = data[8:]
			wf := GRPCWireField{FieldNumber: fnum, WireType: "fixed64", Uint64: &v}
			if fv := math.Float64frombits(v); !math.IsNaN(fv) && !math.IsInf(fv, 0) {
				wf.Float64 = &fv
			}
			fields = append(fields, wf)
		case 2:
			ln, lnN := binary.Uvarint(data)
			if lnN <= 0 {
				return nil, fmt.Errorf("invalid length-delimited varint")
			}
			data = data[lnN:]
			if ln > uint64(len(data)) {
				return nil, fmt.Errorf("truncated length-delimited field")
			}
			chunk := data[:ln]
			data = data[ln:]
			f := GRPCWireField{FieldNumber: fnum, WireType: "bytes", Base64: base64.StdEncoding.EncodeToString(chunk)}
			if utf8.Valid(chunk) && isPrintableUTF8(chunk) {
				f.String = string(chunk)
			}
			if len(chunk) > 0 && depth+1 <= maxGRPCWireDepth {
				if nested, nerr := DecodeProtoWireFields(chunk, depth+1); nerr == nil && len(nested) > 0 {
					f.Nested = nested
				}
			}
			fields = append(fields, f)
		case 5:
			if len(data) < 4 {
				return nil, fmt.Errorf("truncated fixed32 field")
			}
			v32 := binary.LittleEndian.Uint32(data[:4])
			v := uint64(v32)
			data = data[4:]
			wf := GRPCWireField{FieldNumber: fnum, WireType: "fixed32", Uint64: &v}
			if fv := math.Float32frombits(v32); !math.IsNaN(float64(fv)) && !math.IsInf(float64(fv), 0) {
				wf.Float32 = &fv
			}
			fields = append(fields, wf)
		default:
			return nil, fmt.Errorf("unsupported protobuf wire type %d", wtype)
		}
	}
	return fields, nil
}

func isPrintableUTF8(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	for _, r := range string(b) {
		if r < 0x20 && r != '\n' && r != '\r' && r != '\t' {
			return false
		}
	}
	return true
}

func decodeSubMessage(f GRPCWireField) []GRPCWireField {
	if f.WireType != "bytes" || f.Base64 == "" {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(f.Base64)
	if err != nil {
		return nil
	}
	fields, err := DecodeProtoWireFields(raw, 0)
	if err != nil {
		return nil
	}
	return fields
}
