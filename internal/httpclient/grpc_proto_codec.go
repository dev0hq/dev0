package httpclient

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

func encodeProtoFixed32Field(fieldNum uint64, bits uint32) []byte {
	tag := encodeProtoVarint((fieldNum << 3) | 5)
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], bits)
	return append(tag, b[:]...)
}

func zigzagEncode64(v int64) uint64 {
	return uint64((v << 1) ^ (v >> 63))
}

func encodeTypedFieldValue(schema *GRPCProtoSchema, f ProtoFieldDef, val any, depth int) ([]byte, error) {
	if depth > maxGRPCWireDepth {
		return nil, fmt.Errorf("message nesting depth exceeds %d", maxGRPCWireDepth)
	}
	if val == nil {
		return nil, nil
	}
	if f.MapKey != "" && f.MapValue != "" {
		return encodeProtoMapField(schema, f, val, depth)
	}
	if f.Repeated {
		if arr, ok := val.([]any); ok {
			var out []byte
			single := f
			single.Repeated = false
			for _, item := range arr {
				part, err := encodeTypedFieldValue(schema, single, item, depth)
				if err != nil {
					return nil, err
				}
				out = append(out, part...)
			}
			return out, nil
		}
	}
	switch f.Type {
	case "string":
		str, ok := val.(string)
		if !ok {
			str = fmt.Sprint(val)
		}
		return encodeProtoBytesField(f.Number, []byte(str)), nil
	case "bytes":
		str, ok := val.(string)
		if !ok {
			return nil, fmt.Errorf("field %q expects base64 string for bytes", f.Name)
		}
		raw, err := base64.StdEncoding.DecodeString(str)
		if err != nil {
			return nil, fmt.Errorf("field %q invalid base64: %w", f.Name, err)
		}
		return encodeProtoBytesField(f.Number, raw), nil
	case "bool":
		b, ok := val.(bool)
		if !ok {
			return nil, fmt.Errorf("field %q expects boolean", f.Name)
		}
		if b {
			return encodeProtoVarintField(f.Number, 1), nil
		}
		return encodeProtoVarintField(f.Number, 0), nil
	case "int32", "int64", "uint32", "uint64":
		fv, ok := val.(float64)
		if !ok {
			return nil, fmt.Errorf("field %q expects number", f.Name)
		}
		return encodeProtoVarintField(f.Number, uint64(int64(fv))), nil
	case "sint32", "sint64":
		fv, ok := val.(float64)
		if !ok {
			return nil, fmt.Errorf("field %q expects number", f.Name)
		}
		return encodeProtoVarintField(f.Number, zigzagEncode64(int64(fv))), nil
	case "float":
		fv, ok := val.(float64)
		if !ok {
			return nil, fmt.Errorf("field %q expects number", f.Name)
		}
		return encodeProtoFixed32Field(f.Number, math.Float32bits(float32(fv))), nil
	case "double":
		fv, ok := val.(float64)
		if !ok {
			return nil, fmt.Errorf("field %q expects number", f.Name)
		}
		return encodeProtoFixed64Field(f.Number, math.Float64bits(fv)), nil
	case "fixed32", "sfixed32":
		fv, ok := val.(float64)
		if !ok {
			return nil, fmt.Errorf("field %q expects number", f.Name)
		}
		return encodeProtoFixed32Field(f.Number, uint32(int64(fv))), nil
	case "fixed64", "sfixed64":
		fv, ok := val.(float64)
		if !ok {
			return nil, fmt.Errorf("field %q expects number", f.Name)
		}
		return encodeProtoFixed64Field(f.Number, uint64(int64(fv))), nil
	default:
		if ev, ok := schema.lookupEnum(f.Type); ok {
			switch tv := val.(type) {
			case string:
				num, found := ev[tv]
				if !found {
					return nil, fmt.Errorf("unknown enum value %q for field %q", tv, f.Name)
				}
				return encodeProtoVarintField(f.Number, uint64(int64(num))), nil
			case float64:
				return encodeProtoVarintField(f.Number, uint64(int64(tv))), nil
			}
		}
		if subMsg, ok := schema.lookupMessage(f.Type); ok {
			obj, ok := val.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("field %q expects object for message %s", f.Name, subMsg.Name)
			}
			subBytes, err := encodeProtoObjectWithSchema(schema, subMsg, obj, depth+1)
			if err != nil {
				return nil, err
			}
			return encodeProtoBytesField(f.Number, subBytes), nil
		}
		return nil, fmt.Errorf("unknown protobuf type %q for field %q", f.Type, f.Name)
	}
}

