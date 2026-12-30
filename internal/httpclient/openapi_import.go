package httpclient

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// ImportedCollection represents a parsed OpenAPI 3.x or Postman v2.1 collection.
type ImportedCollection struct {
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Format      string            `json:"format"` // "openapi3" | "postman_v2"
	BaseURL     string            `json:"baseUrl,omitempty"`
	Variables   map[string]string `json:"variables,omitempty"`
	Requests    []ImportedRequest `json:"requests"`
}

var (
	openAPIAllowedMethods = []string{"get", "post", "put", "patch", "delete", "head", "options"}
	openAPIPathParamRe    = regexp.MustCompile(`\{([A-Za-z0-9_.-]+)\}`)
)

// ParseOpenAPIOrPostman parses an OpenAPI 3.0/3.1 JSON spec or Postman Collection v2.1 JSON
// into a structured ImportedCollection with deterministic request ordering.
func ParseOpenAPIOrPostman(rawJSON string) (ImportedCollection, error) {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" {
		return ImportedCollection{}, fmt.Errorf("collection spec JSON is empty")
	}
	if len(trimmed) > maxImportSpecBytes {
		return ImportedCollection{}, fmt.Errorf("collection spec exceeds %d MiB limit", maxImportSpecBytes>>20)
	}
	if !strings.HasPrefix(trimmed, "{") {
		return ImportedCollection{}, fmt.Errorf("collection spec must be a JSON object")
	}
	if !jsonDepthWithin([]byte(trimmed), maxPrettyJSONDepth) {
		return ImportedCollection{}, fmt.Errorf("JSON nesting depth exceeds %d", maxPrettyJSONDepth)
	}
	var probe map[string]any
	if err := json.Unmarshal([]byte(trimmed), &probe); err != nil {
		return ImportedCollection{}, fmt.Errorf("invalid JSON spec: %w", err)
	}
	if _, hasOAPI := probe["openapi"]; hasOAPI {
		return parseOpenAPI3Collection(trimmed)
	}
	if _, hasPaths := probe["paths"]; hasPaths {
		return parseOpenAPI3Collection(trimmed)
	}
	if _, hasItem := probe["item"]; hasItem {
		return parsePostmanV2Collection(trimmed)
	}
	if info, ok := probe["info"].(map[string]any); ok {
		if schema, _ := info["schema"].(string); strings.Contains(strings.ToLower(schema), "postman") {
			return parsePostmanV2Collection(trimmed)
		}
	}
	return ImportedCollection{}, fmt.Errorf("unrecognized JSON spec (expected OpenAPI 3.x or Postman Collection v2.1)")
}

type oapiParameter struct {
	Name    string `json:"name"`
	In      string `json:"in"` // path | query | header | cookie
	Example any    `json:"example"`
	Schema  *struct {
		Default any `json:"default"`
		Example any `json:"example"`
	} `json:"schema"`
}

func resolveOAPIParamSample(p oapiParameter) string {
	for _, cand := range []any{p.Example, func() any {
		if p.Schema != nil {
			if p.Schema.Example != nil {
				return p.Schema.Example
			}
			return p.Schema.Default
		}
		return nil
	}()} {
		if cand == nil {
			continue
		}
		switch v := cand.(type) {
		case string:
			return v
		default:
			if b, err := json.Marshal(v); err == nil {
				return string(b)
			}
		}
	}
	return ""
}

