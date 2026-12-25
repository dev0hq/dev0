package httpclient

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	insomniaVarExprRe = regexp.MustCompile(`\{\{\s*_\.([A-Za-z0-9_.-]+)\s*\}\}`)
	insomniaShortRe   = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_.-]+)\s*\}\}`)
)

type insomniaExportDoc struct {
	Type         string             `json:"_type"`
	ExportFormat int                `json:"__export_format"`
	ExportDate   string             `json:"__export_date,omitempty"`
	ExportSource string             `json:"__export_source,omitempty"`
	Resources    []insomniaResource `json:"resources"`
}

type insomniaResource struct {
	ID             string            `json:"_id"`
	Type           string            `json:"_type"`
	ParentID       string            `json:"parentId,omitempty"`
	Name           string            `json:"name,omitempty"`
	Description    string            `json:"description,omitempty"`
	Method         string            `json:"method,omitempty"`
	URL            string            `json:"url,omitempty"`
	Headers        []insomniaKV      `json:"headers,omitempty"`
	Parameters     []insomniaKV      `json:"parameters,omitempty"`
	Body           *insomniaBody     `json:"body,omitempty"`
	Authentication map[string]any    `json:"authentication,omitempty"`
	Data           map[string]any    `json:"data,omitempty"`
	MetaSortKey    float64           `json:"metaSortKey,omitempty"`
	Extra          map[string]string `json:"-"`
}

type insomniaKV struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Disabled bool   `json:"disabled,omitempty"`
}

type insomniaBody struct {
	MimeType string       `json:"mimeType,omitempty"`
	Text     string       `json:"text,omitempty"`
	Params   []insomniaKV `json:"params,omitempty"`
}

func normalizeInsomniaVars(s string) string {
	if !strings.Contains(s, "{{") {
		return s
	}
	return insomniaVarExprRe.ReplaceAllString(s, "{{$1}}")
}

func toInsomniaVarExpr(s string) string {
	if !strings.Contains(s, "{{") {
		return s
	}
	return insomniaShortRe.ReplaceAllStringFunc(s, func(match string) string {
		sub := insomniaShortRe.FindStringSubmatch(match)
		if len(sub) != 2 || strings.HasPrefix(sub[1], "_.") {
			return match
		}
		return "{{ _." + sub[1] + " }}"
	})
}

func formatInsomniaScalar(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	default:
		if b, err := json.Marshal(x); err == nil {
			return string(b)
		}
		return fmt.Sprint(x)
	}
}

func resolveInsomniaFolderPath(parentID string, groups map[string]insomniaResource) string {
	if parentID == "" {
		return ""
	}
	visited := make(map[string]bool)
	var parts []string
	cur := parentID
	for cur != "" && !visited[cur] && len(parts) < 16 {
		visited[cur] = true
		g, ok := groups[cur]
		if !ok {
			break
		}
		name := strings.TrimSpace(g.Name)
		if name != "" {
			parts = append(parts, name)
		}
		cur = strings.TrimSpace(g.ParentID)
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, "/")
}

// ParseInsomniaExport parses an Insomnia v4 JSON export into an ImportedCollection
// with deterministic ordering and sensitive auth/header/variable values scrubbed.
func ParseInsomniaExport(rawJSON string) (ImportedCollection, error) {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" {
		return ImportedCollection{}, fmt.Errorf("insomnia export JSON is empty")
	}
	if len(trimmed) > maxImportSpecBytes {
		return ImportedCollection{}, fmt.Errorf("insomnia export exceeds %d MiB limit", maxImportSpecBytes>>20)
	}
	if !strings.HasPrefix(trimmed, "{") {
		return ImportedCollection{}, fmt.Errorf("insomnia export must be a JSON object")
	}
	if !jsonDepthWithin([]byte(trimmed), maxPrettyJSONDepth) {
		return ImportedCollection{}, fmt.Errorf("JSON nesting depth exceeds %d", maxPrettyJSONDepth)
	}

	var doc insomniaExportDoc
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		return ImportedCollection{}, fmt.Errorf("parse Insomnia export: %w", err)
	}
	if doc.Type != "" && doc.Type != "export" {
		return ImportedCollection{}, fmt.Errorf("unsupported Insomnia _type %q (expected \"export\")", doc.Type)
	}
	if doc.ExportFormat != 0 && doc.ExportFormat != 4 {
		return ImportedCollection{}, fmt.Errorf("unsupported Insomnia export format %d (expected 4)", doc.ExportFormat)
	}
	if len(doc.Resources) == 0 {
		return ImportedCollection{}, fmt.Errorf("insomnia export contains no resources")
	}

	groups := make(map[string]insomniaResource)
	var workspaceName, workspaceDesc, workspaceID string
	vars := make(map[string]string)
	var rawReqs []insomniaResource

	for _, res := range doc.Resources {
		switch res.Type {
		case "workspace":
			if workspaceID == "" {
				workspaceID = strings.TrimSpace(res.ID)
				workspaceName = strings.TrimSpace(res.Name)
				workspaceDesc = strings.TrimSpace(res.Description)
			}
		case "request_group":
			if id := strings.TrimSpace(res.ID); id != "" {
				groups[id] = res
			}
		case "environment":
			// Prefer the base workspace environment (parentId matches workspaceId) or populate missing keys.
			isBase := workspaceID != "" && strings.TrimSpace(res.ParentID) == workspaceID
			for k, v := range res.Data {
				key := strings.TrimSpace(k)
				if key == "" {
					continue
				}
				if !isBase {
					if _, exists := vars[key]; exists {
						continue
					}
				}
				if IsSecretVarName(key) {
					vars[key] = ""
				} else {
					vars[key] = formatInsomniaScalar(v)
				}
			}
		case "request":
			rawReqs = append(rawReqs, res)
		}
	}

	reqs := make([]ImportedRequest, 0, min(len(rawReqs), maxImportedReqs))
	for _, r := range rawReqs {
		if len(reqs) >= maxImportedReqs {
			break
		}
		method := strings.ToUpper(strings.TrimSpace(r.Method))
		if method == "" {
			method = "GET"
		}
		fullURL := normalizeInsomniaVars(strings.TrimSpace(r.URL))
		var qp []string
		for _, p := range r.Parameters {
			if p.Disabled || strings.TrimSpace(p.Name) == "" {
				continue
			}
			val := normalizeInsomniaVars(p.Value)
			if IsSecretVarName(p.Name) {
				val = ""
			}
			qp = append(qp, url.QueryEscape(strings.TrimSpace(p.Name))+"="+val)
		}
		if len(qp) > 0 {
			sep := "?"
			if strings.Contains(fullURL, "?") {
				sep = "&"
			}
			fullURL += sep + strings.Join(qp, "&")
		}

		hdrs := make(map[string]string)
		for _, h := range r.Headers {
			if h.Disabled {
				continue
			}
			k := strings.TrimSpace(h.Name)
			if k == "" {
				continue
			}
			if IsSecretVarName(k) {
				hdrs[k] = ""
			} else {
				hdrs[k] = normalizeInsomniaVars(h.Value)
			}
		}

		req := Request{
			Method:  method,
			URL:     fullURL,
			Headers: hdrs,
		}

		if len(r.Authentication) > 0 {
			authType, _ := r.Authentication["type"].(string)
			switch strings.ToLower(strings.TrimSpace(authType)) {
			case "bearer":
				req.AuthType = "bearer"
				req.AuthToken = ""
				req.HasAuthSecret = true
			case "basic":
				req.AuthType = "basic"
				req.AuthUser = ""
				req.AuthToken = ""
				req.HasAuthSecret = true
			case "apikey", "api-key":
				req.AuthType = "api-key"
				req.AuthToken = ""
				req.HasAuthSecret = true
				if keyName, _ := r.Authentication["key"].(string); strings.TrimSpace(keyName) != "" {
					req.AuthHeader = strings.TrimSpace(keyName)
				}
			}
		}

		if r.Body != nil {
			mimeLow := strings.ToLower(strings.TrimSpace(r.Body.MimeType))
			switch {
			case strings.Contains(mimeLow, "multipart/form-data") && len(r.Body.Params) > 0:
				mp := make(map[string]string)
				for _, p := range r.Body.Params {
					if p.Disabled || strings.TrimSpace(p.Name) == "" {
						continue
					}
					k := strings.TrimSpace(p.Name)
					if IsSecretVarName(k) {
						mp[k] = ""
					} else {
						mp[k] = normalizeInsomniaVars(p.Value)
					}
				}
				if len(mp) > 0 {
					req.Multipart = mp
				}
			case strings.Contains(mimeLow, "application/x-www-form-urlencoded") && len(r.Body.Params) > 0:
				vals := url.Values{}
				for _, p := range r.Body.Params {
					if p.Disabled || strings.TrimSpace(p.Name) == "" {
						continue
					}
					k := strings.TrimSpace(p.Name)
					if IsSecretVarName(k) {
						vals.Add(k, "")
					} else {
						vals.Add(k, normalizeInsomniaVars(p.Value))
					}
				}
				req.Body = vals.Encode()
				if req.Headers["Content-Type"] == "" {
					req.Headers["Content-Type"] = "application/x-www-form-urlencoded"
				}
			default:
				req.Body = normalizeInsomniaVars(r.Body.Text)
				if mimeLow != "" && req.Headers["Content-Type"] == "" {
					req.Headers["Content-Type"] = strings.TrimSpace(r.Body.MimeType)
				}
			}
		}

		name := strings.TrimSpace(r.Name)
		if name == "" {
			name = method + " " + fullURL
		}
		reqs = append(reqs, ImportedRequest{
			Name:    name,
			Folder:  resolveInsomniaFolderPath(strings.TrimSpace(r.ParentID), groups),
			Request: req,
		})
	}

	sort.SliceStable(reqs, func(i, j int) bool {
		if reqs[i].Folder != reqs[j].Folder {
			return reqs[i].Folder < reqs[j].Folder
		}
		if reqs[i].Name != reqs[j].Name {
			return reqs[i].Name < reqs[j].Name
		}
		if reqs[i].Request.Method != reqs[j].Request.Method {
			return reqs[i].Request.Method < reqs[j].Request.Method
		}
		return reqs[i].Request.URL < reqs[j].Request.URL
	})

	if workspaceName == "" {
		workspaceName = "Imported Insomnia Collection"
	}
	var outVars map[string]string
	if len(vars) > 0 {
		outVars = vars
	}
	return ImportedCollection{
		Name:        workspaceName,
		Description: workspaceDesc,
		Format:      "insomnia_v4",
		BaseURL:     vars["baseUrl"],
		Variables:   outVars,
		Requests:    reqs,
	}, nil
}

// ExportInsomniaV4 serializes an ImportedCollection into a valid, secret-redacted Insomnia v4 JSON export.
func ExportInsomniaV4(col ImportedCollection) (string, error) {
	title := strings.TrimSpace(col.Name)
	if title == "" {
		title = "dev0 HTTP Collection"
	}

	const workspaceID = "wrk_dev0_export"
	resources := make([]insomniaResource, 0, len(col.Requests)+4)
	resources = append(resources, insomniaResource{
		ID:          workspaceID,
		Type:        "workspace",
		Name:        title,
		Description: strings.TrimSpace(col.Description),
	})

	envData := make(map[string]any)
	if base := strings.TrimRight(strings.TrimSpace(col.BaseURL), "/"); base != "" {
		envData["baseUrl"] = base
	}
	for k, v := range col.Variables {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		if IsSecretVarName(key) {
			envData[key] = "[REDACTED]"
		} else {
			envData[key] = v
		}
	}
	if len(envData) > 0 {
		resources = append(resources, insomniaResource{
			ID:       "env_dev0_base",
			Type:     "environment",
			ParentID: workspaceID,
			Name:     "Base Environment",
			Data:     envData,
		})
	}

	folderIDs := make(map[string]string)
	ensureFolder := func(folderPath string) string {
		clean := strings.Trim(strings.TrimSpace(folderPath), "/")
		if clean == "" {
			return workspaceID
		}
		parts := strings.Split(clean, "/")
		parentID := workspaceID
		built := ""
		for _, seg := range parts {
			name := strings.TrimSpace(seg)
			if name == "" {
				continue
			}
			if built == "" {
				built = name
			} else {
				built = built + "/" + name
			}
			if existing, ok := folderIDs[built]; ok {
				parentID = existing
				continue
			}
			id := fmt.Sprintf("fld_dev0_%d", len(folderIDs)+1)
			folderIDs[built] = id
			resources = append(resources, insomniaResource{
				ID:       id,
				Type:     "request_group",
				ParentID: parentID,
				Name:     name,
			})
			parentID = id
		}
		return parentID
	}

	limit := min(len(col.Requests), maxImportedReqs)
	for i := 0; i < limit; i++ {
		item := col.Requests[i]
		parentID := ensureFolder(item.Folder)
		method := strings.ToUpper(strings.TrimSpace(item.Request.Method))
		if method == "" {
			method = "GET"
		}

		hdrKeys := make([]string, 0, len(item.Request.Headers))
		for k := range item.Request.Headers {
			if strings.TrimSpace(k) != "" {
				hdrKeys = append(hdrKeys, k)
			}
		}
		sort.Strings(hdrKeys)
		hdrs := make([]insomniaKV, 0, len(hdrKeys))
		contentType := ""
		for _, k := range hdrKeys {
			val := item.Request.Headers[k]
			if IsSecretVarName(k) {
				val = "[REDACTED]"
			} else {
				val = toInsomniaVarExpr(val)
			}
			if strings.EqualFold(strings.TrimSpace(k), "Content-Type") {
				contentType = strings.TrimSpace(item.Request.Headers[k])
			}
			hdrs = append(hdrs, insomniaKV{Name: strings.TrimSpace(k), Value: val})
		}

		var auth map[string]any
		switch strings.ToLower(strings.TrimSpace(item.Request.AuthType)) {
		case "bearer":
			auth = map[string]any{"type": "bearer", "token": "[REDACTED]"}
		case "basic":
			auth = map[string]any{"type": "basic", "username": "[REDACTED]", "password": "[REDACTED]"}
		case "api-key", "apikey":
			hdrName := strings.TrimSpace(item.Request.AuthHeader)
			if hdrName == "" {
				hdrName = "X-Api-Key"
			}
			auth = map[string]any{"type": "apikey", "key": hdrName, "value": "[REDACTED]", "addTo": "header"}
		}

		var body *insomniaBody
		if len(item.Request.Multipart) > 0 {
			mkeys := make([]string, 0, len(item.Request.Multipart))
			for k := range item.Request.Multipart {
				if strings.TrimSpace(k) != "" {
					mkeys = append(mkeys, k)
				}
			}
			sort.Strings(mkeys)
			params := make([]insomniaKV, 0, len(mkeys))
			for _, k := range mkeys {
				val := item.Request.Multipart[k]
				if IsSecretVarName(k) {
					val = "[REDACTED]"
				} else {
					val = toInsomniaVarExpr(val)
				}
				params = append(params, insomniaKV{Name: strings.TrimSpace(k), Value: val})
			}
			body = &insomniaBody{MimeType: "multipart/form-data", Params: params}
		} else if strings.TrimSpace(item.Request.Body) != "" {
			mime := contentType
			if mime == "" {
				var probe any
				if json.Unmarshal([]byte(item.Request.Body), &probe) == nil {
					mime = "application/json"
				} else {
					mime = "text/plain"
				}
			}
			body = &insomniaBody{MimeType: mime, Text: toInsomniaVarExpr(item.Request.Body)}
		}

		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = method + " " + item.Request.URL
		}
		resources = append(resources, insomniaResource{
			ID:             fmt.Sprintf("req_dev0_%d", i+1),
			Type:           "request",
			ParentID:       parentID,
			Name:           name,
			Method:         method,
			URL:            toInsomniaVarExpr(strings.TrimSpace(item.Request.URL)),
			Headers:        hdrs,
			Body:           body,
			Authentication: auth,
			MetaSortKey:    float64(i + 1),
		})
	}

	doc := insomniaExportDoc{
		Type:         "export",
		ExportFormat: 4,
		ExportDate:   time.Now().UTC().Format(time.RFC3339),
		ExportSource: "dev0",
		Resources:    resources,
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