func encodeProtoMapField(schema *GRPCProtoSchema, f ProtoFieldDef, val any, depth int) ([]byte, error) {
	obj, ok := val.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("map field %q expects JSON object", f.Name)
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	keyDef := ProtoFieldDef{Name: "key", Type: f.MapKey, Number: 1}
	valDef := ProtoFieldDef{Name: "value", Type: f.MapValue, Number: 2}
	var out []byte
	for _, k := range keys {
		var typedKey any = k
		switch f.MapKey {
		case "string":
		case "bool":
			bv, err := strconv.ParseBool(k)
			if err != nil {
				return nil, fmt.Errorf("map field %q invalid bool key %q", f.Name, k)
			}
			typedKey = bv
		case "int32", "int64", "sint32", "sint64", "sfixed32", "sfixed64":
			iv, err := strconv.ParseInt(k, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("map field %q invalid integer key %q", f.Name, k)
			}
			typedKey = float64(iv)
		case "uint32", "uint64", "fixed32", "fixed64":
			uv, err := strconv.ParseUint(k, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("map field %q invalid unsigned key %q", f.Name, k)
			}
			typedKey = float64(uv)
		default:
			return nil, fmt.Errorf("unsupported map key type %q on field %q", f.MapKey, f.Name)
		}
		kBytes, err := encodeTypedFieldValue(schema, keyDef, typedKey, depth+1)
		if err != nil {
			return nil, err
		}
		vBytes, err := encodeTypedFieldValue(schema, valDef, obj[k], depth+1)
		if err != nil {
			return nil, err
		}
		entry := append(kBytes, vBytes...)
		out = append(out, encodeProtoBytesField(f.Number, entry)...)
		if len(out) > MaxGRPCMessageBytes {
			return nil, fmt.Errorf("encoded gRPC payload exceeds %d bytes", MaxGRPCMessageBytes)
		}
	}
	return out, nil
}

func encodeProtoObjectWithSchema(schema *GRPCProtoSchema, msg ProtoMessageDef, obj map[string]any, depth int) ([]byte, error) {
	byName := make(map[string]ProtoFieldDef, len(msg.Fields)*2)
	for _, f := range msg.Fields {
		byName[f.Name] = f
		byName[snakeToCamel(f.Name)] = f
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	seenOneof := make(map[string]string)
	var out []byte
	for _, k := range keys {
		f, ok := byName[k]
		if !ok {
			if fnum, err := strconv.ParseUint(k, 10, 64); err == nil && fnum > 0 {
				part, perr := encodeJSONWireValue(fnum, obj[k], depth)
				if perr != nil {
					return nil, perr
				}
				out = append(out, part...)
				continue
			}
			return nil, fmt.Errorf("unknown field %q on message %s", k, msg.Name)
		}
		if f.Oneof != "" && obj[k] != nil {
			if prev, dup := seenOneof[f.Oneof]; dup {
				return nil, fmt.Errorf("oneof %q on message %s accepts at most one field (got %q and %q)", f.Oneof, msg.Name, prev, f.Name)
			}
			seenOneof[f.Oneof] = f.Name
		}
		part, err := encodeTypedFieldValue(schema, f, obj[k], depth)
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
		if len(out) > MaxGRPCMessageBytes {
			return nil, fmt.Errorf("encoded gRPC payload exceeds %d bytes", MaxGRPCMessageBytes)
		}
	}
	return out, nil
}

// EncodeProtoJSONWithSchema encodes named JSON fields into protobuf wire bytes using a parsed .proto schema.
func EncodeProtoJSONWithSchema(schema *GRPCProtoSchema, messageType, jsonStr string) ([]byte, error) {
	msg, ok := schema.lookupMessage(messageType)
	if !ok {
		return nil, fmt.Errorf("message type %q not found in .proto schema", messageType)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(jsonStr)), &obj); err != nil {
		return nil, fmt.Errorf("invalid JSON payload: %w", err)
	}
	return encodeProtoObjectWithSchema(schema, msg, obj, 0)
}

