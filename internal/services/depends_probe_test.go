package services

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
)

func TestValidateAndRunAllowlistedCmdProbe(t *testing.T) {
	bin, args, err := ValidateProbeCommand("redis-cli -h 127.0.0.1 -p 6379 ping")
	if err != nil {
		t.Fatalf("ValidateProbeCommand valid: %v", err)
	}
	if bin != "redis-cli" || len(args) != 5 {
		t.Fatalf("unexpected parsed cmd: bin=%q args=%v", bin, args)
	}

	badCmds := []string{
		"",
		"sh -c 'echo ok'",
		"powershell -Command 1",
		"cmd.exe /c dir",
		"redis-cli ping; whoami",
		"redis-cli ping | cat",
		"redis-cli ping && id",
		"../redis-cli ping",
		"unknown-bin --check",
		"curl http://127.0.0.1:8080/health",
		"php -r 'echo 1;'",
		"php-cgi -v",
		"mongosh --eval 'db.stats()'",
		"psql -c 'SELECT 1'",
		"mc ls local",
	}
	for _, raw := range badCmds {
		if _, _, err := ValidateProbeCommand(raw); err == nil {
			t.Errorf("ValidateProbeCommand(%q) succeeded, want rejection", raw)
		}
	}

	origRunner := probeCmdRunner
	t.Cleanup(func() { probeCmdRunner = origRunner })

	probeCmdRunner = func(_ context.Context, gotBin string, gotArgs []string) error {
		if gotBin == "redis-cli" && len(gotArgs) == 1 && gotArgs[0] == "ping" {
			time.Sleep(5 * time.Millisecond)
			return nil
		}
		return errors.New("probe failed")
	}

	ok, latency := ProbeHealthWithLatency("cmd:redis-cli ping", "127.0.0.1", time.Second)
	if !ok {
		t.Fatalf("expected allowlisted cmd probe to succeed")
	}
	if latency < 0 {
		t.Fatalf("expected non-negative latency, got %d", latency)
	}

	if ok, _ := ProbeHealthWithLatency("cmd:redis-cli bad", "127.0.0.1", time.Second); ok {
		t.Fatalf("expected failing cmd probe to return false")
	}
	if ok, _ := ProbeHealthWithLatency("cmd:sh -c true", "127.0.0.1", time.Second); ok {
		t.Fatalf("expected non-allowlisted cmd probe to return false")
	}
}

func TestCollectDependencyOrderAndCycleDetection(t *testing.T) {
	manifests := []config.ServiceManifest{
		{ID: "app", Name: "App", DependsOn: []string{"redis", "mysql"}},
		{ID: "redis", Name: "Redis"},
		{ID: "mysql", Name: "MySQL", DependsOn: []string{"init"}},
		{ID: "init", Name: "Init"},
	}

	order, err := collectDependencyOrder(manifests, "app")
	if err != nil {
		t.Fatalf("collectDependencyOrder: %v", err)
	}
	pos := make(map[string]int, len(order))
	for i, mf := range order {
		pos[mf.ID] = i
	}
	if pos["init"] >= pos["mysql"] || pos["mysql"] >= pos["app"] || pos["redis"] >= pos["app"] {
		t.Fatalf("invalid topological dependency order: %v", pos)
	}

	cyclic := []config.ServiceManifest{
		{ID: "a", DependsOn: []string{"b"}},
		{ID: "b", DependsOn: []string{"a"}},
	}
	if _, err := collectDependencyOrder(cyclic, "a"); err == nil {
		t.Fatal("expected cycle error from collectDependencyOrder")
	}
}

func TestStartDependsOnReadinessWaitAndProbeLatency(t *testing.T) {
	origTimeout := dependencyReadyTimeout
	origPoll := dependencyPollInterval
	origRunner := probeCmdRunner
	t.Cleanup(func() {
		dependencyReadyTimeout = origTimeout
		dependencyPollInterval = origPoll
		probeCmdRunner = origRunner
	})
	dependencyReadyTimeout = 500 * time.Millisecond
	dependencyPollInterval = 20 * time.Millisecond

	// Simulate a probe that turns healthy on the 2nd check.
	var attempts int
	probeCmdRunner = func(_ context.Context, bin string, _ []string) error {
		if bin == "redis-cli" {
			attempts++
			if attempts >= 2 {
				return nil
			}
			return errors.New("starting")
		}
		return errors.New("never ready")
	}

	// Open a dummy local TCP listener for the TCP latency status check.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port

	tmp := t.TempDir()
	paths := config.Paths{
		BaseDir:     tmp,
		RuntimesDir: filepath.Join(tmp, "runtimes"),
		LogsDir:     filepath.Join(tmp, "logs"),
	}
	for _, d := range []string{paths.RuntimesDir, paths.LogsDir} {
		_ = os.MkdirAll(d, 0o755)
	}

	manifests := []config.ServiceManifest{
		{ID: "dep-ok", Name: "DepOK", HealthProbe: "cmd:redis-cli ping"},
		{ID: "dep-dead", Name: "DepDead", HealthProbe: "cmd:mysqladmin ping"},
		{ID: "worker", Name: "Worker", DependsOn: []string{"dep-ok"}},
		{ID: "blocked", Name: "Blocked", DependsOn: []string{"dep-dead"}},
	}
	mgr, err := NewManager(paths, "127.0.0.1", manifests, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	// Seed dep-ok and dep-dead as running entries to test waitForServiceReady cleanly across OSes.
	mgr.mu.Lock()
	mgr.procs["dep-ok"] = &procEntry{done: make(chan struct{}), port: port}
	mgr.procs["dep-dead"] = &procEntry{done: make(chan struct{})}
	mgr.mu.Unlock()

	if !mgr.waitForServiceReady(manifests[0], port, 400*time.Millisecond) {
		t.Fatal("expected dep-ok to become ready after 2nd poll")
	}
	if attempts < 2 {
		t.Fatalf("expected >= 2 probe attempts, got %d", attempts)
	}

	if mgr.waitForServiceReady(manifests[1], 0, 120*time.Millisecond) {
		t.Fatal("expected dep-dead to time out")
	}

	// Verify ProbeHealthWithLatency on open TCP port.
	ok, lat := ProbeHealthWithLatency("tcp:"+strconv.Itoa(port), "127.0.0.1", 200*time.Millisecond)
	if !ok || lat < 0 {
		t.Fatalf("expected open tcp probe ok with non-negative latency, got ok=%v lat=%d", ok, lat)
	}
}
