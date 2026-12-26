package httpclient

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	harVersion     = "1.2"
	harCreatorName = "dev0"
)

var (
	harCreatorMu  sync.RWMutex
	harCreatorVer = "8.0.0"
)

// SetHARCreatorVersion updates the creator.version written into exported HAR 1.2 archives.
func SetHARCreatorVersion(ver string) {
	v := strings.TrimSpace(ver)
	if v == "" {
		return
	}
	harCreatorMu.Lock()
	harCreatorVer = v
	harCreatorMu.Unlock()
}

func getHARCreatorVersion() string {
	harCreatorMu.RLock()
	defer harCreatorMu.RUnlock()
	return harCreatorVer
}

// sanitizeHARFileName strips directory components (POSIX and Windows) and control/quote
// characters so local filesystem paths never leak into imported or exported HAR records.
func sanitizeHARFileName(name string) string {
	s := strings.TrimSpace(name)
	if idx := strings.LastIndexAny(s, `/\`); idx >= 0 {
		s = s[idx+1:]
	}
	s = strings.NewReplacer("\r", "", "\n", "", `"`, "", "\x00", "").Replace(strings.TrimSpace(s))
	if s == "" || s == "." || s == ".." {
		return ""
	}
	return s
}

// HARArchive models a subset of HTTP Archive (HAR) 1.2.
type HARArchive struct {
	Log HARLog `json:"log"`
}

// HARLog contains HAR metadata and captured request/response entries.
type HARLog struct {
	Version string     `json:"version"`
	Creator HARCreator `json:"creator"`
	Entries []HAREntry `json:"entries"`
}

// HARCreator identifies the tool that exported the HAR archive.
type HARCreator struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// HAREntry represents a single HTTP transaction in a HAR 1.2 archive.
type HAREntry struct {
	StartedDateTime string      `json:"startedDateTime"`
	Time            int64       `json:"time"`
	Request         HARRequest  `json:"request"`
	Response        HARResponse `json:"response"`
	Timings         *HARTimings `json:"timings,omitempty"`
	Comment         string      `json:"comment,omitempty"`
}

// HARRequest models the request portion of a HAR 1.2 entry.
type HARRequest struct {
	Method      string         `json:"method"`
	URL         string         `json:"url"`
	HTTPVersion string         `json:"httpVersion"`
	Cookies     []HARNameValue `json:"cookies"`
	Headers     []HARNameValue `json:"headers"`
	QueryString []HARNameValue `json:"queryString"`
	PostData    *HARPostData   `json:"postData,omitempty"`
	HeadersSize int            `json:"headersSize"`
	BodySize    int            `json:"bodySize"`
}

// HARResponse models the response portion of a HAR 1.2 entry.
type HARResponse struct {
	Status      int            `json:"status"`
	StatusText  string         `json:"statusText"`
	HTTPVersion string         `json:"httpVersion"`
	Cookies     []HARNameValue `json:"cookies"`
	Headers     []HARNameValue `json:"headers"`
	Content     HARContent     `json:"content"`
	RedirectURL string         `json:"redirectURL"`
	HeadersSize int            `json:"headersSize"`
	BodySize    int            `json:"bodySize"`
}

// HARNameValue represents a name/value pair used for headers, cookies, and query parameters.
type HARNameValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// HARPostData models request payload data in HAR 1.2.
type HARPostData struct {
	MimeType string     `json:"mimeType"`
	Text     string     `json:"text,omitempty"`
	Params   []HARParam `json:"params,omitempty"`
}

// HARParam models a single form parameter in HAR 1.2 postData.
type HARParam struct {
	Name        string `json:"name"`
	Value       string `json:"value,omitempty"`
	FileName    string `json:"fileName,omitempty"`
	ContentType string `json:"contentType,omitempty"`
}

// HARContent models response content metadata in HAR 1.2.
type HARContent struct {
	Size     int    `json:"size"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text,omitempty"`
}

// HARTimings models millisecond phase durations in HAR 1.2.
type HARTimings struct {
	DNS     int64 `json:"dns"`
	Connect int64 `json:"connect"`
	SSL     int64 `json:"ssl"`
	Send    int64 `json:"send"`
	Wait    int64 `json:"wait"`
	Receive int64 `json:"receive"`
}

func isSensitiveHARHeader(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	if sensitiveTrafficHeaders[low] || IsSecretVarName(low) {
		return true
	}
	return low == "set-cookie" || low == "cookie" || low == "x-csrf-token" || low == "x-xsrf-token"
}

func applyRedact(redact func(string) string, s string) string {
	if redact == nil || s == "" {
		return s
	}
	return redact(s)
}

func redactHARURL(rawURL string, redact func(string) string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return applyRedact(redact, rawURL)
	}
	if u.User != nil {
		u.User = url.UserPassword("[REDACTED]", "[REDACTED]")
	}
	q := u.Query()
	changed := false
	for k := range q {
		if IsSecretVarName(k) {
			q.Set(k, "[REDACTED]")
			changed = true
		}
	}
	if changed {
		u.RawQuery = q.Encode()
	}
	return applyRedact(redact, u.String())
}

