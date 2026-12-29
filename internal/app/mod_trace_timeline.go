package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const maxTraceRedisRing = 500

// TraceRedisActivity records one redacted Redis command event available for request trace correlation.
type TraceRedisActivity struct {
	ID           string `json:"id"`
	TimestampMs  int64  `json:"timestampMs"`
	ConnectionID string `json:"connectionId,omitempty"`
	Command      string `json:"command"`
	DurationMs   int64  `json:"durationMs"`
	RequestID    string `json:"requestId,omitempty"`
	Error        string `json:"error,omitempty"`
}

// TraceTimelineSpan is one unified chronological span across HTTP, SQL, Redis, Logs, and Mailpit.
type TraceTimelineSpan struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"` // http | sql | redis | log | mail
	Label      string `json:"label"`
	OffsetMs   int64  `json:"offsetMs"`
	DurationMs int64  `json:"durationMs"`
	Meta       string `json:"meta"`
	IsError    bool   `json:"isError,omitempty"`
	ConnID     string `json:"connId,omitempty"`
	TargetRef  string `json:"targetRef,omitempty"`
}

// RequestTraceTimeline is the single correlated payload for the pure-SVG/CSS trace timeline UI.
type RequestTraceTimeline struct {
	Summary RequestTraceSummary `json:"summary"`
	TotalMs int64               `json:"totalMs"`
	Spans   []TraceTimelineSpan `json:"spans"`
}

func redactTraceRedisCommand(raw string) string {
	redacted := store.Redact(raw)
	fields := strings.Fields(redacted)
	if len(fields) == 0 {
		return redacted
	}
	verb := strings.ToUpper(fields[0])
	switch verb {
	case "AUTH":
		if len(fields) == 2 {
			return fields[0] + " [REDACTED]"
		}
		if len(fields) >= 3 {
			return fields[0] + " " + fields[1] + " [REDACTED]"
		}
	case "CONFIG":
		if len(fields) >= 4 && strings.EqualFold(fields[1], "SET") {
			param := strings.ToLower(fields[2])
			if param == "requirepass" || param == "masterauth" {
				return strings.Join(fields[:3], " ") + " [REDACTED]"
			}
		}
	case "ACL":
		if len(fields) >= 4 && strings.EqualFold(fields[1], "SETUSER") {
			out := make([]string, len(fields))
			copy(out, fields)
			for i := 3; i < len(out); i++ {
				if strings.HasPrefix(out[i], ">") {
					out[i] = ">[REDACTED]"
				}
			}
			return strings.Join(out, " ")
		}
	}
	return redacted
}

// RecordRedisActivity appends a redacted Redis command entry to the trace correlation ring when enabled.
func (m *HTTPModule) RecordRedisActivity(entry TraceRedisActivity) {
	if m == nil {
		return
	}
	ts := m.traceStore()
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if !ts.enabled {
		return
	}
	ts.redisSeq++
	if strings.TrimSpace(entry.ID) == "" {
		entry.ID = fmt.Sprintf("redis-%d", ts.redisSeq)
	}
	if entry.TimestampMs <= 0 {
		entry.TimestampMs = time.Now().UnixMilli()
	}
	cmd := redactTraceRedisCommand(entry.Command)
	if len(cmd) > maxTraceQueryStringBytes {
		cmd = cmd[:maxTraceQueryStringBytes] + "…"
	}
	entry.Command = cmd
	entry.Error = store.Redact(entry.Error)
	entry.RequestID = store.Redact(strings.TrimSpace(entry.RequestID))
	entry.ConnectionID = store.Redact(strings.TrimSpace(entry.ConnectionID))

	ts.redisActivity = append(ts.redisActivity, entry)
	if len(ts.redisActivity) > maxTraceRedisRing {
		overflow := len(ts.redisActivity) - maxTraceRedisRing
		copy(ts.redisActivity, ts.redisActivity[overflow:])
		ts.redisActivity = ts.redisActivity[:maxTraceRedisRing]
	}
}

