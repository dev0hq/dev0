package logs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/registry"
	"github.com/dev0hq/dev0/internal/store"
)

const (
	maxLogMessageBytes   = 16 << 10 // 16 KiB per ring-buffer message
	maxJSONPrettyBytes   = 64 << 10 // skip pretty-printing above 64 KiB
	maxJSONPrettyDepth   = 32
	maxStackDetailsBytes = 32 << 10 // 32 KiB folded stack trace cap
	maxTailLines         = 2000
	tailChunkSize        = 64 << 10
	maxTailReadBytes     = 16 << 20 // 16 MiB safety cap for newline-less files
	maxSearchRegexBytes  = 256
)

func truncateLogString(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "... [truncated]"
}

func jsonDepthWithin(data []byte, maxDepth int) bool {
	depth := 0
	inString := false
	escaped := false
	for _, b := range data {
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if b == '\\' {
				escaped = true
				continue
			}
			if b == '"' {
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
		case '{', '[':
			depth++
			if depth > maxDepth {
				return false
			}
		case '}', ']':
			if depth > 0 {
				depth--
			}
		}
	}
	return true
}

// Entry is a parsed log line displayed in the unified Log Viewer and docked drawer.
type Entry struct {
	ID          int64             `json:"id"`
	TS          string            `json:"ts"`
	TSUnixMilli int64             `json:"tsUnixMilli,omitempty"`
	Source      string            `json:"source"`
	Level       string            `json:"level"` // info, ok, warn, err, debug
	Message     string            `json:"message"`
	Raw         string            `json:"raw"`
	Details     string            `json:"details,omitempty"` // folded stack trace or pretty JSON
	Fields      map[string]string `json:"fields,omitempty"`
	Fingerprint string            `json:"fingerprint,omitempty"`
}

// Parser converts a raw log line into a structured Entry.
type Parser func(source, raw string) Entry

var (
	parsers    = registry.New[Parser]()
	laravelRe  = regexp.MustCompile(`^\[(\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}:\d{2})\]\s+[^.]+\.([A-Z]+):\s*(.*)$`)
	nginxErrRe = regexp.MustCompile(`^(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}) \[([a-z]+)\]`)
)

func init() {
	_ = parsers.Register("plain", parsePlain)
	_ = parsers.Register("json", parseJSON)
	_ = parsers.Register("laravel", parseLaravel)
	_ = parsers.Register("symfony", parseSymfony)
	_ = parsers.Register("nginx", parseNginx)
	_ = parsers.Register("caddy", parseCaddy)
	_ = parsers.Register("auto", parseAuto)
}

// RegisterParser lets extensions add custom log formats (e.g., Symfony, Zap, Caddy).
func RegisterParser(name string, p Parser) error {
	return parsers.Register(name, p)
}

// RegisteredParsers returns names of all installed log parsers.
func RegisteredParsers() []string {
	return parsers.Keys()
}

var timestampLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02T15:04:05.999999999-0700",
	"2006-01-02T15:04:05-0700",
	"2006-01-02 15:04:05.999999999-07:00",
	"2006-01-02 15:04:05-07:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04:05",
	"2006/01/02 15:04:05",
}

func parseTimestampUnixMilli(raw string) int64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	for _, layout := range timestampLayouts {
		if parsed, err := time.Parse(layout, s); err == nil {
			return parsed.UnixMilli()
		}
	}
	return 0
}

func extractJSONTimestamp(obj map[string]any) (string, int64) {
	for _, key := range []string{"timestamp", "time", "ts", "@timestamp"} {
		val, ok := obj[key]
		if !ok || val == nil {
			continue
		}
		switch t := val.(type) {
		case string:
			trimmed := strings.TrimSpace(t)
			if trimmed == "" {
				continue
			}
			if ms := parseTimestampUnixMilli(trimmed); ms > 0 {
				return trimmed, ms
			}
		case float64:
			if t >= 1e12 && t < 1e15 {
				ms := int64(t)
				return time.UnixMilli(ms).UTC().Format("2006-01-02 15:04:05"), ms
			}
			if t >= 1e9 && t < 1e12 {
				ms := int64(t * 1000)
				return time.UnixMilli(ms).UTC().Format("2006-01-02 15:04:05"), ms
			}
		}
	}
	now := time.Now()
	return now.Format("15:04:05"), now.UnixMilli()
}