// DecodeProtoWireWithSchema decodes protobuf wire bytes into named JSON fields using a parsed .proto schema.
func DecodeProtoWireWithSchema(schema *GRPCProtoSchema, messageType string, raw []byte) (map[string]any, error) {
	msg, ok := schema.lookupMessage(messageType)
	if !ok {
		return nil, fmt.Errorf("message type %q not found in .proto schema", messageType)
	}
	return decodeProtoMsgWithSchema(schema, msg, raw, 0)
}

func decodeEnumValue(ev map[string]int32, raw uint64) any {
	for name, num := range ev {
		if int64(num) == int64(raw) {
			return name
		}
	}
	return int32(raw)
}

func decodePackedProtoField(schema *GRPCProtoSchema, def ProtoFieldDef, raw []byte) ([]any, bool) {
	switch def.Type {
	case "bool", "int32", "int64", "uint32", "uint64", "sint32", "sint64":
	case "fixed32", "sfixed32", "float", "fixed64", "sfixed64", "double":
	default:
		if _, ok := schema.lookupEnum(def.Type); !ok {
			return nil, false
		}
	}
	if len(raw) == 0 {
		return nil, true
	}
	var vals []any
	for len(raw) > 0 && len(vals) < 1024 {
		switch def.Type {
		case "fixed32", "sfixed32", "float":
			if len(raw) < 4 {
				return nil, false
			}
			u := binary.LittleEndian.Uint32(raw[:4])
			raw = raw[4:]
			switch def.Type {
			case "sfixed32":
				vals = append(vals, int64(int32(u)))
			case "float":
				f := float64(math.Float32frombits(u))
				if math.IsNaN(f) || math.IsInf(f, 0) {
					vals = append(vals, strconv.FormatFloat(f, 'g', -1, 32))
				} else {
					vals = append(vals, float32(f))
				}
			default:
				vals = append(vals, uint64(u))
			}
		case "fixed64", "sfixed64", "double":
			if len(raw) < 8 {
				return nil, false
			}
			u := binary.LittleEndian.Uint64(raw[:8])
			raw = raw[8:]
			switch def.Type {
			case "sfixed64":
				vals = append(vals, int64(u))
			case "double":
				f := math.Float64frombits(u)
				if math.IsNaN(f) || math.IsInf(f, 0) {
					vals = append(vals, strconv.FormatFloat(f, 'g', -1, 64))
				} else {
					vals = append(vals, f)
				}
			default:
				vals = append(vals, u)
			}
		default:
			u, n := binary.Uvarint(raw)
			if n <= 0 {
				return nil, false
			}
			raw = raw[n:]
			switch def.Type {
			case "bool":
				vals = append(vals, u != 0)
			case "int32":
				vals = append(vals, int64(int32(u)))
			case "int64":
				vals = append(vals, int64(u))
			case "sint32":
				vals = append(vals, int64(int32((u>>1)^-(u&1))))
			case "sint64":
				vals = append(vals, int64((u>>1)^-(u&1)))
			case "uint32":
				vals = append(vals, uint64(uint32(u)))
			case "uint64":
				vals = append(vals, u)
			default:
				if ev, ok := schema.lookupEnum(def.Type); ok {
					vals = append(vals, decodeEnumValue(ev, u))
				} else {
					vals = append(vals, u)
				}
			}
		}
	}
	return vals, true
}