func (m *HTTPModule) correlateRedisActivity(reqID string, startMs, endMs int64) []TraceRedisActivity {
	ts := m.traceStore()
	out := make([]TraceRedisActivity, 0)
	ts.mu.Lock()
	for i := len(ts.redisActivity) - 1; i >= 0 && len(out) < maxTraceItemsPerRequest; i-- {
		r := ts.redisActivity[i]
		match := (reqID != "" && r.RequestID != "" && strings.EqualFold(r.RequestID, reqID)) ||
			matchesTraceWindow(r.TimestampMs, startMs, endMs)
		if match {
			out = append(out, r)
		}
	}
	ts.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].TimestampMs != out[j].TimestampMs {
			return out[i].TimestampMs < out[j].TimestampMs
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func buildTraceTimeline(detail RequestTraceDetail) RequestTraceTimeline {
	baseStart := detail.Summary.StartedAtMs
	reqDur := detail.Summary.DurationMs
	if reqDur < 1 {
		reqDur = 1
	}
	maxEnd := reqDur

	spans := make([]TraceTimelineSpan, 0, 1+len(detail.SQLQueries)+len(detail.RedisCommands)+len(detail.Logs)+len(detail.Emails))
	spans = append(spans, TraceTimelineSpan{
		ID:         "http-" + detail.Summary.ID,
		Kind:       "http",
		Label:      strings.TrimSpace(detail.Summary.Method + " " + detail.Summary.Host),
		OffsetMs:   0,
		DurationMs: reqDur,
		Meta:       fmt.Sprintf("%d · %d ms", detail.Summary.StatusCode, reqDur),
		IsError:    detail.Summary.StatusCode >= 400 || detail.Summary.StatusCode == 0,
		TargetRef:  detail.Summary.URL,
	})

	truncLabel := func(s string, maxLen int) string {
		if len(s) > maxLen {
			return s[:maxLen] + "…"
		}
		return s
	}

	for _, q := range detail.SQLQueries {
		off := int64(0)
		if baseStart > 0 && q.TimestampMs > 0 && q.TimestampMs > baseStart {
			off = q.TimestampMs - baseStart
		}
		dur := q.DurationMs
		if dur < 1 {
			dur = 1
		}
		if off+dur > maxEnd {
			maxEnd = off + dur
		}
		spans = append(spans, TraceTimelineSpan{
			ID:         "sql-" + q.ID,
			Kind:       "sql",
			Label:      truncLabel(q.Query, 64),
			OffsetMs:   off,
			DurationMs: dur,
			Meta:       fmt.Sprintf("%d ms", q.DurationMs),
			IsError:    q.Error != "",
			ConnID:     q.ConnectionID,
			TargetRef:  q.Query,
		})
	}

	for _, r := range detail.RedisCommands {
		off := int64(0)
		if baseStart > 0 && r.TimestampMs > 0 && r.TimestampMs > baseStart {
			off = r.TimestampMs - baseStart
		}
		dur := r.DurationMs
		if dur < 1 {
			dur = 1
		}
		if off+dur > maxEnd {
			maxEnd = off + dur
		}
		spans = append(spans, TraceTimelineSpan{
			ID:         "redis-" + r.ID,
			Kind:       "redis",
			Label:      truncLabel(r.Command, 64),
			OffsetMs:   off,
			DurationMs: dur,
			Meta:       fmt.Sprintf("%d ms", r.DurationMs),
			IsError:    r.Error != "",
			ConnID:     r.ConnectionID,
			TargetRef:  r.Command,
		})
	}

	for _, entry := range detail.Logs {
		off := int64(0)
		if baseStart > 0 && entry.TSUnixMilli > 0 && entry.TSUnixMilli > baseStart {
			off = entry.TSUnixMilli - baseStart
		}
		if off > maxEnd {
			maxEnd = off
		}
		lvl := strings.ToLower(entry.Level)
		spans = append(spans, TraceTimelineSpan{
			ID:         fmt.Sprintf("log-%d", entry.ID),
			Kind:       "log",
			Label:      truncLabel(entry.Source+": "+entry.Message, 64),
			OffsetMs:   off,
			DurationMs: 1,
			Meta:       fmt.Sprintf("+%d ms", off),
			IsError:    lvl == "err" || lvl == "error" || lvl == "fatal",
		})
	}

	for _, mail := range detail.Emails {
		off := int64(0)
		if ts := parseTraceTimestampMs(mail.Created); baseStart > 0 && ts > 0 && ts > baseStart {
			off = ts - baseStart
		}
		if off > maxEnd {
			maxEnd = off
		}
		subj := mail.Subject
		if subj == "" {
			subj = "(no subject)"
		}
		spans = append(spans, TraceTimelineSpan{
			ID:         "mail-" + mail.ID,
			Kind:       "mail",
			Label:      truncLabel(subj, 64),
			OffsetMs:   off,
			DurationMs: 1,
			Meta:       fmt.Sprintf("+%d ms", off),
			TargetRef:  mail.ID,
		})
	}

	rank := map[string]int{"http": 0, "sql": 1, "redis": 2, "log": 3, "mail": 4}
	sort.SliceStable(spans, func(i, j int) bool {
		if spans[i].OffsetMs != spans[j].OffsetMs {
			return spans[i].OffsetMs < spans[j].OffsetMs
		}
		if rank[spans[i].Kind] != rank[spans[j].Kind] {
			return rank[spans[i].Kind] < rank[spans[j].Kind]
		}
		return spans[i].ID < spans[j].ID
	})

	return RequestTraceTimeline{
		Summary: detail.Summary,
		TotalMs: maxEnd,
		Spans:   spans,
	}
}

// GetRequestTraceTimeline returns the unified chronological span timeline correlating HTTP, SQL,
// Redis commands, SessionIndex logs, and Mailpit emails for traceID.
func (api *HTTPAPI) GetRequestTraceTimeline(traceID string) (RequestTraceTimeline, error) {
	detail, err := api.GetRequestTraceDetail(traceID)
	if err != nil {
		return RequestTraceTimeline{}, err
	}
	return buildTraceTimeline(detail), nil
}

// --- Timeline v2 Exports (OTLP/JSON & Chrome Trace Event JSON) ---

func hexHashID(seed string, bytesLen int) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:bytesLen])
}

