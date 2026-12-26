package app

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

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
	for i := range detail.RedisCommands {
		detail.RedisCommands[i].Command = store.Redact(detail.RedisCommands[i].Command)
		detail.RedisCommands[i].Error = store.Redact(detail.RedisCommands[i].Error)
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
		d.RedisCommands = d.RedisCommands[:min(len(d.RedisCommands), caps[1])]
		d.Emails = d.Emails[:min(len(d.Emails), caps[2])]
		d.Summary.LogCount = len(d.Logs)
		d.Summary.SQLCount = len(d.SQLQueries)
		d.Summary.RedisCount = len(d.RedisCommands)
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

// ClearRequestTraces drops all buffered request traces and correlated SQL/Redis activity entries.
func (api *HTTPAPI) ClearRequestTraces() {
	if _, _, err := api.m.server(); err != nil {
		return
	}
	ts := api.m.traceStore()
	ts.mu.Lock()
	ts.traces = nil
	ts.sqlActivity = nil
	ts.redisActivity = nil
	ts.mu.Unlock()
}
