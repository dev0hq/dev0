package app

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/mailpit"
	"github.com/dev0hq/dev0/internal/store"
)

const maxTraceBundleBytes = 256 << 10 // 256 KiB

// TraceBundle is the redacted, size-bounded .dev0trace.json export envelope.
type TraceBundle struct {
	Version    string             `json:"version"`
	ExportedAt string             `json:"exportedAt"`
	Trace      RequestTraceDetail `json:"trace"`
}

const (
	maxRequestTraces         = 200
	maxTraceSQLRing          = 500
	maxTraceItemsPerRequest  = 50
	traceWindowBeforeMs      = 250
	traceWindowAfterMs       = 2000
	defaultTraceMailpitURL   = "http://127.0.0.1:8025"
	maxTraceQueryStringBytes = 2048
)

// TraceSQLActivity records one redacted SQL query event available for request trace correlation.
type TraceSQLActivity struct {
	ID           string `json:"id"`
	TimestampMs  int64  `json:"timestampMs"`
	ConnectionID string `json:"connectionId,omitempty"`
	Database     string `json:"database,omitempty"`
	Query        string `json:"query"`
	DurationMs   int64  `json:"durationMs"`
	RequestID    string `json:"requestId,omitempty"`
	Error        string `json:"error,omitempty"`
}

// TraceLogEntry is a redacted log line correlated with a captured request trace.
type TraceLogEntry struct {
	ID          int64  `json:"id"`
	TS          string `json:"ts"`
	TSUnixMilli int64  `json:"tsUnixMilli,omitempty"`
	Source      string `json:"source"`
	Level       string `json:"level"`
	Message     string `json:"message"`
	Details     string `json:"details,omitempty"`
}

// TraceMailSummary is a redacted Mailpit message summary correlated with a request trace.
type TraceMailSummary struct {
	ID      string `json:"id"`
	From    string `json:"from"`
	To      string `json:"to"`
	Subject string `json:"subject"`
	Snippet string `json:"snippet"`
	Created string `json:"created"`
}

// RequestTraceSummary summarizes one correlated .test proxy request trace.
type RequestTraceSummary struct {
	ID          string `json:"id"`
	ExchangeID  string `json:"exchangeId"`
	RequestID   string `json:"requestId,omitempty"`
	Method      string `json:"method"`
	URL         string `json:"url"`
	Host        string `json:"host"`
	StatusCode  int    `json:"statusCode"`
	DurationMs  int64  `json:"durationMs"`
	CapturedAt  string `json:"capturedAt"`
	StartedAtMs int64  `json:"startedAtMs"`
	SQLCount    int    `json:"sqlCount"`
	LogCount    int    `json:"logCount"`
	MailCount   int    `json:"mailCount"`
}

// RequestTraceDetail contains full redacted correlation details for a single request trace.
type RequestTraceDetail struct {
	Summary     RequestTraceSummary `json:"summary"`
	ReqHeaders  map[string]string   `json:"reqHeaders,omitempty"`
	RespHeaders map[string]string   `json:"respHeaders,omitempty"`
	SQLQueries  []TraceSQLActivity  `json:"sqlQueries"`
	Logs        []TraceLogEntry     `json:"logs"`
	Emails      []TraceMailSummary  `json:"emails"`
}

type requestTraceRecord struct {
	summary     RequestTraceSummary
	endedAtMs   int64
	reqHeaders  map[string]string
	respHeaders map[string]string
}

type requestTraceStore struct {
	mu             sync.Mutex
	enabled        bool
	seq            uint64
	sqlSeq         uint64
	traces         []requestTraceRecord
	sqlActivity    []TraceSQLActivity
	mailpitFetcher func(baseURL, query string, start, limit int) (mailpit.MessagePage, error)
}

var traceStores sync.Map

func (m *HTTPModule) traceStore() *requestTraceStore {
	if v, ok := traceStores.Load(m); ok {
		return v.(*requestTraceStore)
	}
	ts := &requestTraceStore{}
	actual, _ := traceStores.LoadOrStore(m, ts)
	return actual.(*requestTraceStore)
}