type otlpAnyValue struct {
	StringValue string `json:"stringValue,omitempty"`
	IntValue    string `json:"intValue,omitempty"`
}

type otlpKV struct {
	Key   string       `json:"key"`
	Value otlpAnyValue `json:"value"`
}

type otlpSpan struct {
	TraceID           string   `json:"traceId"`
	SpanID            string   `json:"spanId"`
	ParentSpanID      string   `json:"parentSpanId,omitempty"`
	Name              string   `json:"name"`
	Kind              int      `json:"kind"` // 2=SERVER, 3=CLIENT, 1=INTERNAL
	StartTimeUnixNano string   `json:"startTimeUnixNano"`
	EndTimeUnixNano   string   `json:"endTimeUnixNano"`
	Attributes        []otlpKV `json:"attributes,omitempty"`
	Status            struct {
		Code int `json:"code"` // 1=OK, 2=ERROR
	} `json:"status"`
}

// FormatTraceOTLPJSON converts a redacted RequestTraceDetail into OpenTelemetry OTLP/JSON format.
func FormatTraceOTLPJSON(detail RequestTraceDetail) ([]byte, error) {
	detail = redactTraceDetail(detail)
	for i := range detail.RedisCommands {
		detail.RedisCommands[i].Command = redactTraceRedisCommand(detail.RedisCommands[i].Command)
	}
	tl := buildTraceTimeline(detail)
	traceHex := hexHashID("trace:"+detail.Summary.ID+":"+detail.Summary.RequestID, 16)
	rootSpanID := hexHashID("span:http-"+detail.Summary.ID, 8)
	baseNs := detail.Summary.StartedAtMs * 1_000_000
	if baseNs <= 0 {
		baseNs = time.Now().UnixNano()
	}
	spans := make([]otlpSpan, 0, len(tl.Spans))
	for _, sp := range tl.Spans {
		sID := hexHashID("span:"+sp.ID, 8)
		parentID := rootSpanID
		kind := 3 // CLIENT
		switch sp.Kind {
		case "http":
			sID = rootSpanID
			parentID = ""
			kind = 2 // SERVER
		case "log":
			kind = 1 // INTERNAL
		}
		startNs := baseNs + sp.OffsetMs*1_000_000
		durNs := max(sp.DurationMs, int64(1)) * 1_000_000
		os := otlpSpan{
			TraceID:           traceHex,
			SpanID:            sID,
			ParentSpanID:      parentID,
			Name:              sp.Label,
			Kind:              kind,
			StartTimeUnixNano: strconv.FormatInt(startNs, 10),
			EndTimeUnixNano:   strconv.FormatInt(startNs+durNs, 10),
			Attributes: []otlpKV{
				{Key: "dev0.span.kind", Value: otlpAnyValue{StringValue: sp.Kind}},
				{Key: "dev0.span.meta", Value: otlpAnyValue{StringValue: store.Redact(sp.Meta)}},
			},
		}
		if sp.ConnID != "" {
			os.Attributes = append(os.Attributes, otlpKV{Key: "dev0.connection.id", Value: otlpAnyValue{StringValue: sp.ConnID}})
		}
		if sp.Kind == "http" {
			os.Attributes = append(os.Attributes,
				otlpKV{Key: "http.method", Value: otlpAnyValue{StringValue: detail.Summary.Method}},
				otlpKV{Key: "http.status_code", Value: otlpAnyValue{IntValue: strconv.Itoa(detail.Summary.StatusCode)}},
				otlpKV{Key: "http.url", Value: otlpAnyValue{StringValue: detail.Summary.URL}},
			)
		}
		if sp.IsError {
			os.Status.Code = 2
		} else {
			os.Status.Code = 1
		}
		spans = append(spans, os)
	}
	payload := map[string]any{
		"resourceSpans": []any{
			map[string]any{
				"resource": map[string]any{
					"attributes": []otlpKV{
						{Key: "service.name", Value: otlpAnyValue{StringValue: "dev0"}},
						{Key: "dev0.trace.id", Value: otlpAnyValue{StringValue: detail.Summary.ID}},
					},
				},
				"scopeSpans": []any{
					map[string]any{
						"scope": map[string]any{"name": "dev0.request-trace", "version": "2"},
						"spans": spans,
					},
				},
			},
		},
	}
	return json.MarshalIndent(payload, "", "  ")
}

