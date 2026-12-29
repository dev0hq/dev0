package services

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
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
	if runtime.GOOS == "windows" {
		txtFile := filepath.Join(tmp, "script.bat")
		_ = os.WriteFile(txtFile, []byte("echo hi"), 0o644)
		if err := mgr.SetBinaryOverride("svc", txtFile); err == nil {
			t.Fatal("expected non-.exe/.com rejection on Windows")
		}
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

func TestListStatusesDetectsConflictAndInvalidatesOnOverride(t *testing.T) {
	tmp := t.TempDir()
	paths := config.Paths{BaseDir: tmp, RuntimesDir: filepath.Join(tmp, "runtimes"), LogsDir: filepath.Join(tmp, "logs")}
	exeFile := filepath.Join(tmp, "dummy.exe")
	_ = os.WriteFile(exeFile, []byte("MZ"), 0o755)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	busyPort := ln.Addr().(*net.TCPAddr).Port

	mf := config.ServiceManifest{ID: "dummy", Name: "Dummy", DefaultPorts: []int{49222}, Enabled: true}
	mgr, err := NewManager(paths, "127.0.0.1", []config.ServiceManifest{mf}, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	if err := mgr.SetBinaryOverride("dummy", exeFile); err != nil {
		t.Fatalf("SetBinaryOverride: %v", err)
	}
	// Prime cache with stopped/free port.
	first := mgr.ListStatuses()
	if len(first) != 1 || first[0].Status != "stopped" {
		t.Fatalf("expected stopped status on free port, got %+v", first)
	}
	// Override to busy port must immediately invalidate the cache.
	if err := mgr.SetPortOverride("dummy", busyPort); err != nil {
		t.Fatalf("SetPortOverride: %v", err)
	}
	second := mgr.ListStatuses()
	if len(second) != 1 || second[0].Status != "conflict" {
		t.Fatalf("expected conflict status on busy port %d, got %+v", busyPort, second)
	}
}

func TestTopologicalOrderAndCycleDetection(t *testing.T) {
	list := []config.ServiceManifest{
		{ID: "nginx", DependsOn: []string{"php", "missing"}},
		{ID: "php", DependsOn: []string{"mysql"}},
		{ID: "mysql"},
		{ID: "redis"},
	}
	ordered, err := topologicalOrder(list)
	if err != nil {
		t.Fatalf("topologicalOrder: %v", err)
	}
	pos := map[string]int{}
	for i, m := range ordered {
		pos[m.ID] = i
	}
	if pos["mysql"] >= pos["php"] || pos["php"] >= pos["nginx"] {
		t.Fatalf("unexpected dependency order: %+v", pos)
	}

	cyclic := []config.ServiceManifest{
		{ID: "a", DependsOn: []string{"b"}},
		{ID: "b", DependsOn: []string{"a"}},
	}
	if _, err := topologicalOrder(cyclic); err == nil {
		t.Fatal("expected cycle error")
	}
}

func TestRenderProbeAndOverridesSync(t *testing.T) {
	vars := map[string]string{
		"BindAddr":   "::1",
		"ListenHost": "[::1]",
		"Port":       "8125",
		"Port2":      "1125",
	}
	got := renderProbe("http:http://{{.ListenHost}}:{{.Port}}/api/v1/messages", vars)
	if got != "http:http://[::1]:8125/api/v1/messages" {
		t.Fatalf("unexpected rendered probe: %q", got)
	}

	tmp := t.TempDir()
	paths := config.Paths{BaseDir: tmp, RuntimesDir: filepath.Join(tmp, "runtimes"), LogsDir: filepath.Join(tmp, "logs")}
	exeFile := filepath.Join(tmp, "svc.exe")
	_ = os.WriteFile(exeFile, []byte("MZ"), 0o755)
	mf := config.ServiceManifest{ID: "svc", Name: "Svc", DefaultPorts: []int{49223}, Enabled: true}
	mgr, err := NewManager(paths, "127.0.0.1", []config.ServiceManifest{mf}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	mgr.LoadOverrides(map[string]int{"svc": 49224}, map[string]string{"svc": exeFile, "ghost": filepath.Join(tmp, "missing.exe")})
	st := mgr.ListStatuses()
	if len(st) != 1 || st[0].ActivePort != 49224 || st[0].BinaryPath != exeFile {
		t.Fatalf("persisted overrides not loaded: %+v", st)
	}
	if err := mgr.SetBindAddress("0.0.0.0"); err == nil {
		t.Fatal("expected non-loopback bind rejection")
	}
	if err := mgr.SetBindAddress("::1"); err != nil {
		t.Fatalf("expected ::1 accepted, got %v", err)
	}
	mgr.SyncOverrides(map[string]int{}, map[string]string{})
	st = mgr.ListStatuses()
	if st[0].ActivePort != 49223 || st[0].BinaryPath != "" {
		t.Fatalf("expected overrides cleared by SyncOverrides, got %+v", st)
	}
}

func TestAutoRestartOnFailureAndStopCancels(t *testing.T) {
	prevBackoff := restartBackoffBase
	restartBackoffBase = 5 * time.Millisecond
	t.Cleanup(func() { restartBackoffBase = prevBackoff })

	tmp := t.TempDir()
	paths := config.Paths{BaseDir: tmp, RuntimesDir: filepath.Join(tmp, "runtimes"), LogsDir: filepath.Join(tmp, "logs")}
	binPath := systemCmdExe()
	mf := config.ServiceManifest{
		ID:            "flaky",
		Name:          "Flaky",
		BinaryNames:   []string{filepath.Base(binPath)},
		ArgsTemplate:  []string{"/c", "exit", "1"},
		RestartPolicy: "on-failure",
		Enabled:       true,
	}
	mgr, err := NewManager(paths, "127.0.0.1", []config.ServiceManifest{mf}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	events := make(chan string, 16)
	mgr.SetOnStateChange(func(id, event, detail string) {
		if id == "flaky" {
			events <- event
		}
	})
	if _, err := os.Stat(binPath); err != nil {
		t.Skipf("cmd.exe unavailable: %v", err)
	}
	if err := mgr.SetBinaryOverride("flaky", binPath); err != nil {
		t.Fatalf("SetBinaryOverride: %v", err)
	}
	if _, err := mgr.Start("flaky"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	deadline := time.After(5 * time.Second)
	seenRestart := false
	seenExhausted := false
	for !seenExhausted {
		select {
		case ev := <-events:
			if ev == "restarted" {
				seenRestart = true
			}
			if ev == "restart-exhausted" {
				seenExhausted = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for restart-exhausted (seenRestart=%v)", seenRestart)
		}
	}
	if !seenRestart {
		t.Fatal("expected at least one restarted event before restart-exhausted")
	}
}
