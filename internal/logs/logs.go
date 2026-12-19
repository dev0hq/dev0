package logs

import (
	"encoding/json"
	"errors"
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
	ID      int64  `json:"id"`
	TS      string `json:"ts"`
	Source  string `json:"source"`
	Level   string `json:"level"` // info, ok, warn, err, debug
	Message string `json:"message"`
	Raw     string `json:"raw"`
	Details string `json:"details,omitempty"` // folded stack trace or pretty JSON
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
	_ = parsers.Register("nginx", parseNginx)
}

// RegisterParser lets extensions add custom log formats (e.g., Symfony, Zap, Caddy).
func RegisterParser(name string, p Parser) error {
	return parsers.Register(name, p)
}

// RegisteredParsers returns names of all installed log parsers.
func RegisteredParsers() []string {
	return parsers.Keys()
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
	return Entry{TS: time.Now().Format("15:04:05"), Source: source, Level: level, Message: clean, Raw: clean}
}

var sensitiveJSONKeyRe = regexp.MustCompile(`(?i)^(password|passwd|secret|token|api[_-]?key|access[_-]?token|refresh[_-]?token|client[_-]?secret|private[_-]?key|authorization|private-token|cookie)$`)

func redactJSONValue(v any, depth int) any {
	if depth > maxJSONPrettyDepth {
		return v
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
	return Entry{
		TS:      time.Now().Format("15:04:05"),
		Source:  source,
		Level:   lvl,
		Message: msg,
		Raw:     clean,
		Details: details,
	}
}

func parseLaravel(source, raw string) Entry {
	clean := store.Redact(strings.TrimRight(raw, "\r\n"))
	m := laravelRe.FindStringSubmatch(clean)
	if len(m) != 4 {
		return parsePlain(source, raw)
	}
	return Entry{
		TS:      m[1],
		Source:  source,
		Level:   normalizeLevel(m[2]),
		Message: m[3],
		Raw:     clean,
	}
}

func parseNginx(source, raw string) Entry {
	clean := store.Redact(strings.TrimRight(raw, "\r\n"))
	m := nginxErrRe.FindStringSubmatch(clean)
	if len(m) != 3 {
		return parsePlain(source, raw)
	}
	return Entry{
		TS:      m[1],
		Source:  source,
		Level:   normalizeLevel(m[2]),
		Message: clean,
		Raw:     clean,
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

// Append adds a structured entry with secret redaction.
func (r *RingBuffer) Append(source, level, message string) Entry {
	redacted := store.Redact(truncateLogString(message, maxLogMessageBytes))
	r.mu.Lock()
	r.nextID++
	e := Entry{
		ID:      r.nextID,
		TS:      time.Now().Format("15:04:05"),
		Source:  source,
		Level:   normalizeLevel(level),
		Message: redacted,
		Raw:     redacted,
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

// Query filters entries by source, minimum/exact level, and optional regex or substring.
func (r *RingBuffer) Query(source, level, search string, limit int) []Entry {
	if limit <= 0 {
		limit = 200
	}
	var re *regexp.Regexp
	trimmedSearch := strings.TrimSpace(search)
	if trimmedSearch != "" && len(trimmedSearch) <= maxSearchRegexBytes {
		if compiled, err := regexp.Compile("(?i)" + trimmedSearch); err == nil {
			re = compiled
		}
	}
	wantSource := source != "" && source != "all"
	wantLevel := level != "" && level != "all"
	targetLevel := ""
	if wantLevel {
		targetLevel = normalizeLevel(level)
	}
	lowerSearch := ""
	if search != "" && re == nil {
		lowerSearch = strings.ToLower(search)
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
		if search != "" {
			if re != nil && !re.MatchString(e.Raw) {
				continue
			} else if re == nil && !strings.Contains(strings.ToLower(e.Raw), lowerSearch) {
				continue
			}
		}
		out = append(out, e)
	}
	return out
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