func extractRequestID(ex httpclient.CapturedExchange) string {
	for _, hdrMap := range []map[string]string{ex.ReqHeaders, ex.RespHeaders} {
		for k, v := range hdrMap {
			lk := strings.ToLower(strings.TrimSpace(k))
			if lk == "x-request-id" || lk == "x-correlation-id" {
				clean := strings.TrimSpace(v)
				if clean != "" && !isRedactionPlaceholder(clean) {
					return store.Redact(clean)
				}
			}
		}
	}
	return ""
}

func redactTraceHeaders(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		if isSensitiveHTTPKey(k) || strings.EqualFold(strings.TrimSpace(k), "set-cookie") {
			out[k] = "[REDACTED]"
		} else {
			out[k] = store.Redact(v)
		}
	}
	return out
}

func parseTraceTimestampMs(raw string) int64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

// RecordSQLActivity appends a redacted SQL activity entry to the trace correlation ring when enabled.
func (m *HTTPModule) RecordSQLActivity(entry TraceSQLActivity) {
	if m == nil {
		return
	}
	ts := m.traceStore()
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if !ts.enabled {
		return
	}
	ts.sqlSeq++
	if strings.TrimSpace(entry.ID) == "" {
		entry.ID = fmt.Sprintf("sql-%d", ts.sqlSeq)
	}
	if entry.TimestampMs <= 0 {
		entry.TimestampMs = time.Now().UnixMilli()
	}
	q := store.Redact(entry.Query)
	if len(q) > maxTraceQueryStringBytes {
		q = q[:maxTraceQueryStringBytes] + "…"
	}
	entry.Query = q
	entry.Error = store.Redact(entry.Error)
	entry.RequestID = store.Redact(strings.TrimSpace(entry.RequestID))
	entry.ConnectionID = store.Redact(strings.TrimSpace(entry.ConnectionID))
	entry.Database = store.Redact(strings.TrimSpace(entry.Database))

	ts.sqlActivity = append(ts.sqlActivity, entry)
	if len(ts.sqlActivity) > maxTraceSQLRing {
		overflow := len(ts.sqlActivity) - maxTraceSQLRing
		copy(ts.sqlActivity, ts.sqlActivity[overflow:])
		ts.sqlActivity = ts.sqlActivity[:maxTraceSQLRing]
	}
}

func (m *HTTPModule) recordTraceForExchange(ex httpclient.CapturedExchange) {
	if m == nil {
		return
	}
	ts := m.traceStore()
	ts.mu.Lock()
	if !ts.enabled {
		ts.mu.Unlock()
		return
	}
	endMs := parseTraceTimestampMs(ex.CapturedAt)
	if endMs <= 0 {
		endMs = time.Now().UnixMilli()
	}
	dur := ex.DurationMs
	if dur < 0 {
		dur = 0
	}
	startMs := endMs - dur
	ts.seq++
	id := fmt.Sprintf("tr-%d-%d", endMs, ts.seq)
	reqID := extractRequestID(ex)
	rec := requestTraceRecord{
		summary: RequestTraceSummary{
			ID:          id,
			ExchangeID:  ex.ID,
			RequestID:   reqID,
			Method:      ex.Method,
			URL:         store.Redact(ex.URL),
			Host:        store.Redact(ex.Host),
			StatusCode:  ex.StatusCode,
			DurationMs:  dur,
			CapturedAt:  ex.CapturedAt,
			StartedAtMs: startMs,
		},
		endedAtMs:   endMs,
		reqHeaders:  redactTraceHeaders(ex.ReqHeaders),
		respHeaders: redactTraceHeaders(ex.RespHeaders),
	}
	ts.traces = append(ts.traces, rec)
	if len(ts.traces) > maxRequestTraces {
		overflow := len(ts.traces) - maxRequestTraces
		copy(ts.traces, ts.traces[overflow:])
		ts.traces = ts.traces[:maxRequestTraces]
	}
	ts.mu.Unlock()
}

