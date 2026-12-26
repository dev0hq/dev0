package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fullTestConfigV4(p Paths) Config {
	return Config{
		SchemaVersion:       CurrentSchemaVersion,
		Theme:               ThemeDark,
		AccentOverride:      "#ff5500",
		Density:             DensityCompact,
		FontSize:            15,
		TranslucentBackdrop: true,
		WWWRoots:            []string{`D:\projects`, `C:\work`},
		TLD:                 "localdev",
		BindAddress:         "::1",
		WebServer:           "native",
		DNSEnabled:          true,
		DNSPort:             5354,
		RuntimeDir:          filepath.Join(p.BaseDir, "custom-runtimes"),
		ActivePHP:           "8.3",
		DefaultEditor:       "vscode",
		CustomEditors: []EditorConfig{
			{ID: "zed", Name: "Zed", Path: `C:\tools\zed.exe`, Args: []string{"-n"}},
		},
		Profiles: []StackProfile{
			{
				Name:            "laravel-83",
				ActivePHP:       "8.3",
				DefaultEditor:   "vscode",
				WebServer:       "native",
				NodeVersion:     "22",
				ServicePorts:    map[string]int{"mysql": 3307},
				EnabledServices: []string{"mysql"},
			},
		},
		BackupDir:            filepath.Join(p.BaseDir, "custom-backups"),
		BackupRetention:      25,
		BackupSchedule:       "daily",
		LogRotateMaxMB:       64,
		LogRotateKeep:        7,
		LaunchAtStartup:      true,
		StartMinimized:       true,
		AutoStartServices:    true,
		AutoStartTray:        true,
		MinimizeToTray:       false,
		NotificationsEnabled: false,
		AutoCheckUpdates:     true,
		UpdateChannel:        UpdateChannelStable,
		GlobalHotkey:         "Ctrl+Shift+D",
		SafeModeDefault:      false,
		MCPEnabled:           true,
		MCP: MCPConfig{
			Enabled: true,
			Mode:    "interactive-write",
			Port:    19191,
			Policy: MCPPolicyConfig{
				AllowNonProdSessionRules: true,
				MaxSessionRuleTTLMin:     60,
				AuditExportMaxRows:       1000,
			},
		},
		EnabledModules:   []string{"services", "sites", "settings"},
		DisabledModules:  []string{"redis", "http"},
		Keybindings:      map[string]string{"palette": "Ctrl+P"},
		Hooks:            map[string]string{"afterStart": "echo ready"},
		ServicePorts:     map[string]int{"redis": 6380, "mysql": 3307},
		ServiceBinaries:  map[string]string{"redis": `C:\redis\redis-server.exe`},
		SiteNodeVersions: map[string]string{"app.test": "22.14.0"},
		Daemon: DaemonConfig{
			Enabled:        true,
			AutoStart:      true,
			IdleTimeoutSec: 600,
		},
		Remotes: RemotesConfig{
			DefaultTimeoutSec: 45,
			AllowAutoTunnel:   true,
		},
		Proxy: ProxyConfig{
			Engine:         "native",
			HTTPPort:       8080,
			HTTPSPort:      8443,
			TrafficCapture: true,
		},
		Worktrees: WorktreesConfig{
			AutoCloneDB: false,
			AutoCleanup: true,
			MaxActive:   10,
		},
	}
}

