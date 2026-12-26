package logs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	// PluginLogParserTimeout caps a single external log-parser invocation (fail-closed).
	PluginLogParserTimeout = 500 * time.Millisecond
	// PluginLogParserMaxLines caps lines passed to or accepted from an external log parser per call.
	PluginLogParserMaxLines = 500
	// PluginLogParserMaxLineBytes caps each line passed to an external log parser.
	PluginLogParserMaxLineBytes = 16 << 10
	// PluginLogParserMaxTotalBytes caps total input bytes sent to an external log parser per call.
	PluginLogParserMaxTotalBytes = 1 << 20
)

// PluginLogParserFunc parses bounded raw log lines via an external parser (e.g. a Tier B v5 plugin).
type PluginLogParserFunc func(ctx context.Context, source string, lines []string) ([]Entry, error)

var (
	pluginLogParsersMu sync.RWMutex
	pluginLogParsers   = make(map[string]PluginLogParserFunc)
)

// RegisterPluginLogParser registers or replaces a bounded external log parser by name.
func RegisterPluginLogParser(name string, fn PluginLogParserFunc) error {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return errors.New("plugin log parser name is required")
	}
	if fn == nil {
		return errors.New("plugin log parser function is required")
	}
	pluginLogParsersMu.Lock()
	pluginLogParsers[clean] = fn
	pluginLogParsersMu.Unlock()
	return nil
}

// UnregisterPluginLogParser removes a previously registered external log parser.
func UnregisterPluginLogParser(name string) {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return
	}
	pluginLogParsersMu.Lock()
	delete(pluginLogParsers, clean)
	pluginLogParsersMu.Unlock()
}

// RegisteredPluginLogParsers returns sorted names of registered external log parsers.
func RegisteredPluginLogParsers() []string {
	pluginLogParsersMu.RLock()
	out := make([]string, 0, len(pluginLogParsers))
	for k := range pluginLogParsers {
		out = append(out, k)
	}
	pluginLogParsersMu.RUnlock()
	sort.Strings(out)
	return out
}

// ParseLinesWithPlugin invokes a registered external log parser with fail-closed timeout,
// input/output bounds, truncation, and secret redaction.
func ParseLinesWithPlugin(ctx context.Context, name, source string, lines []string) ([]Entry, error) {
	clean := strings.TrimSpace(name)
	pluginLogParsersMu.RLock()
	fn, ok := pluginLogParsers[clean]
	pluginLogParsersMu.RUnlock()
	if !ok || fn == nil {
		return nil, fmt.Errorf("plugin log parser %q is not registered", clean)
	}
	return ParseLinesWithPluginFunc(ctx, source, lines, fn)
}

