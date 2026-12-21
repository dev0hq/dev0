package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/netguard"
)

const (
	// MaxPluginQueryBytes caps a plugin db.query payload at 64 KiB.
	MaxPluginQueryBytes = 64 << 10
	// MaxLoopbackBodyBytes caps proxied loopback HTTP request/response bodies at 1 MiB.
	MaxLoopbackBodyBytes = 1 << 20
	// MaxPanelCards caps cards returned by a plugin ui.panel schema.
	MaxPanelCards = 24
	// MaxPanelTables caps tables returned by a plugin ui.panel schema.
	MaxPanelTables = 12
	// MaxPanelColumns caps columns per table in a plugin ui.panel schema.
	MaxPanelColumns = 16
	// MaxPanelRows caps rows per table in a plugin ui.panel schema.
	MaxPanelRows = 200
	// MaxPanelActions caps actions returned by a plugin ui.panel schema.
	MaxPanelActions = 12
	// MaxPanelTextBytes caps individual string values in a plugin ui.panel schema.
	MaxPanelTextBytes = 256
	// MaxLoopbackHeaders caps response headers returned from a proxied loopback HTTP request.
	MaxLoopbackHeaders = 32

	loopbackHTTPTimeout      = 10 * time.Second
	loopbackHTTPMaxRedirects = 3
)

var (
	allowedCardTones = map[string]struct{}{
		"":      {},
		"ok":    {},
		"warn":  {},
		"err":   {},
		"muted": {},
	}
	allowedActionTones = map[string]struct{}{
		"":        {},
		"primary": {},
		"danger":  {},
	}
	blockedNoSQLSafeModeKeys = map[string]string{
		"drop":              "drop",
		"dropdatabase":      "dropDatabase",
		"dropindexes":       "dropIndexes",
		"dropcollection":    "dropCollection",
		"delete":            "delete",
		"deleteone":         "deleteOne",
		"deletemany":        "deleteMany",
		"remove":            "remove",
		"update":            "update",
		"updateone":         "updateOne",
		"updatemany":        "updateMany",
		"replaceone":        "replaceOne",
		"insert":            "insert",
		"insertone":         "insertOne",
		"insertmany":        "insertMany",
		"save":              "save",
		"bulkwrite":         "bulkWrite",
		"findandmodify":     "findAndModify",
		"findoneanddelete":  "findOneAndDelete",
		"findoneandupdate":  "findOneAndUpdate",
		"findoneandreplace": "findOneAndReplace",
		"createcollection":  "createCollection",
		"createindexes":     "createIndexes",
		"renamecollection":  "renameCollection",
		"eval":              "eval",
		"shutdown":          "shutdown",
		"$out":              "$out",
		"$merge":            "$merge",
	}
	nosqlOpEnvelopeKeys = map[string]struct{}{
		"op":        {},
		"operation": {},
		"command":   {},
		"action":    {},
		"method":    {},
	}
	nosqlShellMutationRe = regexp.MustCompile(`(?i)\.(drop|dropDatabase|dropIndexes|dropCollection|delete|deleteOne|deleteMany|remove|update|updateOne|updateMany|replaceOne|insert|insertOne|insertMany|save|bulkWrite|findAndModify|findOneAndDelete|findOneAndUpdate|findOneAndReplace|createCollection|createIndexes|renameCollection)\s*\(`)
)

// PanelCard describes a strictly typed metric/status card rendered without raw HTML.
type PanelCard struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"`
	Hint  string `json:"hint,omitempty"`
}

