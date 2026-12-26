package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadSaveConfigAndDefaults(t *testing.T) {
	dir := t.TempDir()
	paths, err := ResolvePaths(dir)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	cfg, err := Load(paths)
	if err != nil {
		t.Fatalf("Load initial: %v", err)
	}
	if cfg.Theme != ThemeSystem {
		t.Fatalf("expected system default theme, got %q", cfg.Theme)
	}
	if cfg.BindAddress != "127.0.0.1" {
		t.Fatalf("expected 127.0.0.1 default bind, got %q", cfg.BindAddress)
	}
	if !cfg.SafeModeDefault {
		t.Fatalf("expected safeModeDefault true")
	}

	cfg.Theme = ThemeLight
	cfg.FontSize = 99 // should clamp back to 14
	cfg.TLD = ".DEV"
	if err := Save(paths, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, err := Load(paths)
	if err != nil {
		t.Fatalf("Load reload: %v", err)
	}
	if reloaded.Theme != ThemeLight {
		t.Fatalf("expected persisted light theme, got %q", reloaded.Theme)
	}
	if reloaded.FontSize != 14 {
		t.Fatalf("expected normalized fontSize 14, got %d", reloaded.FontSize)
	}
	if reloaded.TLD != "dev" {
		t.Fatalf("expected normalized tld 'dev', got %q", reloaded.TLD)
	}
}

func TestLoadServiceManifestsWithCustomOverride(t *testing.T) {
	dir := t.TempDir()
	custom := `{
		"id": "meilisearch",
		"name": "Meilisearch",
		"category": "search",
		"binaryNames": ["meilisearch.exe"],
		"defaultPorts": [7700],
		"enabled": true
	}`
	if err := os.WriteFile(filepath.Join(dir, "meilisearch.json"), []byte(custom), 0o644); err != nil {
		t.Fatalf("write custom manifest: %v", err)
	}
	list, err := LoadServiceManifests(dir)
	if err != nil {
		t.Fatalf("LoadServiceManifests: %v", err)
	}
	if len(list) != len(BuiltInServices())+1 {
		t.Fatalf("expected %d manifests, got %d", len(BuiltInServices())+1, len(list))
	}
	found := false
	for _, m := range list {
		if m.ID == "meilisearch" && !m.BuiltIn {
			found = true
		}
	}
	if !found {
		t.Fatalf("custom meilisearch manifest not merged")
	}
}

func TestLoadProjectManifestMissingReturnsNil(t *testing.T) {
	m, err := LoadProjectManifest(t.TempDir())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m != nil {
		t.Fatalf("expected nil manifest when missing")
	}
}

func TestValidateLoopbackBindAddressAndNormalize(t *testing.T) {
	for _, ok := range []string{"127.0.0.1", " 127.0.0.1 ", "::1"} {
		got, err := ValidateLoopbackBindAddress(ok)
		if err != nil {
			t.Fatalf("expected %q to be valid, got err: %v", ok, err)
		}
		if got != "127.0.0.1" && got != "::1" {
			t.Fatalf("unexpected canonical loopback %q", got)
		}
	}
	for _, bad := range []string{"", "0.0.0.0", "192.168.1.10", "127.0.0.2", "127.0.0.1\n1.2.3.4", "localhost", "::1%lo"} {
		if _, err := ValidateLoopbackBindAddress(bad); err == nil {
			t.Fatalf("expected error for bind address %q", bad)
		}
	}

	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := Defaults(paths)
	cfg.BindAddress = "127.0.0.1\n0.0.0.0"
	cfg.TLD = "bad/tld!"
	norm := Normalize(cfg, paths)
	if norm.BindAddress != "127.0.0.1" {
		t.Fatalf("expected fallback bind address 127.0.0.1, got %q", norm.BindAddress)
	}
	if norm.TLD != "test" {
		t.Fatalf("expected fallback TLD test, got %q", norm.TLD)
	}
}

func TestServiceManifestValidationAndBuiltInOverrideRejected(t *testing.T) {
	valid := ServiceManifest{
		ID:           "custom-search",
		Name:         "Custom Search",
		BinaryNames:  []string{"search.exe"},
		DetectGlobs:  []string{`C:\tools\search\*.exe`},
		DefaultPorts: []int{7700},
		HealthProbe:  "http:http://127.0.0.1:7700/health",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid manifest, got %v", err)
	}

	cases := []struct {
		name string
		mod  func(*ServiceManifest)
	}{
		{"binary slash", func(m *ServiceManifest) { m.BinaryNames = []string{`sub\search.exe`} }},
		{"binary dotdot", func(m *ServiceManifest) { m.BinaryNames = []string{`..search.exe`} }},
		{"unc glob", func(m *ServiceManifest) { m.DetectGlobs = []string{`\\evil\share\a.exe`} }},
		{"unix unc glob", func(m *ServiceManifest) { m.DetectGlobs = []string{`//evil/share/a.exe`} }},
		{"blocked env PATH", func(m *ServiceManifest) { m.Env = map[string]string{"Path": `C:\evil`} }},
		{"blocked env LD_PRELOAD", func(m *ServiceManifest) { m.Env = map[string]string{"LD_PRELOAD": `/tmp/x.so`} }},
		{"blocked env PHPRC", func(m *ServiceManifest) { m.Env = map[string]string{"PHPRC": `C:\evil`} }},
		{"bad tcp probe", func(m *ServiceManifest) { m.HealthProbe = "tcp:99999" }},
		{"non-loopback http probe", func(m *ServiceManifest) { m.HealthProbe = "http:http://example.com/health" }},
		{"bad probe scheme", func(m *ServiceManifest) { m.HealthProbe = "ftp:127.0.0.1:21" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := valid
			m.Env = nil
			tc.mod(&m)
			if err := m.Validate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}

	dir := t.TempDir()
	// Partial safe override of a built-in service should succeed while keeping BuiltIn=true.
	safeOverride := `{"id":"nginx","defaultPorts":[8088,8443],"healthProbe":"tcp:8088"}`
	if err := os.WriteFile(filepath.Join(dir, "nginx.json"), []byte(safeOverride), 0o644); err != nil {
		t.Fatal(err)
	}
	list, err := LoadServiceManifests(dir)
	if err != nil {
		t.Fatalf("expected safe built-in override to succeed, got %v", err)
	}
	foundNginx := false
	for _, m := range list {
		if m.ID == "nginx" {
			foundNginx = true
			if !m.BuiltIn || len(m.DefaultPorts) != 2 || m.DefaultPorts[0] != 8088 || m.Name != "Nginx" {
				t.Fatalf("unexpected merged nginx override: %+v", m)
			}
		}
	}
	if !foundNginx {
		t.Fatal("expected nginx manifest present after override")
	}
	// Unsafe built-in override must still fail validation.
	unsafeOverride := `{"id":"nginx","env":{"PATH":"C:\\evil"}}`
	if err := os.WriteFile(filepath.Join(dir, "nginx.json"), []byte(unsafeOverride), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadServiceManifests(dir); err == nil {
		t.Fatal("expected error when attempting unsafe built-in override")
	}

	symDir := t.TempDir()
	target := filepath.Join(t.TempDir(), "real.json")
	custom := `{"id":"symtest","name":"Sym","binaryNames":["sym.exe"],"defaultPorts":[9999]}`
	if err := os.WriteFile(target, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(symDir, "symtest.json")); err == nil {
		list, err := LoadServiceManifests(symDir)
		if err != nil {
			t.Fatalf("LoadServiceManifests with symlink failed: %v", err)
		}
		for _, m := range list {
			if m.ID == "symtest" {
				t.Fatal("expected symlinked service manifest to be skipped")
			}
		}
	}
}

func TestLoadRejectsLegacyV1Config(t *testing.T) {
	dir := t.TempDir()
	paths, err := ResolvePaths(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		`{"theme":"dark","enabledModules":["services","sites","settings"]}`,
		`{"schemaVersion":1,"theme":"dark"}`,
	} {
		if err := os.WriteFile(paths.ConfigFile, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(paths); err == nil || !strings.Contains(err.Error(), "upgrade via v7.x") {
			t.Fatalf("expected legacy rejection error for %s, got %v", raw, err)
		}
	}
}

func TestValidateConfigRejectsInvalidValues(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := Defaults(paths)
	if err := Validate(base); err != nil {
		t.Fatalf("expected defaults valid, got %v", err)
	}
	cases := []struct {
		name string
		mod  func(*Config)
	}{
		{"bad theme", func(c *Config) { c.Theme = "neon" }},
		{"bad density", func(c *Config) { c.Density = "giant" }},
		{"font too small", func(c *Config) { c.FontSize = 8 }},
		{"font too large", func(c *Config) { c.FontSize = 24 }},
		{"bad accent", func(c *Config) { c.AccentOverride = "red" }},
		{"bad tld", func(c *Config) { c.TLD = "bad/tld" }},
		{"non-loopback bind", func(c *Config) { c.BindAddress = "0.0.0.0" }},
		{"bad retention", func(c *Config) { c.BackupRetention = 500 }},
		{"bad schedule", func(c *Config) { c.BackupSchedule = "weekly" }},
		{"unc wwwRoot", func(c *Config) { c.WWWRoots = []string{`\\server\share`} }},
		{"bad service port", func(c *Config) { c.ServicePorts = map[string]int{"redis": 70000} }},
		{"bad service port key", func(c *Config) { c.ServicePorts = map[string]int{"BAD!": 6379} }},
		{"unc service binary", func(c *Config) { c.ServiceBinaries = map[string]string{"redis": `\\host\redis.exe`} }},
		{"empty custom editor", func(c *Config) { c.CustomEditors = []EditorConfig{{ID: "", Path: ""}} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := base.Clone()
			tc.mod(&c)
			if err := Validate(c); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
	// Clone must deep-copy ServicePorts and ServiceBinaries.
	base.ServicePorts = map[string]int{"redis": 6380}
	base.ServiceBinaries = map[string]string{"redis": `C:\redis\redis-server.exe`}
	cloned := base.Clone()
	cloned.ServicePorts["redis"] = 6381
	cloned.ServiceBinaries["redis"] = `D:\other\redis-server.exe`
	if base.ServicePorts["redis"] != 6380 || base.ServiceBinaries["redis"] != `C:\redis\redis-server.exe` {
		t.Fatal("Clone shared ServicePorts or ServiceBinaries map")
	}
}

func TestBuiltInServicesAndLifecycleValidation(t *testing.T) {
	for _, m := range BuiltInServices() {
		if err := m.Validate(); err != nil {
			t.Fatalf("built-in service %s failed validation: %v", m.ID, err)
		}
		if m.ID == "mailpit" && m.HealthProbe != "http:http://{{.ListenHost}}:{{.Port}}/api/v1/messages" {
			t.Fatalf("expected templated Mailpit healthProbe, got %q", m.HealthProbe)
		}
		if m.ID == "mysql" && (m.StopBinary != "mysqladmin.exe" || len(m.StopArgs) == 0 || m.StopTimeoutSec != 10) {
			t.Fatalf("expected graceful mysqladmin stop config, got StopBinary=%q StopArgs=%v StopTimeoutSec=%d", m.StopBinary, m.StopArgs, m.StopTimeoutSec)
		}
	}
	base := ServiceManifest{
		ID:                 "api",
		Name:               "API",
		BinaryNames:        []string{"api.exe"},
		DefaultPorts:       []int{8080},
		DependsOn:          []string{"postgres"},
		RestartPolicy:      "on-failure",
		StopTimeoutSec:     5,
		StopBinary:         "api-ctl.exe",
		Readiness:          &ServiceReadiness{Probe: "tcp:8080", IntervalMs: 200, TimeoutSec: 15, InitialDelayMs: 100},
		GracefulStopSignal: "SIGTERM",
		EnvFromVault:       []string{"API_SECRET", "DB_PASSWORD"},
		MemoryLimitMB:      512,
		CPULimitPct:        50,
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("expected valid lifecycle manifest, got %v", err)
	}
	cases := []struct {
		name string
		mod  func(*ServiceManifest)
	}{
		{"self depend", func(m *ServiceManifest) { m.DependsOn = []string{"api"} }},
		{"bad dep id", func(m *ServiceManifest) { m.DependsOn = []string{"BAD!"} }},
		{"bad restart policy", func(m *ServiceManifest) { m.RestartPolicy = "forever" }},
		{"timeout too high", func(m *ServiceManifest) { m.StopTimeoutSec = 99 }},
		{"negative timeout", func(m *ServiceManifest) { m.StopTimeoutSec = -1 }},
		{"slash in stopBinary", func(m *ServiceManifest) { m.StopBinary = `sub\ctl.exe` }},
		{"dotdot in stopBinary", func(m *ServiceManifest) { m.StopBinary = `..ctl.exe` }},
		{"bad readiness interval", func(m *ServiceManifest) { m.Readiness = &ServiceReadiness{IntervalMs: 10} }},
		{"bad readiness timeout", func(m *ServiceManifest) { m.Readiness = &ServiceReadiness{TimeoutSec: 300} }},
		{"bad readiness probe", func(m *ServiceManifest) { m.Readiness = &ServiceReadiness{Probe: "cmd:sh -c whoami; id"} }},
		{"bad stop signal", func(m *ServiceManifest) { m.GracefulStopSignal = "SIGKILL" }},
		{"blocked envFromVault", func(m *ServiceManifest) { m.EnvFromVault = []string{"PATH"} }},
		{"bad envFromVault", func(m *ServiceManifest) { m.EnvFromVault = []string{"BAD=KEY"} }},
		{"low memoryLimitMb", func(m *ServiceManifest) { m.MemoryLimitMB = 4 }},
		{"high cpuLimitPct", func(m *ServiceManifest) { m.CPULimitPct = 101 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := base
			tc.mod(&m)
			if err := m.Validate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestProxyFastCGIKeepAliveDefaultAndOverride(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	def := Defaults(paths)
	if !def.Proxy.FastCGIKeepAlive {
		t.Fatal("expected Defaults().Proxy.FastCGIKeepAlive to be true")
	}

	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	// Existing v6 config omitting fastCgiKeepAlive should inherit true.
	omitted := `{"schemaVersion":6,"ui":{"theme":"dark"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"native","httpPort":8080,"httpsPort":8443}}`
	if err := os.WriteFile(paths.ConfigFile, []byte(omitted), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(paths)
	if err != nil {
		t.Fatalf("Load omitted fastCgiKeepAlive: %v", err)
	}
	if !got.Proxy.FastCGIKeepAlive {
		t.Fatal("expected omitted fastCgiKeepAlive to default to true")
	}

	// Explicit false must be preserved across save/load.
	explicitFalse := `{"schemaVersion":6,"ui":{"theme":"dark"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"native","httpPort":8080,"httpsPort":8443,"fastCgiKeepAlive":false}}`
	if err := os.WriteFile(paths.ConfigFile, []byte(explicitFalse), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = Load(paths)
	if err != nil {
		t.Fatalf("Load explicit false fastCgiKeepAlive: %v", err)
	}
	if got.Proxy.FastCGIKeepAlive {
		t.Fatal("expected explicit fastCgiKeepAlive=false to be preserved")
	}
}

func TestNormalizeMCPDisableSyncsLegacyMirror(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := Defaults(paths)
	cfg.MCPEnabled = true
	cfg.MCP.Enabled = false
	norm := Normalize(cfg, paths)
	if norm.MCP.Enabled || norm.MCPEnabled {
		t.Fatalf("expected disabling canonical MCP.Enabled to clear legacy MCPEnabled, got mcp=%v flat=%v", norm.MCP.Enabled, norm.MCPEnabled)
	}
	cfg.MCP.Enabled = true
	cfg.MCPEnabled = false
	norm = Normalize(cfg, paths)
	if !norm.MCP.Enabled || !norm.MCPEnabled {
		t.Fatalf("expected canonical MCP.Enabled=true to sync legacy MCPEnabled, got mcp=%v flat=%v", norm.MCP.Enabled, norm.MCPEnabled)
	}
}

func TestConfigUpdateChannelPersistenceAndValidation(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(paths)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UpdateChannel != UpdateChannelStable {
		t.Fatalf("expected default updateChannel=%q, got %q", UpdateChannelStable, cfg.UpdateChannel)
	}
	cfg.UpdateChannel = "nightly"
	if err := Validate(cfg); err == nil {
		t.Fatal("expected invalid updateChannel rejected")
	}
	cfg.UpdateChannel = UpdateChannelPrerelease
	if err := Validate(cfg); err != nil {
		t.Fatalf("expected prerelease valid: %v", err)
	}
	if err := Save(paths, cfg); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"updateChannel": "prerelease"`) {
		t.Fatalf("expected desktop.updateChannel persisted in config.json, got:\n%s", string(raw))
	}
	reloaded, err := Load(paths)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.UpdateChannel != UpdateChannelPrerelease {
		t.Fatalf("expected reloaded updateChannel=%q, got %q", UpdateChannelPrerelease, reloaded.UpdateChannel)
	}
	// Migrating v6 config without desktop.updateChannel defaults to stable.
	v6 := `{"schemaVersion":6,"ui":{"theme":"dark"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"native","httpPort":80,"httpsPort":443}}`
	if err := os.WriteFile(paths.ConfigFile, []byte(v6), 0o600); err != nil {
		t.Fatal(err)
	}
	migrated, err := Load(paths)
	if err != nil {
		t.Fatalf("migrate v6: %v", err)
	}
	if migrated.UpdateChannel != UpdateChannelStable {
		t.Fatalf("expected migrated updateChannel=%q, got %q", UpdateChannelStable, migrated.UpdateChannel)
	}
}