func parsePlain(source, raw string) Entry {
	clean := store.Redact(strings.TrimRight(raw, "\r\n"))
	level := "info"
	lower := strings.ToLower(clean)
	switch {
	case strings.Contains(lower, "error") || strings.Contains(lower, "fatal") || strings.Contains(lower, "exception"):
		level = "err"
	case strings.Contains(lower, "warn"):
		level = "warn"
	case strings.Contains(lower, "debug"):
		level = "debug"
	}
	now := time.Now()
	return Entry{
		TS:          now.Format("15:04:05"),
		TSUnixMilli: now.UnixMilli(),
		Source:      source,
		Level:       level,
		Message:     clean,
		Raw:         clean,
	}
}

var sensitiveJSONKeyRe = regexp.MustCompile(`(?i)(?:^|[_-])(?:password|passwd|pwd|pass|secret|token|api[_-]?key|access[_-]?token|refresh[_-]?token|client[_-]?secret|private[_-]?key|authorization|private-token|cookie|credential)(?:$|[_-])|(?:password|passwd|secret|token|api[_-]?key|private[_-]?key|authorization|private-token|cookie|credential)$`)

func redactJSONValue(v any, depth int) any {
	if depth > maxJSONPrettyDepth {
		switch x := v.(type) {
		case string:
			return store.Redact(x)
		case map[string]any, []any:
			return "[TRUNCATED]"
		default:
			return v
		}
	}
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			rk := store.Redact(k)
			if sensitiveJSONKeyRe.MatchString(k) {
				if _, isStr := val.(string); isStr {
					out[rk] = "[REDACTED]"
					continue
				}
			}
			out[rk] = redactJSONValue(val, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = redactJSONValue(item, depth+1)
		}
		return out
	case string:
		return store.Redact(x)
	default:
		return v
	}
}

func parseJSON(source, raw string) Entry {
	trimmed := strings.TrimSpace(raw)
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return parsePlain(source, raw)
	}
	// Redact after JSON decoding so \uXXXX-escaped keys or values cannot bypass regex redaction.
	redactedObj, _ := redactJSONValue(obj, 0).(map[string]any)
	var clean string
	if compact, err := json.Marshal(redactedObj); err == nil {
		clean = string(compact)
	} else {
		clean = store.Redact(trimmed)
	}
	lvl := "info"
	if v, ok := redactedObj["level"].(string); ok {
		lvl = normalizeLevel(v)
	}
	msg := clean
	if v, ok := redactedObj["msg"].(string); ok {
		msg = v
	} else if v, ok := redactedObj["message"].(string); ok {
		msg = v
	}
	details := ""
	if len(clean) <= maxJSONPrettyBytes && jsonDepthWithin([]byte(clean), maxJSONPrettyDepth) {
		if pretty, err := json.MarshalIndent(redactedObj, "", "  "); err == nil {
			details = string(pretty)
		}
	}
	fields := extractJSONScalarFields(redactedObj, 12)
	ts, tsMilli := extractJSONTimestamp(redactedObj)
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

func parseLaravel(source, raw string) Entry {
	clean := store.Redact(strings.TrimRight(raw, "\r\n"))
	m := laravelRe.FindStringSubmatch(clean)
	if len(m) != 4 {
		return parsePlain(source, raw)
	}
	return Entry{
		TS:          m[1],
		TSUnixMilli: parseTimestampUnixMilli(m[1]),
		Source:      source,
		Level:       normalizeLevel(m[2]),
		Message:     m[3],
		Raw:         clean,
	}
}