// PanelTable describes a strictly typed tabular dataset rendered without raw HTML.
type PanelTable struct {
	ID      string     `json:"id"`
	Title   string     `json:"title,omitempty"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
}

// PanelAction describes a safe RPC action button bound to a plugin method name.
type PanelAction struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Method string `json:"method"`
	Tone   string `json:"tone,omitempty"`
}

// PluginPanelSchema is the strictly typed UI schema returned by ui:panel plugins (zero raw HTML).
type PluginPanelSchema struct {
	Title   string        `json:"title"`
	Cards   []PanelCard   `json:"cards,omitempty"`
	Tables  []PanelTable  `json:"tables,omitempty"`
	Actions []PanelAction `json:"actions,omitempty"`
}

// LoopbackHTTPResponse captures a bounded response from a loopback-only proxied HTTP call.
type LoopbackHTTPResponse struct {
	StatusCode int               `json:"statusCode"`
	Headers    map[string]string `json:"headers,omitempty"`
	Body       string            `json:"body"`
	Truncated  bool              `json:"truncated,omitempty"`
}

// ParseAndValidatePanelSchema strictly decodes a plugin ui.panel response, rejecting unknown fields
// (such as raw HTML) and enforcing item and text bounds.
func ParseAndValidatePanelSchema(raw json.RawMessage) (PluginPanelSchema, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return PluginPanelSchema{}, fmt.Errorf("panel schema is empty")
	}
	var s PluginPanelSchema
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return PluginPanelSchema{}, fmt.Errorf("decode panel schema: %w", err)
	}
	if err := ensureEOF(dec); err != nil {
		return PluginPanelSchema{}, fmt.Errorf("decode panel schema: %w", err)
	}
	if err := ValidatePanelSchema(s); err != nil {
		return PluginPanelSchema{}, err
	}
	return s, nil
}

// ValidatePanelSchema enforces bounds, safe identifiers, tone allowlists, and column alignment.
func ValidatePanelSchema(s PluginPanelSchema) error {
	if err := validatePanelText("title", s.Title, true); err != nil {
		return err
	}
	if len(s.Cards) > MaxPanelCards {
		return fmt.Errorf("panel schema exceeds max cards (%d)", MaxPanelCards)
	}
	if len(s.Tables) > MaxPanelTables {
		return fmt.Errorf("panel schema exceeds max tables (%d)", MaxPanelTables)
	}
	if len(s.Actions) > MaxPanelActions {
		return fmt.Errorf("panel schema exceeds max actions (%d)", MaxPanelActions)
	}

	seenCards := make(map[string]struct{}, len(s.Cards))
	for _, c := range s.Cards {
		if err := ValidateID(c.ID); err != nil {
			return fmt.Errorf("panel card id: %w", err)
		}
		if _, dup := seenCards[c.ID]; dup {
			return fmt.Errorf("duplicate panel card id %q", c.ID)
		}
		seenCards[c.ID] = struct{}{}
		if err := validatePanelText("card label", c.Label, true); err != nil {
			return err
		}
		if err := validatePanelText("card value", c.Value, false); err != nil {
			return err
		}
		if err := validatePanelText("card hint", c.Hint, false); err != nil {
			return err
		}
		if _, ok := allowedCardTones[c.Tone]; !ok {
			return fmt.Errorf("panel card %q has unsupported tone %q", c.ID, c.Tone)
		}
	}

	seenTables := make(map[string]struct{}, len(s.Tables))
	for _, tbl := range s.Tables {
		if err := ValidateID(tbl.ID); err != nil {
			return fmt.Errorf("panel table id: %w", err)
		}
		if _, dup := seenTables[tbl.ID]; dup {
			return fmt.Errorf("duplicate panel table id %q", tbl.ID)
		}
		seenTables[tbl.ID] = struct{}{}
		if err := validatePanelText("table title", tbl.Title, false); err != nil {
			return err
		}
		if len(tbl.Columns) == 0 || len(tbl.Columns) > MaxPanelColumns {
			return fmt.Errorf("panel table %q must declare 1..%d columns", tbl.ID, MaxPanelColumns)
		}
		for _, col := range tbl.Columns {
			if err := validatePanelText("table column", col, true); err != nil {
				return err
			}
		}
		if len(tbl.Rows) > MaxPanelRows {
			return fmt.Errorf("panel table %q exceeds max rows (%d)", tbl.ID, MaxPanelRows)
		}
		for rIdx, row := range tbl.Rows {
			if len(row) != len(tbl.Columns) {
				return fmt.Errorf("panel table %q row %d has %d cells, expected %d", tbl.ID, rIdx, len(row), len(tbl.Columns))
			}
			for _, cell := range row {
				if err := validatePanelText("table cell", cell, false); err != nil {
					return err
				}
			}
		}
	}

	seenActions := make(map[string]struct{}, len(s.Actions))
	for _, a := range s.Actions {
		if err := ValidateID(a.ID); err != nil {
			return fmt.Errorf("panel action id: %w", err)
		}
		if _, dup := seenActions[a.ID]; dup {
			return fmt.Errorf("duplicate panel action id %q", a.ID)
		}
		seenActions[a.ID] = struct{}{}
		if err := validatePanelText("action label", a.Label, true); err != nil {
			return err
		}
		if err := validatePanelText("action method", a.Method, true); err != nil {
			return err
		}
		if _, ok := allowedActionTones[a.Tone]; !ok {
			return fmt.Errorf("panel action %q has unsupported tone %q", a.ID, a.Tone)
		}
	}
	return nil
}

func validatePanelText(field, val string, required bool) error {
	if required && strings.TrimSpace(val) == "" {
		return fmt.Errorf("panel %s is required", field)
	}
	if len(val) > MaxPanelTextBytes {
		return fmt.Errorf("panel %s exceeds %d byte limit", field, MaxPanelTextBytes)
	}
	if hasControlChars(val) {
		return fmt.Errorf("panel %s must not contain control characters", field)
	}
	return nil
}

// CheckPluginDBQueryNoSQL rejects mutating/destructive MongoDB/NoSQL operations when safeMode is enabled.
func CheckPluginDBQueryNoSQL(query string, safeMode bool) error {
	if !safeMode {
		return nil
	}
	trimmed := strings.TrimSpace(query)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '{' || trimmed[0] == '[' {
		var payload any
		if err := json.Unmarshal([]byte(trimmed), &payload); err == nil {
			if badKey := findBlockedNoSQLKey(payload); badKey != "" {
				return fmt.Errorf("blocked by Safe Mode: mutating NoSQL command %q requires disabling Safe Mode", badKey)
			}
			return nil
		}
	}
	if m := nosqlShellMutationRe.FindStringSubmatch(trimmed); len(m) >= 2 {
		return fmt.Errorf("blocked by Safe Mode: mutating NoSQL command %q requires disabling Safe Mode", m[1])
	}
	return nil
}

func findBlockedNoSQLKey(v any) string {
	switch cur := v.(type) {
	case map[string]any:
		for k, val := range cur {
			normKey := strings.ToLower(strings.TrimSpace(k))
			if canonical, blocked := blockedNoSQLSafeModeKeys[normKey]; blocked {
				return canonical
			}
			if _, isOpKey := nosqlOpEnvelopeKeys[normKey]; isOpKey {
				if opName, ok := val.(string); ok {
					if canonical, blocked := blockedNoSQLSafeModeKeys[strings.ToLower(strings.TrimSpace(opName))]; blocked {
						return canonical
					}
				}
			}
			if found := findBlockedNoSQLKey(val); found != "" {
				return found
			}
		}
	case []any:
		for _, item := range cur {
			if found := findBlockedNoSQLKey(item); found != "" {
				return found
			}
		}
	}
	return ""
}

// DoLoopbackHTTP executes a strictly loopback-only HTTP request with bounded body sizes
// and redirect validation. Non-loopback hosts are rejected before dialing.
func DoLoopbackHTTP(ctx context.Context, method, rawURL, body string) (LoopbackHTTPResponse, error) {
	upperMethod := strings.ToUpper(strings.TrimSpace(method))
	if _, ok := allowedHTTPMethods[upperMethod]; !ok {
		return LoopbackHTTPResponse{}, fmt.Errorf("unsupported http method %q", method)
	}
	if len(body) > MaxLoopbackBodyBytes {
		return LoopbackHTTPResponse{}, fmt.Errorf("request body exceeds %d byte limit", MaxLoopbackBodyBytes)
	}
	u, err := validateLoopbackURL(rawURL)
	if err != nil {
		return LoopbackHTTPResponse{}, err
	}

	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, loopbackHTTPTimeout)
		defer cancel()
	}

	client := &http.Client{
		Transport: &http.Transport{
			DialContext: netguard.NewDialContext(5*time.Second, 15*time.Second, true),
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= loopbackHTTPMaxRedirects {
				return fmt.Errorf("too many loopback redirects")
			}
			if _, err := validateLoopbackURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}

	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, upperMethod, u.String(), bodyReader)
	if err != nil {
		return LoopbackHTTPResponse{}, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return LoopbackHTTPResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxLoopbackBodyBytes+1))
	if err != nil {
		return LoopbackHTTPResponse{}, err
	}
	truncated := len(data) > MaxLoopbackBodyBytes
	if truncated {
		data = data[:MaxLoopbackBodyBytes]
	}

	headers := make(map[string]string)
	count := 0
	for k, vals := range resp.Header {
		if count >= MaxLoopbackHeaders {
			break
		}
		lk := strings.ToLower(k)
		if lk == "set-cookie" || lk == "authorization" {
			continue
		}
		headers[k] = strings.Join(vals, ", ")
		count++
	}

	return LoopbackHTTPResponse{
		StatusCode: resp.StatusCode,
		Headers:    headers,
		Body:       string(data),
		Truncated:  truncated,
	}, nil
}

func validateLoopbackURL(rawURL string) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || hasControlChars(trimmed) {
		return nil, fmt.Errorf("invalid or empty loopback URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("parse loopback URL: %w", err)
	}
	if u.User != nil {
		return nil, fmt.Errorf("loopback URL must not contain credentials")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("loopback URL scheme %q is not allowed", u.Scheme)
	}
	host := u.Hostname()
	if !netguard.IsLoopbackHost(host) {
		return nil, fmt.Errorf("refusing non-loopback HTTP target %q (only localhost, 127.0.0.1, ::1 allowed)", host)
	}
	return u, nil
}