func matchesTraceWindow(eventMs, startMs, endMs int64) bool {
	if eventMs <= 0 || startMs <= 0 {
		return false
	}
	return eventMs >= startMs-traceWindowBeforeMs && eventMs <= endMs+traceWindowAfterMs
}

func logEntryMatchesRequestID(e logs.Entry, reqID string) bool {
	if reqID == "" {
		return false
	}
	low := strings.ToLower(reqID)
	for k, v := range e.Fields {
		lk := strings.ToLower(strings.TrimSpace(k))
		if (lk == "request_id" || lk == "x-request-id" || lk == "correlation_id" || lk == "x-correlation-id") &&
			strings.EqualFold(strings.TrimSpace(v), reqID) {
			return true
		}
	}
	if strings.Contains(strings.ToLower(e.Raw), low) {
		return true
	}
	if e.Details != "" && strings.Contains(strings.ToLower(e.Details), low) {
		return true
	}
	return false
}

func mailpitBaseURLForTrace(deps Deps) (string, bool) {
	if deps.ListServiceStatuses != nil {
		for _, st := range deps.ListServiceStatuses() {
			if strings.EqualFold(st.ID, "mailpit") && strings.EqualFold(st.Status, "running") {
				port := st.ActivePort
				if port <= 0 {
					port = 8025
				}
				return fmt.Sprintf("http://127.0.0.1:%d", port), true
			}
		}
	}
	return defaultTraceMailpitURL, false
}

func (m *HTTPModule) correlateTrace(deps Deps, rec requestTraceRecord, includeMailpit bool) RequestTraceDetail {
	ts := m.traceStore()
	reqID := rec.summary.RequestID
	startMs := rec.summary.StartedAtMs
	endMs := rec.endedAtMs

	// 1. SQL activity correlation (by exact RequestID or timestamp window).
	sqlOut := make([]TraceSQLActivity, 0)
	ts.mu.Lock()
	for i := len(ts.sqlActivity) - 1; i >= 0 && len(sqlOut) < maxTraceItemsPerRequest; i-- {
		s := ts.sqlActivity[i]
		match := (reqID != "" && s.RequestID != "" && strings.EqualFold(s.RequestID, reqID)) ||
			matchesTraceWindow(s.TimestampMs, startMs, endMs)
		if match {
			sqlOut = append(sqlOut, s)
		}
	}
	fetcher := ts.mailpitFetcher
	ts.mu.Unlock()

	// 2. logs.RingBuffer correlation (by X-Request-Id or timestamp window).
	logOut := make([]TraceLogEntry, 0)
	if deps.Host != nil {
		if modAny, ok := deps.Host.Get("logs"); ok {
			if lm, ok := modAny.(*LogsModule); ok && lm.buf != nil {
				entries := lm.buf.Query("all", "all", "", 500)
				for _, e := range entries {
					if len(logOut) >= maxTraceItemsPerRequest {
						break
					}
					if logEntryMatchesRequestID(e, reqID) || matchesTraceWindow(e.TSUnixMilli, startMs, endMs) {
						logOut = append(logOut, TraceLogEntry{
							ID:          e.ID,
							TS:          e.TS,
							TSUnixMilli: e.TSUnixMilli,
							Source:      store.Redact(e.Source),
							Level:       e.Level,
							Message:     store.Redact(e.Message),
							Details:     store.Redact(e.Details),
						})
					}
				}
			}
		}
	}

	// 3. Mailpit correlation (only when requested in detail view and Mailpit is running or mocked).
	mailOut := make([]TraceMailSummary, 0)
	if includeMailpit {
		baseURL, running := mailpitBaseURLForTrace(deps)
		if fetcher == nil && running {
			fetcher = mailpit.SearchMessages
		}
		if fetcher != nil {
			query := ""
			if page, err := fetcher(baseURL, query, 0, 50); err == nil {
				lowReqID := strings.ToLower(reqID)
				for _, msg := range page.Messages {
					if len(mailOut) >= maxTraceItemsPerRequest {
						break
					}
					createdMs := parseTraceTimestampMs(msg.Created)
					idMatch := lowReqID != "" && (strings.Contains(strings.ToLower(msg.Subject), lowReqID) ||
						strings.Contains(strings.ToLower(msg.Snippet), lowReqID))
					if idMatch || matchesTraceWindow(createdMs, startMs, endMs) {
						mailOut = append(mailOut, TraceMailSummary{
							ID:      msg.ID,
							From:    store.Redact(msg.From),
							To:      store.Redact(msg.To),
							Subject: store.Redact(msg.Subject),
							Snippet: store.Redact(msg.Snippet),
							Created: msg.Created,
						})
					}
				}
			}
		}
	}

	sort.SliceStable(sqlOut, func(i, j int) bool {
		if sqlOut[i].TimestampMs != sqlOut[j].TimestampMs {
			return sqlOut[i].TimestampMs < sqlOut[j].TimestampMs
		}
		return sqlOut[i].ID < sqlOut[j].ID
	})
	sort.SliceStable(logOut, func(i, j int) bool {
		if logOut[i].TSUnixMilli != logOut[j].TSUnixMilli {
			return logOut[i].TSUnixMilli < logOut[j].TSUnixMilli
		}
		return logOut[i].ID < logOut[j].ID
	})
	sort.SliceStable(mailOut, func(i, j int) bool {
		ti, tj := parseTraceTimestampMs(mailOut[i].Created), parseTraceTimestampMs(mailOut[j].Created)
		if ti != tj {
			return ti < tj
		}
		return mailOut[i].ID < mailOut[j].ID
	})

	summary := rec.summary
	summary.SQLCount = len(sqlOut)
	summary.LogCount = len(logOut)
	summary.MailCount = len(mailOut)
	return RequestTraceDetail{
		Summary:     summary,
		ReqHeaders:  rec.reqHeaders,
		RespHeaders: rec.respHeaders,
		SQLQueries:  sqlOut,
		Logs:        logOut,
		Emails:      mailOut,
	}
}

