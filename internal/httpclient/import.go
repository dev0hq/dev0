package httpclient

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	maxImportSpecBytes = 2 << 20 // 2 MiB
	maxImportedReqs    = 200
)

// ImportedRequest holds a parsed request ready to save into an HTTP collection.
type ImportedRequest struct {
	Name    string  `json:"name"`
	Folder  string  `json:"folder,omitempty"`
	Request Request `json:"request"`
}

// ImportCollectionSpec parses OpenAPI 3.x JSON, Postman v2.1 JSON, or cURL commands into ImportedRequests.
func ImportCollectionSpec(raw, format string) ([]ImportedRequest, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("import input is empty")
	}
	if len(trimmed) > maxImportSpecBytes {
		return nil, fmt.Errorf("import spec exceeds %d MiB limit", maxImportSpecBytes>>20)
	}
	fmtName := strings.ToLower(strings.TrimSpace(format))
	if fmtName == "" || fmtName == "auto" {
		if strings.HasPrefix(trimmed, "{") {
			if !jsonDepthWithin([]byte(trimmed), maxPrettyJSONDepth) {
				return nil, fmt.Errorf("JSON nesting depth exceeds %d", maxPrettyJSONDepth)
			}
			var probe map[string]any
			if err := json.Unmarshal([]byte(trimmed), &probe); err != nil {
				return nil, fmt.Errorf("invalid JSON spec: %w", err)
			}
			if _, ok := probe["openapi"]; ok {
				fmtName = "openapi"
			} else if _, ok := probe["paths"]; ok {
				fmtName = "openapi"
			} else if _, ok := probe["item"]; ok {
				fmtName = "postman"
			} else {
				return nil, fmt.Errorf("unrecognized JSON collection format (expected OpenAPI 3.x or Postman v2.1)")
			}
		} else if strings.HasPrefix(strings.ToLower(trimmed), "curl ") {
			fmtName = "curl"
		} else {
			return nil, fmt.Errorf("unrecognized import format (expected OpenAPI 3.x JSON, Postman v2.1 JSON, or cURL)")
		}
	}

	switch fmtName {
	case "openapi":
		return parseOpenAPISpec(trimmed)
	case "postman":
		return parsePostmanCollection(trimmed)
	case "curl":
		return parseCurlCommands(trimmed)
	default:
		return nil, fmt.Errorf("unsupported import format %q", format)
	}
}

func parseOpenAPISpec(raw string) ([]ImportedRequest, error) {
	var spec struct {
		Servers []struct {
			URL string `json:"url"`
		} `json:"servers"`
		Paths map[string]map[string]struct {
			Summary     string   `json:"summary"`
			OperationID string   `json:"operationId"`
			Tags        []string `json:"tags"`
			RequestBody *struct {
				Content map[string]struct {
					Example any `json:"example"`
				} `json:"content"`
			} `json:"requestBody"`
		} `json:"paths"`
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return nil, fmt.Errorf("parse OpenAPI spec: %w", err)
	}
	baseURL := ""
	if len(spec.Servers) > 0 {
		baseURL = strings.TrimRight(strings.TrimSpace(spec.Servers[0].URL), "/")
	}
	var out []ImportedRequest
	allowedMethods := map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true, "head": true, "options": true}
	for p, ops := range spec.Paths {
		for m, op := range ops {
			if len(out) >= maxImportedReqs {
				return out, nil
			}
			lm := strings.ToLower(m)
			if !allowedMethods[lm] {
				continue
			}
			name := strings.TrimSpace(op.Summary)
			if name == "" {
				name = strings.TrimSpace(op.OperationID)
			}
			if name == "" {
				name = strings.ToUpper(lm) + " " + p
			}
			folder := ""
			if len(op.Tags) > 0 {
				folder = op.Tags[0]
			}
			hdrs := map[string]string{"Accept": "application/json"}
			body := ""
			if op.RequestBody != nil {
				if jsonMedia, ok := op.RequestBody.Content["application/json"]; ok {
					hdrs["Content-Type"] = "application/json"
					if jsonMedia.Example != nil {
						if b, err := json.MarshalIndent(jsonMedia.Example, "", "  "); err == nil {
							body = string(b)
						}
					}
				}
			}
			fullURL := baseURL + p
			if baseURL == "" {
				fullURL = "{{baseUrl}}" + p
			}
			out = append(out, ImportedRequest{
				Name:   name,
				Folder: folder,
				Request: Request{
					Method:  strings.ToUpper(lm),
					URL:     fullURL,
					Headers: hdrs,
					Body:    body,
				},
			})
		}
	}
	return out, nil
}

