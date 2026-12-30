package app

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/dev0hq/dev0/internal/logs"
)

// RequestTraceStatus reports whether opt-in request trace recording is enabled and current ring counts.
type RequestTraceStatus struct {
	Enabled    bool `json:"enabled"`
	Count      int  `json:"count"`
	SQLCount   int  `json:"sqlCount"`
	RedisCount int  `json:"redisCount"`
}

// GetRequestTraceStatus returns the current request trace recording state and buffered item counts.
func (api *HTTPAPI) GetRequestTraceStatus() RequestTraceStatus {
	if _, _, err := api.m.server(); err != nil {
		return RequestTraceStatus{}
	}
	ts := api.m.traceStore()
	ts.mu.Lock()
	st := RequestTraceStatus{
		Enabled:    ts.enabled,
		Count:      len(ts.traces),
		SQLCount:   len(ts.sqlActivity),
		RedisCount: len(ts.redisActivity),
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
	redisSnap := make([]TraceRedisActivity, len(ts.redisActivity))
	copy(redisSnap, ts.redisActivity)
	ts.mu.Unlock()
	if len(recs) == 0 {
		return []RequestTraceSummary{}
	}

	// Build Redis indices once: RequestID map + timestamp-sorted slice.
	redisByReq := make(map[string][]int)
	redisByTime := make([]int, 0, len(redisSnap))
	for idx, r := range redisSnap {
		if rid := strings.ToLower(strings.TrimSpace(r.RequestID)); rid != "" {
			redisByReq[rid] = append(redisByReq[rid], idx)
		}
		if r.TimestampMs > 0 {
			redisByTime = append(redisByTime, idx)
		}
	}
	sort.Slice(redisByTime, func(i, j int) bool {
		return redisSnap[redisByTime[i]].TimestampMs < redisSnap[redisByTime[j]].TimestampMs
	})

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
	logLowRaw := make([]string, len(logSnap))
	logLowDetails := make([]string, len(logSnap))
	for idx, e := range logSnap {
		for _, rid := range logEntryRequestIDFields(e) {
			logByReq[rid] = append(logByReq[rid], idx)
		}
		if e.Raw != "" {
			logLowRaw[idx] = strings.ToLower(e.Raw)
		}
		if e.Details != "" {
			logLowDetails[idx] = strings.ToLower(e.Details)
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

		// Count correlated Redis entries (capped at maxTraceItemsPerRequest, deduplicated).
		seenRedis := make(map[int]struct{})
		if reqKey != "" {
			for _, idx := range redisByReq[reqKey] {
				seenRedis[idx] = struct{}{}
				if len(seenRedis) >= maxTraceItemsPerRequest {
					break
				}
			}
		}
		if len(seenRedis) < maxTraceItemsPerRequest && summary.StartedAtMs > 0 {
			lo := sort.Search(len(redisByTime), func(i int) bool {
				return redisSnap[redisByTime[i]].TimestampMs >= winStart
			})
			for i := lo; i < len(redisByTime) && len(seenRedis) < maxTraceItemsPerRequest; i++ {
				idx := redisByTime[i]
				if redisSnap[idx].TimestampMs > winEnd {
					break
				}
				seenRedis[idx] = struct{}{}
			}
		}
		summary.RedisCount = len(seenRedis)

		// Count correlated log entries (aligned with logEntryMatchesRequestID, capped at maxTraceItemsPerRequest, deduplicated).
		seenLog := make(map[int]struct{})
		if reqKey != "" {
			for _, idx := range logByReq[reqKey] {
				seenLog[idx] = struct{}{}
				if len(seenLog) >= maxTraceItemsPerRequest {
					break
				}
			}
			for idx := 0; idx < len(logSnap) && len(seenLog) < maxTraceItemsPerRequest; idx++ {
				if _, already := seenLog[idx]; already {
					continue
				}
				if (logLowRaw[idx] != "" && strings.Contains(logLowRaw[idx], reqKey)) ||
					(logLowDetails[idx] != "" && strings.Contains(logLowDetails[idx], reqKey)) {
					seenLog[idx] = struct{}{}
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