// RequestTraceStatus reports whether opt-in request trace recording is enabled and current ring counts.
type RequestTraceStatus struct {
	Enabled  bool `json:"enabled"`
	Count    int  `json:"count"`
	SQLCount int  `json:"sqlCount"`
}

// GetRequestTraceStatus returns the current request trace recording state and buffered item counts.
func (api *HTTPAPI) GetRequestTraceStatus() RequestTraceStatus {
	if _, _, err := api.m.server(); err != nil {
		return RequestTraceStatus{}
	}
	ts := api.m.traceStore()
	ts.mu.Lock()
	st := RequestTraceStatus{
		Enabled:  ts.enabled,
		Count:    len(ts.traces),
		SQLCount: len(ts.sqlActivity),
	}
	ts.mu.Unlock()
	return st
}

// SetRequestTraceEnabled enables or disables opt-in request trace correlation recording.
func (api *HTTPAPI) SetRequestTraceEnabled(enabled bool) bool {
	if _, _, err := api.m.server(); err != nil {
		return false
	}
	ts := api.m.traceStore()
	ts.mu.Lock()
	ts.enabled = enabled
	ts.mu.Unlock()
	return enabled
}

func logEntryRequestIDFields(e logs.Entry) []string {
	var ids []string
	for k, v := range e.Fields {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "request_id" || lk == "x-request-id" || lk == "correlation_id" || lk == "x-correlation-id" {
			if clean := strings.ToLower(strings.TrimSpace(v)); clean != "" {
				ids = append(ids, clean)
			}
		}
	}
	return ids
}

