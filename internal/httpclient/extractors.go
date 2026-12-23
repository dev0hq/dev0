package httpclient

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxExtractorRules     = 100
	maxExtractorRegexLen  = 512
	maxExtractorBodyBytes = 512 << 10
)

// ResponseExtractorRule defines one variable extraction rule applied to an HTTP response.
// Named ResponseExtractorRule to coexist with legacy ExtractorRule in rules.go.
type ResponseExtractorRule struct {
	VarName    string `json:"varName"`
	Source     string `json:"source"` // "jsonpath" | "header" | "regex"
	Expression string `json:"expression"`
}

type jsonPathSegment struct {
	isIndex bool
	key     string
	index   int
}

func parseJSONPathSegments(expr string) ([]jsonPathSegment, error) {
	s := strings.TrimSpace(expr)
	s = strings.TrimPrefix(s, "$")
	s = strings.TrimPrefix(s, ".")
	if s == "" {
		return nil, fmt.Errorf("empty JSON path expression")
	}

	var segs []jsonPathSegment
	i := 0
	for i < len(s) {
		switch s[i] {
		case '.':
			i++
		case '[':
			i++
			if i >= len(s) {
				return nil, fmt.Errorf("unclosed '[' in JSON path %q", expr)
			}
			if s[i] == '\'' || s[i] == '"' {
				quote := s[i]
				i++
				var b strings.Builder
				closed := false
				for i < len(s) {
					if s[i] == quote {
						i++
						closed = true
						break
					}
					b.WriteByte(s[i])
					i++
				}
				if !closed || i >= len(s) || s[i] != ']' {
					return nil, fmt.Errorf("invalid quoted bracket key in JSON path %q", expr)
				}
				i++
				segs = append(segs, jsonPathSegment{key: b.String()})
			} else {
				end := strings.IndexByte(s[i:], ']')
				if end < 0 {
					return nil, fmt.Errorf("unclosed '[' in JSON path %q", expr)
				}
				rawIdx := strings.TrimSpace(s[i : i+end])
				idx, err := strconv.Atoi(rawIdx)
				if err != nil || idx < 0 {
					return nil, fmt.Errorf("invalid array index %q in JSON path %q", rawIdx, expr)
				}
				segs = append(segs, jsonPathSegment{isIndex: true, index: idx})
				i += end + 1
			}
		default:
			start := i
			for i < len(s) && s[i] != '.' && s[i] != '[' {
				i++
			}
			tok := strings.TrimSpace(s[start:i])
			if tok == "" {
				continue
			}
			segs = append(segs, jsonPathSegment{key: tok})
		}
	}
	if len(segs) == 0 {
		return nil, fmt.Errorf("empty JSON path expression")
	}
	return segs, nil
}

func resolveJSONBracketPath(body, expr string) (string, bool, error) {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return "", false, nil
	}
	segs, err := parseJSONPathSegments(expr)
	if err != nil {
		return "", false, err
	}
	var root any
	if err := json.Unmarshal([]byte(trimmed), &root); err != nil {
		return "", false, nil
	}
	cur := root
	for _, seg := range segs {
		switch node := cur.(type) {
		case map[string]any:
			if seg.isIndex {
				return "", false, nil
			}
			val, ok := node[seg.key]
			if !ok {
				return "", false, nil
			}
			cur = val
		case []any:
			var idx int
			if seg.isIndex {
				idx = seg.index
			} else {
				parsed, perr := strconv.Atoi(seg.key)
				if perr != nil || parsed < 0 {
					return "", false, nil
				}
				idx = parsed
			}
			if idx >= len(node) {
				return "", false, nil
			}
			cur = node[idx]
		default:
			return "", false, nil
		}
	}
	if cur == nil {
		return "", true, nil
	}
	switch v := cur.(type) {
	case string:
		return v, true, nil
	case float64:
		if v == float64(int64(v)) {
			return strconv.FormatInt(int64(v), 10), true, nil
		}
		return strconv.FormatFloat(v, 'g', -1, 64), true, nil
	case bool:
		return strconv.FormatBool(v), true, nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return "", false, nil
		}
		return string(b), true, nil
	}
}

// EvaluateResponseExtractors evaluates jsonpath (dot/bracket), header (case-insensitive),
// and bounded regex (RE2) extraction rules against an HTTP response.
func EvaluateResponseExtractors(status int, headers map[string]string, body string, rules []ResponseExtractorRule) (map[string]string, error) {
	_ = status
	if len(rules) > maxExtractorRules {
		return nil, fmt.Errorf("too many extractor rules (%d; max %d)", len(rules), maxExtractorRules)
	}
	out := make(map[string]string)
	boundedBody := body
	if len(boundedBody) > maxExtractorBodyBytes {
		boundedBody = boundedBody[:maxExtractorBodyBytes]
	}

	for _, r := range rules {
		name := strings.TrimSpace(r.VarName)
		expr := strings.TrimSpace(r.Expression)
		if name == "" || expr == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(r.Source)) {
		case "jsonpath", "json":
			val, ok, err := resolveJSONBracketPath(boundedBody, expr)
			if err != nil {
				return nil, fmt.Errorf("extractor %q: %w", name, err)
			}
			if ok {
				out[name] = val
			}
		case "header":
			if val, ok := lookupHeaderCI(headers, expr); ok {
				out[name] = val
			}
		case "regex":
			if len(expr) > maxExtractorRegexLen {
				return nil, fmt.Errorf("extractor %q: regex exceeds %d byte cap", name, maxExtractorRegexLen)
			}
			re, err := regexp.Compile(expr)
			if err != nil {
				return nil, fmt.Errorf("extractor %q: invalid regex: %w", name, err)
			}
			match := re.FindStringSubmatch(boundedBody)
			if len(match) >= 2 {
				out[name] = match[1]
			} else if len(match) == 1 {
				out[name] = match[0]
			}
		default:
			return nil, fmt.Errorf("extractor %q: unsupported source %q (expected jsonpath, header, or regex)", name, r.Source)
		}
	}
	return out, nil
}
