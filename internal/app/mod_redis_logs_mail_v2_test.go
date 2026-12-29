package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/store"
)

func TestRedisStreamsV3ProdPrefixGuards(t *testing.T) {
	port, stopStub := startStubRedisForAPI(t)
	defer stopStub()

	db, err := store.Open(filepath.Join(t.TempDir(), "rds-v3.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	prodAlias := store.DBConnection{
		ID:     "redis-prod-eu",
		Label:  "Prod EU",
		Engine: "redis",
		Host:   "127.0.0.1",
		Port:   port,
		Env:    "prod-eu",
	}

	m := NewRedisModule()
	if err := m.Init(Deps{
		DB:     db,
		Config: func() config.Config { return config.Config{SafeModeDefault: true} },
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			return prodAlias, "", nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()

	if err := m.api.RedisStreamGroupCreate(prodAlias.ID, "k", "g", "$", true, false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd guard on RedisStreamGroupCreate for prod-eu, got %v", err)
	}
	if _, err := m.api.RedisStreamGroupDestroy(prodAlias.ID, "k", "g", false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd guard on RedisStreamGroupDestroy for prod-eu, got %v", err)
	}
	if _, err := m.api.RedisStreamClaim(prodAlias.ID, "k", "g", "c1", 0, []string{"1-0"}, false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd guard on RedisStreamClaim for prod-eu, got %v", err)
	}
	if _, err := m.api.RedisStreamAutoClaim(prodAlias.ID, "k", "g", "c1", 0, "0-0", 10, false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd guard on RedisStreamAutoClaim for prod-eu, got %v", err)
	}
	if _, err := m.api.RedisStreamTrim(prodAlias.ID, "k", 10, true, false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd guard on RedisStreamTrim for prod-eu, got %v", err)
	}
}

func TestLogsAlertsExportAndWatchSetConfinement(t *testing.T) {
	a, _ := newTestApp(t)
	logsMod := testMod[*LogsModule](t, a, "logs")
	api := logsMod.api

	var notified []string
	logsMod.mu.Lock()
	logsMod.deps.Notify = func(category, title, body string) {
		notified = append(notified, category+":"+title+":"+body)
	}
	logsMod.mu.Unlock()

	// Alert rule validation & CRUD
	if _, err := api.SaveLogAlertRule(LogAlertRule{Name: "bad", Pattern: "[unclosed"}); err == nil {
		t.Fatal("expected invalid regex rejected")
	}
	saved, err := api.SaveLogAlertRule(LogAlertRule{
		Name:        "Fatal DB",
		Source:      "php",
		MinLevel:    "warn",
		Pattern:     "deadlock|fatal",
		Enabled:     true,
		CooldownSec: 60,
	})
	if err != nil {
		t.Fatalf("SaveLogAlertRule: %v", err)
	}
	rules, err := api.ListLogAlertRules()
	if err != nil || len(rules) != 1 || rules[0].ID != saved.ID {
		t.Fatalf("unexpected rules: %+v (%v)", rules, err)
	}

	entries := []logs.Entry{
		{TS: "2026-12-26T10:00:00Z", Source: "php", Level: "err", Message: "SQL deadlock token=secret999"},
	}
	matches, err := api.EvaluateLogAlerts(entries)
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected 1 alert match, got %+v (%v)", matches, err)
	}
	if len(notified) != 1 || strings.Contains(notified[0], "secret999") {
		t.Fatalf("expected redacted shell notification, got %+v", notified)
	}
	// Second immediate evaluation should be suppressed by cooldown
	matches2, err := api.EvaluateLogAlerts(entries)
	if err != nil || len(matches2) != 0 {
		t.Fatalf("expected cooldown suppression, got %+v (%v)", matches2, err)
	}
	if err := api.DeleteLogAlertRule(saved.ID); err != nil {
		t.Fatalf("DeleteLogAlertRule: %v", err)
	}

	// Filtered export with CSV neutralization
	logsMod.idx.Add(logs.Entry{TS: "2026-12-26T10:00:00Z", Source: "nginx", Level: "err", Message: "=SUM(1,2)", Raw: "=SUM(1,2)"})
	csvOut, err := api.ExportLogs(logs.QueryV2Options{Source: "nginx"}, "csv")
	if err != nil || !strings.Contains(csvOut, "'=SUM(1,2)") {
		t.Fatalf("expected neutralized CSV export, got %q (%v)", csvOut, err)
	}

	// Watch set path confinement
	outside := filepath.Join(t.TempDir(), "outside.log")
	_ = os.WriteFile(outside, []byte("x\n"), 0o600)
	if err := api.SaveLogWatchSet("ws-1", []store.LogWatchItem{{Path: outside}}); err == nil {
		t.Fatal("expected SaveLogWatchSet to reject path outside allowed roots")
	}

	allowed := filepath.Join(a.paths.LogsDir, "allowed.log")
	if err := os.WriteFile(allowed, []byte("ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := api.SaveLogWatchSet("ws-1", []store.LogWatchItem{{Path: allowed, Parser: "plain"}}); err != nil {
		t.Fatalf("SaveLogWatchSet allowed: %v", err)
	}
	wsItems, err := api.ListLogWatchSet("ws-1")
	if err != nil || len(wsItems) != 1 {
		t.Fatalf("ListLogWatchSet: %+v (%v)", wsItems, err)
	}

	// Windows reserved attachment filename sanitization
	for _, tc := range [][2]string{
		{"CON", "_CON"},
		{"con.txt", "_con.txt"},
		{"PRN.pdf", "_PRN.pdf"},
		{"AUX", "_AUX"},
		{"NUL.log", "_NUL.log"},
		{"COM1.bin", "_COM1.bin"},
		{"LPT9.csv", "_LPT9.csv"},
		{"report.pdf", "report.pdf"},
	} {
		if got := sanitizeMailpitAttachmentName(tc[0], "1"); got != tc[1] {
			t.Fatalf("sanitizeMailpitAttachmentName(%q)=%q want %q", tc[0], got, tc[1])
		}
	}
}

func TestLogsAlertRegexLRUBoundedAndAsyncEval(t *testing.T) {
	lru := newAlertRegexLRU(2)
	r1, err := compileAlertTestRe("alpha")
	if err != nil {
		t.Fatal(err)
	}
	r2, _ := compileAlertTestRe("beta")
	r3, _ := compileAlertTestRe("gamma")
	lru.put("alpha", r1)
	lru.put("beta", r2)
	// Touch alpha so beta becomes least recently used.
	if _, ok := lru.get("alpha"); !ok {
		t.Fatal("expected alpha in LRU")
	}
	lru.put("gamma", r3)
	if lru.len() != 2 {
		t.Fatalf("expected LRU bounded to 2, got %d", lru.len())
	}
	if _, ok := lru.get("beta"); ok {
		t.Fatal("expected least-recently-used beta evicted")
	}
	if _, ok := lru.get("alpha"); !ok {
		t.Fatal("expected alpha retained after touch")
	}

	// Verify evalLiveAlert does NOT block the RingBuffer.AppendEntry caller when Notify blocks.
	a, _ := newTestApp(t)
	logsMod := testMod[*LogsModule](t, a, "logs")
	notifyStarted := make(chan struct{}, 1)
	releaseNotify := make(chan struct{})
	defer close(releaseNotify)

	rule := LogAlertRule{
		ID:          "async-rule-1",
		Name:        "Async Test",
		Source:      "app",
		MinLevel:    "warn",
		Pattern:     "boom-async",
		Enabled:     true,
		CooldownSec: 60,
	}
	logsMod.mu.Lock()
	logsMod.alertRules = []LogAlertRule{rule}
	logsMod.deps.Notify = func(_, _, _ string) {
		select {
		case notifyStarted <- struct{}{}:
		default:
		}
		<-releaseNotify
	}
	logsMod.mu.Unlock()

	done := make(chan struct{})
	go func() {
		a.logBuf.Append("app", "err", "boom-async happened")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(250 * time.Millisecond):
		t.Fatal("RingBuffer.Append blocked on evalLiveAlert Notify callback")
	}
	select {
	case <-notifyStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("expected async worker to invoke Notify callback")
	}
	logAlertCooldownMu.Lock()
	delete(logAlertLastFired, rule.ID)
	logAlertCooldownMu.Unlock()
}

func compileAlertTestRe(pattern string) (*regexp.Regexp, error) {
	return regexp.Compile("(?i)" + pattern)
}
