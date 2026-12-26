package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/mailpit"
	"github.com/dev0hq/dev0/internal/store"
)

func TestRequestTraceCorrelationAndRedaction(t *testing.T) {
	logBuf := logs.NewRingBuffer(200)
	logsMod := NewLogsModule(logBuf)
	httpMod := NewHTTPModule()

	host := NewModuleHost(Deps{})
	if err := host.Register(logsMod); err != nil {
		t.Fatalf("register logs: %v", err)
	}
	if err := host.Register(httpMod); err != nil {
		t.Fatalf("register http: %v", err)
	}
	deps := Deps{Host: host, StopCtx: context.Background(), Log: func(string, string, string) {}}
	host.SetDeps(deps)
	if err := logsMod.Init(deps); err != nil {
		t.Fatalf("init logs: %v", err)
	}
	if err := httpMod.Init(deps); err != nil {
		t.Fatalf("init http: %v", err)
	}
	t.Cleanup(func() {
		stopTrafficProxyForModule(httpMod)
		traceStores.Delete(httpMod)
		_ = httpMod.Close()
		_ = logsMod.Close()
	})

	now := time.Now().UTC()
	ts := httpMod.traceStore()
	ts.mailpitFetcher = func(_, _ string, _, _ int) (mailpit.MessagePage, error) {
		return mailpit.MessagePage{
			Messages: []mailpit.MessageSummary{
				{
					ID:      "mail-1",
					From:    "app@dev0.test",
					To:      "user@dev0.test",
					Subject: "Welcome req-abc-123",
					Snippet: "token=ghp_1234567890abcdef1234567890abcdef1234",
					Created: now.Format(time.RFC3339Nano),
				},
				{
					ID:      "mail-old",
					From:    "old@dev0.test",
					To:      "user@dev0.test",
					Subject: "Unrelated",
					Created: now.Add(-10 * time.Minute).Format(time.RFC3339Nano),
				},
			},
		}, nil
	}

	// Disabled by default (opt-in).
	if st := httpMod.api.GetRequestTraceStatus(); st.Enabled || st.Count != 0 || st.SQLCount != 0 {
		t.Fatalf("expected disabled empty trace status by default, got %+v", st)
	}
	httpMod.RecordCapturedExchange(httpclient.CapturedExchange{
		ID:         "ignored-ex",
		Method:     "GET",
		URL:        "http://app.test/ignored",
		Host:       "app.test",
		StatusCode: 200,
		DurationMs: 10,
		CapturedAt: now.Format(time.RFC3339Nano),
	})
	if got := httpMod.api.ListRequestTraces(10); len(got) != 0 {
		t.Fatalf("expected 0 traces when disabled, got %d", len(got))
	}

	// Enable tracing and record correlated SQL, log, and mail.
	if !httpMod.api.SetRequestTraceEnabled(true) {
		t.Fatal("expected tracing enabled")
	}
	if st := httpMod.api.GetRequestTraceStatus(); !st.Enabled {
		t.Fatalf("expected enabled trace status, got %+v", st)
	}
	httpMod.RecordSQLActivity(TraceSQLActivity{
		TimestampMs: now.UnixMilli(),
		Database:    "app_db",
		Query:       "SELECT * FROM users WHERE password='supersecretpassword'",
		DurationMs:  4,
		RequestID:   "req-abc-123",
	})
	httpMod.RecordSQLActivity(TraceSQLActivity{
		TimestampMs: now.Add(-5 * time.Minute).UnixMilli(),
		Database:    "app_db",
		Query:       "SELECT 1",
		DurationMs:  1,
		RequestID:   "other-req",
	})
	logBuf.AppendEntry(logs.Entry{
		TS:          now.Format(time.RFC3339Nano),
		TSUnixMilli: now.UnixMilli(),
		Source:      "php",
		Level:       "info",
		Message:     "Handled request",
		Raw:         "Handled request req-abc-123",
		Fields:      map[string]string{"request_id": "req-abc-123"},
	})
	httpMod.RecordCapturedExchange(httpclient.CapturedExchange{
		ID:         "ex-trace-1",
		Method:     "POST",
		URL:        "http://app.test/signup",
		Host:       "app.test",
		StatusCode: 201,
		DurationMs: 25,
		ReqHeaders: map[string]string{
			"X-Request-Id":  "req-abc-123",
			"Authorization": "Bearer live_tok",
		},
		RespHeaders: map[string]string{
			"Set-Cookie": "sid=secret_sid",
		},
		CapturedAt: now.Format(time.RFC3339Nano),
	})

	summaries := httpMod.api.ListRequestTraces(10)
	if len(summaries) != 1 {
		t.Fatalf("expected 1 trace summary, got %d", len(summaries))
	}
	if summaries[0].RequestID != "req-abc-123" || summaries[0].SQLCount != 1 || summaries[0].LogCount != 1 {
		t.Fatalf("unexpected summary: %+v", summaries[0])
	}

	detail, err := httpMod.api.GetRequestTraceDetail(summaries[0].ID)
	if err != nil {
		t.Fatalf("GetRequestTraceDetail: %v", err)
	}
	if len(detail.SQLQueries) != 1 || len(detail.Logs) != 1 || len(detail.Emails) != 1 {
		t.Fatalf("unexpected correlated counts: sql=%d logs=%d mail=%d", len(detail.SQLQueries), len(detail.Logs), len(detail.Emails))
	}
	if detail.ReqHeaders["Authorization"] != "[REDACTED]" || detail.RespHeaders["Set-Cookie"] != "[REDACTED]" {
		t.Fatalf("expected headers redacted: req=%+v resp=%+v", detail.ReqHeaders, detail.RespHeaders)
	}
	if strings.Contains(detail.SQLQueries[0].Query, "supersecretpassword") {
		t.Fatalf("expected SQL password redacted: %q", detail.SQLQueries[0].Query)
	}
	if strings.Contains(detail.Emails[0].Snippet, "ghp_1234567890abcdef1234567890abcdef1234") {
		t.Fatalf("expected Mailpit secret redacted: %q", detail.Emails[0].Snippet)
	}

	if _, err := httpMod.api.GetRequestTraceDetail("missing-id"); err == nil {
		t.Fatal("expected error for unknown trace ID")
	}

	httpMod.api.ClearRequestTraces()
	if got := httpMod.api.ListRequestTraces(10); len(got) != 0 {
		t.Fatalf("expected empty traces after clear, got %d", len(got))
	}
	if st := httpMod.api.GetRequestTraceStatus(); !st.Enabled || st.Count != 0 || st.SQLCount != 0 {
		t.Fatalf("expected cleared counts while staying enabled, got %+v", st)
	}
}

