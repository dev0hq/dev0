package app

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/store"
)

func TestMigrationFromV190PreservesConfigBackupAndSQLite(t *testing.T) {
	baseDir := filepath.Join(t.TempDir(), "dev0")
	paths, err := config.ResolvePaths(baseDir)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	wwwDir := filepath.Join(baseDir, "projects")
	// Authentic v2.5.0 sectioned config.json with explicit false overrides.
	v2Raw := []byte(`{
  "schemaVersion": 2,
  "ui": {
    "theme": "dark",
    "accentOverride": "#38bdf8",
    "density": "compact",
    "fontSize": 15,
    "translucentBackdrop": true
  },
  "network": {
    "wwwRoots": [` + quoteJSON(t, wwwDir) + `],
    "tld": "local",
    "bindAddress": "127.0.0.1",
    "webServer": "caddy",
    "dnsEnabled": true,
    "dnsPort": 5353
  },
  "runtimes": {
    "runtimeDir": ` + quoteJSON(t, paths.RuntimesDir) + `,
    "activePhp": "8.3",
    "defaultEditor": "zed",
    "customEditors": [
      {
        "id": "zed",
        "name": "Zed",
        "path": "C:\\Tools\\Zed\\zed.exe",
        "args": ["--wait"]
      }
    ],
    "profiles": [
      {
        "name": "laravel-83",
        "activePhp": "8.3",
        "defaultEditor": "zed",
        "webServer": "caddy",
        "nodeVersion": "22",
        "servicePorts": {
          "mysql": 3307,
          "redis": 6380
        },
        "enabledServices": ["mysql", "redis", "mailpit"]
      }
    ]
  },
  "backupsAndLogs": {
    "backupDir": ` + quoteJSON(t, paths.BackupsDir) + `,
    "backupRetention": 14,
    "backupSchedule": "daily",
    "logRotateMaxMb": 25,
    "logRotateKeep": 5
  },
  "desktop": {
    "launchAtStartup": true,
    "startMinimized": true,
    "autoStartServices": true,
    "autoStartTray": true,
    "minimizeToTray": false,
    "notificationsEnabled": false,
    "autoCheckUpdates": true,
    "globalHotkey": "Ctrl+Shift+D"
  },
  "safety": {
    "safeModeDefault": false
  },
  "mcp": {
    "enabled": false
  },
  "modules": {
    "enabledModules": ["services", "sites", "logs", "database", "settings"],
    "disabledModules": ["redis", "http"]
  },
  "overrides": {
    "keybindings": {
      "palette": "Ctrl+Space"
    },
    "hooks": {
      "site.create": "echo created"
    },
    "servicePorts": {
      "mysql": 3307,
      "redis": 6380
    },
    "serviceBinaries": {
      "mysql": "C:\\Tools\\mysql\\bin\\mysqld.exe"
    },
    "siteNodeVersions": {
      "api.local": "22.14.0"
    }
  }
}
`)

	if err := fsutil.WriteAtomicTemp(paths.BaseDir, "v2-config-*.tmp", paths.ConfigFile, v2Raw, 0o600); err != nil {
		t.Fatalf("write v2 config.json: %v", err)
	}

	// Populate a v1.9.0 SQLite dev0.db via store.Open with representative user records.
	seedDB, err := store.Open(paths.Database)
	if err != nil {
		t.Fatalf("store.Open (seed): %v", err)
	}
	if err := seedDB.SetKV("ui.lastView", "sites"); err != nil {
		t.Fatalf("SetKV: %v", err)
	}
	wantSite := store.RegisteredSite{
		ID:         "site-api",
		Domain:     "api.local",
		Path:       filepath.Join(wwwDir, "api"),
		Runtime:    "php",
		ProxyPort:  8080,
		TLSEnabled: true,
	}
	if err := seedDB.SaveRegisteredSite(wantSite); err != nil {
		t.Fatalf("SaveRegisteredSite: %v", err)
	}
	wantSSH := store.SSHHost{
		ID:        "ssh-prod",
		Label:     "Production",
		Host:      "example.internal",
		Port:      2222,
		Username:  "deploy",
		AuthType:  "key",
		KeyPath:   `C:\Keys\prod_ed25519`,
		SecretRef: "dev0/ssh/ssh-prod",
		Env:       "production",
		Folder:    "core",
	}
	if err := seedDB.SaveSSHHost(wantSSH); err != nil {
		t.Fatalf("SaveSSHHost: %v", err)
	}
	wantConn := store.DBConnection{
		ID:            "db-main",
		Label:         "Main MySQL",
		Engine:        "mysql",
		Host:          "127.0.0.1",
		Port:          3307,
		Username:      "root",
		DatabaseName:  "app",
		SecretRef:     "dev0/db/db-main",
		Env:           "local",
		ReadOnly:      true,
		TLSMode:       "disable",
		SentinelAddrs: []string{"127.0.0.1:26379"},
	}
	if err := seedDB.SaveDBConnection(wantConn); err != nil {
		t.Fatalf("SaveDBConnection: %v", err)
	}
	if err := seedDB.SaveSnippet(store.Snippet{
		ID:       "snip-migrate",
		Name:     "Migrate",
		Command:  "php artisan migrate",
		Category: "laravel",
		EnvGuard: "confirm-prod",
	}); err != nil {
		t.Fatalf("SaveSnippet: %v", err)
	}
	if err := seedDB.SaveGitAccount(store.GitAccount{
		ID:        "git-gh",
		Provider:  "github",
		Label:     "Work GitHub",
		BaseURL:   "https://api.github.com",
		SecretRef: "dev0/git/git-gh",
		Enabled:   true,
	}); err != nil {
		t.Fatalf("SaveGitAccount: %v", err)
	}
	if err := seedDB.RecordQueryHistory(wantConn.ID, "SELECT * FROM users LIMIT 10", 12); err != nil {
		t.Fatalf("RecordQueryHistory: %v", err)
	}
	if err := seedDB.Close(); err != nil {
		t.Fatalf("seedDB.Close: %v", err)
	}

	// Simulate v3 boot: config.Load auto-migrates v2 -> v3 and writes config.v2.*.bak.json.
	cfg, err := config.Load(paths)
	if err != nil {
		t.Fatalf("config.Load (migrate): %v", err)
	}
	if cfg.SchemaVersion != config.CurrentSchemaVersion {
		t.Fatalf("expected schemaVersion %d, got %d", config.CurrentSchemaVersion, cfg.SchemaVersion)
	}
	if cfg.SafeModeDefault {
		t.Fatal("expected safeModeDefault=false to survive migration")
	}
	if cfg.MinimizeToTray {
		t.Fatal("expected minimizeToTray=false to survive migration")
	}
	if cfg.NotificationsEnabled {
		t.Fatal("expected notificationsEnabled=false to survive migration")
	}
	if cfg.MCPEnabled {
		t.Fatal("expected mcpEnabled=false to survive migration")
	}
	if cfg.Theme != config.ThemeDark || cfg.Density != config.DensityCompact || cfg.FontSize != 15 {
		t.Fatalf("unexpected UI settings after migration: theme=%s density=%s fontSize=%d", cfg.Theme, cfg.Density, cfg.FontSize)
	}
	if len(cfg.CustomEditors) != 1 || cfg.CustomEditors[0].ID != "zed" {
		t.Fatalf("expected custom editor zed preserved, got %+v", cfg.CustomEditors)
	}
	if len(cfg.Profiles) != 1 || cfg.Profiles[0].Name != "laravel-83" || cfg.Profiles[0].ServicePorts["mysql"] != 3307 {
		t.Fatalf("expected profile laravel-83 preserved, got %+v", cfg.Profiles)
	}
	if cfg.ServicePorts["mysql"] != 3307 || cfg.ServicePorts["redis"] != 6380 {
		t.Fatalf("expected servicePorts preserved, got %+v", cfg.ServicePorts)
	}
	if cfg.SiteNodeVersions["api.local"] != "22.14.0" {
		t.Fatalf("expected siteNodeVersions preserved, got %+v", cfg.SiteNodeVersions)
	}

	// Verify timestamped v2 backup preserves original bytes verbatim.
	backups, err := filepath.Glob(filepath.Join(paths.BaseDir, "config.v2.*.bak.json"))
	if err != nil {
		t.Fatalf("glob v2 backups: %v", err)
	}
	if len(backups) != 1 {
		t.Fatalf("expected exactly 1 v2 backup file, got %v", backups)
	}
	backupBytes, err := fsutil.ReadFileCapped(backups[0], 1<<20)
	if err != nil {
		t.Fatalf("read backup %s: %v", backups[0], err)
	}
	if string(backupBytes) != string(v2Raw) {
		t.Fatalf("backup %s does not match original v2 config bytes", backups[0])
	}

	// Verify on-disk config.json is now canonical v3 structured JSON.
	migratedBytes, err := fsutil.ReadFileCapped(paths.ConfigFile, 1<<20)
	if err != nil {
		t.Fatalf("read migrated config.json: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(migratedBytes, &doc); err != nil {
		t.Fatalf("unmarshal migrated config.json: %v", err)
	}
	if doc["schemaVersion"] != float64(config.CurrentSchemaVersion) {
		t.Fatalf("expected on-disk schemaVersion=%d, got %v", config.CurrentSchemaVersion, doc["schemaVersion"])
	}
	for _, section := range []string{"ui", "network", "runtimes", "desktop", "safety", "mcp", "modules", "overrides", "daemon", "remotes", "proxy"} {
		if _, ok := doc[section]; !ok {
			t.Fatalf("expected v3 section %q in migrated config.json", section)
		}
	}

	// Second reload must be lossless and must not create a second backup.
	reloaded, err := config.Load(paths)
	if err != nil {
		t.Fatalf("config.Load (reload): %v", err)
	}
	if !reflect.DeepEqual(reloaded, cfg) {
		t.Fatalf("reload mismatch:\n got: %+v\nwant: %+v", reloaded, cfg)
	}
	backupsAfterReload, err := filepath.Glob(filepath.Join(paths.BaseDir, "config.v2.*.bak.json"))
	if err != nil {
		t.Fatalf("glob v2 backups after reload: %v", err)
	}
	if len(backupsAfterReload) != 1 {
		t.Fatalf("expected still 1 backup after reload, got %v", backupsAfterReload)
	}

	// Re-open SQLite and boot App facade with migrated config and existing dev0.db.
	db, err := store.Open(paths.Database)
	if err != nil {
		t.Fatalf("store.Open (reopen): %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	appInst, err := newAppWithDeps(paths, reloaded, db, newMemSecrets(), nil)
	if err != nil {
		t.Fatalf("newAppWithDeps: %v", err)
	}
	t.Cleanup(func() { appInst.host.CloseAll() })

	if gotCfg := appInst.getConfig(); !reflect.DeepEqual(gotCfg, cfg) {
		t.Fatalf("booted app config mismatch:\n got: %+v\nwant: %+v", gotCfg, cfg)
	}

	if val, ok, err := db.GetKV("ui.lastView"); err != nil || !ok || val != "sites" {
		t.Fatalf("expected kv ui.lastView=sites, got val=%q ok=%v err=%v", val, ok, err)
	}
	sites, err := db.ListRegisteredSites()
	if err != nil || len(sites) != 1 || sites[0].Domain != wantSite.Domain || !sites[0].TLSEnabled {
		t.Fatalf("expected registered site preserved, got %+v err=%v", sites, err)
	}
	hosts, err := db.ListSSHHosts()
	if err != nil || len(hosts) != 1 || hosts[0].Host != wantSSH.Host || hosts[0].Port != wantSSH.Port {
		t.Fatalf("expected SSH host preserved, got %+v err=%v", hosts, err)
	}
	conns, err := db.ListDBConnections()
	if err != nil || len(conns) != 1 || conns[0].Port != wantConn.Port || !conns[0].ReadOnly || !reflect.DeepEqual(conns[0].SentinelAddrs, wantConn.SentinelAddrs) {
		t.Fatalf("expected DB connection preserved, got %+v err=%v", conns, err)
	}
	snippets, err := db.ListSnippets()
	if err != nil || len(snippets) != 1 || snippets[0].ID != "snip-migrate" {
		t.Fatalf("expected snippet preserved, got %+v err=%v", snippets, err)
	}
	accounts, err := db.ListGitAccounts()
	if err != nil || len(accounts) != 1 || accounts[0].ID != "git-gh" || !accounts[0].Enabled {
		t.Fatalf("expected git account preserved, got %+v err=%v", accounts, err)
	}
	history, err := db.ListQueryHistory(wantConn.ID, 10)
	if err != nil || len(history) != 1 || history[0].DurationMs != 12 {
		t.Fatalf("expected query history preserved, got %+v err=%v", history, err)
	}
}

func quoteJSON(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal json string: %v", err)
	}
	return string(b)
}
