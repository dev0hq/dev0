package app

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

func TestHTTPModuleCloseStopsTrafficProxyAndEmitsEvents(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	bus := NewEventBus()
	trafficCh := make(chan httpclient.CapturedExchange, 4)
	unsubTraffic := Subscribe(bus, "http:traffic-captured", func(ex httpclient.CapturedExchange) {
		trafficCh <- ex
	})
	defer unsubTraffic()

	var (
		mu      sync.Mutex
		emitted []string
	)
	mod := NewHTTPModule()
	if err := mod.Init(Deps{
		Bus: bus,
		Log: func(string, string, string) {},
		EventsEmit: func(event string, _ ...any) {
			mu.Lock()
			emitted = append(emitted, event)
			mu.Unlock()
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}

	st, err := mod.api.StartTrafficProxy(upstream.URL)
	if err != nil {
		t.Fatalf("StartTrafficProxy: %v", err)
	}
	if !st.Running || st.ListenAddr == "" {
		t.Fatalf("expected running traffic proxy, got %+v", st)
	}

	resp, err := http.Get("http://" + st.ListenAddr + "/ping")
	if err != nil {
		t.Fatalf("GET through traffic proxy: %v", err)
	}
	_ = resp.Body.Close()

	select {
	case ex := <-trafficCh:
		if ex.Method != http.MethodGet || ex.StatusCode != http.StatusOK {
			t.Fatalf("unexpected captured exchange: %+v", ex)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for http:traffic-captured EventBus message")
	}

	mu.Lock()
	sawTrafficEmit := false
	for _, ev := range emitted {
		if ev == "http:traffic-captured" {
			sawTrafficEmit = true
		}
	}
	mu.Unlock()
	if !sawTrafficEmit {
		t.Fatalf("expected EventsEmit(http:traffic-captured), got %v", emitted)
	}

	if err := mod.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, loaded := trafficProxies.Load(mod); loaded {
		t.Fatal("expected trafficProxies entry to be deleted on Close")
	}

	conn, dialErr := net.DialTimeout("tcp", st.ListenAddr, 300*time.Millisecond)
	if dialErr == nil {
		_ = conn.Close()
		t.Fatalf("traffic proxy listener %s is still accepting connections after Close()", st.ListenAddr)
	}
}

func TestHTTPModuleWebhookEmitsEventBusAndWailsEvent(t *testing.T) {
	bus := NewEventBus()
	whCh := make(chan httpclient.WebhookEvent, 4)
	unsub := Subscribe(bus, "http:webhook-event", func(ev httpclient.WebhookEvent) {
		whCh <- ev
	})
	defer unsub()

	emitCh := make(chan string, 4)
	mod := NewHTTPModule()
	if err := mod.Init(Deps{
		Bus: bus,
		Log: func(string, string, string) {},
		EventsEmit: func(event string, _ ...any) {
			emitCh <- event
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = mod.Close() }()

	// Pick an ephemeral free port on loopback.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	if err := mod.api.StartWebhookCatcher(port); err != nil {
		t.Fatalf("StartWebhookCatcher(%d): %v", port, err)
	}

	resp, err := http.Post("http://127.0.0.1:"+itoa(port)+"/hooks/stripe", "application/json", strings.NewReader(`{"id":"evt_1"}`))
	if err != nil {
		t.Fatalf("POST webhook: %v", err)
	}
	_ = resp.Body.Close()

	select {
	case ev := <-whCh:
		if ev.Method != http.MethodPost || ev.Path != "/hooks/stripe" {
			t.Fatalf("unexpected webhook event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for http:webhook-event EventBus message")
	}

	select {
	case name := <-emitCh:
		if name != "http:webhook-event" {
			t.Fatalf("expected http:webhook-event, got %q", name)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for EventsEmit(http:webhook-event)")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [16]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestHTTPInterpolationSessionVarsAndHistoryRedaction(t *testing.T) {
	var (
		mu          sync.Mutex
		gotPath     string
		gotAuth     string
		gotCustom   string
		gotBodyText string
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotPath = r.URL.RequestURI()
		gotAuth = r.Header.Get("Authorization")
		gotCustom = r.Header.Get("X-Env")
		gotBodyText = string(b)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	dbPath := filepath.Join(t.TempDir(), "http.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	mod := NewHTTPModule()
	if err := db.ApplyModuleMigrations("http", mod.Migrations()); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	if err := mod.Init(Deps{DB: db, Log: func(string, string, string) {}}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = mod.Close() })

	env, err := mod.api.SaveHTTPEnvironment(HTTPEnvironment{
		Name: "Local",
		Variables: map[string]string{
			"baseUrl": upstream.URL,
			"envName": "from-env",
			"version": "v2",
		},
	})
	if err != nil {
		t.Fatalf("SaveHTTPEnvironment: %v", err)
	}
	if err := mod.api.SetActiveHTTPEnvironment(env.ID); err != nil {
		t.Fatalf("SetActiveHTTPEnvironment: %v", err)
	}
	if got := mod.api.GetActiveHTTPEnvironment(); got != env.ID {
		t.Fatalf("expected active env %q, got %q", env.ID, got)
	}

	const secretToken = "ghp_super_secret_session_token_987654321"
	if err := mod.api.SetSessionVar("envName", "from-session"); err != nil {
		t.Fatalf("SetSessionVar envName: %v", err)
	}
	if err := mod.api.SetSessionVar("api_token", secretToken); err != nil {
		t.Fatalf("SetSessionVar api_token: %v", err)
	}

	// Verify GetSessionVars masks secret values.
	sessViews := mod.api.GetSessionVars()
	if len(sessViews) != 2 {
		t.Fatalf("expected 2 session vars, got %+v", sessViews)
	}
	for _, sv := range sessViews {
		if sv.Key == "api_token" {
			if !sv.IsSecret || strings.Contains(sv.Value, secretToken) {
				t.Fatalf("secret session var was not masked: %+v", sv)
			}
		}
		if sv.Key == "envName" {
			if sv.IsSecret || sv.Value != "from-session" {
				t.Fatalf("unexpected non-secret session var: %+v", sv)
			}
		}
	}

	resp, err := mod.api.SendHTTPRequestTracked("req-1", httpclient.Request{
		Method: "POST",
		URL:    "{{baseUrl}}/api/{{version}}/items?tok={{api_token}}",
		Headers: map[string]string{
			"X-Env": "{{envName}}",
		},
		Body:      `{"token":"{{api_token}}"}`,
		AuthType:  "bearer",
		AuthToken: "{{api_token}}",
	})
	if err != nil {
		t.Fatalf("SendHTTPRequestTracked: %v", err)
	}
	if resp.Status != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.Status)
	}

	mu.Lock()
	path, auth, custom, bodyText := gotPath, gotAuth, gotCustom, gotBodyText
	mu.Unlock()
	if path != "/api/v2/items?tok="+secretToken {
		t.Fatalf("unexpected interpolated path: %q", path)
	}
	if auth != "Bearer "+secretToken {
		t.Fatalf("unexpected interpolated Authorization: %q", auth)
	}
	if custom != "from-session" {
		t.Fatalf("expected sessionVars to override envVars, got %q", custom)
	}
	if bodyText != `{"token":"`+secretToken+`"}` {
		t.Fatalf("unexpected interpolated body: %q", bodyText)
	}

	// Verify secret variable value NEVER landed in SQLite http_history!
	var rawHistory string
	if err := db.SQL().QueryRow(`SELECT request_json FROM http_history ORDER BY id DESC LIMIT 1`).Scan(&rawHistory); err != nil {
		t.Fatalf("query http_history: %v", err)
	}
	if strings.Contains(rawHistory, secretToken) {
		t.Fatalf("secret variable value leaked into http_history SQLite row: %s", rawHistory)
	}
	if !strings.Contains(rawHistory, "{{baseUrl}}") {
		t.Fatalf("expected uninterpolated template preserved in http_history, got: %s", rawHistory)
	}

	mod.api.ClearSessionVars()
	if got := mod.api.GetSessionVars(); len(got) != 0 {
		t.Fatalf("expected empty session vars after clear, got %+v", got)
	}
}
