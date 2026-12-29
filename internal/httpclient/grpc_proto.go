package httpclient

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const maxProtoSourceBytes = 256 << 10

var (
	protoPkgRe     = regexp.MustCompile(`^\s*package\s+([A-Za-z_][A-Za-z0-9_.]*)\s*;`)
	protoFieldRe   = regexp.MustCompile(`^\s*(repeated|optional|required)?\s*([A-Za-z_][A-Za-z0-9_.]*)\s+([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(\d+)\b`)
	protoEnumValRe = regexp.MustCompile(`^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(-?\d+)\b`)
	protoRPCRe     = regexp.MustCompile(`^\s*rpc\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(\s*(stream\s+)?([A-Za-z_][A-Za-z0-9_.]*)\s*\)\s*returns\s*\(\s*(stream\s+)?([A-Za-z_][A-Za-z0-9_.]*)\s*\)`)
)

// ProtoFieldDef represents one field declared inside a parsed .proto message.
type ProtoFieldDef struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Number   uint64 `json:"number"`
	Repeated bool   `json:"repeated,omitempty"`
}

// ProtoMessageDef describes one message type from a .proto schema.
type ProtoMessageDef struct {
	Name   string          `json:"name"`
	Fields []ProtoFieldDef `json:"fields"`
}

// GRPCProtoSchemaSummary summarizes a parsed .proto schema for UI autocomplete and field mapping.
type GRPCProtoSchemaSummary struct {
	Package  string            `json:"package,omitempty"`
	Messages []ProtoMessageDef `json:"messages"`
	Services []GRPCServiceInfo `json:"services"`
}

// GRPCProtoSchema holds parsed message, enum, and service definitions from a .proto source file.
type GRPCProtoSchema struct {
	Package  string
	Messages map[string]ProtoMessageDef
	Enums    map[string]map[string]int32
	Services []GRPCServiceInfo
}

func stripProtoComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	i := 0
	var quote byte
	for i < len(src) {
		ch := src[i]
		if quote != 0 {
			b.WriteByte(ch)
			if ch == '\\' && i+1 < len(src) {
				i++
				b.WriteByte(src[i])
			} else if ch == quote {
				quote = 0
			}
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			b.WriteByte(ch)
			i++
			continue
		}
		if i+1 < len(src) && src[i] == '/' && src[i+1] == '/' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if i+1 < len(src) && src[i] == '/' && src[i+1] == '*' {
			i += 2
			for i+1 < len(src) && (src[i] != '*' || src[i+1] != '/') {
				if src[i] == '\n' {
					b.WriteByte('\n')
				}
				i++
			}
			i += 2
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return b.String()
}

// ParseProtoSchema parses a bounded pure-Go subset of proto2/proto3 definitions (package, messages, enums, services).
func ParseProtoSchema(source string) (*GRPCProtoSchema, error) {
	if len(source) > maxProtoSourceBytes {
		return nil, fmt.Errorf(".proto schema exceeds %d KiB cap", maxProtoSourceBytes>>10)
	}
	clean := stripProtoComments(source)
	clean = strings.NewReplacer("{", "{\n", "}", "\n}\n", ";", ";\n").Replace(clean)
	schema := &GRPCProtoSchema{
		Messages: make(map[string]ProtoMessageDef),
		Enums:    make(map[string]map[string]int32),
	}
	type frame struct {
		kind string // message | enum | service
		name string
	}
	var stack []frame
	var curSvc *GRPCServiceInfo

	currentFull := func() string {
		var parts []string
		if schema.Package != "" {
			parts = append(parts, schema.Package)
		}
		for _, f := range stack {
			if f.kind == "message" || f.kind == "enum" {
				parts = append(parts, f.name)
			}
		}
		return strings.Join(parts, ".")
	}

	qualify := func(name string) string {
		cur := currentFull()
		if cur == "" {
			return name
		}
		return cur + "." + name
	}

	for _, rawLine := range strings.Split(clean, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if m := protoPkgRe.FindStringSubmatch(line); len(m) == 2 && len(stack) == 0 {
			schema.Package = m[1]
			continue
		}
		if strings.HasPrefix(line, "message ") {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "message "))
			parts := strings.FieldsFunc(rest, func(r rune) bool { return r == '{' || r == ' ' || r == '\t' })
			if len(parts) == 0 {
				continue
			}
			name := parts[0]
			full := qualify(name)
			schema.Messages[full] = ProtoMessageDef{Name: full}
			stack = append(stack, frame{kind: "message", name: name})
			if strings.Contains(line, "}") {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		if strings.HasPrefix(line, "oneof ") && len(stack) > 0 && stack[len(stack)-1].kind == "message" {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "oneof "))
			parts := strings.FieldsFunc(rest, func(r rune) bool { return r == '{' || r == ' ' || r == '\t' })
			name := ""
			if len(parts) > 0 {
				name = parts[0]
			}
			stack = append(stack, frame{kind: "oneof", name: name})
			if strings.Contains(line, "}") {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		if strings.HasPrefix(line, "enum ") {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "enum "))
			parts := strings.FieldsFunc(rest, func(r rune) bool { return r == '{' || r == ' ' || r == '\t' })
			if len(parts) == 0 {
				continue
			}
			name := parts[0]
			full := qualify(name)
			schema.Enums[full] = make(map[string]int32)
			stack = append(stack, frame{kind: "enum", name: name})
			if strings.Contains(line, "}") {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		if strings.HasPrefix(line, "service ") {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "service "))
			parts := strings.FieldsFunc(rest, func(r rune) bool { return r == '{' || r == ' ' || r == '\t' })
			if len(parts) == 0 {
				continue
			}
			name := parts[0]
			full := name
			if schema.Package != "" && !strings.Contains(name, ".") {
				full = schema.Package + "." + name
			}
			schema.Services = append(schema.Services, GRPCServiceInfo{Name: full})
			curSvc = &schema.Services[len(schema.Services)-1]
			stack = append(stack, frame{kind: "service", name: name})
			if strings.Contains(line, "}") {
				stack = stack[:len(stack)-1]
				curSvc = nil
			}
			continue
		}
		if len(stack) > 0 {
			top := stack[len(stack)-1]
			if top.kind == "message" || top.kind == "oneof" {
				if m := protoFieldRe.FindStringSubmatch(line); len(m) == 5 {
					num, err := strconv.ParseUint(m[4], 10, 64)
					if err == nil && num > 0 {
						fullMsg := currentFull()
						def := schema.Messages[fullMsg]
						def.Fields = append(def.Fields, ProtoFieldDef{
							Name:     m[3],
							Type:     m[2],
							Number:   num,
							Repeated: m[1] == "repeated",
						})
						schema.Messages[fullMsg] = def
					}
				}
			} else if top.kind == "enum" {
				if m := protoEnumValRe.FindStringSubmatch(line); len(m) == 3 {
					val, err := strconv.ParseInt(m[2], 10, 32)
					if err == nil {
						fullEnum := currentFull()
						if ev, ok := schema.Enums[fullEnum]; ok {
							ev[m[1]] = int32(val)
						}
					}
				}
			} else if top.kind == "service" && curSvc != nil {
				if m := protoRPCRe.FindStringSubmatch(line); len(m) == 6 {
					inType := resolveProtoTypeName(schema.Package, m[3])
					outType := resolveProtoTypeName(schema.Package, m[5])
					curSvc.Methods = append(curSvc.Methods, GRPCMethodInfo{
						Name:            m[1],
						FullMethod:      "/" + curSvc.Name + "/" + m[1],
						InputType:       inType,
						OutputType:      outType,
						ClientStreaming: strings.TrimSpace(m[2]) == "stream",
						ServerStreaming: strings.TrimSpace(m[4]) == "stream",
					})
				}
			}
		}
		if strings.Contains(line, "}") && len(stack) > 0 {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if top.kind == "service" {
				curSvc = nil
			}
		}
	}
	return schema, nil
}