func listV3Backups(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "config.v3.") && strings.HasSuffix(e.Name(), ".bak.json") {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestV4DefaultsAndNormalize(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	def := Defaults(paths)
	if def.SchemaVersion != CurrentSchemaVersion || CurrentSchemaVersion != 7 {
		t.Fatalf("expected Defaults SchemaVersion 7, got %d", def.SchemaVersion)
	}
	if !def.Daemon.Enabled || !def.Daemon.AutoStart {
		t.Fatalf("expected v4 daemon enabled & autoStart defaults true, got %+v", def.Daemon)
	}
	if def.Proxy.Engine != "native" || def.WebServer != "native" {
		t.Fatalf("expected v4 fresh install default proxy.engine=native, got proxy.engine=%q webServer=%q", def.Proxy.Engine, def.WebServer)
	}
	if def.MCP.Enabled || def.MCP.Mode != "read-only" || def.MCP.Port != 0 {
		t.Fatalf("unexpected v4 default mcp config: %+v", def.MCP)
	}
	for _, v := range []int{0, -1, -99} {
		cfg := def.Clone()
		cfg.SchemaVersion = v
		norm := Normalize(cfg, paths)
		if norm.SchemaVersion != CurrentSchemaVersion {
			t.Fatalf("expected Normalize(%d) -> %d, got %d", v, CurrentSchemaVersion, norm.SchemaVersion)
		}
	}
}

func TestV3RejectedInV8(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	v3 := `{"schemaVersion":3,"ui":{"theme":"dark"},"network":{"bindAddress":"127.0.0.1","webServer":"caddy"}}`
	if err := os.WriteFile(paths.ConfigFile, []byte(v3), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(paths); err == nil || !strings.Contains(err.Error(), "upgrade via v7.x") {
		t.Fatalf("expected upgrade via v7.x error for v3, got %v", err)
	}
	if backups := listV3Backups(t, paths.BaseDir); len(backups) != 0 {
		t.Fatalf("expected no backup written on rejected v3 config, got %v", backups)
	}
}

func TestV4SaveLoadRoundTripEveryField(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := fullTestConfigV4(paths)
	if err := Validate(want); err != nil {
		t.Fatalf("Validate v4 config: %v", err)
	}
	if err := Save(paths, want); err != nil {
		t.Fatalf("Save v4: %v", err)
	}
	got, err := Load(paths)
	if err != nil {
		t.Fatalf("Load v4: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("v4 round-trip mismatch:\n got: %+v\nwant: %+v", got, want)
	}
	if backups := listV3Backups(t, paths.BaseDir); len(backups) != 0 {
		t.Fatalf("expected no backups on native v4 save/load, got %v", backups)
	}
}

func TestV4RejectsLegacyAndMalformedSchemas(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantMsg string
	}{
		{"unversioned v1", `{"theme":"dark"}`, "upgrade via v7.x"},
		{"explicit v1", `{"schemaVersion": 1, "theme":"dark"}`, "upgrade via v7.x"},
		{"explicit v2", `{"schemaVersion": 2, "ui":{"theme":"dark"}}`, "upgrade via v7.x"},
		{"explicit v3", `{"schemaVersion": 3, "ui":{"theme":"dark"}}`, "upgrade via v7.x"},
		{"future version 99", `{"schemaVersion": 99}`, "unsupported config schemaVersion"},
		{"negative version", `{"schemaVersion": -1}`, "invalid config schemaVersion"},
		{"string version", `{"schemaVersion": "4"}`, "invalid schemaVersion"},
		{"null document", `null`, "must be an object"},
		{"bad json", `{broken`, "invalid json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			paths, err := ResolvePaths(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := paths.EnsureDirs(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(paths.ConfigFile, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(paths); err == nil || !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("expected Load error containing %q for %s, got %v", tc.wantMsg, tc.name, err)
			}
			rep, err := ValidateFile(paths)
			if err == nil || rep.Valid || !strings.Contains(rep.Error, tc.wantMsg) {
				t.Fatalf("expected ValidateFile error containing %q for %s, got rep=%+v err=%v", tc.wantMsg, tc.name, rep, err)
			}
			after, readErr := os.ReadFile(paths.ConfigFile)
			if readErr != nil || string(after) != tc.content {
				t.Fatalf("file was mutated on rejected %s", tc.name)
			}
		})
	}
}

func TestValidateFileV4ReadOnly(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	v4 := `{"schemaVersion": 4, "ui": {"theme": "dark", "fontSize": 14}, "network": {"bindAddress": "127.0.0.1"}, "proxy": {"engine": "caddy"}}`
	if err := os.WriteFile(paths.ConfigFile, []byte(v4), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := ValidateFile(paths)
	if err != nil || !rep.Valid || !rep.NeedsMigrate || rep.SchemaVersion != 4 {
		t.Fatalf("unexpected v4 ValidateFile result: rep=%+v err=%v", rep, err)
	}
	if backups := listV3Backups(t, paths.BaseDir); len(backups) != 0 {
		t.Fatalf("ValidateFile must not write backups, found %v", backups)
	}

	if err := Save(paths, fullTestConfigV4(paths)); err != nil {
		t.Fatal(err)
	}
	rep, err = ValidateFile(paths)
	if err != nil || !rep.Valid || rep.NeedsMigrate || rep.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("unexpected v5 ValidateFile result: rep=%+v err=%v", rep, err)
	}

	badV4 := `{"schemaVersion": 4, "mcp": {"mode": "root-access", "port": 22}}`
	if err := os.WriteFile(paths.ConfigFile, []byte(badV4), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err = ValidateFile(paths)
	if err == nil || rep.Valid || rep.Error == "" {
		t.Fatalf("expected invalid report for bad v4 mcp values, got rep=%+v err=%v", rep, err)
	}
}
