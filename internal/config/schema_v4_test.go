package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

var v3BackupNamePattern = regexp.MustCompile(`^config\.v3\.\d{8}-\d{6}(?:-\d+)?\.bak\.json$`)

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
	if def.SchemaVersion != CurrentSchemaVersion || CurrentSchemaVersion != 6 {
		t.Fatalf("expected Defaults SchemaVersion 6, got %d", def.SchemaVersion)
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

func TestV3ToV4MigrationPreservesEngineChoiceAndWritesBackup(t *testing.T) {
	for _, engine := range []string{"nginx", "caddy", "apache"} {
		t.Run("preserve_"+engine, func(t *testing.T) {
			paths, err := ResolvePaths(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := paths.EnsureDirs(); err != nil {
				t.Fatal(err)
			}

			v3 := `{
  "schemaVersion": 3,
  "ui": {
    "theme": "dark",
    "accentOverride": "#ff5500",
    "density": "compact",
    "fontSize": 15,
    "translucentBackdrop": true
  },
  "network": {
    "wwwRoots": ["D:\\projects"],
    "tld": "localdev",
    "bindAddress": "::1",
    "webServer": "` + engine + `",
    "dnsEnabled": true,
    "dnsPort": 5354
  },
  "runtimes": {
    "runtimeDir": "D:\\runtimes",
    "activePhp": "8.3",
    "defaultEditor": "vscode"
  },
  "backupsAndLogs": {
    "backupDir": "D:\\backups",
    "backupRetention": 25,
    "backupSchedule": "daily",
    "logRotateMaxMb": 64,
    "logRotateKeep": 7
  },
  "desktop": {
    "minimizeToTray": false,
    "notificationsEnabled": false
  },
  "safety": {
    "safeModeDefault": false
  },
  "mcp": {
    "enabled": true
  },
  "modules": {
    "enabledModules": ["services", "sites", "settings"],
    "disabledModules": ["redis"]
  },
  "overrides": {
    "keybindings": {"palette": "Ctrl+P"}
  },
  "daemon": {
    "enabled": false,
    "autoStart": false,
    "idleTimeoutSec": 300
  },
  "remotes": {
    "defaultTimeoutSec": 45,
    "allowAutoTunnel": true
  },
  "proxy": {
    "engine": "` + engine + `",
    "httpPort": 8080,
    "httpsPort": 8443,
    "trafficCapture": true
  }
}`
			if err := os.WriteFile(paths.ConfigFile, []byte(v3), 0o600); err != nil {
				t.Fatal(err)
			}

			cfg, err := Load(paths)
			if err != nil {
				t.Fatalf("Load v3 config: %v", err)
			}
			if cfg.SchemaVersion != CurrentSchemaVersion {
				t.Fatalf("expected schemaVersion %d, got %d", CurrentSchemaVersion, cfg.SchemaVersion)
			}
			if cfg.Proxy.Engine != engine || cfg.WebServer != engine {
				t.Fatalf("expected preserved engine %q, got proxy.engine=%q webServer=%q", engine, cfg.Proxy.Engine, cfg.WebServer)
			}
			if cfg.MinimizeToTray || cfg.NotificationsEnabled || cfg.SafeModeDefault {
				t.Fatalf("expected explicit false values preserved")
			}
			if !cfg.MCP.Enabled || cfg.MCP.Mode != "read-only" || !cfg.MCPEnabled {
				t.Fatalf("expected migrated mcp config, got mcp=%+v mcpEnabled=%v", cfg.MCP, cfg.MCPEnabled)
			}

			backups := listV3Backups(t, paths.BaseDir)
			if len(backups) != 1 || !v3BackupNamePattern.MatchString(backups[0]) {
				t.Fatalf("expected 1 timestamped v3 backup, got %v", backups)
			}
			bakPath := filepath.Join(paths.BaseDir, backups[0])
			if runtime.GOOS != "windows" {
				info, err := os.Stat(bakPath)
				if err != nil {
					t.Fatal(err)
				}
				if perm := info.Mode().Perm(); perm != 0o600 {
					t.Fatalf("expected 0600 backup perm, got %o", perm)
				}
			}
			bakBytes, err := os.ReadFile(bakPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(bakBytes) != v3 {
				t.Fatalf("backup bytes do not match original v3 config")
			}

			// Verify consolidated v4 JSON has NO network.webServer and has structured mcp section.
			diskData, err := os.ReadFile(paths.ConfigFile)
			if err != nil {
				t.Fatal(err)
			}
			var rawDoc map[string]map[string]any
			if err := json.Unmarshal(diskData, &rawDoc); err == nil {
				if _, hasLegacyWS := rawDoc["network"]["webServer"]; hasLegacyWS {
					t.Fatal("v4 config.json must not emit consolidated network.webServer field")
				}
				if _, hasMode := rawDoc["mcp"]["mode"]; !hasMode {
					t.Fatalf("expected structured mcp.mode in v4 config.json, got %+v", rawDoc["mcp"])
				}
			}

			// Reloading must be lossless and create no second backup.
			reloaded, err := Load(paths)
			if err != nil {
				t.Fatalf("reload v4: %v", err)
			}
			if !reflect.DeepEqual(cfg, reloaded) {
				t.Fatalf("reload mismatch:\n got: %+v\nwant: %+v", reloaded, cfg)
			}
			if after := listV3Backups(t, paths.BaseDir); len(after) != 1 {
				t.Fatalf("expected still 1 backup after reload, got %v", after)
			}
		})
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
		{"unversioned v1", `{"theme":"dark"}`, "upgrade via v6.x"},
		{"explicit v1", `{"schemaVersion": 1, "theme":"dark"}`, "upgrade via v6.x"},
		{"explicit v2", `{"schemaVersion": 2, "ui":{"theme":"dark"}}`, "upgrade via v6.x"},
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
	v3 := `{"schemaVersion": 3, "ui": {"theme": "dark", "fontSize": 14}, "network": {"bindAddress": "127.0.0.1", "webServer": "caddy"}}`
	if err := os.WriteFile(paths.ConfigFile, []byte(v3), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := ValidateFile(paths)
	if err != nil || !rep.Valid || !rep.NeedsMigrate || rep.SchemaVersion != 3 {
		t.Fatalf("unexpected v3 ValidateFile result: rep=%+v err=%v", rep, err)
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