type postmanItem struct {
	Name    string        `json:"name"`
	Item    []postmanItem `json:"item"`
	Request *struct {
		Method string `json:"method"`
		Header []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		} `json:"header"`
		URL  json.RawMessage `json:"url"`
		Body *struct {
			Mode string `json:"mode"`
			Raw  string `json:"raw"`
		} `json:"body"`
	} `json:"request"`
}

func parsePostmanCollection(raw string) ([]ImportedRequest, error) {
	var col struct {
		Item []postmanItem `json:"item"`
	}
	if err := json.Unmarshal([]byte(raw), &col); err != nil {
		return nil, fmt.Errorf("parse Postman collection: %w", err)
	}
	var out []ImportedRequest
	var walk func(items []postmanItem, folder string)
	walk = func(items []postmanItem, folder string) {
		for _, it := range items {
			if len(out) >= maxImportedReqs {
				return
			}
			if len(it.Item) > 0 {
				nextFolder := it.Name
				if folder != "" {
					nextFolder = folder + "/" + it.Name
				}
				walk(it.Item, nextFolder)
				continue
			}
			if it.Request == nil {
				continue
			}
			rawURL := ""
			if len(it.Request.URL) > 0 {
				if err := json.Unmarshal(it.Request.URL, &rawURL); err != nil {
					var obj struct {
						Raw string `json:"raw"`
					}
					if err2 := json.Unmarshal(it.Request.URL, &obj); err2 == nil {
						rawURL = obj.Raw
					}
				}
			}
			hdrs := make(map[string]string, len(it.Request.Header))
			for _, h := range it.Request.Header {
				if strings.TrimSpace(h.Key) != "" {
					hdrs[h.Key] = h.Value
				}
			}
			body := ""
			if it.Request.Body != nil {
				body = it.Request.Body.Raw
			}
			method := strings.ToUpper(strings.TrimSpace(it.Request.Method))
			if method == "" {
				method = "GET"
			}
			out = append(out, ImportedRequest{
				Name:   strings.TrimSpace(it.Name),
				Folder: folder,
				Request: Request{
					Method:  method,
					URL:     strings.TrimSpace(rawURL),
					Headers: hdrs,
					Body:    body,
				},
			})
		}
	}
	walk(col.Item, "")
	return out, nil
}

func tokenizeShellArgs(s string) []string {
	var args []string
	var cur strings.Builder
	var quote byte
	escaped := false
	flush := func() {
		if cur.Len() > 0 {
			args = append(args, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			if ch != '\n' && ch != '\r' {
				cur.WriteByte(ch)
			}
			escaped = false
			continue
		}
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else if ch == '\\' && quote == '"' {
				escaped = true
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		switch ch {
		case '\\':
			escaped = true
		case '\'', '"':
			quote = ch
		case ' ', '\t', '\r', '\n':
			flush()
		default:
			cur.WriteByte(ch)
		}
	}
	flush()
	return args
}

func parseCurlCommands(raw string) ([]ImportedRequest, error) {
	tokens := tokenizeShellArgs(raw)
	if len(tokens) == 0 || !strings.EqualFold(tokens[0], "curl") {
		return nil, fmt.Errorf("input does not start with curl")
	}
	req := Request{
		Method:  "GET",
		Headers: make(map[string]string),
	}
	hasExplicitMethod := false
	for i := 1; i < len(tokens); i++ {
		tok := tokens[i]
		switch tok {
		case "-X", "--request":
			if i+1 < len(tokens) {
				i++
				req.Method = strings.ToUpper(strings.TrimSpace(tokens[i]))
				hasExplicitMethod = true
			}
		case "-H", "--header":
			if i+1 < len(tokens) {
				i++
				k, v, ok := strings.Cut(tokens[i], ":")
				if ok {
					req.Headers[strings.TrimSpace(k)] = strings.TrimSpace(v)
				}
			}
		case "-d", "--data", "--data-raw", "--data-binary":
			if i+1 < len(tokens) {
				i++
				req.Body = tokens[i]
				if !hasExplicitMethod {
					req.Method = "POST"
				}
			}
		case "--url":
			if i+1 < len(tokens) {
				i++
				req.URL = tokens[i]
			}
		default:
			if !strings.HasPrefix(tok, "-") && req.URL == "" {
				req.URL = tok
			}
		}
	}
	if req.URL == "" {
		return nil, fmt.Errorf("no URL found in curl command")
	}
	return []ImportedRequest{{Name: req.Method + " " + req.URL, Request: req}}, nil
}
