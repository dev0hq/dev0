package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTrafficProxyRPCMethods(t *testing.T) {
	m := NewHTTPModule()
	if _, err := m.api.StartTrafficProxy("http://127.0.0.1:8000"); err == nil {
		t.Fatal("expected error when http module is not initialized")
	}

	if err := m.Init(Deps{}); err != nil {
		t.Fatalf("init http module: %v", err)
	}
	t.Cleanup(func() {
		stopTrafficProxyForModule(m)
		_ = m.Close()
	})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Set-Cookie", "sid=abc123")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer upstream.Close()

	if _, err := m.api.StartTrafficProxy("http://example.com"); err == nil {
		t.Fatal("expected non-loopback target rejected by StartTrafficProxy")
	}

	st, err := m.api.StartTrafficProxy(upstream.URL)
	if err != nil {
		t.Fatalf("StartTrafficProxy failed: %v", err)
	}
	if !st.Running || !strings.HasPrefix(st.ListenAddr, "127.0.0.1:") {
		t.Fatalf("unexpected proxy status: %+v", st)
	}

	req, err := http.NewRequest(http.MethodGet, "http://"+st.ListenAddr+"/health", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer ghp_1234567890abcdef1234567890abcdef1234")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET via traffic proxy failed: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	captured := m.api.ListCapturedTraffic(10)
	if len(captured) != 1 {
		t.Fatalf("expected 1 captured exchange, got %d", len(captured))
	}
	if captured[0].ReqHeaders["Authorization"] != "[REDACTED]" {
		t.Errorf("expected Authorization redacted, got %q", captured[0].ReqHeaders["Authorization"])
	}
	if captured[0].RespHeaders["Set-Cookie"] != "[REDACTED]" {
		t.Errorf("expected Set-Cookie redacted, got %q", captured[0].RespHeaders["Set-Cookie"])
	}
	if m.api.TrafficProxyStatus().Count != 1 {
		t.Errorf("expected status count 1, got %d", m.api.TrafficProxyStatus().Count)
	}

	m.api.ClearCapturedTraffic()
	if got := m.api.ListCapturedTraffic(10); len(got) != 0 {
		t.Fatalf("expected empty list after ClearCapturedTraffic, got %d", len(got))
	}
	if err := m.api.StopTrafficProxy(); err != nil {
		t.Fatalf("StopTrafficProxy failed: %v", err)
	}
	if m.api.TrafficProxyStatus().Running {
		t.Fatal("expected proxy stopped")
	}
}
