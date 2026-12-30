package doctor

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/plugins"
	"github.com/dev0hq/dev0/internal/ports"
)

func findCheck(t *testing.T, rep Report, id string) Check {
	t.Helper()
	for _, c := range rep.Checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("check %q not found in report (%d checks)", id, len(rep.Checks))
	return Check{}
}

func TestExtendedDoctorDaemonChecks(t *testing.T) {
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(paths)

	// Disabled + unreachable -> ok (in-process).
	cfg.Daemon.Enabled = false
	rep := RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{Reachable: false},
	})
	chk := findCheck(t, rep, "daemon")
	if chk.Status != "ok" || chk.ActionView != "settings" || chk.ActionSection != "general" {
		t.Fatalf("unexpected disabled daemon check: %+v", chk)
	}

	// Enabled + unreachable -> warn.
	cfg.Daemon.Enabled = true
	rep = RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{Reachable: false, Error: "pipe not found"},
	})
	chk = findCheck(t, rep, "daemon")
	if chk.Status != "warn" || !strings.Contains(chk.Detail, "pipe not found") {
		t.Fatalf("unexpected unreachable daemon check: %+v", chk)
	}

	// Enabled + reachable -> ok.
	rep = RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{Reachable: true, PID: 4242, Version: "3.3.0", Endpoint: `\\.\pipe\dev0d`},
	})
	chk = findCheck(t, rep, "daemon")
	if chk.Status != "ok" || !strings.Contains(chk.Summary, "4242") {
		t.Fatalf("unexpected connected daemon check: %+v", chk)
	}
}

func TestExtendedDoctorNativeProxyChecks(t *testing.T) {
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(paths)
	cfg.Proxy.Engine = "native"
	cfg.Proxy.HTTPPort = 8080
	cfg.Proxy.HTTPSPort = 8443

	// Listening -> ok.
	rep := RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{},
		NativeProxy:  &NativeProxyProbe{Running: true, HTTPAddr: "127.0.0.1:8080", HTTPSAddr: "127.0.0.1:8443", Routes: 3},
	})
	chk := findCheck(t, rep, "native-proxy")
	if chk.Status != "ok" || chk.ActionView != "settings" || chk.ActionSection != "stack" {
		t.Fatalf("unexpected running native-proxy check: %+v", chk)
	}

	// Port conflict when stopped -> err.
	rep = RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{},
		NativeProxy:  &NativeProxyProbe{Running: false},
		PortOwners: map[int]ports.PortOwner{
			8080: {Port: 8080, PID: 9999, ProcessName: "httpd.exe", IsSelf: false},
		},
	})
	chk = findCheck(t, rep, "native-proxy")
	if chk.Status != "err" || !strings.Contains(chk.Detail, "httpd.exe") {
		t.Fatalf("expected err for port conflict, got %+v", chk)
	}

	// Same HTTP and HTTPS port -> err.
	cfg.Proxy.HTTPSPort = 8080
	rep = RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{},
	})
	chk = findCheck(t, rep, "native-proxy")
	if chk.Status != "err" {
		t.Fatalf("expected err for colliding proxy ports, got %+v", chk)
	}
}

