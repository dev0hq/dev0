package services

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
)

func TestRenderArgsSubstitutesPlaceholders(t *testing.T) {
	got, err := RenderArgs(
		[]string{"--bind={{.BindAddr}}", "--port={{.Port}}", "-D", "{{.DataDir}}"},
		map[string]string{"BindAddr": "127.0.0.1", "Port": "5432", "DataDir": `C:\data`},
	)
	if err != nil {
		t.Fatalf("RenderArgs: %v", err)
	}
	if got[0] != "--bind=127.0.0.1" || got[1] != "--port=5432" || got[3] != `C:\data` {
		t.Fatalf("unexpected rendered args: %#v", got)
	}
}

func TestIsPortOpenDetectsListener(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	if !IsPortOpen("127.0.0.1", port, 200*time.Millisecond) {
		t.Fatalf("expected open port %d", port)
	}
	_ = ln.Close()
	if IsPortOpen("127.0.0.1", port, 120*time.Millisecond) {
		t.Fatalf("expected closed port %d", port)
	}
}

func TestSetBinaryOverrideValidation(t *testing.T) {
	tmp := t.TempDir()
	paths := config.Paths{BaseDir: tmp, RuntimesDir: filepath.Join(tmp, "runtimes"), LogsDir: filepath.Join(tmp, "logs")}
	mgr, err := NewManager(paths, "127.0.0.1", nil, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	if err := mgr.SetBinaryOverride("svc", `\\server\share\app.exe`); err == nil {
		t.Fatal("expected UNC rejection")
	}
	if err := mgr.SetBinaryOverride("svc", tmp); err == nil {
		t.Fatal("expected directory rejection")
	}
	txtFile := filepath.Join(tmp, "script.bat")
	_ = os.WriteFile(txtFile, []byte("echo hi"), 0o644)
	if err := mgr.SetBinaryOverride("svc", txtFile); err == nil {
		t.Fatal("expected non-.exe/.com rejection on Windows")
	}
	exeFile := filepath.Join(tmp, "app.exe")
	_ = os.WriteFile(exeFile, []byte("MZ"), 0o755)
	if err := mgr.SetBinaryOverride("svc", exeFile); err != nil {
		t.Fatalf("expected valid .exe override to succeed, got %v", err)
	}
}

func TestStartWatcherRejectsBadWorkDir(t *testing.T) {
	tmp := t.TempDir()
	paths := config.Paths{BaseDir: tmp, RuntimesDir: filepath.Join(tmp, "runtimes"), LogsDir: filepath.Join(tmp, "logs")}
	mgr, err := NewManager(paths, "127.0.0.1", nil, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	if _, err := mgr.StartWatcher("site", "w", "echo hi", `\\server\share`); err == nil {
		t.Fatal("expected UNC workDir rejection")
	}
	if _, err := mgr.StartWatcher("site", "w", "echo hi", filepath.Join(tmp, "missing")); err == nil {
		t.Fatal("expected missing workDir rejection")
	}
}

func TestProbeHealthEnforcesLoopbackAndNoRedirect(t *testing.T) {
	if ProbeHealth("http:https://example.com/health", "127.0.0.1", 200*time.Millisecond) {
		t.Fatal("expected non-loopback probe to be rejected")
	}
	if ProbeHealth("http:http://user:pass@127.0.0.1:8080/health", "127.0.0.1", 200*time.Millisecond) {
		t.Fatal("expected userinfo probe to be rejected")
	}

	var hitTarget bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitTarget = true
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redir.Close()

	if !ProbeHealth("http:"+redir.URL, "127.0.0.1", time.Second) {
		t.Fatal("expected 302 from loopback without redirect follow to return true (<500)")
	}
	if hitTarget {
		t.Fatal("expected ProbeHealth not to follow redirects")
	}
}