func decodeProtoMsgWithSchema(schema *GRPCProtoSchema, msg ProtoMessageDef, raw []byte, depth int) (map[string]any, error) {
	if depth > maxGRPCWireDepth {
		return nil, fmt.Errorf("decode depth exceeds %d", maxGRPCWireDepth)
	}
	fields, err := DecodeProtoWireFields(raw, depth)
	if err != nil {
		return nil, err
	}
	byNum := make(map[uint64]ProtoFieldDef, len(msg.Fields))
	for _, f := range msg.Fields {
		byNum[f.Number] = f
	}
	out := make(map[string]any)
	for _, wf := range fields {
		def, hasDef := byNum[wf.FieldNumber]
		key := fmt.Sprintf("field_%d", wf.FieldNumber)
		if hasDef {
			key = def.Name
		}
		if hasDef && def.MapKey != "" && def.MapValue != "" && wf.WireType == "bytes" {
			entryRaw, berr := base64.StdEncoding.DecodeString(wf.Base64)
			if berr == nil {
				entryMsg := ProtoMessageDef{
					Name: def.Name + "Entry",
					Fields: []ProtoFieldDef{
						{Name: "key", Type: def.MapKey, Number: 1},
						{Name: "value", Type: def.MapValue, Number: 2},
					},
				}
				if decEntry, derr := decodeProtoMsgWithSchema(schema, entryMsg, entryRaw, depth+1); derr == nil {
					var mk string
					if kv, exists := decEntry["key"]; exists {
						mk = fmt.Sprint(kv)
					} else {
						switch f := def.MapKey; f {
						case "bool":
							mk = "false"
						case "int32", "int64", "sint32", "sint64", "sfixed32", "sfixed64", "uint32", "uint64", "fixed32", "fixed64":
							mk = "0"
						default:
							mk = ""
						}
					}
					existing, _ := out[key].(map[string]any)
					if existing == nil {
						existing = make(map[string]any)
					}
					existing[mk] = decEntry["value"]
					out[key] = existing
					continue
				}
			}
		}
		if hasDef && def.Repeated && wf.WireType == "bytes" {
			if rawPacked, berr := base64.StdEncoding.DecodeString(wf.Base64); berr == nil {
				if packed, ok := decodePackedProtoField(schema, def, rawPacked); ok {
					existing, _ := out[key].([]any)
					out[key] = append(existing, packed...)
					continue
				}
			}
		}
		var val any
		switch {
		case hasDef && def.Type == "bool" && wf.Uint64 != nil:
			val = *wf.Uint64 != 0
		case hasDef && def.Type == "string":
			val = wf.String
		case hasDef && def.Type == "bytes":
			val = wf.Base64
		case hasDef && def.Type == "int32" && wf.Uint64 != nil:
			val = int64(int32(*wf.Uint64))
		case hasDef && def.Type == "int64" && wf.Uint64 != nil:
			val = int64(*wf.Uint64)
		case hasDef && def.Type == "uint32" && wf.Uint64 != nil:
			val = uint64(uint32(*wf.Uint64))
		case hasDef && def.Type == "uint64" && wf.Uint64 != nil:
			val = *wf.Uint64
		case hasDef && def.Type == "sint32" && wf.Uint64 != nil:
			u := *wf.Uint64
			val = int64(int32((u >> 1) ^ -(u & 1)))
		case hasDef && def.Type == "sint64" && wf.Uint64 != nil:
			u := *wf.Uint64
			val = int64((u >> 1) ^ -(u & 1))
		case hasDef && def.Type == "sfixed32" && wf.Uint64 != nil:
			val = int64(int32(*wf.Uint64))
		case hasDef && def.Type == "sfixed64" && wf.Uint64 != nil:
			val = int64(*wf.Uint64)
		case hasDef && def.Type == "fixed32" && wf.Uint64 != nil:
			val = uint64(uint32(*wf.Uint64))
		case hasDef && def.Type == "fixed64" && wf.Uint64 != nil:
			val = *wf.Uint64
		case hasDef && def.Type == "float" && wf.Float32 != nil:
			val = *wf.Float32
		case hasDef && def.Type == "double" && wf.Float64 != nil:
			val = *wf.Float64
		case hasDef && wf.WireType == "bytes":
			if subMsg, ok := schema.lookupMessage(def.Type); ok {
				subRaw, berr := base64.StdEncoding.DecodeString(wf.Base64)
				if berr == nil {
					if dec, derr := decodeProtoMsgWithSchema(schema, subMsg, subRaw, depth+1); derr == nil {
						val = dec
					}
				}
			}
			if val == nil {
				val = wf.String
			}
		case hasDef && wf.Uint64 != nil:
			if ev, ok := schema.lookupEnum(def.Type); ok {
				val = decodeEnumValue(ev, *wf.Uint64)
			} else {
				val = *wf.Uint64
			}
		case wf.String != "":
			val = wf.String
		case wf.Uint64 != nil:
			val = *wf.Uint64
		default:
			val = wf.Base64
		}
		if hasDef && def.Repeated {
			existing, _ := out[key].([]any)
			out[key] = append(existing, val)
		} else {
			out[key] = val
		}
	}
	return out, nil
}