// FormatTraceChromeJSON converts a redacted RequestTraceDetail into Chrome Trace Event Format JSON.
func FormatTraceChromeJSON(detail RequestTraceDetail) ([]byte, error) {
	detail = redactTraceDetail(detail)
	for i := range detail.RedisCommands {
		detail.RedisCommands[i].Command = redactTraceRedisCommand(detail.RedisCommands[i].Command)
	}
	tl := buildTraceTimeline(detail)
	tidMap := map[string]int{"http": 1, "sql": 2, "redis": 3, "log": 4, "mail": 5}
	events := make([]map[string]any, 0, len(tl.Spans)+5)
	for name, tid := range tidMap {
		events = append(events, map[string]any{
			"name": "thread_name",
			"ph":   "M",
			"pid":  1,
			"tid":  tid,
			"args": map[string]any{"name": name},
		})
	}
	for _, sp := range tl.Spans {
		tid := tidMap[sp.Kind]
		if tid == 0 {
			tid = 6
		}
		args := map[string]any{
			"id":      sp.ID,
			"meta":    store.Redact(sp.Meta),
			"isError": sp.IsError,
		}
		if sp.ConnID != "" {
			args["connId"] = sp.ConnID
		}
		if sp.TargetRef != "" {
			args["target"] = store.Redact(sp.TargetRef)
		}
		events = append(events, map[string]any{
			"name": sp.Label,
			"cat":  sp.Kind,
			"ph":   "X",
			"ts":   sp.OffsetMs * 1000,
			"dur":  max(sp.DurationMs, int64(1)) * 1000,
			"pid":  1,
			"tid":  tid,
			"args": args,
		})
	}
	payload := map[string]any{
		"displayTimeUnit": "ms",
		"traceEvents":     events,
		"metadata": map[string]any{
			"format":     "chrome-trace-event/dev0-v2",
			"traceId":    detail.Summary.ID,
			"exportedAt": time.Now().UTC().Format(time.RFC3339),
		},
	}
	return json.MarshalIndent(payload, "", "  ")
}