func parseOpenAPI3Collection(raw string) (ImportedCollection, error) {
	var spec struct {
		OpenAPI string `json:"openapi"`
		Info    struct {
			Title       string `json:"title"`
			Description string `json:"description"`
		} `json:"info"`
		Servers []struct {
			URL       string `json:"url"`
			Variables map[string]struct {
				Default string `json:"default"`
			} `json:"variables"`
		} `json:"servers"`
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return ImportedCollection{}, fmt.Errorf("parse OpenAPI 3 spec: %w", err)
	}
	baseURL := ""
	if len(spec.Servers) > 0 {
		u := strings.TrimSpace(spec.Servers[0].URL)
		for k, v := range spec.Servers[0].Variables {
			u = strings.ReplaceAll(u, "{"+k+"}", v.Default)
		}
		baseURL = strings.TrimRight(u, "/")
	}
	name := strings.TrimSpace(spec.Info.Title)
	if name == "" {
		name = "Imported OpenAPI Collection"
	}

	pathKeys := make([]string, 0, len(spec.Paths))
	for p := range spec.Paths {
		pathKeys = append(pathKeys, p)
	}
	sort.Strings(pathKeys)

	reqs := make([]ImportedRequest, 0)
	for _, p := range pathKeys {
		rawItem := spec.Paths[p]
		var pathParams []oapiParameter
		if rawParams, ok := rawItem["parameters"]; ok {
			_ = json.Unmarshal(rawParams, &pathParams)
		}
		for _, method := range openAPIAllowedMethods {
			if len(reqs) >= maxImportedReqs {
				break
			}
			opRaw, ok := rawItem[method]
			if !ok {
				continue
			}
			var op struct {
				Summary     string          `json:"summary"`
				OperationID string          `json:"operationId"`
				Tags        []string        `json:"tags"`
				Parameters  []oapiParameter `json:"parameters"`
				RequestBody *struct {
					Content map[string]struct {
						Example  any `json:"example"`
						Examples map[string]struct {
							Value any `json:"value"`
						} `json:"examples"`
						Schema json.RawMessage `json:"schema"`
					} `json:"content"`
				} `json:"requestBody"`
			}
			if err := json.Unmarshal(opRaw, &op); err != nil {
				continue
			}
			mergedParams := make(map[string]oapiParameter)
			for _, pp := range pathParams {
				mergedParams[strings.ToLower(pp.In)+":"+pp.Name] = pp
			}
			for _, opP := range op.Parameters {
				mergedParams[strings.ToLower(opP.In)+":"+opP.Name] = opP
			}
			hdrs := map[string]string{"Accept": "application/json"}
			qParams := make([]string, 0)
			paramKeys := make([]string, 0, len(mergedParams))
			for k := range mergedParams {
				paramKeys = append(paramKeys, k)
			}
			sort.Strings(paramKeys)
			for _, k := range paramKeys {
				param := mergedParams[k]
				if strings.TrimSpace(param.Name) == "" {
					continue
				}
				sample := resolveOAPIParamSample(param)
				switch strings.ToLower(param.In) {
				case "header":
					if sample == "" {
						sample = "{{" + param.Name + "}}"
					}
					hdrs[param.Name] = sample
				case "query":
					if sample == "" {
						sample = "{{" + param.Name + "}}"
					}
					qParams = append(qParams, url.QueryEscape(param.Name)+"="+sample)
				}
			}

			body := ""
			if op.RequestBody != nil {
				if jm, ok := op.RequestBody.Content["application/json"]; ok {
					hdrs["Content-Type"] = "application/json"
					exVal := jm.Example
					if exVal == nil && len(jm.Examples) > 0 {
						exNames := make([]string, 0, len(jm.Examples))
						for ek := range jm.Examples {
							exNames = append(exNames, ek)
						}
						sort.Strings(exNames)
						exVal = jm.Examples[exNames[0]].Value
					}
					if exVal != nil {
						if b, err := json.MarshalIndent(exVal, "", "  "); err == nil {
							body = string(b)
						}
					} else if len(jm.Schema) > 0 {
						body = synthesizeJSONFromSchema(jm.Schema)
					}
				} else if tm, ok := op.RequestBody.Content["text/plain"]; ok {
					hdrs["Content-Type"] = "text/plain"
					if s, ok := tm.Example.(string); ok {
						body = s
					}
				}
			}

			fullURL := baseURL + p
			if baseURL == "" {
				fullURL = "{{baseUrl}}" + p
			}
			if len(qParams) > 0 {
				sep := "?"
				if strings.Contains(fullURL, "?") {
					sep = "&"
				}
				fullURL += sep + strings.Join(qParams, "&")
			}
			reqName := strings.TrimSpace(op.Summary)
			if reqName == "" {
				reqName = strings.TrimSpace(op.OperationID)
			}
			if reqName == "" {
				reqName = strings.ToUpper(method) + " " + p
			}
			folder := ""
			if len(op.Tags) > 0 {
				folder = strings.TrimSpace(op.Tags[0])
			}
			reqs = append(reqs, ImportedRequest{
				Name:   reqName,
				Folder: folder,
				Request: Request{
					Method:  strings.ToUpper(method),
					URL:     fullURL,
					Headers: hdrs,
					Body:    body,
				},
			})
		}
	}
	return ImportedCollection{
		Name:        name,
		Description: strings.TrimSpace(spec.Info.Description),
		Format:      "openapi3",
		BaseURL:     baseURL,
		Requests:    reqs,
	}, nil
}

func synthesizeJSONFromSchema(raw json.RawMessage) string {
	var schema struct {
		Example    any `json:"example"`
		Properties map[string]struct {
			Type    string `json:"type"`
			Example any    `json:"example"`
			Default any    `json:"default"`
		} `json:"properties"`
	}
	if json.Unmarshal(raw, &schema) != nil {
		return ""
	}
	if schema.Example != nil {
		if b, err := json.MarshalIndent(schema.Example, "", "  "); err == nil {
			return string(b)
		}
	}
	if len(schema.Properties) == 0 {
		return ""
	}
	obj := make(map[string]any, len(schema.Properties))
	for k, prop := range schema.Properties {
		if prop.Example != nil {
			obj[k] = prop.Example
		} else if prop.Default != nil {
			obj[k] = prop.Default
		} else {
			switch prop.Type {
			case "integer", "number":
				obj[k] = 0
			case "boolean":
				obj[k] = false
			case "array":
				obj[k] = []any{}
			case "object":
				obj[k] = map[string]any{}
			default:
				obj[k] = ""
			}
		}
	}
	b, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return ""
	}
	return string(b)
}