// ListRequestTraces returns up to limit most recent correlated proxy request traces (newest first)
// using a single snapshot and indexed window/RequestID lookup (O((N+S+L) log(S+L))).
func (api *HTTPAPI) ListRequestTraces(limit int) []RequestTraceSummary {
	_, deps, err := api.m.server()
	if err != nil {
		return []RequestTraceSummary{}
	}
	if limit <= 0 || limit > maxRequestTraces {
		limit = maxRequestTraces
	}
	ts := api.m.traceStore()
	ts.mu.Lock()
	n := min(len(ts.traces), limit)
	recs := make([]requestTraceRecord, 0, n)
	for i := len(ts.traces) - 1; i >= len(ts.traces)-n; i-- {
		recs = append(recs, ts.traces[i])
	}
	sqlSnap := make([]TraceSQLActivity, len(ts.sqlActivity))
	copy(sqlSnap, ts.sqlActivity)
	ts.mu.Unlock()
	if len(recs) == 0 {
		return []RequestTraceSummary{}
	}

	// Build SQL indices once: RequestID map + timestamp-sorted slice.
	sqlByReq := make(map[string][]int)
	sqlByTime := make([]int, 0, len(sqlSnap))
	for idx, s := range sqlSnap {
		if rid := strings.ToLower(strings.TrimSpace(s.RequestID)); rid != "" {
			sqlByReq[rid] = append(sqlByReq[rid], idx)
		}
		if s.TimestampMs > 0 {
			sqlByTime = append(sqlByTime, idx)
		}
	}
	sort.Slice(sqlByTime, func(i, j int) bool {
		return sqlSnap[sqlByTime[i]].TimestampMs < sqlSnap[sqlByTime[j]].TimestampMs
	})

	// Fetch logs once and build RequestID map + timestamp-sorted slice.
	var logSnap []logs.Entry
	if deps.Host != nil {
		if modAny, ok := deps.Host.Get("logs"); ok {
			if lm, ok := modAny.(*LogsModule); ok && lm.buf != nil {
				logSnap = lm.buf.Query("all", "all", "", 500)
			}
		}
	}
	logByReq := make(map[string][]int)
	logByTime := make([]int, 0, len(logSnap))
	for idx, e := range logSnap {
		for _, rid := range logEntryRequestIDFields(e) {
			logByReq[rid] = append(logByReq[rid], idx)
		}
		if e.TSUnixMilli > 0 {
			logByTime = append(logByTime, idx)
		}
	}
	sort.Slice(logByTime, func(i, j int) bool {
		return logSnap[logByTime[i]].TSUnixMilli < logSnap[logByTime[j]].TSUnixMilli
	})

	out := make([]RequestTraceSummary, 0, len(recs))
	for _, rec := range recs {
		summary := rec.summary
		reqKey := strings.ToLower(strings.TrimSpace(summary.RequestID))
		winStart := summary.StartedAtMs - traceWindowBeforeMs
		winEnd := rec.endedAtMs + traceWindowAfterMs

		// Count correlated SQL entries (capped at maxTraceItemsPerRequest, deduplicated).
		seenSQL := make(map[int]struct{})
		if reqKey != "" {
			for _, idx := range sqlByReq[reqKey] {
				seenSQL[idx] = struct{}{}
				if len(seenSQL) >= maxTraceItemsPerRequest {
					break
				}
			}
		}
		if len(seenSQL) < maxTraceItemsPerRequest && summary.StartedAtMs > 0 {
			lo := sort.Search(len(sqlByTime), func(i int) bool {
				return sqlSnap[sqlByTime[i]].TimestampMs >= winStart
			})
			for i := lo; i < len(sqlByTime) && len(seenSQL) < maxTraceItemsPerRequest; i++ {
				idx := sqlByTime[i]
				if sqlSnap[idx].TimestampMs > winEnd {
					break
				}
				seenSQL[idx] = struct{}{}
			}
		}
		summary.SQLCount = len(seenSQL)

		// Count correlated log entries (capped at maxTraceItemsPerRequest, deduplicated).
		seenLog := make(map[int]struct{})
		if reqKey != "" {
			for _, idx := range logByReq[reqKey] {
				seenLog[idx] = struct{}{}
				if len(seenLog) >= maxTraceItemsPerRequest {
					break
				}
			}
		}
		if len(seenLog) < maxTraceItemsPerRequest && summary.StartedAtMs > 0 {
			lo := sort.Search(len(logByTime), func(i int) bool {
				return logSnap[logByTime[i]].TSUnixMilli >= winStart
			})
			for i := lo; i < len(logByTime) && len(seenLog) < maxTraceItemsPerRequest; i++ {
				idx := logByTime[i]
				if logSnap[idx].TSUnixMilli > winEnd {
					break
				}
				seenLog[idx] = struct{}{}
			}
		}
		summary.LogCount = len(seenLog)
		summary.MailCount = 0
		out = append(out, summary)
	}
	return out
}