func marshalCappedTrace(detail RequestTraceDetail, maxBytes int, formatFn func(RequestTraceDetail) ([]byte, error)) ([]byte, error) {
	raw, err := formatFn(detail)
	if err != nil {
		return nil, err
	}
	if len(raw) <= maxBytes {
		return raw, nil
	}
	for _, caps := range [][3]int{{10, 10, 5}, {5, 5, 2}, {2, 2, 1}, {0, 0, 0}} {
		d := detail
		d.Logs = d.Logs[:min(len(d.Logs), caps[0])]
		d.SQLQueries = d.SQLQueries[:min(len(d.SQLQueries), caps[1])]
		d.RedisCommands = d.RedisCommands[:min(len(d.RedisCommands), caps[1])]
		d.Emails = d.Emails[:min(len(d.Emails), caps[2])]
		d.Summary.LogCount = len(d.Logs)
		d.Summary.SQLCount = len(d.SQLQueries)
		d.Summary.RedisCount = len(d.RedisCommands)
		d.Summary.MailCount = len(d.Emails)
		raw, err = formatFn(d)
		if err != nil {
			return nil, err
		}
		if len(raw) <= maxBytes {
			return raw, nil
		}
	}
	return nil, fmt.Errorf("trace exceeds %d KiB limit", maxBytes>>10)
}

// ExportRequestTraceOTLP serializes a redacted, size-bounded OpenTelemetry OTLP/JSON document for traceID.
func (api *HTTPAPI) ExportRequestTraceOTLP(traceID string) (string, error) {
	detail, err := api.GetRequestTraceDetail(traceID)
	if err != nil {
		return "", err
	}
	detail = redactTraceDetail(detail)
	raw, err := marshalCappedTrace(detail, maxTraceBundleBytes, FormatTraceOTLPJSON)
	if err != nil {
		return "", fmt.Errorf("otlp trace export: %w", err)
	}
	return string(raw), nil
}

// ExportRequestTraceChrome serializes a redacted, size-bounded Chrome Trace Event JSON document for traceID.
func (api *HTTPAPI) ExportRequestTraceChrome(traceID string) (string, error) {
	detail, err := api.GetRequestTraceDetail(traceID)
	if err != nil {
		return "", err
	}
	detail = redactTraceDetail(detail)
	raw, err := marshalCappedTrace(detail, maxTraceBundleBytes, FormatTraceChromeJSON)
	if err != nil {
		return "", fmt.Errorf("chrome trace export: %w", err)
	}
	return string(raw), nil
}

func recordRedisTraceActivity(deps Deps, connID, commandLine string, durMs int64, execErr error) {
	if deps.Host == nil {
		return
	}
	modAny, ok := deps.Host.Get("http")
	if !ok {
		return
	}
	hm, ok := modAny.(*HTTPModule)
	if !ok || hm == nil {
		return
	}
	errMsg := ""
	if execErr != nil {
		errMsg = execErr.Error()
	}
	hm.RecordRedisActivity(TraceRedisActivity{
		TimestampMs:  time.Now().UnixMilli(),
		ConnectionID: connID,
		Command:      commandLine,
		DurationMs:   durMs,
		Error:        errMsg,
	})
}