func TestExtendedDoctorPluginsDriftCheck(t *testing.T) {
	baseDir := t.TempDir()
	paths, err := config.ResolvePaths(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(paths)

	pluginDir := filepath.Join(baseDir, plugins.PluginsDirName, "demo")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(pluginDir, "demo.bin")
	binBytes := []byte("demo-plugin-binary-v1")
	if err := os.WriteFile(binPath, binBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binBytes)
	digest := hex.EncodeToString(sum[:])

	mf := plugins.PluginManifest{
		ID:           "demo",
		Name:         "Demo Plugin",
		Version:      "1.0.0",
		Entry:        "demo.bin",
		SHA256:       digest,
		Capabilities: []string{plugins.CapUIPanel},
	}
	mfRaw, _ := json.Marshal(mf)
	if err := os.WriteFile(filepath.Join(pluginDir, plugins.ManifestFileName), mfRaw, 0o644); err != nil {
		t.Fatal(err)
	}

	// Matching approval -> ok.
	rep := RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{},
		PluginApprovals: map[string]PluginApprovalRecord{
			"demo": {ID: "demo", SHA256: digest, Capabilities: []string{plugins.CapUIPanel}},
		},
	})
	chk := findCheck(t, rep, "plugins-drift")
	if chk.Status != "ok" || chk.ActionView != "plugins" {
		t.Fatalf("expected ok plugins-drift check, got %+v", chk)
	}

	// Approval SHA-256 drift -> err.
	rep = RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{},
		PluginApprovals: map[string]PluginApprovalRecord{
			"demo": {ID: "demo", SHA256: strings.Repeat("0", 64), Capabilities: []string{plugins.CapUIPanel}},
		},
	})
	chk = findCheck(t, rep, "plugins-drift")
	if chk.Status != "err" || !strings.Contains(chk.Detail, "approved sha256 drifted") {
		t.Fatalf("expected err for approval sha256 drift, got %+v", chk)
	}

	// Binary tampered on disk -> err.
	if err := os.WriteFile(binPath, []byte("tampered-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	rep = RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{},
		PluginApprovals: map[string]PluginApprovalRecord{
			"demo": {ID: "demo", SHA256: digest, Capabilities: []string{plugins.CapUIPanel}},
		},
	})
	chk = findCheck(t, rep, "plugins-drift")
	if chk.Status != "err" || !strings.Contains(chk.Detail, "binary hash mismatch") {
		t.Fatalf("expected err for tampered plugin binary, got %+v", chk)
	}
}

func TestExtendedDoctorTrustedRemotesDriftCheck(t *testing.T) {
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(paths)

	// All trusted -> ok.
	rep := RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{},
		RemotesTrust: []RemoteTrustRecord{
			{ID: "staging", Name: "Staging Box", Trusted: true},
		},
	})
	chk := findCheck(t, rep, "remotes-drift")
	if chk.Status != "ok" || chk.ActionView != "remotes" {
		t.Fatalf("expected ok remotes-drift check, got %+v", chk)
	}

	// Pending trust -> warn.
	rep = RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{},
		RemotesTrust: []RemoteTrustRecord{
			{ID: "dev1", Name: "Dev One", Trusted: false, Drifted: false},
		},
	})
	chk = findCheck(t, rep, "remotes-drift")
	if chk.Status != "warn" || !strings.Contains(chk.Detail, "Dev One") {
		t.Fatalf("expected warn for untrusted remote, got %+v", chk)
	}

	// Drifted SHA-256 -> err.
	rep = RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{},
		RemotesTrust: []RemoteTrustRecord{
			{ID: "prod1", Name: "Prod Box", Trusted: false, Drifted: true},
		},
	})
	chk = findCheck(t, rep, "remotes-drift")
	if chk.Status != "err" || !strings.Contains(chk.Detail, "Prod Box") {
		t.Fatalf("expected err for drifted remote, got %+v", chk)
	}
}

