package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/httpclient"
)

func TestTraceTimelineExportsOTLPAndChromeJSON(t *testing.T) {
	httpMod := NewHTTPModule()
	if err := httpMod.Init(Deps{StopCtx: context.Background(), Log: func(string, string, string) {}}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() {
		stopTrafficProxyForModule(httpMod)
		traceStores.Delete(httpMod)
		_ = httpMod.Close()
	})

	httpMod.api.SetRequestTraceEnabled(true)
	now := time.Now().UTC()
	httpMod.RecordSQLActivity(TraceSQLActivity{
		TimestampMs:  now.Add(4 * time.Millisecond).UnixMilli(),
		ConnectionID: "pg-local",
		Query:        "SELECT * FROM users WHERE password='supersecretpassword'",
		DurationMs:   6,
		RequestID:    "req-exp-1",
	})
	httpMod.RecordRedisActivity(TraceRedisActivity{
		TimestampMs:  now.Add(11 * time.Millisecond).UnixMilli(),
		ConnectionID: "redis-local",
		Command:      "AUTH secret_token_12345",
		DurationMs:   2,
		RequestID:    "req-exp-1",
	})
	httpMod.RecordCapturedExchange(httpclient.CapturedExchange{
		ID:         "ex-exp-1",
		Method:     "GET",
		URL:        "http://app.test/profile",
		Host:       "app.test",
		StatusCode: 200,
		DurationMs: 25,
		ReqHeaders: map[string]string{"X-Request-Id": "req-exp-1"},
		CapturedAt: now.Add(25 * time.Millisecond).Format(time.RFC3339Nano),
	})

	list := httpMod.api.ListRequestTraces(5)
	if len(list) != 1 {
		t.Fatalf("expected 1 trace, got %d", len(list))
	}
	id := list[0].ID

	otlpRaw, err := httpMod.api.ExportRequestTraceOTLP(id)
	if err != nil {
		t.Fatalf("ExportRequestTraceOTLP: %v", err)
	}
	if strings.Contains(otlpRaw, "supersecretpassword") || strings.Contains(otlpRaw, "secret_token_12345") {
		t.Fatalf("OTLP export leaked secret: %s", otlpRaw)
	}
	var otlp map[string]any
	if err := json.Unmarshal([]byte(otlpRaw), &otlp); err != nil {
		t.Fatalf("invalid OTLP JSON: %v", err)
	}
	rs, ok := otlp["resourceSpans"].([]any)
	if !ok || len(rs) != 1 {
		t.Fatalf("unexpected OTLP resourceSpans: %+v", otlp)
	}

	chromeRaw, err := httpMod.api.ExportRequestTraceChrome(id)
	if err != nil {
		t.Fatalf("ExportRequestTraceChrome: %v", err)
	}
	if strings.Contains(chromeRaw, "supersecretpassword") || strings.Contains(chromeRaw, "secret_token_12345") {
		t.Fatalf("Chrome trace export leaked secret: %s", chromeRaw)
	}
	var chrome map[string]any
	if err := json.Unmarshal([]byte(chromeRaw), &chrome); err != nil {
		t.Fatalf("invalid Chrome trace JSON: %v", err)
	}
	evs, ok := chrome["traceEvents"].([]any)
	if !ok || len(evs) < 8 { // 5 metadata threads + 3 spans
		t.Fatalf("expected >=8 chrome trace events, got %d", len(evs))
	}
}

func TestMarshalCappedTracePropagatesErrors(t *testing.T) {
	sentinel := errors.New("marshal boom")
	_, err := marshalCappedTrace(RequestTraceDetail{}, maxTraceBundleBytes, func(RequestTraceDetail) ([]byte, error) {
		return nil, sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel marshal error propagated, got %v", err)
	}
}