// GetRequestTraceDetail returns full correlated SQL queries, logs, and Mailpit messages for traceID.
func (api *HTTPAPI) GetRequestTraceDetail(traceID string) (RequestTraceDetail, error) {
	_, deps, err := api.m.server()
	if err != nil {
		return RequestTraceDetail{}, err
	}
	id := strings.TrimSpace(traceID)
	if id == "" {
		return RequestTraceDetail{}, fmt.Errorf("trace id is required")
	}
	ts := api.m.traceStore()
	ts.mu.Lock()
	var found *requestTraceRecord
	for i := len(ts.traces) - 1; i >= 0; i-- {
		if ts.traces[i].summary.ID == id || ts.traces[i].summary.ExchangeID == id {
			cp := ts.traces[i]
			found = &cp
			break
		}
	}
	ts.mu.Unlock()
	if found == nil {
		if deps.DB != nil && deps.DB.SQL() != nil {
			if rec, perr := deps.DB.GetPinnedTrace(id); perr == nil {
				var detail RequestTraceDetail
				if json.Unmarshal([]byte(rec.DetailJSON), &detail) == nil {
					return detail, nil
				}
			}
		}
		return RequestTraceDetail{}, fmt.Errorf("request trace %q not found", id)
	}
	return api.m.correlateTrace(deps, *found, true), nil
}

func redactTraceDetail(detail RequestTraceDetail) RequestTraceDetail {
	detail.Summary.URL = store.Redact(detail.Summary.URL)
	detail.Summary.Host = store.Redact(detail.Summary.Host)
	detail.Summary.RequestID = store.Redact(detail.Summary.RequestID)
	detail.ReqHeaders = redactTraceHeaders(detail.ReqHeaders)
	detail.RespHeaders = redactTraceHeaders(detail.RespHeaders)
	for i := range detail.SQLQueries {
		detail.SQLQueries[i].Query = store.Redact(detail.SQLQueries[i].Query)
		detail.SQLQueries[i].Error = store.Redact(detail.SQLQueries[i].Error)
	}
	for i := range detail.Logs {
		detail.Logs[i].Message = store.Redact(detail.Logs[i].Message)
		detail.Logs[i].Details = store.Redact(detail.Logs[i].Details)
	}
	for i := range detail.Emails {
		detail.Emails[i].Subject = store.Redact(detail.Emails[i].Subject)
		detail.Emails[i].Snippet = store.Redact(detail.Emails[i].Snippet)
	}
	return detail
}

func trimTraceDetailToCap(detail RequestTraceDetail, maxBytes int, wrap func(RequestTraceDetail) any) (RequestTraceDetail, []byte, error) {
	marshal := func(d RequestTraceDetail) ([]byte, error) {
		if wrap != nil {
			return json.MarshalIndent(wrap(d), "", "  ")
		}
		return json.Marshal(d)
	}
	raw, err := marshal(detail)
	if err != nil {
		return detail, nil, err
	}
	if len(raw) <= maxBytes {
		return detail, raw, nil
	}
	for _, caps := range [][3]int{{10, 10, 5}, {5, 5, 2}, {2, 2, 1}, {0, 0, 0}} {
		d := detail
		d.Logs = d.Logs[:min(len(d.Logs), caps[0])]
		d.SQLQueries = d.SQLQueries[:min(len(d.SQLQueries), caps[1])]
		d.Emails = d.Emails[:min(len(d.Emails), caps[2])]
		d.Summary.LogCount = len(d.Logs)
		d.Summary.SQLCount = len(d.SQLQueries)
		d.Summary.MailCount = len(d.Emails)
		raw, err = marshal(d)
		if err != nil {
			return d, nil, err
		}
		if len(raw) <= maxBytes {
			return d, raw, nil
		}
	}
	return detail, nil, fmt.Errorf("trace exceeds %d KiB limit", maxBytes>>10)
}