// ParseLinesWithPluginFunc executes fn under a strict timeout and enforces input/output caps
// and redaction so a hanging or oversized plugin parser can never block or OOM the host.
func ParseLinesWithPluginFunc(ctx context.Context, source string, lines []string, fn PluginLogParserFunc) ([]Entry, error) {
	if fn == nil {
		return nil, errors.New("plugin log parser function is required")
	}
	if len(lines) == 0 {
		return []Entry{}, nil
	}
	if len(lines) > PluginLogParserMaxLines {
		return nil, fmt.Errorf("plugin log parser input exceeds %d line cap", PluginLogParserMaxLines)
	}
	bounded := make([]string, len(lines))
	totalBytes := 0
	for i, line := range lines {
		if len(line) > PluginLogParserMaxLineBytes {
			return nil, fmt.Errorf("plugin log parser line %d exceeds %d byte cap", i, PluginLogParserMaxLineBytes)
		}
		totalBytes += len(line)
		if totalBytes > PluginLogParserMaxTotalBytes {
			return nil, fmt.Errorf("plugin log parser input exceeds %d byte total cap", PluginLogParserMaxTotalBytes)
		}
		bounded[i] = line
	}

	if ctx == nil {
		ctx = context.Background()
	}
	callCtx, cancel := context.WithTimeout(ctx, PluginLogParserTimeout)
	defer cancel()

	type parseResult struct {
		entries []Entry
		err     error
	}
	resCh := make(chan parseResult, 1)
	go func() {
		entries, err := fn(callCtx, source, bounded)
		resCh <- parseResult{entries: entries, err: err}
	}()

	var res parseResult
	select {
	case <-callCtx.Done():
		return nil, fmt.Errorf("plugin log parser timed out or cancelled: %w", callCtx.Err())
	case res = <-resCh:
	}
	if res.err != nil {
		return nil, res.err
	}
	maxOut := min(len(bounded), PluginLogParserMaxLines)
	if len(res.entries) > maxOut {
		return nil, fmt.Errorf("plugin log parser returned %d entries (cap %d)", len(res.entries), maxOut)
	}

	now := time.Now()
	out := make([]Entry, len(res.entries))
	for i, e := range res.entries {
		msg := store.Redact(truncateLogString(e.Message, maxLogMessageBytes))
		raw := e.Raw
		if raw == "" {
			raw = msg
		} else {
			raw = store.Redact(truncateLogString(raw, maxLogMessageBytes))
		}
		details := ""
		if e.Details != "" {
			details = store.Redact(truncateLogString(e.Details, maxStackDetailsBytes))
		}
		ts := strings.TrimSpace(e.TS)
		if ts == "" {
			ts = now.Format("15:04:05")
		}
		tsMilli := e.TSUnixMilli
		if tsMilli <= 0 {
			tsMilli = parseTimestampUnixMilli(ts)
		}
		if tsMilli <= 0 {
			tsMilli = now.UnixMilli()
		}
		var fields map[string]string
		if len(e.Fields) > 0 {
			fields = make(map[string]string, min(len(e.Fields), 32))
			for k, v := range e.Fields {
				if len(fields) >= 32 {
					break
				}
				rk := store.Redact(k)
				rv := store.Redact(v)
				if sensitiveJSONKeyRe.MatchString(k) {
					rv = "[REDACTED]"
				}
				if len(rv) > maxFieldValueLen {
					rv = rv[:maxFieldValueLen] + "…"
				}
				fields[rk] = rv
			}
		}
		out[i] = Entry{
			ID:          int64(i + 1),
			TS:          ts,
			TSUnixMilli: tsMilli,
			Source:      source,
			Level:       normalizeLevel(e.Level),
			Message:     msg,
			Raw:         raw,
			Details:     details,
			Fields:      fields,
		}
	}
	return out, nil
}

var (
	// Matches Monolog / Symfony lines such as:
	// [2026-12-21T14:22:03.123456+00:00] app.ERROR: Message text {"user_id":42} []
	// [2026-12-21 14:22:03] security.WARNING: Auth failed {"ip":"127.0.0.1"} {"req":"abc"}
	symfonyRe = regexp.MustCompile(`^\[(\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?)\]\s+([A-Za-z0-9_.-]+)\.([A-Z]+):\s*(.*)$`)
)

// isCaddyJSON reports whether a decoded JSON log object looks like a Caddy (Zap) log entry.
func isCaddyJSON(obj map[string]any) bool {
	if obj == nil {
		return false
	}
	logger, hasLogger := obj["logger"].(string)
	if !hasLogger || strings.TrimSpace(logger) == "" {
		return false
	}
	if _, hasReq := obj["request"].(map[string]any); hasReq {
		return true
	}
	if _, hasTS := obj["ts"]; hasTS {
		low := strings.ToLower(logger)
		if strings.HasPrefix(low, "http.") ||
			strings.HasPrefix(low, "tls.") ||
			strings.HasPrefix(low, "admin") ||
			strings.HasPrefix(low, "caddy") ||
			strings.HasPrefix(low, "pki") {
			return true
		}
		if _, hasStatus := obj["status"]; hasStatus {
			return true
		}
	}
	return false
}

// parseCaddy parses Caddy's structured JSON access and runtime logs (Zap format).
// Non-JSON lines fall back safely to parsePlain.
func parseCaddy(source, raw string) Entry {
	trimmed := strings.TrimSpace(raw)
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return parsePlain(source, raw)
	}
	redactedObj, _ := redactJSONValue(obj, 0).(map[string]any)
	return buildCaddyEntry(source, trimmed, redactedObj)
}