// LooksLikeHAR reports whether rawJSON resembles a HAR 1.2 document.
func LooksLikeHAR(rawJSON string) bool {
	trimmed := strings.TrimSpace(rawJSON)
	if !strings.HasPrefix(trimmed, "{") || len(trimmed) > maxImportSpecBytes {
		return false
	}
	if !jsonDepthWithin([]byte(trimmed), maxPrettyJSONDepth) {
		return false
	}
	var probe struct {
		Log *struct {
			Version string            `json:"version"`
			Entries []json.RawMessage `json:"entries"`
		} `json:"log"`
	}
	if json.Unmarshal([]byte(trimmed), &probe) != nil || probe.Log == nil {
		return false
	}
	return probe.Log.Entries != nil || strings.HasPrefix(strings.TrimSpace(probe.Log.Version), "1.")
}

// ParseHAR parses a HAR 1.2 JSON document into a secret-redacted ImportedCollection.
// Sensitive headers, cookies, auth values, and matched secret tokens are scrubbed.
func ParseHAR(rawJSON string, redact func(string) string) (ImportedCollection, error) {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" {
		return ImportedCollection{}, fmt.Errorf("HAR JSON is empty")
	}
	if len(trimmed) > maxImportSpecBytes {
		return ImportedCollection{}, fmt.Errorf("HAR JSON exceeds %d MiB limit", maxImportSpecBytes>>20)
	}
	if !strings.HasPrefix(trimmed, "{") {
		return ImportedCollection{}, fmt.Errorf("HAR input must be a JSON object")
	}
	if !jsonDepthWithin([]byte(trimmed), maxPrettyJSONDepth) {
		return ImportedCollection{}, fmt.Errorf("JSON nesting depth exceeds %d", maxPrettyJSONDepth)
	}

	var archive HARArchive
	if err := json.Unmarshal([]byte(trimmed), &archive); err != nil {
		return ImportedCollection{}, fmt.Errorf("parse HAR 1.2 JSON: %w", err)
	}
	if archive.Log.Entries == nil {
		return ImportedCollection{}, fmt.Errorf("HAR document missing log.entries")
	}

	reqs := make([]ImportedRequest, 0, min(len(archive.Log.Entries), maxImportedReqs))
	baseURL := ""
	for i, entry := range archive.Log.Entries {
		if len(reqs) >= maxImportedReqs {
			break
		}
		rawURL := strings.TrimSpace(entry.Request.URL)
		if rawURL == "" {
			continue
		}
		method := strings.ToUpper(strings.TrimSpace(entry.Request.Method))
		if method == "" {
			method = "GET"
		}
		folder := ""
		reqPath := rawURL
		if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
			if baseURL == "" && (u.Scheme == "http" || u.Scheme == "https") {
				baseURL = u.Scheme + "://" + u.Host
			}
			folder = u.Host
			if u.Path != "" {
				reqPath = u.Path
			} else {
				reqPath = "/"
			}
		}

		hdrs := make(map[string]string)
		for _, h := range entry.Request.Headers {
			key := strings.TrimSpace(h.Name)
			if key == "" || strings.HasPrefix(key, ":") {
				continue
			}
			if isSensitiveHARHeader(key) {
				hdrs[key] = ""
			} else {
				hdrs[key] = applyRedact(redact, h.Value)
			}
		}

		req := Request{
			Method:  method,
			URL:     redactHARURL(rawURL, redact),
			Headers: hdrs,
		}
		if entry.Request.PostData != nil {
			pd := entry.Request.PostData
			mime := strings.ToLower(strings.TrimSpace(pd.MimeType))
			if strings.Contains(mime, "multipart/form-data") && len(pd.Params) > 0 {
				req.Multipart = make(map[string]string, len(pd.Params))
				for _, p := range pd.Params {
					name := strings.TrimSpace(p.Name)
					if name == "" {
						continue
					}
					if IsSecretVarName(name) {
						req.Multipart[name] = ""
					} else if p.FileName != "" {
						base := sanitizeHARFileName(p.FileName)
						if base != "" {
							req.Multipart[name] = "@" + applyRedact(redact, base)
						} else {
							req.Multipart[name] = "@file"
						}
					} else {
						val := applyRedact(redact, p.Value)
						if strings.HasPrefix(val, "@") {
							if base := sanitizeHARFileName(strings.TrimPrefix(val, "@")); base != "" {
								val = "@" + base
							} else {
								val = "@file"
							}
						}
						req.Multipart[name] = val
					}
				}
			} else if pd.Text != "" {
				req.Body = applyRedact(redact, pd.Text)
			} else if len(pd.Params) > 0 {
				vals := url.Values{}
				for _, p := range pd.Params {
					if strings.TrimSpace(p.Name) == "" {
						continue
					}
					if IsSecretVarName(p.Name) {
						vals.Add(p.Name, "[REDACTED]")
					} else {
						vals.Add(p.Name, applyRedact(redact, p.Value))
					}
				}
				req.Body = vals.Encode()
			}
		}

		name := strings.TrimSpace(entry.Comment)
		if name == "" {
			name = fmt.Sprintf("%s %s", method, reqPath)
		}
		if name == "" {
			name = fmt.Sprintf("Request %d", i+1)
		}
		reqs = append(reqs, ImportedRequest{
			Name:    name,
			Folder:  folder,
			Request: req,
		})
	}

	return ImportedCollection{
		Name:     "Imported HAR Archive",
		Format:   "har_1_2",
		BaseURL:  baseURL,
		Requests: reqs,
	}, nil
}