func parseNginx(source, raw string) Entry {
	clean := store.Redact(strings.TrimRight(raw, "\r\n"))
	m := nginxErrRe.FindStringSubmatch(clean)
	if len(m) != 3 {
		return parsePlain(source, raw)
	}
	return Entry{
		TS:          m[1],
		TSUnixMilli: parseTimestampUnixMilli(m[1]),
		Source:      source,
		Level:       normalizeLevel(m[2]),
		Message:     clean,
		Raw:         clean,
	}
}

func normalizeLevel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "err", "error", "crit", "critical", "alert", "emerg", "fatal":
		return "err"
	case "warn", "warning", "notice":
		return "warn"
	case "debug", "trace":
		return "debug"
	case "ok", "success":
		return "ok"
	default:
		return "info"
	}
}

// RingBuffer stores recent structured log entries in memory for instant filtering.
type RingBuffer struct {
	mu      sync.RWMutex
	maxSize int
	nextID  int64
	entries []Entry
	head    int
	count   int
	subSeq  int64
	subs    map[int64]func(Entry)
	subSnap []func(Entry)
}

func (r *RingBuffer) rebuildSubSnapLocked() {
	if len(r.subs) == 0 {
		r.subSnap = nil
		return
	}
	snap := make([]func(Entry), 0, len(r.subs))
	for _, fn := range r.subs {
		snap = append(snap, fn)
	}
	r.subSnap = snap
}

// NewRingBuffer creates a bounded in-memory log store.
func NewRingBuffer(maxSize int) *RingBuffer {
	if maxSize <= 0 {
		maxSize = 2000
	}
	return &RingBuffer{maxSize: maxSize, entries: make([]Entry, maxSize)}
}

// Subscribe registers a listener invoked whenever a new entry is appended.
// The callback runs outside RingBuffer's lock and must not block.
func (r *RingBuffer) Subscribe(fn func(Entry)) func() {
	if fn == nil {
		return func() {}
	}
	r.mu.Lock()
	if r.subs == nil {
		r.subs = make(map[int64]func(Entry))
	}
	r.subSeq++
	id := r.subSeq
	r.subs[id] = fn
	r.rebuildSubSnapLocked()
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		if _, ok := r.subs[id]; ok {
			delete(r.subs, id)
			r.rebuildSubSnapLocked()
		}
		r.mu.Unlock()
	}
}

// Append adds a plain structured entry with secret redaction.
func (r *RingBuffer) Append(source, level, message string) Entry {
	now := time.Now()
	return r.AppendEntry(Entry{
		TS:          now.Format("15:04:05"),
		TSUnixMilli: now.UnixMilli(),
		Source:      source,
		Level:       level,
		Message:     message,
		Raw:         message,
	})
}