func TestExtendedDoctorV9DeprecationsCheck(t *testing.T) {
	baseDir := t.TempDir()
	paths, err := config.ResolvePaths(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(paths)

	// Clean canonical v7 config + IPC v7 daemon -> ok.
	if err := config.Save(paths, cfg); err != nil {
		t.Fatal(err)
	}
	rep := RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{Reachable: true, PID: 123, ProtocolVersion: 7},
	})
	chk := findCheck(t, rep, "v9-deprecations")
	if chk.Status != "ok" {
		t.Fatalf("expected ok for canonical v7 config and IPC v7, got %+v", chk)
	}

	// Legacy v4 config + flat mcpEnabled + IPC v6 daemon + plugin v4 -> warn.
	if err := os.WriteFile(paths.ConfigFile, []byte(`{"schemaVersion":4,"mcpEnabled":true,"proxy":{"engine":"native"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	pluginDir := filepath.Join(baseDir, plugins.PluginsDirName, "legacy-v4")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exePath := filepath.Join(pluginDir, "plug.exe")
	if err := os.WriteFile(exePath, []byte("bin"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("bin"))
	mJSON, _ := json.Marshal(plugins.PluginManifest{
		ID:              "legacy-v4",
		Name:            "Legacy v4",
		Version:         "1.0.0",
		ProtocolVersion: plugins.ProtocolVersionV5,
		Entry:           "plug.exe",
		SHA256:          hex.EncodeToString(sum[:]),
	})
	if err := os.WriteFile(filepath.Join(pluginDir, plugins.ManifestFileName), mJSON, 0o644); err != nil {
		t.Fatal(err)
	}
	rep = RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{Reachable: true, PID: 123, ProtocolVersion: 6},
	})
	chk = findCheck(t, rep, "v9-deprecations")
	if chk.Status != "warn" {
		t.Fatalf("expected warn for v9 deprecations, got %+v", chk)
	}
	for _, code := range []string{"CONFIG_SCHEMA_V4_DEPRECATED", "CONFIG_FLAT_MCP_ENABLED_DEPRECATED", "DAEMON_IPC_V6_DEPRECATED", "PLUGIN_PROTOCOL_V5_DEPRECATED"} {
		if !strings.Contains(chk.Detail, code) {
			t.Fatalf("expected %s in detail %q", code, chk.Detail)
		}
	}
}

func TestExtendedDoctorProtocolSchemaAndSigPolicy(t *testing.T) {
	baseDir := t.TempDir()
	paths, err := config.ResolvePaths(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(paths)
	cfg.Daemon.Enabled = true

	// Missing config.json -> schema-floor ok.
	rep := RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{Reachable: true, PID: 10, Version: "12.0.0", ProtocolVersion: 11},
	})
	if chk := findCheck(t, rep, "schema-floor"); chk.Status != "ok" {
		t.Fatalf("expected ok schema-floor when missing, got %+v", chk)
	}
	if chk := findCheck(t, rep, "plugin-sig-policy"); chk.Status != "ok" {
		t.Fatalf("expected ok plugin-sig-policy, got %+v", chk)
	}
	if chk := findCheck(t, rep, "daemon"); chk.Status != "ok" || !strings.Contains(chk.Summary, "IPC v11") {
		t.Fatalf("expected ok daemon IPC v11, got %+v", chk)
	}

	// Daemon IPC v10 -> warn (below current v11, above min v10).
	rep = RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{Reachable: true, PID: 10, Version: "11.0.0", ProtocolVersion: 10},
	})
	if chk := findCheck(t, rep, "daemon"); chk.Status != "warn" {
		t.Fatalf("expected warn daemon IPC v10, got %+v", chk)
	}

	// Daemon IPC v9 -> err (below MinProtocolVersion=10).
	rep = RunWithOptions(cfg, paths, nil, "", Options{
		DaemonStatus: &DaemonProbeResult{Reachable: true, PID: 10, Version: "10.0.0", ProtocolVersion: 9},
	})
	if chk := findCheck(t, rep, "daemon"); chk.Status != "err" || !strings.Contains(chk.Summary, "below floor") {
		t.Fatalf("expected err daemon IPC v9 below floor, got %+v", chk)
	}

	// Current v11 config -> schema-floor ok.
	if err := config.Save(paths, cfg); err != nil {
		t.Fatal(err)
	}
	rep = RunWithOptions(cfg, paths, nil, "", Options{DaemonStatus: &DaemonProbeResult{}})
	if chk := findCheck(t, rep, "schema-floor"); chk.Status != "ok" || !strings.Contains(chk.Summary, "v11") {
		t.Fatalf("expected ok schema-floor v11, got %+v", chk)
	}

	// Older migratable v9 config -> warn.
	if err := os.WriteFile(paths.ConfigFile, []byte(`{"schemaVersion":9,"proxy":{"engine":"native"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rep = RunWithOptions(cfg, paths, nil, "", Options{DaemonStatus: &DaemonProbeResult{}})
	if chk := findCheck(t, rep, "schema-floor"); chk.Status != "warn" || !strings.Contains(chk.Summary, "migration available") {
		t.Fatalf("expected warn schema-floor v9, got %+v", chk)
	}

	// Retired v6 config -> err.
	if err := os.WriteFile(paths.ConfigFile, []byte(`{"schemaVersion":6}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rep = RunWithOptions(cfg, paths, nil, "", Options{DaemonStatus: &DaemonProbeResult{}})
	if chk := findCheck(t, rep, "schema-floor"); chk.Status != "err" {
		t.Fatalf("expected err schema-floor v6, got %+v", chk)
	}
}