func buildCaddyEntry(source, trimmed string, obj map[string]any) Entry {
	var clean string
	if compact, err := json.Marshal(obj); err == nil {
		clean = string(compact)
	} else {
		clean = store.Redact(trimmed)
	}

	lvl := "info"
	if v, ok := obj["level"].(string); ok {
		lvl = normalizeLevel(v)
	}
	logger, _ := obj["logger"].(string)
	rawMsg, _ := obj["msg"].(string)
	errText, _ := obj["error"].(string)

	fields := extractJSONScalarFields(obj, 8)
	if fields == nil {
		fields = make(map[string]string, 8)
	}
	if logger != "" {
		fields["logger"] = truncateField(logger)
	}

	var method, uri, host string
	if req, ok := obj["request"].(map[string]any); ok {
		if m, ok := req["method"].(string); ok && m != "" {
			method = m
			fields["method"] = truncateField(m)
		}
		if u, ok := req["uri"].(string); ok && u != "" {
			uri = u
			fields["uri"] = truncateField(u)
		}
		if h, ok := req["host"].(string); ok && h != "" {
			host = h
			fields["host"] = truncateField(h)
		}
		if ip, ok := req["remote_ip"].(string); ok && ip != "" {
			fields["remote_ip"] = truncateField(ip)
		}
	}

	statusCode := 0
	if st, ok := obj["status"].(float64); ok && st > 0 {
		statusCode = int(st)
		fields["status"] = strconv.Itoa(statusCode)
		if lvl == "info" {
			if statusCode >= 500 {
				lvl = "err"
			} else if statusCode >= 400 {
				lvl = "warn"
			}
		}
	}

	durLabel := ""
	if dur, ok := obj["duration"].(float64); ok && dur >= 0 {
		durLabel = formatCaddyDuration(dur)
		fields["duration"] = durLabel
	}

	msg := formatCaddyMessage(logger, rawMsg, errText, method, uri, host, statusCode, durLabel, clean)

	details := ""
	if len(clean) <= maxJSONPrettyBytes && jsonDepthWithin([]byte(clean), maxJSONPrettyDepth) {
		if pretty, err := json.MarshalIndent(obj, "", "  "); err == nil {
			details = string(pretty)
		}
	}
	ts, tsMilli := extractJSONTimestamp(obj)
	if len(fields) == 0 {
		fields = nil
	}
	return Entry{
		TS:          ts,
		TSUnixMilli: tsMilli,
		Source:      source,
		Level:       lvl,
		Message:     msg,
		Raw:         clean,
		Details:     details,
		Fields:      fields,
	}
}

func formatCaddyDuration(sec float64) string {
	ms := sec * 1000
	if ms >= 1000 {
		return fmt.Sprintf("%.2fs", sec)
	}
	if ms >= 10 {
		return fmt.Sprintf("%.1fms", ms)
	}
	return fmt.Sprintf("%.2fms", ms)
}

func formatCaddyMessage(logger, rawMsg, errText, method, uri, host string, status int, durLabel, fallback string) string {
	if method != "" && uri != "" {
		var b strings.Builder
		b.WriteString(method)
		b.WriteByte(' ')
		if host != "" {
			b.WriteString(host)
		}
		b.WriteString(uri)
		if status > 0 {
			fmt.Fprintf(&b, " -> %d", status)
		}
		if durLabel != "" {
			fmt.Fprintf(&b, " (%s)", durLabel)
		}
		if errText != "" {
			b.WriteString(" — ")
			b.WriteString(errText)
		}
		return b.String()
	}
	if rawMsg != "" {
		if logger != "" && errText != "" {
			return fmt.Sprintf("[%s] %s: %s", logger, rawMsg, errText)
		}
		if logger != "" {
			return fmt.Sprintf("[%s] %s", logger, rawMsg)
		}
		if errText != "" {
			return fmt.Sprintf("%s: %s", rawMsg, errText)
		}
		return rawMsg
	}
	return fallback
}

func truncateField(v string) string {
	redacted := store.Redact(v)
	if len(redacted) > maxFieldValueLen {
		return redacted[:maxFieldValueLen] + "…"
	}
	return redacted
}

// isSymfonyMonolog distinguishes Symfony/Monolog lines from plain Laravel lines in auto mode.
func isSymfonyMonolog(trimmed string) bool {
	if !symfonyRe.MatchString(trimmed) {
		return false
	}
	// ISO-8601 fractional/timezone timestamp or trailing Monolog extra/context bracket.
	if strings.HasSuffix(trimmed, " []") || strings.HasSuffix(trimmed, " {}") {
		return true
	}
	closeIdx := strings.IndexByte(trimmed, ']')
	if closeIdx > 1 {
		tsPart := trimmed[1:closeIdx]
		if strings.ContainsAny(tsPart, "TZ+") || strings.Contains(tsPart, ".") {
			return true
		}
	}
	return false
}