// ExportOpenAPI3 serializes an ImportedCollection into valid, secret-free OpenAPI 3.0.3 JSON.
func ExportOpenAPI3(col ImportedCollection) (string, error) {
	title := strings.TrimSpace(col.Name)
	if title == "" {
		title = "dev0 HTTP Collection"
	}
	baseURL := strings.TrimRight(strings.TrimSpace(col.BaseURL), "/")
	if baseURL == "" {
		for _, r := range col.Requests {
			if u, err := url.Parse(strings.TrimSpace(r.Request.URL)); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
				baseURL = u.Scheme + "://" + u.Host
				break
			}
		}
	}

	paths := make(map[string]map[string]any)
	for _, item := range col.Requests {
		method := strings.ToLower(strings.TrimSpace(item.Request.Method))
		if method == "" {
			method = "get"
		}
		rawURL := strings.TrimSpace(item.Request.URL)
		pathStr := "/"
		var queryParams url.Values
		if baseURL != "" && strings.HasPrefix(rawURL, baseURL) {
			rest := strings.TrimPrefix(rawURL, baseURL)
			if u, err := url.Parse(rest); err == nil {
				pathStr = u.Path
				queryParams = u.Query()
			}
		} else if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
			pathStr = u.Path
			queryParams = u.Query()
		} else {
			pathStr = strings.TrimPrefix(rawURL, "{{baseUrl}}")
			if qIdx := strings.Index(pathStr, "?"); qIdx >= 0 {
				queryParams, _ = url.ParseQuery(pathStr[qIdx+1:])
				pathStr = pathStr[:qIdx]
			}
		}
		if pathStr == "" {
			pathStr = "/"
		}
		if !strings.HasPrefix(pathStr, "/") {
			pathStr = "/" + pathStr
		}

		params := make([]map[string]any, 0)
		for _, m := range openAPIPathParamRe.FindAllStringSubmatch(pathStr, -1) {
			params = append(params, map[string]any{
				"name":     m[1],
				"in":       "path",
				"required": true,
				"schema":   map[string]any{"type": "string"},
			})
		}
		qKeys := make([]string, 0, len(queryParams))
		for k := range queryParams {
			qKeys = append(qKeys, k)
		}
		sort.Strings(qKeys)
		for _, k := range qKeys {
			params = append(params, map[string]any{
				"name":    k,
				"in":      "query",
				"example": queryParams.Get(k),
				"schema":  map[string]any{"type": "string"},
			})
		}
		hKeys := make([]string, 0, len(item.Request.Headers))
		for k := range item.Request.Headers {
			hKeys = append(hKeys, k)
		}
		sort.Strings(hKeys)
		for _, k := range hKeys {
			lk := strings.ToLower(strings.TrimSpace(k))
			if lk == "" || lk == "accept" || lk == "content-type" {
				continue
			}
			val := item.Request.Headers[k]
			if IsSecretVarName(k) {
				val = "[REDACTED]"
			}
			params = append(params, map[string]any{
				"name":    k,
				"in":      "header",
				"example": val,
				"schema":  map[string]any{"type": "string"},
			})
		}

		op := map[string]any{
			"summary":   item.Name,
			"responses": map[string]any{"200": map[string]any{"description": "OK"}},
		}
		if strings.TrimSpace(item.Folder) != "" {
			op["tags"] = []string{strings.TrimSpace(item.Folder)}
		}
		if len(params) > 0 {
			op["parameters"] = params
		}
		if strings.TrimSpace(item.Request.Body) != "" {
			var parsedBody any
			if json.Unmarshal([]byte(item.Request.Body), &parsedBody) == nil {
				op["requestBody"] = map[string]any{
					"content": map[string]any{
						"application/json": map[string]any{
							"example": parsedBody,
						},
					},
				}
			} else {
				op["requestBody"] = map[string]any{
					"content": map[string]any{
						"text/plain": map[string]any{
							"example": item.Request.Body,
						},
					},
				}
			}
		}
		if paths[pathStr] == nil {
			paths[pathStr] = make(map[string]any)
		}
		paths[pathStr][method] = op
	}

	doc := map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":       title,
			"version":     "1.0.0",
			"description": strings.TrimSpace(col.Description),
		},
		"paths": paths,
	}
	if baseURL != "" {
		doc["servers"] = []map[string]any{{"url": baseURL}}
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
