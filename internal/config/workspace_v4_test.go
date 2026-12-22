package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceLoadMissingReturnsNil(t *testing.T) {
	m, needsMig, err := LoadWorkspaceManifest(t.TempDir())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m != nil || needsMig {
		t.Fatalf("expected (nil, false), got (%+v, %v)", m, needsMig)
	}
}

func TestWorkspaceLoadV1RejectedAndV2Migrates(t *testing.T) {
	for _, raw := range []string{
		`{"name": "legacy-app", "domain": "legacy.test", "phpVersion": "8.3"}`,
		`{"schemaVersion": 1, "name": "legacy-app"}`,
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, WorkspaceManifestFilename)
		if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadWorkspaceManifest(dir); err == nil || !strings.Contains(err.Error(), "upgrade through v2.5.0 or v3.0.0 first") {
			t.Fatalf("expected v1 rejection for %s, got %v", raw, err)
		}
		if err := MigrateWorkspaceFile(dir); err == nil || !strings.Contains(err.Error(), "upgrade through v2.5.0 or v3.0.0 first") {
			t.Fatalf("expected migrate v1 rejection for %s, got %v", raw, err)
		}
	}

	dir := t.TempDir()
	path := filepath.Join(dir, WorkspaceManifestFilename)
	v2Raw := `{"schemaVersion": 2, "name": "v2-app", "domain": "v2.test", "runtimes": {"php": "8.3"}}`
	if err := os.WriteFile(path, []byte(v2Raw), 0o644); err != nil {
		t.Fatal(err)
	}
	m, needsMig, err := LoadWorkspaceManifest(dir)
	if err != nil {
		t.Fatalf("LoadWorkspaceManifest v2: %v", err)
	}
	if !needsMig || m.SchemaVersion != WorkspaceSchemaVersionV4 || m.Runtimes.PHP != "8.3" {
		t.Fatalf("unexpected adapted v2 manifest: m=%+v needsMig=%v", m, needsMig)
	}
	if err := MigrateWorkspaceFile(dir); err != nil {
		t.Fatalf("MigrateWorkspaceFile v2: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var foundBackup bool
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".dev0.v2.") && strings.HasSuffix(e.Name(), ".bak.json") {
			foundBackup = true
			break
		}
	}
	if !foundBackup {
		t.Fatalf("expected .dev0.v2.*.bak.json backup file in %s", dir)
	}
}

func TestWorkspaceLoadV3AutoAdaptsToV4(t *testing.T) {
	dir := t.TempDir()
	v3 := `{
		"schemaVersion": 3,
		"name": "v3-app",
		"domain": "v3.test",
		"runtime": "php",
		"runtimes": {"php": "8.3", "node": "22"},
		"editor": "vscode",
		"proxyPort": 3000,
		"docRoot": "public",
		"services": ["nginx", "mysql"],
		"watchers": [{"name": "vite", "command": "npm run dev", "workDir": "frontend", "autoStart": true}],
		"tasks": [{"name": "test", "command": "go test ./..."}],
		"database": {"engine": "postgres", "name": "v3_dev"},
		"routes": [{"path": "/api", "proxyPass": "http://127.0.0.1:8080"}],
		"logFiles": ["storage/logs/laravel.log"],
		"env": {"APP_ENV": "local"},
		"hooks": {"postStart": "echo hi"},
		"remote": {"devbox": "staging", "host": "dev.internal", "workDir": "/srv/app"},
		"proxy": {"engine": "native", "httpPort": 8080, "httpsPort": 8443, "trafficCapture": true}
	}`
	path := filepath.Join(dir, WorkspaceManifestFilename)
	if err := os.WriteFile(path, []byte(v3), 0o644); err != nil {
		t.Fatal(err)
	}

	m, needsMig, err := LoadWorkspaceManifest(dir)
	if err != nil {
		t.Fatalf("LoadWorkspaceManifest: %v", err)
	}
	if !needsMig {
		t.Fatal("expected needsMigration=true for v3 manifest")
	}
	if m.SchemaVersion != WorkspaceSchemaVersionV4 {
		t.Fatalf("expected schemaVersion 4, got %d", m.SchemaVersion)
	}
	if m.Runtimes.PHP != "8.3" || m.Runtimes.Node != "22" {
		t.Fatalf("runtimes not preserved: %+v", m.Runtimes)
	}
	if m.Remote == nil || m.Remote.Devbox != "staging" || m.Proxy == nil || m.Proxy.Engine != "native" {
		t.Fatalf("v3 remote/proxy not preserved: remote=%+v proxy=%+v", m.Remote, m.Proxy)
	}
}