func TestDBQueryExecutionRecordsSQLTraceActivity(t *testing.T) {
	baseDir := t.TempDir()
	metaDB, err := store.Open(filepath.Join(baseDir, "dev0.sqlite"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = metaDB.Close() })

	conn := store.DBConnection{
		ID:       "sqlite-trace",
		Label:    "Trace SQLite",
		Engine:   "sqlite",
		FilePath: filepath.Join(baseDir, "app.sqlite"),
		Env:      "local",
	}
	if err := metaDB.SaveDBConnection(conn); err != nil {
		t.Fatalf("SaveDBConnection: %v", err)
	}

	httpMod := NewHTTPModule()
	dbMod := NewDBModule()
	host := NewModuleHost(Deps{})
	if err := host.Register(httpMod); err != nil {
		t.Fatalf("register http: %v", err)
	}
	if err := host.Register(dbMod); err != nil {
		t.Fatalf("register db: %v", err)
	}
	deps := Deps{
		Host:    host,
		DB:      metaDB,
		Secrets: newMemSecrets(),
		Config:  func() config.Config { return config.Config{SafeModeDefault: true} },
		StopCtx: context.Background(),
		Log:     func(string, string, string) {},
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			return conn, "", nil
		},
	}
	host.SetDeps(deps)
	if err := httpMod.Init(deps); err != nil {
		t.Fatalf("init http: %v", err)
	}
	if err := dbMod.Init(deps); err != nil {
		t.Fatalf("init db: %v", err)
	}
	t.Cleanup(func() {
		stopTrafficProxyForModule(httpMod)
		traceStores.Delete(httpMod)
		_ = httpMod.Close()
		_ = dbMod.Close()
	})

	httpMod.api.SetRequestTraceEnabled(true)
	if _, err := dbMod.api.RunDBQuery("q-trace-1", conn.ID, "SELECT 42 AS answer", 10, 0); err != nil {
		t.Fatalf("RunDBQuery: %v", err)
	}
	if st := httpMod.api.GetRequestTraceStatus(); st.SQLCount != 1 {
		t.Fatalf("expected SQLCount=1 after RunDBQuery, got %+v", st)
	}
	ts := httpMod.traceStore()
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if len(ts.sqlActivity) != 1 || ts.sqlActivity[0].Query != "SELECT 42 AS answer" || ts.sqlActivity[0].ConnectionID != conn.ID {
		t.Fatalf("unexpected recorded SQL activity: %+v", ts.sqlActivity)
	}
}