// Summary returns a deterministic UI-friendly summary of the parsed .proto schema.
func (s *GRPCProtoSchema) Summary() GRPCProtoSchemaSummary {
	if s == nil {
		return GRPCProtoSchemaSummary{}
	}
	names := make([]string, 0, len(s.Messages))
	for k := range s.Messages {
		names = append(names, k)
	}
	sort.Strings(names)
	msgs := make([]ProtoMessageDef, 0, len(names))
	for _, n := range names {
		msgs = append(msgs, s.Messages[n])
	}
	return GRPCProtoSchemaSummary{Package: s.Package, Messages: msgs, Services: s.Services}
}

func resolveProtoTypeName(pkg, raw string) string {
	t := strings.TrimPrefix(strings.TrimSpace(raw), ".")
	if t == "" || strings.Contains(t, ".") || pkg == "" {
		return t
	}
	return pkg + "." + t
}

func (s *GRPCProtoSchema) lookupMessage(name string) (ProtoMessageDef, bool) {
	if s == nil {
		return ProtoMessageDef{}, false
	}
	clean := strings.TrimPrefix(strings.TrimSpace(name), ".")
	if m, ok := s.Messages[clean]; ok {
		return m, true
	}
	if s.Package != "" {
		if m, ok := s.Messages[s.Package+"."+clean]; ok {
			return m, true
		}
	}
	for k, m := range s.Messages {
		if strings.HasSuffix(k, "."+clean) {
			return m, true
		}
	}
	return ProtoMessageDef{}, false
}

func (s *GRPCProtoSchema) lookupEnum(name string) (map[string]int32, bool) {
	if s == nil {
		return nil, false
	}
	clean := strings.TrimPrefix(strings.TrimSpace(name), ".")
	if e, ok := s.Enums[clean]; ok {
		return e, true
	}
	if s.Package != "" {
		if e, ok := s.Enums[s.Package+"."+clean]; ok {
			return e, true
		}
	}
	for k, e := range s.Enums {
		if strings.HasSuffix(k, "."+clean) {
			return e, true
		}
	}
	return nil, false
}

func snakeToCamel(s string) string {
	parts := strings.Split(s, "_")
	if len(parts) <= 1 {
		return s
	}
	var b strings.Builder
	b.WriteString(parts[0])
	for _, p := range parts[1:] {
		if p == "" {
			continue
		}
		b.WriteString(strings.ToUpper(p[:1]) + p[1:])
	}
	return b.String()
}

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
				vals = append(vals, math.Float32frombits(u))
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
				vals = append(vals, math.Float64frombits(u))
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
