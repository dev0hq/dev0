package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/mcpcore"
)

func TestV9TraceTimelineOrderingAndRedaction(t *testing.T) {
	hm := NewHTTPModule()
	hm.traceStore().enabled = true
	base := time.Now().UnixMilli()

	// Record Redis activity containing a secret token — must be redacted.
	hm.RecordRedisActivity(TraceRedisActivity{
		TimestampMs:  base + 15,
		ConnectionID: "local-redis",
		Command:      "SET session:1 Bearer sk-secret1234567890abcdef",
		DurationMs:   4,
		RequestID:    "req-v9-1",
	})

	// Disabled ring drops entries without panicking.
	hm.traceStore().enabled = false
	hm.RecordRedisActivity(TraceRedisActivity{
		TimestampMs: base + 20,
		Command:     "GET ignored",
		RequestID:   "req-v9-1",
	})
	hm.traceStore().enabled = true

	redisHits := hm.correlateRedisActivity("req-v9-1", base, base+100)
	if len(redisHits) != 1 {
		t.Fatalf("expected 1 correlated redis hit, got %d", len(redisHits))
	}
	if strings.Contains(redisHits[0].Command, "sk-secret1234567890abcdef") {
		t.Fatalf("expected secret token redacted from Redis trace, got %q", redisHits[0].Command)
	}

	detail := RequestTraceDetail{
		Summary: RequestTraceSummary{
			ID:          "tr-1",
			Method:      "POST",
			Host:        "api.test",
			StatusCode:  201,
			StartedAtMs: base,
			DurationMs:  50,
		},
		SQLQueries: []TraceSQLActivity{
			{ID: "q1", Query: "SELECT 1", TimestampMs: base + 5, DurationMs: 12},
		},
		RedisCommands: redisHits,
		Logs: []TraceLogEntry{
			{ID: 7, Source: "php", Level: "error", Message: "boom", TSUnixMilli: base + 30},
		},
		Emails: []TraceMailSummary{
			{ID: "m1", Subject: "Welcome", Created: time.UnixMilli(base + 45).UTC().Format(time.RFC3339)},
		},
	}

	tl := buildTraceTimeline(detail)
	if len(tl.Spans) != 5 {
		t.Fatalf("expected 5 spans (http+sql+redis+log+mail), got %d", len(tl.Spans))
	}
	if tl.Spans[0].Kind != "http" || tl.Spans[0].OffsetMs != 0 {
		t.Fatalf("expected http span first at offset 0, got %+v", tl.Spans[0])
	}
	for i := 1; i < len(tl.Spans); i++ {
		if tl.Spans[i].OffsetMs < tl.Spans[i-1].OffsetMs {
			t.Fatalf("spans out of chronological order at %d: %+v < %+v", i, tl.Spans[i], tl.Spans[i-1])
		}
	}
	if tl.TotalMs < 50 {
		t.Fatalf("expected TotalMs >= 50, got %d", tl.TotalMs)
	}
}

func TestV9MCPv4SessionStoreTTLAndEviction(t *testing.T) {
	st := mcpcore.NewSessionStore(25*time.Millisecond, maxInProcessMCPSessions)
	id, err := st.Create(MCPProtocolVersionV4)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !st.Touch(id) {
		t.Fatal("expected fresh session to touch")
	}
	sub := &mcpcore.NotifySub{SessionID: id, Ch: make(chan mcpcore.Notification, 1)}
	if !st.AttachSub(id, 1, sub) {
		t.Fatal("expected attachSub to succeed on active session")
	}
	deleted := make(chan string, 1)
	st.SetOnDelete(func(sid string) { deleted <- sid })

	time.Sleep(40 * time.Millisecond)
	if st.Touch(id) {
		t.Fatal("expected expired session touch to return false")
	}
	select {
	case got := <-deleted:
		if got != id {
			t.Fatalf("onDelete got %q, want %q", got, id)
		}
	default:
		t.Fatal("expected onDelete callback when session expired")
	}
	if st.AttachSub(id, 2, sub) {
		t.Fatal("expected attachSub to fail on expired session")
	}

	// Negotiate version + Accept header checks.
	if got := negotiateAppMCPProtocolVersion([]byte(`{"protocolVersion":"2024-11-05"}`)); got != MCPProtocolVersionLegacy {
		t.Fatalf("got %q, want %q", got, MCPProtocolVersionLegacy)
	}
	if got := negotiateAppMCPProtocolVersion([]byte(`{"protocolVersion":"2025-03-26"}`)); got != MCPProtocolVersionV4 {
		t.Fatalf("got %q, want %q", got, MCPProtocolVersionV4)
	}
	if !mcpWantsSSEResponse("text/event-stream, application/json;q=0.5") {
		t.Fatal("expected SSE preferred")
	}
	if mcpWantsSSEResponse("application/json;q=1.0, text/event-stream;q=0.2") {
		t.Fatal("expected JSON preferred over lower-q SSE")
	}
}

func TestV9DBAnalyticsJSONLAndCancel(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	content := strings.Join([]string{
		`{"id":1,"service":"api","ms":12}`,
		`{"id":2,"service":"worker","ms":45}`,
		`{"id":3,"service":"api","ms":18}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	summary, err := db.InspectAnalyticsFile(path, "jsonl")
	if err != nil {
		t.Fatalf("InspectAnalyticsFile: %v", err)
	}
	if summary.Format != "jsonl" || summary.RowCount != 3 {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	res, err := db.RunFileAnalyticsQuery(context.Background(), db.FileAnalyticsRequest{
		Sources: []db.AnalyticsSourceSpec{{Table: "ev", Path: path, Format: "jsonl"}},
		SQL:     "SELECT service, COUNT(*) AS cnt FROM ev GROUP BY service ORDER BY service",
	})
	if err != nil {
		t.Fatalf("RunFileAnalyticsQuery: %v", err)
	}
	if res.RowCount != 2 {
		t.Fatalf("expected 2 grouped rows, got %d (%+v)", res.RowCount, res.Rows)
	}

	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := db.RunFileAnalyticsQuery(cancelledCtx, db.FileAnalyticsRequest{
		Sources: []db.AnalyticsSourceSpec{{Table: "ev", Path: path, Format: "jsonl"}},
		SQL:     "SELECT * FROM ev",
	}); err == nil {
		t.Fatal("expected cancelled context error from RunFileAnalyticsQuery")
	}
}
