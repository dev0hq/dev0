package httpclient

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const maxProtoSourceBytes = 256 << 10

var (
	protoPkgRe     = regexp.MustCompile(`^\s*package\s+([A-Za-z_][A-Za-z0-9_.]*)\s*;`)
	protoFieldRe   = regexp.MustCompile(`^\s*(repeated|optional|required)?\s*([A-Za-z_][A-Za-z0-9_.]*)\s+([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(\d+)\b`)
	protoMapRe     = regexp.MustCompile(`^\s*map\s*<\s*([A-Za-z0-9_]+)\s*,\s*([A-Za-z_][A-Za-z0-9_.]*)\s*>\s+([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(\d+)\b`)
	protoEnumValRe = regexp.MustCompile(`^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(-?\d+)\b`)
	protoRPCRe     = regexp.MustCompile(`^\s*rpc\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(\s*(stream\s+)?([A-Za-z_][A-Za-z0-9_.]*)\s*\)\s*returns\s*\(\s*(stream\s+)?([A-Za-z_][A-Za-z0-9_.]*)\s*\)`)
)

// ProtoFieldDef represents one field declared inside a parsed .proto message.
type ProtoFieldDef struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Number   uint64 `json:"number"`
	Repeated bool   `json:"repeated,omitempty"`
	Oneof    string `json:"oneof,omitempty"`
	MapKey   string `json:"mapKey,omitempty"`
	MapValue string `json:"mapValue,omitempty"`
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
				oneofName := ""
				if top.kind == "oneof" {
					oneofName = top.name
				}
				if mm := protoMapRe.FindStringSubmatch(line); len(mm) == 5 && top.kind == "message" {
					num, err := strconv.ParseUint(mm[4], 10, 64)
					if err == nil && num > 0 {
						fullMsg := currentFull()
						def := schema.Messages[fullMsg]
						def.Fields = append(def.Fields, ProtoFieldDef{
							Name:     mm[3],
							Type:     "map<" + mm[1] + "," + mm[2] + ">",
							Number:   num,
							Repeated: true,
							MapKey:   mm[1],
							MapValue: mm[2],
						})
						schema.Messages[fullMsg] = def
					}
				} else if m := protoFieldRe.FindStringSubmatch(line); len(m) == 5 {
					num, err := strconv.ParseUint(m[4], 10, 64)
					if err == nil && num > 0 {
						fullMsg := currentFull()
						def := schema.Messages[fullMsg]
						def.Fields = append(def.Fields, ProtoFieldDef{
							Name:     m[3],
							Type:     m[2],
							Number:   num,
							Repeated: m[1] == "repeated",
							Oneof:    oneofName,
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