// parseSymfony parses Symfony / Monolog structured log lines:
// `[timestamp] channel.LEVEL: message {context_json} [extra_json]`
func parseSymfony(source, raw string) Entry {
	trimmed := strings.TrimRight(raw, "\r\n")
	m := symfonyRe.FindStringSubmatch(trimmed)
	if len(m) != 5 {
		return parsePlain(source, raw)
	}
	ts := m[1]
	channel := strings.TrimSpace(m[2])
	level := normalizeLevel(m[3])
	body := strings.TrimSpace(m[4])

	msg, ctxObj, extraVal := splitMonologTrailingJSON(body)
	cleanMsg := store.Redact(msg)
	cleanRaw := store.Redact(trimmed)

	fields := make(map[string]string, 8)
	if channel != "" {
		fields["channel"] = truncateField(channel)
	}

	details := ""
	detailPayload := make(map[string]any, 2)
	if ctxObj != nil {
		redactedCtx, _ := redactJSONValue(ctxObj, 0).(map[string]any)
		for k, v := range extractJSONScalarFields(redactedCtx, 10) {
			if _, exists := fields[k]; !exists {
				fields[k] = v
			}
		}
		if len(redactedCtx) > 0 {
			detailPayload["context"] = redactedCtx
		}
	}
	if extraVal != nil {
		redactedExtra := redactJSONValue(extraVal, 0)
		switch ex := redactedExtra.(type) {
		case map[string]any:
			if len(ex) > 0 {
				detailPayload["extra"] = ex
				for k, v := range extractJSONScalarFields(ex, 4) {
					if _, exists := fields[k]; !exists {
						fields[k] = v
					}
				}
			}
		case []any:
			if len(ex) > 0 {
				detailPayload["extra"] = ex
			}
		}
	}
	if len(detailPayload) > 0 {
		if encoded, err := json.Marshal(detailPayload); err == nil &&
			len(encoded) <= maxJSONPrettyBytes &&
			jsonDepthWithin(encoded, maxJSONPrettyDepth) {
			if pretty, err := json.MarshalIndent(detailPayload, "", "  "); err == nil {
				details = string(pretty)
			}
		}
	}

	if cleanMsg == "" {
		cleanMsg = cleanRaw
	}
	if len(fields) == 0 {
		fields = nil
	}

	return Entry{
		TS:          ts,
		TSUnixMilli: parseTimestampUnixMilli(ts),
		Source:      source,
		Level:       level,
		Message:     cleanMsg,
		Raw:         cleanRaw,
		Details:     details,
		Fields:      fields,
	}
}

// splitMonologTrailingJSON strips up to two trailing JSON values (extra, then context)
// appended by Monolog's LineFormatter.
func splitMonologTrailingJSON(body string) (string, map[string]any, any) {
	rest, tail1, ok1 := peelTrailingJSON(body)
	if !ok1 {
		return body, nil, nil
	}
	rest2, tail2, ok2 := peelTrailingJSON(rest)
	if ok2 {
		if ctxMap, ok := tail2.(map[string]any); ok {
			return rest2, ctxMap, tail1
		}
		// Both were arrays (e.g. `[] []`) — treat as empty context/extra.
		return rest2, nil, tail1
	}
	if ctxMap, ok := tail1.(map[string]any); ok {
		return rest, ctxMap, nil
	}
	return rest, nil, tail1
}

// peelTrailingJSON extracts a balanced JSON object or array at the end of s,
// preceded by whitespace.
func peelTrailingJSON(s string) (string, any, bool) {
	trimmed := strings.TrimRight(s, " \t")
	if len(trimmed) < 2 {
		return s, nil, false
	}
	closeCh := trimmed[len(trimmed)-1]
	var openCh byte
	switch closeCh {
	case '}':
		openCh = '{'
	case ']':
		openCh = '['
	default:
		return s, nil, false
	}

	depth := 0
	inString := false
	start := -1
	for i := len(trimmed) - 1; i >= 0; i-- {
		ch := trimmed[i]
		if ch == '"' {
			// Count preceding backslashes to distinguish escaped quotes.
			bs := 0
			for j := i - 1; j >= 0 && trimmed[j] == '\\'; j-- {
				bs++
			}
			if bs%2 == 0 {
				inString = !inString
			}
			continue
		}
		if inString {
			continue
		}
		if ch == closeCh {
			depth++
		} else if ch == openCh {
			depth--
			if depth == 0 {
				start = i
				break
			}
		}
	}
	if start < 0 {
		return s, nil, false
	}
	// Must be separated from preceding text by whitespace (or start of string).
	if start > 0 && trimmed[start-1] != ' ' && trimmed[start-1] != '\t' {
		return s, nil, false
	}
	candidate := trimmed[start:]
	var parsed any
	if err := json.Unmarshal([]byte(candidate), &parsed); err != nil {
		return s, nil, false
	}
	prefix := strings.TrimRight(trimmed[:start], " \t")
	return prefix, parsed, true
}
