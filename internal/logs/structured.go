package logs

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	maxMergedLogFiles = 8
	maxFieldValueLen  = 120
)

var (
	uuidNormRe     = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	hexAddrNormRe  = regexp.MustCompile(`\b0x[0-9a-fA-F]{4,}\b`)
	fileLineNormRe = regexp.MustCompile(`([\\/][^\s:()]+):\d+(?::\d+)?`)
	numNormRe      = regexp.MustCompile(`\b\d+\b`)
	wsNormRe       = regexp.MustCompile(`\s+`)
)

// ErrorGroup aggregates repeated warn/err entries sharing a normalized stack/message fingerprint.
type ErrorGroup struct {
	Fingerprint   string `json:"fingerprint"`
	Level         string `json:"level"`
	Source        string `json:"source"`
	SampleMessage string `json:"sampleMessage"`
	Details       string `json:"details,omitempty"`
	Count         int    `json:"count"`
	FirstTS       string `json:"firstTs"`
	LastTS        string `json:"lastTs"`
}

func extractJSONScalarFields(obj map[string]any, limit int) map[string]string {
	if len(obj) == 0 || limit <= 0 {
		return nil
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		low := strings.ToLower(k)
		if low == "msg" || low == "message" || low == "level" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]string, min(len(keys), limit))
	for _, k := range keys {
		if len(out) >= limit {
			break
		}
		var formatted string
		switch v := obj[k].(type) {
		case string:
			formatted = store.Redact(v)
		case float64:
			if v == float64(int64(v)) {
				formatted = fmt.Sprintf("%d", int64(v))
			} else {
				formatted = fmt.Sprintf("%g", v)
			}
		case bool:
			formatted = fmt.Sprintf("%t", v)
		default:
			continue
		}
		if len(formatted) > maxFieldValueLen {
			formatted = formatted[:maxFieldValueLen] + "…"
		}
		out[k] = formatted
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ComputeFingerprint returns a short deterministic SHA-256 fingerprint for an error/warning entry.
func ComputeFingerprint(source, level, message, details string) string {
	norm := strings.ToLower(strings.TrimSpace(message))
	if details != "" {
		lines := strings.SplitN(details, "\n", 4)
		norm += "\n" + strings.ToLower(strings.TrimSpace(strings.Join(lines[:min(len(lines), 3)], " ")))
	}
	norm = uuidNormRe.ReplaceAllString(norm, "<uuid>")
	norm = hexAddrNormRe.ReplaceAllString(norm, "<hex>")
	norm = fileLineNormRe.ReplaceAllString(norm, "$1:<line>")
	norm = numNormRe.ReplaceAllString(norm, "<n>")
	norm = wsNormRe.ReplaceAllString(norm, " ")

	sum := sha256.Sum256([]byte(strings.ToLower(source) + "|" + strings.ToLower(level) + "|" + norm))
	return hex.EncodeToString(sum[:6])
}

// GroupErrors collapses matching warn/err entries into ErrorGroups sorted by count descending, then latest TS.
func GroupErrors(entries []Entry) []ErrorGroup {
	byFP := make(map[string]*ErrorGroup)
	for _, e := range entries {
		lvl := normalizeLevel(e.Level)
		if lvl != "err" && lvl != "warn" {
			continue
		}
		fp := e.Fingerprint
		if fp == "" {
			fp = ComputeFingerprint(e.Source, lvl, e.Message, e.Details)
		}
		if g, ok := byFP[fp]; ok {
			g.Count++
			if e.TS != "" && (g.FirstTS == "" || e.TS < g.FirstTS) {
				g.FirstTS = e.TS
			}
			if e.TS != "" && e.TS >= g.LastTS {
				g.LastTS = e.TS
				g.SampleMessage = e.Message
				if e.Details != "" {
					g.Details = e.Details
				}
			}
		} else {
			byFP[fp] = &ErrorGroup{
				Fingerprint:   fp,
				Level:         lvl,
				Source:        e.Source,
				SampleMessage: e.Message,
				Details:       e.Details,
				Count:         1,
				FirstTS:       e.TS,
				LastTS:        e.TS,
			}
		}
	}
	out := make([]ErrorGroup, 0, len(byFP))
	for _, g := range byFP {
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].LastTS > out[j].LastTS
	})
	return out
}

func parseAuto(source, raw string) Entry {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "{") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && isCaddyJSON(obj) {
			redactedObj, _ := redactJSONValue(obj, 0).(map[string]any)
			return buildCaddyEntry(source, trimmed, redactedObj)
		}
		return parseJSON(source, raw)
	}
	if isSymfonyMonolog(trimmed) {
		return parseSymfony(source, raw)
	}
	if laravelRe.MatchString(trimmed) {
		return parseLaravel(source, raw)
	}
	if nginxErrRe.MatchString(trimmed) {
		return parseNginx(source, raw)
	}
	return parsePlain(source, raw)
}

// TailMergedFiles tails up to maxMergedLogFiles files and merges entries sorted by timestamp.
func TailMergedFiles(paths []string, maxLines int) ([]Entry, error) {
	if maxLines <= 0 || maxLines > maxTailLines {
		maxLines = 400
	}
	limit := min(len(paths), maxMergedLogFiles)
	if limit == 0 {
		return []Entry{}, nil
	}
	perFile := max(50, maxLines/limit+20)
	type indexedEntry struct {
		entry Entry
		seq   int
	}
	merged := make([]indexedEntry, 0, maxLines)
	seq := 0
	var firstErr error
	for i := 0; i < limit; i++ {
		entries, err := TailFile(paths[i], "auto", perFile)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, e := range entries {
			merged = append(merged, indexedEntry{entry: e, seq: seq})
			seq++
		}
	}
	if len(merged) == 0 && firstErr != nil {
		return nil, firstErr
	}
	sort.SliceStable(merged, func(i, j int) bool {
		mi := entryTimestampMilli(merged[i].entry)
		mj := entryTimestampMilli(merged[j].entry)
		if mi > 0 && mj > 0 && mi != mj {
			return mi < mj
		}
		ti, tj := merged[i].entry.TS, merged[j].entry.TS
		if ti != "" && tj != "" && ti != tj {
			return ti < tj
		}
		return merged[i].seq < merged[j].seq
	})
	if len(merged) > maxLines {
		merged = merged[len(merged)-maxLines:]
	}
	out := make([]Entry, len(merged))
	for i, item := range merged {
		out[i] = item.entry
	}
	return out, nil
}

func entryTimestampMilli(e Entry) int64 {
	if e.TSUnixMilli > 0 {
		return e.TSUnixMilli
	}
	return parseTimestampUnixMilli(e.TS)
}