// ExportHAR formats requests as a secret-redacted HAR 1.2 JSON archive.
// Sensitive headers, cookies, auth tokens, and detected secret patterns are redacted.
func ExportHAR(colName string, reqs []ImportedRequest, redact func(string) string) (string, error) {
	entries := make([]HAREntry, 0, len(reqs))
	now := time.Now().UTC().Format(time.RFC3339)

	for _, item := range reqs {
		req := item.Request
		method := strings.ToUpper(strings.TrimSpace(req.Method))
		if method == "" {
			method = "GET"
		}
		safeURL := redactHARURL(req.URL, redact)

		hKeys := make([]string, 0, len(req.Headers))
		for k := range req.Headers {
			if strings.TrimSpace(k) != "" {
				hKeys = append(hKeys, k)
			}
		}
		sort.Strings(hKeys)
		harHeaders := make([]HARNameValue, 0, len(hKeys))
		mimeType := ""
		for _, k := range hKeys {
			val := req.Headers[k]
			if isSensitiveHARHeader(k) {
				val = "[REDACTED]"
			} else {
				val = applyRedact(redact, val)
			}
			if strings.EqualFold(k, "Content-Type") {
				mimeType = val
			}
			harHeaders = append(harHeaders, HARNameValue{Name: k, Value: val})
		}

		qParams := make([]HARNameValue, 0)
		if u, err := url.Parse(safeURL); err == nil {
			q := u.Query()
			qk := make([]string, 0, len(q))
			for k := range q {
				qk = append(qk, k)
			}
			sort.Strings(qk)
			for _, k := range qk {
				for _, v := range q[k] {
					if IsSecretVarName(k) {
						v = "[REDACTED]"
					}
					qParams = append(qParams, HARNameValue{Name: k, Value: applyRedact(redact, v)})
				}
			}
		}

		var postData *HARPostData
		bodySize := 0
		if len(req.Multipart) > 0 {
			mKeys := make([]string, 0, len(req.Multipart))
			for k := range req.Multipart {
				mKeys = append(mKeys, k)
			}
			sort.Strings(mKeys)
			params := make([]HARParam, 0, len(mKeys))
			for _, k := range mKeys {
				v := req.Multipart[k]
				if IsSecretVarName(k) {
					v = "[REDACTED]"
				} else if strings.HasPrefix(strings.TrimSpace(v), "@") {
					base := sanitizeHARFileName(strings.TrimPrefix(strings.TrimSpace(v), "@"))
					if base != "" {
						v = "@" + applyRedact(redact, base)
					} else {
						v = "@file"
					}
				} else {
					v = applyRedact(redact, v)
				}
				params = append(params, HARParam{Name: k, Value: v})
			}
			postData = &HARPostData{
				MimeType: "multipart/form-data",
				Params:   params,
			}
		} else if req.Body != "" {
			redactedBody := applyRedact(redact, req.Body)
			bodySize = len(redactedBody)
			if mimeType == "" {
				mimeType = "application/octet-stream"
			}
			postData = &HARPostData{
				MimeType: mimeType,
				Text:     redactedBody,
			}
		}

		comment := strings.TrimSpace(item.Name)
		if f := strings.TrimSpace(item.Folder); f != "" {
			if comment != "" {
				comment = f + " / " + comment
			} else {
				comment = f
			}
		}

		entries = append(entries, HAREntry{
			StartedDateTime: now,
			Time:            0,
			Comment:         comment,
			Request: HARRequest{
				Method:      method,
				URL:         safeURL,
				HTTPVersion: "HTTP/1.1",
				Cookies:     []HARNameValue{},
				Headers:     harHeaders,
				QueryString: qParams,
				PostData:    postData,
				HeadersSize: -1,
				BodySize:    bodySize,
			},
			Response: HARResponse{
				Status:      0,
				StatusText:  "",
				HTTPVersion: "HTTP/1.1",
				Cookies:     []HARNameValue{},
				Headers:     []HARNameValue{},
				Content:     HARContent{Size: 0, MimeType: ""},
				RedirectURL: "",
				HeadersSize: -1,
				BodySize:    0,
			},
		})
	}

	archive := HARArchive{
		Log: HARLog{
			Version: harVersion,
			Creator: HARCreator{
				Name:    harCreatorName,
				Version: getHARCreatorVersion(),
			},
			Entries: entries,
		},
	}
	b, err := json.MarshalIndent(archive, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal HAR 1.2: %w", err)
	}
	return string(b), nil
}
