package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var v1BackupNamePattern = regexp.MustCompile(`^config\.v1\.\d{8}-\d{6}(?:-\d+)?\.bak\.json$`)

func fullTestConfig(p Paths) Config {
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
		WebServer:           "caddy",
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
				WebServer:       "nginx",
				NodeVersion:     "22",
				ServicePorts:    map[string]int{"mysql": 3307},
				EnabledServices: []string{"nginx", "mysql"},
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
		EnabledModules:       []string{"services", "sites", "settings"},
		DisabledModules:      []string{"redis", "http"},
		Keybindings:          map[string]string{"palette": "Ctrl+P"},
		Hooks:                map[string]string{"afterStart": "echo ready"},
		ServicePorts:         map[string]int{"redis": 6380, "mysql": 3307},
		ServiceBinaries:      map[string]string{"redis": `C:\redis\redis-server.exe`},
		SiteNodeVersions:     map[string]string{"app.test": "22.14.0"},
	}
}

func listV1Backups(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "config.v1.") && strings.HasSuffix(e.Name(), ".bak.json") {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestDefaultsAndNormalizeSchemaVersion(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	def := Defaults(paths)
	if def.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("expected Defaults SchemaVersion %d, got %d", CurrentSchemaVersion, def.SchemaVersion)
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

func TestV1ToV2MigrationLosslessWithBackupAndNoSecondBackup(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}

	v1 := `{
  "theme": "dark",
  "accentOverride": "#ff5500",
  "density": "compact",
  "fontSize": 15,
  "wwwRoots": ["D:\\projects", "C:\\work"],
  "tld": "localdev",
  "bindAddress": "::1",
  "webServer": "caddy",
  "dnsEnabled": true,
  "dnsPort": 5354,
  "runtimeDir": "D:\\runtimes",
  "backupDir": "D:\\backups",
  "backupRetention": 25,
  "backupSchedule": "daily",
  "logRotateMaxMb": 64,
  "logRotateKeep": 7,
  "activePhp": "8.3",
  "defaultEditor": "vscode",
  "customEditors": [{"id": "zed", "name": "Zed", "path": "C:\\tools\\zed.exe", "args": ["-n"]}],
  "profiles": [{"name": "laravel-83", "activePhp": "8.3", "defaultEditor": "vscode", "webServer": "nginx", "nodeVersion": "22", "servicePorts": {"mysql": 3307}, "enabledServices": ["nginx", "mysql"]}],
  "launchAtStartup": true,
  "startMinimized": true,
  "autoStartServices": true,
  "autoStartTray": true,
  "minimizeToTray": false,
  "notificationsEnabled": false,
  "autoCheckUpdates": true,
  "mcpEnabled": true,
  "translucentBackdrop": true,
  "globalHotkey": "Ctrl+Shift+D",
  "safeModeDefault": false,
  "enabledModules": ["services", "sites", "settings"],
  "keybindings": {"palette": "Ctrl+P"},
  "hooks": {"afterStart": "echo ready"},
  "servicePorts": {"redis": 6380},
  "serviceBinaries": {"redis": "C:\\redis\\redis-server.exe"},
  "siteNodeVersions": {"app.test": "22.14.0"}
}`
	if err := os.WriteFile(paths.ConfigFile, []byte(v1), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(paths)
	if err != nil {
		t.Fatalf("Load v1 config: %v", err)
	}
	if cfg.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("expected schemaVersion %d, got %d", CurrentSchemaVersion, cfg.SchemaVersion)
	}
	if cfg.MinimizeToTray || cfg.NotificationsEnabled || cfg.SafeModeDefault {
		t.Fatalf("expected false overrides preserved, got minimizeToTray=%v notificationsEnabled=%v safeModeDefault=%v",
			cfg.MinimizeToTray, cfg.NotificationsEnabled, cfg.SafeModeDefault)
	}
	if !cfg.MCPEnabled || !cfg.TranslucentBackdrop || !cfg.DNSEnabled {
		t.Fatalf("expected boolean true fields preserved")
	}
	if !slices.Contains(cfg.DisabledModules, "redis") || slices.Contains(cfg.DisabledModules, "services") || slices.Contains(cfg.DisabledModules, "settings") {
		t.Fatalf("expected legacy enabledModules -> disabledModules migration, got %v", cfg.DisabledModules)
	}
	if !reflect.DeepEqual(cfg.Keybindings, map[string]string{"palette": "Ctrl+P"}) {
		t.Fatalf("expected exact keybindings override, got %v", cfg.Keybindings)
	}

	// Verify exactly one timestamped backup with original v1 bytes.
	backups := listV1Backups(t, paths.BaseDir)
	if len(backups) != 1 {
		t.Fatalf("expected 1 backup file, got %d: %v", len(backups), backups)
	}
	if !v1BackupNamePattern.MatchString(backups[0]) {
		t.Fatalf("unexpected backup filename %q", backups[0])
	}
	bakData, err := os.ReadFile(filepath.Join(paths.BaseDir, backups[0]))
	if err != nil {
		t.Fatal(err)
	}
	if string(bakData) != v1 {
		t.Fatalf("backup bytes do not match original v1 config")
	}

	// Verify on-disk config.json is canonical v2 with all top-level sections.
	diskData, err := os.ReadFile(paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(diskData, &top); err != nil {
		t.Fatalf("parse migrated v2 json: %v", err)
	}
	wantSections := []string{
		"schemaVersion", "ui", "network", "runtimes", "backupsAndLogs",
		"desktop", "safety", "mcp", "modules", "overrides",
	}
	for _, sec := range wantSections {
		if _, ok := top[sec]; !ok {
			t.Fatalf("missing v2 top-level section %q", sec)
		}
	}
	// Ensure explicit false values are present on disk.
	var v2Disk configFileV2
	if err := json.Unmarshal(diskData, &v2Disk); err != nil {
		t.Fatal(err)
	}
	if v2Disk.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("expected disk schemaVersion %d, got %d", CurrentSchemaVersion, v2Disk.SchemaVersion)
	}
	if v2Disk.Desktop.MinimizeToTray || v2Disk.Desktop.NotificationsEnabled || v2Disk.Safety.SafeModeDefault {
		t.Fatalf("expected disk false overrides preserved in v2 JSON")
	}

	// Reloading must preserve every field and create NO second backup.
	reloaded, err := Load(paths)
	if err != nil {
		t.Fatalf("reload migrated v2 config: %v", err)
	}
	if !reflect.DeepEqual(cfg, reloaded) {
		t.Fatalf("reloaded config mismatch:\n got: %+v\nwant: %+v", reloaded, cfg)
	}
	if backupsAfter := listV1Backups(t, paths.BaseDir); len(backupsAfter) != 1 {
		t.Fatalf("expected still 1 backup after reload, got %d: %v", len(backupsAfter), backupsAfter)
	}
}

func TestV1ExplicitSchemaVersionMigratesAndCollisionIsUnique(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	v1 := `{"schemaVersion": 1, "theme": "light", "safeModeDefault": false}`
	if err := os.WriteFile(paths.ConfigFile, []byte(v1), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(paths)
	if err != nil {
		t.Fatalf("first migration failed: %v", err)
	}
	if cfg.SchemaVersion != CurrentSchemaVersion || cfg.Theme != ThemeLight || cfg.SafeModeDefault {
		t.Fatalf("unexpected migrated config: %+v", cfg)
	}
	// Restore v1 and migrate again immediately to verify non-colliding backup path.
	if err := os.WriteFile(paths.ConfigFile, []byte(v1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(paths); err != nil {
		t.Fatalf("second migration failed: %v", err)
	}
	backups := listV1Backups(t, paths.BaseDir)
	if len(backups) != 2 {
		t.Fatalf("expected 2 unique backup files, got %d: %v", len(backups), backups)
	}
}

func TestV2SaveLoadRoundTripEveryField(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := fullTestConfig(paths)
	if err := Save(paths, want); err != nil {
		t.Fatalf("Save v2: %v", err)
	}
	got, err := Load(paths)
	if err != nil {
		t.Fatalf("Load v2: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("v2 round-trip mismatch:\n got: %+v\nwant: %+v", got, want)
	}
	if backups := listV1Backups(t, paths.BaseDir); len(backups) != 0 {
		t.Fatalf("expected no backups on native v2 save/load, got %v", backups)
	}

	// Empty keybindings map must stay empty on reload rather than resurrecting defaults.
	want.Keybindings = map[string]string{}
	if err := Save(paths, want); err != nil {
		t.Fatalf("Save empty keybindings: %v", err)
	}
	got, err = Load(paths)
	if err != nil {
		t.Fatalf("Load empty keybindings: %v", err)
	}
	if len(got.Keybindings) != 0 {
		t.Fatalf("expected empty keybindings preserved, got %v", got.Keybindings)
	}
}

func TestV2PartialJSONKeepsDefaultTrueBooleans(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	partial := `{"schemaVersion": 2, "ui": {"theme": "dark"}, "desktop": {"minimizeToTray": false}}`
	if err := os.WriteFile(paths.ConfigFile, []byte(partial), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(paths)
	if err != nil {
		t.Fatalf("Load partial v2: %v", err)
	}
	if cfg.Theme != ThemeDark {
		t.Fatalf("expected dark theme, got %q", cfg.Theme)
	}
	if cfg.MinimizeToTray {
		t.Fatalf("expected explicit minimizeToTray=false preserved")
	}
	if !cfg.NotificationsEnabled || !cfg.SafeModeDefault {
		t.Fatalf("expected omitted default-true booleans to remain true, got notificationsEnabled=%v safeModeDefault=%v",
			cfg.NotificationsEnabled, cfg.SafeModeDefault)
	}
}

func TestRejectUnsupportedAndMalformedSchemaVersion(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{"future version 99", `{"schemaVersion": 99}`},
		{"negative version", `{"schemaVersion": -1}`},
		{"string version", `{"schemaVersion": "2"}`},
		{"null document", `null`},
		{"array document", `[]`},
		{"bad json", `{broken`},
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
			if _, err := Load(paths); err == nil {
				t.Fatalf("expected Load error for %s", tc.name)
			}
			rep, err := ValidateFile(paths)
			if err == nil || rep.Valid || rep.Error == "" {
				t.Fatalf("expected ValidateFile error for %s, got rep=%+v err=%v", tc.name, rep, err)
			}
			if tc.name == "future version 99" && rep.SchemaVersion != 99 {
				t.Fatalf("expected report SchemaVersion 99, got %d", rep.SchemaVersion)
			}
			after, readErr := os.ReadFile(paths.ConfigFile)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if string(after) != tc.content {
				t.Fatalf("file was mutated on failed Load/ValidateFile for %s", tc.name)
			}
		})
	}
}

func TestValidateFileDoesNotMutateDisk(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Missing file returns invalid report without creating directories/files.
	rep, err := ValidateFile(paths)
	if err == nil || rep.Valid || rep.Path != paths.ConfigFile {
		t.Fatalf("expected invalid report for missing file, got rep=%+v err=%v", rep, err)
	}
	if _, statErr := os.Stat(paths.ConfigFile); !os.IsNotExist(statErr) {
		t.Fatalf("ValidateFile must not create config.json")
	}

	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	// Valid v1 file reports valid + needsMigrate without writing backup or rewriting config.json.
	v1 := `{"theme": "dark", "fontSize": 14, "bindAddress": "127.0.0.1"}`
	if err := os.WriteFile(paths.ConfigFile, []byte(v1), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err = ValidateFile(paths)
	if err != nil || !rep.Valid || !rep.NeedsMigrate || rep.SchemaVersion != 0 {
		t.Fatalf("unexpected v1 ValidateFile result: rep=%+v err=%v", rep, err)
	}
	if backups := listV1Backups(t, paths.BaseDir); len(backups) != 0 {
		t.Fatalf("ValidateFile must not write backups, found %v", backups)
	}
	after, err := os.ReadFile(paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != v1 {
		t.Fatalf("ValidateFile must not rewrite config.json")
	}

	// Valid v2 file reports valid + needsMigrate=false.
	if err := Save(paths, fullTestConfig(paths)); err != nil {
		t.Fatal(err)
	}
	rep, err = ValidateFile(paths)
	if err != nil || !rep.Valid || rep.NeedsMigrate || rep.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("unexpected v2 ValidateFile result: rep=%+v err=%v", rep, err)
	}

	// Invalid field value in v2 must fail ValidateFile (must not be normalized away).
	badV2 := `{"schemaVersion": 2, "ui": {"fontSize": 99}, "network": {"bindAddress": "0.0.0.0"}}`
	if err := os.WriteFile(paths.ConfigFile, []byte(badV2), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err = ValidateFile(paths)
	if err == nil || rep.Valid || rep.SchemaVersion != CurrentSchemaVersion || rep.Error == "" {
		t.Fatalf("expected invalid report for bad v2 values, got rep=%+v err=%v", rep, err)
	}
}