// ExportRequestTraceBundle serializes a redacted, size-bounded .dev0trace.json bundle for traceID.
func (api *HTTPAPI) ExportRequestTraceBundle(traceID string) (string, error) {
	detail, err := api.GetRequestTraceDetail(traceID)
	if err != nil {
		return "", err
	}
	detail = redactTraceDetail(detail)
	exportedAt := time.Now().UTC().Format(time.RFC3339)
	_, raw, err := trimTraceDetailToCap(detail, maxTraceBundleBytes, func(d RequestTraceDetail) any {
		return TraceBundle{Version: "1", ExportedAt: exportedAt, Trace: d}
	})
	if err != nil {
		return "", fmt.Errorf("trace bundle: %w", err)
	}
	return string(raw), nil
}

// PinRequestTrace saves a redacted, 256 KiB-capped snapshot of traceID into SQLite.
func (api *HTTPAPI) PinRequestTrace(traceID string) (store.PinnedTraceRecord, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return store.PinnedTraceRecord{}, err
	}
	detail, err := api.GetRequestTraceDetail(traceID)
	if err != nil {
		return store.PinnedTraceRecord{}, err
	}
	detail = redactTraceDetail(detail)
	trimmed, raw, err := trimTraceDetailToCap(detail, maxTraceBundleBytes, nil)
	if err != nil {
		return store.PinnedTraceRecord{}, fmt.Errorf("pin trace: %w", err)
	}
	return deps.DB.SavePinnedTrace(store.PinnedTraceRecord{
		ID:          trimmed.Summary.ID,
		ExchangeID:  trimmed.Summary.ExchangeID,
		RequestID:   trimmed.Summary.RequestID,
		Method:      trimmed.Summary.Method,
		URL:         trimmed.Summary.URL,
		Host:        trimmed.Summary.Host,
		StatusCode:  trimmed.Summary.StatusCode,
		DurationMs:  trimmed.Summary.DurationMs,
		CapturedAt:  trimmed.Summary.CapturedAt,
		StartedAtMs: trimmed.Summary.StartedAtMs,
		DetailJSON:  string(raw),
	})
}

// UnpinRequestTrace removes a pinned trace snapshot from SQLite.
func (api *HTTPAPI) UnpinRequestTrace(traceID string) error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	return deps.DB.DeletePinnedTrace(traceID)
}

// ListPinnedRequestTraces returns summaries of pinned request traces persisted in SQLite.
func (api *HTTPAPI) ListPinnedRequestTraces(limit int) ([]RequestTraceSummary, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	recs, err := deps.DB.ListPinnedTraces(limit)
	if err != nil {
		return nil, err
	}
	out := make([]RequestTraceSummary, 0, len(recs))
	for _, r := range recs {
		var detail RequestTraceDetail
		if json.Unmarshal([]byte(r.DetailJSON), &detail) == nil && detail.Summary.ID != "" {
			out = append(out, detail.Summary)
			continue
		}
		out = append(out, RequestTraceSummary{
			ID:          r.ID,
			ExchangeID:  r.ExchangeID,
			RequestID:   r.RequestID,
			Method:      r.Method,
			URL:         r.URL,
			Host:        r.Host,
			StatusCode:  r.StatusCode,
			DurationMs:  r.DurationMs,
			CapturedAt:  r.CapturedAt,
			StartedAtMs: r.StartedAtMs,
		})
	}
	return out, nil
}

// ClearRequestTraces drops all buffered request traces and correlated SQL activity entries.
func (api *HTTPAPI) ClearRequestTraces() {
	if _, _, err := api.m.server(); err != nil {
		return
	}
	ts := api.m.traceStore()
	ts.mu.Lock()
	ts.traces = nil
	ts.sqlActivity = nil
	ts.mu.Unlock()
}