// AppendEntry adds a pre-parsed Entry while preserving Details, Fields, Fingerprint, TS,
// and TSUnixMilli, and enforcing truncation and secret redaction across all text fields.
func (r *RingBuffer) AppendEntry(entry Entry) Entry {
	now := time.Now()
	ts := strings.TrimSpace(entry.TS)
	if ts == "" {
		ts = now.Format("15:04:05")
	}
	tsMilli := entry.TSUnixMilli
	if tsMilli <= 0 {
		tsMilli = parseTimestampUnixMilli(ts)
	}
	if tsMilli <= 0 {
		tsMilli = now.UnixMilli()
	}
	msg := store.Redact(truncateLogString(entry.Message, maxLogMessageBytes))
	raw := entry.Raw
	if raw == "" {
		raw = msg
	} else {
		raw = store.Redact(truncateLogString(raw, maxLogMessageBytes))
	}
	details := ""
	if entry.Details != "" {
		details = store.Redact(truncateLogString(entry.Details, maxStackDetailsBytes))
	}
	var fields map[string]string
	if len(entry.Fields) > 0 {
		fields = make(map[string]string, len(entry.Fields))
		for k, v := range entry.Fields {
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

	r.mu.Lock()
	r.nextID++
	e := Entry{
		ID:          r.nextID,
		TS:          ts,
		TSUnixMilli: tsMilli,
		Source:      entry.Source,
		Level:       normalizeLevel(entry.Level),
		Message:     msg,
		Raw:         raw,
		Details:     details,
		Fields:      fields,
		Fingerprint: entry.Fingerprint,
	}
	if r.count < r.maxSize {
		r.entries[(r.head+r.count)%r.maxSize] = e
		r.count++
	} else {
		r.entries[r.head] = e
		r.head = (r.head + 1) % r.maxSize
	}
	listeners := r.subSnap
	r.mu.Unlock()
	for _, fn := range listeners {
		fn(e)
	}
	return e
}

// levelRank orders severities from most verbose to most severe for minimum-level filtering.
func levelRank(level string) int {
	switch normalizeLevel(level) {
	case "debug":
		return 0
	case "info", "ok":
		return 1
	case "warn":
		return 2
	case "err":
		return 3
	default:
		return 1
	}
}

// Query filters entries by source, exact level, and optional regex or substring (including details).
// Searches longer than maxSearchRegexBytes or invalid regexes fall back safely to substring matching.
func (r *RingBuffer) Query(source, level, search string, limit int) []Entry {
	if entries, err := r.QueryWithOptions(source, level, "", search, limit); err == nil {
		return entries
	}
	if limit <= 0 {
		limit = 200
	}
	wantSource := source != "" && source != "all"
	wantLevel := level != "" && level != "all"
	targetLevel := ""
	if wantLevel {
		targetLevel = normalizeLevel(level)
	}
	lowerSearch := strings.ToLower(search)
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Entry, 0, min(limit, r.count))
	for i := r.count - 1; i >= 0 && len(out) < limit; i-- {
		e := r.entries[(r.head+i)%r.maxSize]
		if wantSource && !strings.EqualFold(e.Source, source) {
			continue
		}
		if wantLevel && e.Level != targetLevel {
			continue
		}
		if lowerSearch != "" && !strings.Contains(strings.ToLower(e.Raw), lowerSearch) && !strings.Contains(strings.ToLower(e.Details), lowerSearch) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// QueryWithOptions filters entries by source, exact level or minimum level, and regex/substring
// across both Raw and Details, returning any invalid regex error instead of silently falling back.
func (r *RingBuffer) QueryWithOptions(source, level, minLevel, search string, limit int) ([]Entry, error) {
	if limit <= 0 {
		limit = 200
	}
	var re *regexp.Regexp
	trimmedSearch := strings.TrimSpace(search)
	if trimmedSearch != "" {
		if len(trimmedSearch) > maxSearchRegexBytes {
			return nil, fmt.Errorf("search regex exceeds %d byte limit", maxSearchRegexBytes)
		}
		compiled, err := regexp.Compile("(?i)" + trimmedSearch)
		if err != nil {
			return nil, fmt.Errorf("invalid search regex: %w", err)
		}
		re = compiled
	}
	wantSource := source != "" && source != "all"
	wantLevel := level != "" && level != "all"
	wantMinLevel := minLevel != "" && minLevel != "all"
	targetLevel := ""
	if wantLevel {
		targetLevel = normalizeLevel(level)
	}
	minRank := 0
	if wantMinLevel {
		minRank = levelRank(minLevel)
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Entry, 0, min(limit, r.count))
	for i := r.count - 1; i >= 0 && len(out) < limit; i-- {
		e := r.entries[(r.head+i)%r.maxSize]
		if wantSource && !strings.EqualFold(e.Source, source) {
			continue
		}
		if wantLevel && e.Level != targetLevel {
			continue
		}
		if wantMinLevel && levelRank(e.Level) < minRank {
			continue
		}
		if re != nil && !re.MatchString(e.Raw) && (e.Details == "" || !re.MatchString(e.Details)) {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// Clear removes all buffered entries and releases references in backing memory.
func (r *RingBuffer) Clear() {
	r.mu.Lock()
	clear(r.entries)
	r.head = 0
	r.count = 0
	r.mu.Unlock()
}

// TailFile reads up to maxLines from the end of a log file in 64 KiB backward chunks,
// folding stack-trace continuation lines into Details.
func TailFile(path, parserName string, maxLines int) ([]Entry, error) {
	if maxLines <= 0 {
		maxLines = 250
	} else if maxLines > maxTailLines {
		maxLines = maxTailLines
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	stat, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := stat.Size()
	if size == 0 {
		return nil, nil
	}

	readBufSize := tailChunkSize
	if size < int64(readBufSize) {
		readBufSize = int(size)
	}
	readBuf := make([]byte, readBufSize)
	var (
		buf       []byte
		acc       []byte
		totalSize int
		newlines  int
	)
	pos := size
	for pos > 0 && totalSize < maxTailReadBytes {
		readSize := int64(len(readBuf))
		if readSize > pos {
			readSize = pos
		}
		pos -= readSize
		chunk := readBuf[:readSize]
		if _, err := f.ReadAt(chunk, pos); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		endIdx := len(chunk) - 1
		if pos+readSize == size && len(chunk) > 0 && chunk[endIdx] == '\n' {
			endIdx--
		}
		cut := -1
		for i := endIdx; i >= 0; i-- {
			if chunk[i] == '\n' {
				newlines++
				if newlines == maxLines {
					cut = i + 1
					break
				}
			}
		}
		slice := chunk
		if cut >= 0 {
			slice = chunk[cut:]
		}
		if len(acc) == 0 && (cut >= 0 || pos == 0) {
			buf = slice
			break
		}
		slices.Reverse(slice)
		acc = append(acc, slice...)
		totalSize += len(slice)
		if cut >= 0 {
			break
		}
	}

	if len(acc) > 0 {
		slices.Reverse(acc)
		buf = acc
	}
	if len(buf) > 0 && buf[len(buf)-1] == '\n' {
		buf = buf[:len(buf)-1]
	}
	lines := strings.Split(string(buf), "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}

	p, ok := parsers.Get(parserName)
	if !ok {
		p = parsePlain
	}
	source := filepath.Base(path)
	var (
		entries       []Entry
		detailBuilder strings.Builder
		detailDirty   bool
		detailCapped  bool
	)
	flushDetails := func() {
		if detailDirty && len(entries) > 0 {
			entries[len(entries)-1].Details = detailBuilder.String()
			detailBuilder.Reset()
			detailDirty = false
			detailCapped = false
		}
	}
	for i, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		// Fold stack-trace lines into the previous entry's Details field.
		if len(entries) > 0 && (strings.HasPrefix(line, "#") || strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t")) && strings.Contains(line, ":") {
			if !detailDirty {
				detailBuilder.Reset()
				detailBuilder.WriteString(entries[len(entries)-1].Details)
				detailDirty = true
				detailCapped = detailBuilder.Len() >= maxStackDetailsBytes
			}
			if !detailCapped {
				redacted := store.Redact(line)
				sep := 0
				if detailBuilder.Len() > 0 {
					sep = 1
				}
				rem := maxStackDetailsBytes - detailBuilder.Len() - sep
				if rem <= 0 {
					detailCapped = true
				} else {
					if sep == 1 {
						detailBuilder.WriteByte('\n')
					}
					if len(redacted) > rem {
						detailBuilder.WriteString(redacted[:rem])
						detailBuilder.WriteString("... [truncated]")
						detailCapped = true
					} else {
						detailBuilder.WriteString(redacted)
					}
				}
			}
			continue
		}
		flushDetails()
		e := p(source, line)
		e.ID = int64(i + 1)
		entries = append(entries, e)
	}
	flushDetails()
	return entries, nil
}
