package app

import (
	"fmt"
	"sort"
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
}

// RequestTraceTimeline is the single correlated payload for the pure-SVG/CSS trace timeline UI.
type RequestTraceTimeline struct {
	Summary RequestTraceSummary `json:"summary"`
	TotalMs int64               `json:"totalMs"`
	Spans   []TraceTimelineSpan `json:"spans"`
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
	cmd := store.Redact(entry.Command)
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