func TestWorkspaceLoadV4RoundTripAndRejectFutureVersion(t *testing.T) {
	dir := t.TempDir()
	v4 := `{
		"schemaVersion": 4,
		"name": "modern-app",
		"domain": "modern.test",
		"runtimes": {"php": "8.4", "node": "22", "composer": "2.8"},
		"services": ["postgres", "redis"],
		"tasks": [{"name": "test", "command": "go test ./...", "description": "run tests"}],
		"database": {"engine": "postgres", "name": "modern_dev", "seedCommand": "php artisan db:seed"},
		"routes": [{"path": "/api", "proxyPass": "http://127.0.0.1:8080"}],
		"env": {"APP_DEBUG": "true"},
		"logFiles": ["logs/app.log"],
		"remote": {"devbox": "staging", "sshHostId": "ssh-staging", "workDir": "/srv/modern", "autoUse": false},
		"proxy": {"engine": "native", "httpPort": 8080, "httpsPort": 8443, "trafficCapture": true}
	}`
	path := filepath.Join(dir, WorkspaceManifestFilename)
	if err := os.WriteFile(path, []byte(v4), 0o644); err != nil {
		t.Fatal(err)
	}

	m, needsMig, err := LoadWorkspaceManifest(dir)
	if err != nil {
		t.Fatalf("LoadWorkspaceManifest v4: %v", err)
	}
	if needsMig {
		t.Fatal("expected needsMigration=false for v4 manifest")
	}
	if m.Remote == nil || m.Remote.SSHHostID != "ssh-staging" || m.Proxy == nil || m.Proxy.Engine != "native" {
		t.Fatalf("unexpected v4 remote/proxy: remote=%+v proxy=%+v", m.Remote, m.Proxy)
	}

	if err := os.WriteFile(path, []byte(`{"schemaVersion": 99}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadWorkspaceManifest(dir); err == nil {
		t.Fatal("expected error for schemaVersion 99")
	}
}

func TestWorkspaceManifestSHA256AndValidationV4(t *testing.T) {
	dir := t.TempDir()
	raw := []byte(`{"schemaVersion":4,"name":"sha-test"}`)
	if err := os.WriteFile(filepath.Join(dir, WorkspaceManifestFilename), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ManifestSHA256(dir)
	if err != nil {
		t.Fatalf("ManifestSHA256: %v", err)
	}
	sum := sha256.Sum256(raw)
	want := hex.EncodeToString(sum[:])
	if got != want {
		t.Fatalf("sha256 mismatch: got %q want %q", got, want)
	}

	badCases := []string{
		`{"name":"v1-unversioned"}`,
		`{"schemaVersion":1,"name":"v1"}`,
		`{"schemaVersion":4,"docRoot":"../escape"}`,
		`{"schemaVersion":4,"env":{"PATH":"/evil"}}`,
		`{"schemaVersion":4,"env":{"LD_PRELOAD":"/evil.so"}}`,
		`{"schemaVersion":4,"database":{"engine":"oracle"}}`,
		`{"schemaVersion":4,"routes":[{"path":"no-leading-slash"}]}`,
		`{"schemaVersion":4,"logFiles":["\\\\server\\share\\a.log"]}`,
		`{"schemaVersion":4,"tasks":[{"name":"t"}]}`,
		`{"schemaVersion":4,"remote":{"workDir":"/srv/../etc"}}`,
		`{"schemaVersion":4,"proxy":{"engine":"apache2"}}`,
		`{"schemaVersion":4,"proxy":{"httpPort":70000}}`,
		`{"schemaVersion":-1}`,
	}
	for _, tc := range badCases {
		if _, _, err := ParseWorkspaceManifest([]byte(tc)); err == nil {
			t.Errorf("expected validation error for %s", tc)
		}
	}
}

func TestWorkspaceMigrateV3ToV4CreatesBackupAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	rawV3 := `{"schemaVersion":3,"name":"migrate-me","runtimes":{"php":"8.3"},"services":["nginx"]}`
	manifestPath := filepath.Join(dir, WorkspaceManifestFilename)
	if err := os.WriteFile(manifestPath, []byte(rawV3), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := MigrateWorkspaceFile(dir); err != nil {
		t.Fatalf("MigrateWorkspaceFile: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var backups []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".dev0.v3.") && strings.HasSuffix(e.Name(), ".bak.json") {
			backups = append(backups, e.Name())
		}
	}
	if len(backups) != 1 {
		t.Fatalf("expected 1 backup file, got %v", backups)
	}
	bakData, err := os.ReadFile(filepath.Join(dir, backups[0]))
	if err != nil {
		t.Fatal(err)
	}
	if string(bakData) != rawV3 {
		t.Fatalf("backup content mismatch: got %q want %q", string(bakData), rawV3)
	}

	updated, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var m WorkspaceManifestV4
	if err := json.Unmarshal(updated, &m); err != nil {
		t.Fatalf("unmarshal migrated v4: %v", err)
	}
	if m.SchemaVersion != 4 || m.Runtimes.PHP != "8.3" {
		t.Fatalf("unexpected migrated v4: %+v", m)
	}

	if err := MigrateWorkspaceFile(dir); err != nil {
		t.Fatalf("second MigrateWorkspaceFile: %v", err)
	}
	entries2, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, e := range entries2 {
		if strings.HasPrefix(e.Name(), ".dev0.v3.") && strings.HasSuffix(e.Name(), ".bak.json") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected still 1 backup after idempotent migrate, got %d", count)
	}
}
