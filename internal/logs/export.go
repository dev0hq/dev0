package logs

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

// MaxExportBytes caps serialized log export payloads across JSONL, CSV, and plain text.
const MaxExportBytes = 16 << 20 // 16 MiB

// NeutralizeCSVCell prefixes spreadsheet formula triggers (=, +, -, @, \t, \r, \n)
// with a single quote to defend against CSV formula injection.
func NeutralizeCSVCell(cell string) string {
	if cell == "" {
		return ""
	}
	needsPrefix := func(s string) bool {
		if s == "" {
			return false
		}
		switch s[0] {
		case '=', '+', '-', '@', '\t', '\r', '\n':
			return true
		default:
			return false
		}
	}
	trimmed := strings.TrimLeft(cell, " \v\f")
	if needsPrefix(cell) || needsPrefix(trimmed) {
		return "'" + cell
	}
	return cell
}

func isSensitiveLogFieldKey(k string) bool {
	low := strings.ToLower(strings.TrimSpace(k))
	for _, kw := range []string{"password", "passwd", "db_pass", "secret", "token", "api_key", "apikey", "auth", "cookie", "credential"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func redactEntryForExport(e Entry) Entry {
	out := e
	out.Message = store.Redact(e.Message)
	out.Raw = store.Redact(e.Raw)
	out.Details = store.Redact(e.Details)
	if len(e.Fields) > 0 {
		fields := make(map[string]string, len(e.Fields))
		for k, v := range e.Fields {
			if isSensitiveLogFieldKey(k) {
				fields[k] = "[REDACTED]"
			} else {
				fields[k] = store.Redact(v)
			}
		}
		out.Fields = fields
	}
	return out
}

func formatFieldsCompact(fields map[string]string) string {
	if len(fields) == 0 {
		return ""
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+fields[k])
	}
	return strings.Join(parts, " ")
}

// ExportJSONL encodes entries as redacted JSON Lines (one compact object per line).
func ExportJSONL(entries []Entry) ([]byte, error) {
	var buf bytes.Buffer
	var line bytes.Buffer
	enc := json.NewEncoder(&line)
	enc.SetEscapeHTML(false)
	for _, raw := range entries {
		e := redactEntryForExport(raw)
		rec := struct {
			TS          string            `json:"ts"`
			TSUnixMilli int64             `json:"tsUnixMilli,omitempty"`
			Source      string            `json:"source"`
			Level       string            `json:"level"`
			Message     string            `json:"message"`
			Details     string            `json:"details,omitempty"`
			Fields      map[string]string `json:"fields,omitempty"`
			Fingerprint string            `json:"fingerprint,omitempty"`
		}{
			TS:          e.TS,
			TSUnixMilli: e.TSUnixMilli,
			Source:      e.Source,
			Level:       e.Level,
			Message:     e.Message,
			Details:     e.Details,
			Fields:      e.Fields,
			Fingerprint: e.Fingerprint,
		}
		line.Reset()
		if err := enc.Encode(rec); err != nil {
			return nil, fmt.Errorf("encode log jsonl: %w", err)
		}
		if buf.Len()+line.Len() > MaxExportBytes {
			break
		}
		_, _ = buf.Write(line.Bytes())
	}
	return buf.Bytes(), nil
}

// ExportCSV encodes entries as RFC 4180 CSV with secret redaction and formula neutralization.
func ExportCSV(entries []Entry) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write([]string{"ts", "source", "level", "message", "details", "fields"}); err != nil {
		return nil, fmt.Errorf("write csv header: %w", err)
	}
	w.Flush()
	for _, raw := range entries {
		e := redactEntryForExport(raw)
		row := []string{
			NeutralizeCSVCell(e.TS),
			NeutralizeCSVCell(e.Source),
			NeutralizeCSVCell(e.Level),
			NeutralizeCSVCell(e.Message),
			NeutralizeCSVCell(e.Details),
			NeutralizeCSVCell(formatFieldsCompact(e.Fields)),
		}
		var rowBuf bytes.Buffer
		rw := csv.NewWriter(&rowBuf)
		if err := rw.Write(row); err != nil {
			return nil, fmt.Errorf("write csv row: %w", err)
		}
		rw.Flush()
		if err := rw.Error(); err != nil {
			return nil, fmt.Errorf("flush csv row: %w", err)
		}
		if buf.Len()+rowBuf.Len() > MaxExportBytes {
			break
		}
		_, _ = buf.Write(rowBuf.Bytes())
	}
	if err := w.Error(); err != nil {
		return nil, fmt.Errorf("flush csv: %w", err)
	}
	return buf.Bytes(), nil
}

// ExportPlain renders redacted plain-text log lines.
func ExportPlain(entries []Entry) []byte {
	var buf bytes.Buffer
	for _, raw := range entries {
		e := redactEntryForExport(raw)
		line := e.Raw
		if line == "" {
			line = fmt.Sprintf("%s [%s] %s: %s", e.TS, e.Source, e.Level, e.Message)
		}
		if buf.Len()+len(line)+1 > MaxExportBytes {
			break
		}
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// ExportFiltered filters entries using QueryV2 predicate semantics and serializes them
// as "jsonl", "csv", or "log" with secret redaction (and formula neutralization for CSV).
func ExportFiltered(entries []Entry, opts QueryV2Options, format string) ([]byte, int, error) {
	now := time.Now()
	pq, err := ParseQueryPredicates(opts.Query, now)
	if err != nil {
		return nil, 0, err
	}
	if src := strings.TrimSpace(opts.Source); src != "" && !strings.EqualFold(src, "all") {
		pq.Sources = append(pq.Sources, strings.ToLower(src))
	}
	if lvl := strings.TrimSpace(opts.Level); lvl != "" && !strings.EqualFold(lvl, "all") {
		lp, lerr := parseLevelPredicate(lvl)
		if lerr != nil {
			return nil, 0, lerr
		}
		pq.Levels = append(pq.Levels, lp)
	}
	if minLvl := strings.TrimSpace(opts.MinLevel); minLvl != "" && !strings.EqualFold(minLvl, "all") {
		lp, lerr := parseLevelPredicate(">=" + minLvl)
		if lerr != nil {
			return nil, 0, lerr
		}
		pq.Levels = append(pq.Levels, lp)
	}
	if since := strings.TrimSpace(opts.Since); since != "" {
		ms, serr := ParseDurationOrTime(since, now)
		if serr != nil {
			return nil, 0, serr
		}
		if ms > pq.SinceUnixMilli {
			pq.SinceUnixMilli = ms
		}
	}
	limit := opts.Limit
	if limit <= 0 || limit > maxQueryV2Limit {
		limit = maxQueryV2Limit
	}
	matched := make([]Entry, 0, min(limit, len(entries)))
	for _, e := range entries {
		if pq.Matches(e) {
			matched = append(matched, e)
			if len(matched) >= limit {
				break
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "jsonl", "ndjson":
		data, err := ExportJSONL(matched)
		return data, len(matched), err
	case "csv":
		data, err := ExportCSV(matched)
		return data, len(matched), err
	case "", "log", "text", "plain":
		return ExportPlain(matched), len(matched), nil
	default:
		return nil, 0, fmt.Errorf("unsupported log export format %q (use jsonl, csv, or log)", format)
	}
}
