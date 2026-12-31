package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSchemaV8DefaultsAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := Paths{
		BaseDir:     dir,
		ConfigFile:  filepath.Join(dir, "config.json"),
		Database:    filepath.Join(dir, "dev0.db"),
		ServicesDir: filepath.Join(dir, "services.d"),
		LogsDir:     filepath.Join(dir, "logs"),
		RuntimesDir: filepath.Join(dir, "runtimes"),
		BackupsDir:  filepath.Join(dir, "backups"),
		CertsDir:    filepath.Join(dir, "certs"),
	}

	def := Defaults(p)
	if def.SchemaVersion != CurrentSchemaVersion || CurrentSchemaVersion != 11 {
		t.Fatalf("expected CurrentSchemaVersion=11, got %d (const=%d)", def.SchemaVersion, CurrentSchemaVersion)
	}
	if def.Proxy.Engine != "native" {
		t.Fatalf("expected proxy.engine=native, got %q", def.Proxy.Engine)
	}
	if !def.Daemon.OwnDataPlane || !def.Daemon.OwnMCP {
		t.Fatalf("expected daemon.ownDataPlane=true and daemon.ownMCP=true on fresh install, got %+v", def.Daemon)
	}

	def.Daemon.OwnDataPlane = true
	def.MCP.Enabled = true
	def.Proxy.Engine = "caddy"
	if err := Save(p, def); err != nil {
		t.Fatalf("Save v11: %v", err)
	}

	raw, err := os.ReadFile(p.ConfigFile)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if strings.Contains(string(raw), `"mcpEnabled"`) || strings.Contains(string(raw), `"webServer"`) {
		t.Fatalf("v11 config must not emit flat mcpEnabled/webServer mirrors:\n%s", string(raw))
	}
	if !strings.Contains(string(raw), `"ownDataPlane": true`) {
		t.Fatalf("expected ownDataPlane: true on disk:\n%s", string(raw))
	}

	loaded, err := Load(p)
	if err != nil {
		t.Fatalf("Load v11: %v", err)
	}
	if loaded.SchemaVersion != 11 || !loaded.Daemon.OwnDataPlane || !loaded.MCP.Enabled || loaded.Proxy.Engine != "caddy" {
		t.Fatalf("unexpected loaded v11 config: ver=%d ownDataPlane=%v mcp=%v engine=%q",
			loaded.SchemaVersion, loaded.Daemon.OwnDataPlane, loaded.MCP.Enabled, loaded.Proxy.Engine)
	}

	rep, err := ValidateFile(p)
	if err != nil || !rep.Valid || rep.NeedsMigrate || rep.SchemaVersion != 11 {
		t.Fatalf("ValidateFile v11 failed: rep=%+v err=%v", rep, err)
	}
}

func TestSchemaV8MigratesV6V7V8AndRejectsBelowV6(t *testing.T) {
	for _, oldVer := range []int{0, 1, 2, 3, 4, 5, 6, 7} {
		dir := t.TempDir()
		p := Paths{BaseDir: dir, ConfigFile: filepath.Join(dir, "config.json"), ServicesDir: filepath.Join(dir, "services.d"), LogsDir: filepath.Join(dir, "logs"), RuntimesDir: filepath.Join(dir, "runtimes"), BackupsDir: filepath.Join(dir, "backups"), CertsDir: filepath.Join(dir, "certs")}
		if err := os.WriteFile(p.ConfigFile, []byte(`{"schemaVersion":`+string(rune('0'+oldVer))+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(p); err == nil || !strings.Contains(err.Error(), "upgrade via v11.x") {
			t.Fatalf("v%d Load expected upgrade-via-v11.x error, got %v", oldVer, err)
		}
		if rep, err := ValidateFile(p); err == nil || rep.Valid || !strings.Contains(err.Error(), "upgrade via v11.x") {
			t.Fatalf("v%d ValidateFile expected upgrade-via-v11.x error, got rep=%+v err=%v", oldVer, rep, err)
		}
	}

	for _, srcVer := range []int{8, 9, 10} {
		dir := t.TempDir()
		p := Paths{BaseDir: dir, ConfigFile: filepath.Join(dir, "config.json"), ServicesDir: filepath.Join(dir, "services.d"), LogsDir: filepath.Join(dir, "logs"), RuntimesDir: filepath.Join(dir, "runtimes"), BackupsDir: filepath.Join(dir, "backups"), CertsDir: filepath.Join(dir, "certs")}
		raw := map[string]any{
			"schemaVersion": srcVer,
			"ui":            map[string]any{"theme": "dark", "density": "compact", "fontSize": 13},
			"network":       map[string]any{"tld": "local", "bindAddress": "127.0.0.1", "wwwRoots": []string{dir}},
			"proxy":         map[string]any{"engine": "nginx", "httpPort": 8080, "httpsPort": 8443},
			"mcp":           map[string]any{"enabled": true, "mode": "read-only"},
			"daemon":        map[string]any{"enabled": true, "autoStart": false, "idleTimeoutSec": 120},
		}
		b, _ := json.MarshalIndent(raw, "", "  ")
		if err := os.WriteFile(p.ConfigFile, b, 0o600); err != nil {
			t.Fatal(err)
		}

		rep, err := ValidateFile(p)
		if err != nil || !rep.Valid || !rep.NeedsMigrate || rep.SchemaVersion != srcVer {
			t.Fatalf("v%d ValidateFile: rep=%+v err=%v", srcVer, rep, err)
		}

		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("v%d Load migrate: %v", srcVer, err)
		}
		if cfg.SchemaVersion != 11 || cfg.Proxy.Engine != "nginx" || !cfg.MCP.Enabled || cfg.Daemon.AutoStart {
			t.Fatalf("v%d migration mismatch: %+v", srcVer, cfg)
		}

		entries, _ := os.ReadDir(dir)
		foundBak := false
		wantPrefix := "config.v" + map[int]string{8: "8", 9: "9", 10: "10"}[srcVer] + "."
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), wantPrefix) && strings.HasSuffix(e.Name(), ".bak.json") {
				foundBak = true
				if runtime.GOOS != "windows" {
					info, _ := e.Info()
					if info.Mode().Perm() != 0o600 {
						t.Fatalf("backup %s mode = %o, want 0600", e.Name(), info.Mode().Perm())
					}
				}
			}
		}
		if !foundBak {
			t.Fatalf("expected backup matching %s*.bak.json for v%d migration", wantPrefix, srcVer)
		}
	}
}
