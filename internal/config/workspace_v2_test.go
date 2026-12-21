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
	m, migrated, err := LoadWorkspaceManifest(t.TempDir())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m != nil || migrated {
		t.Fatalf("expected (nil, false), got (%+v, %v)", m, migrated)
	}
}

func TestWorkspaceLoadV1AutoAdapts(t *testing.T) {
	dir := t.TempDir()
	v1 := `{
		"name": "legacy-app",
		"domain": "legacy.test",
		"runtime": "php",
		"phpVersion": "8.3",
		"editor": "vscode",
		"proxyPort": 3000,
		"docRoot": "public",
		"services": ["nginx", "mysql"],
		"watchers": [{"name": "vite", "command": "npm run dev", "workDir": "frontend", "autoStart": true}],
		"logFiles": ["storage/logs/laravel.log"],
		"env": {"APP_ENV": "local"},
		"hooks": {"postStart": "echo hi"}
	}`
	path := filepath.Join(dir, WorkspaceManifestFilename)
	if err := os.WriteFile(path, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}

	m, migrated, err := LoadWorkspaceManifest(dir)
	if err != nil {
		t.Fatalf("LoadWorkspaceManifest: %v", err)
	}
	if !migrated {
		t.Fatal("expected migratedFromV1=true")
	}
	if m.SchemaVersion != WorkspaceSchemaVersionV2 {
		t.Fatalf("expected schemaVersion 2, got %d", m.SchemaVersion)
	}
	if m.Runtimes.PHP != "8.3" {
		t.Fatalf("expected phpVersion adapted to runtimes.php=8.3, got %q", m.Runtimes.PHP)
	}
	if m.Name != "legacy-app" || m.Domain != "legacy.test" || m.ProxyPort != 3000 {
		t.Fatalf("unexpected adapted fields: %+v", m)
	}
	if len(m.Watchers) != 1 || m.Watchers[0].Name != "vite" {
		t.Fatalf("watchers not preserved: %+v", m.Watchers)
	}
	if m.Env["APP_ENV"] != "local" || m.Hooks["postStart"] != "echo hi" {
		t.Fatalf("env/hooks not preserved: env=%+v hooks=%+v", m.Env, m.Hooks)
	}
}

func TestWorkspaceLoadV2RoundTripAndRejectFutureVersion(t *testing.T) {
	dir := t.TempDir()
	v2 := `{
		"schemaVersion": 2,
		"name": "modern-app",
		"domain": "modern.test",
		"runtimes": {"php": "8.4", "node": "22", "composer": "2.8"},
		"services": ["nginx", "postgres", "redis"],
		"tasks": [{"name": "test", "command": "go test ./...", "description": "run tests"}],
		"database": {"engine": "postgres", "name": "modern_dev", "seedCommand": "php artisan db:seed"},
		"routes": [{"path": "/api", "proxyPass": "http://127.0.0.1:8080"}],
		"env": {"APP_DEBUG": "true"},
		"logFiles": ["logs/app.log"]
	}`
	path := filepath.Join(dir, WorkspaceManifestFilename)
	if err := os.WriteFile(path, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}

	m, migrated, err := LoadWorkspaceManifest(dir)
	if err != nil {
		t.Fatalf("LoadWorkspaceManifest v2: %v", err)
	}
	if migrated {
		t.Fatal("expected migratedFromV1=false for v2 manifest")
	}
	if m.Runtimes.Node != "22" || m.Database == nil || m.Database.Engine != "postgres" {
		t.Fatalf("unexpected v2 manifest: %+v", m)
	}

	// Verify future schemaVersion is rejected.
	if err := os.WriteFile(path, []byte(`{"schemaVersion": 99}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadWorkspaceManifest(dir); err == nil {
		t.Fatal("expected error for schemaVersion 99")
	}
}

func TestWorkspaceManifestSHA256AndValidation(t *testing.T) {
	dir := t.TempDir()
	raw := []byte(`{"schemaVersion":2,"name":"sha-test"}`)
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
		`{"schemaVersion":2,"docRoot":"../escape"}`,
		`{"schemaVersion":2,"env":{"PATH":"/evil"}}`,
		`{"schemaVersion":2,"env":{"LD_PRELOAD":"/evil.so"}}`,
		`{"schemaVersion":2,"database":{"engine":"oracle"}}`,
		`{"schemaVersion":2,"routes":[{"path":"no-leading-slash"}]}`,
		`{"schemaVersion":2,"logFiles":["\\\\server\\share\\a.log"]}`,
		`{"schemaVersion":2,"tasks":[{"name":"t"}]}`,
		`{"schemaVersion":-1}`,
	}
	for _, tc := range badCases {
		if _, _, err := ParseWorkspaceManifest([]byte(tc)); err == nil {
			t.Errorf("expected validation error for %s", tc)
		}
	}
}

func TestWorkspaceMigrateFileCreatesBackupAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	rawV1 := `{"name":"migrate-me","phpVersion":"8.2","services":["nginx"]}`
	manifestPath := filepath.Join(dir, WorkspaceManifestFilename)
	if err := os.WriteFile(manifestPath, []byte(rawV1), 0o644); err != nil {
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
		if strings.HasPrefix(e.Name(), ".dev0.v1.") && strings.HasSuffix(e.Name(), ".bak.json") {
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
	if string(bakData) != rawV1 {
		t.Fatalf("backup content mismatch: got %q want %q", string(bakData), rawV1)
	}

	updated, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var m WorkspaceManifestV2
	if err := json.Unmarshal(updated, &m); err != nil {
		t.Fatalf("unmarshal migrated v2: %v", err)
	}
	if m.SchemaVersion != 2 || m.Runtimes.PHP != "8.2" {
		t.Fatalf("unexpected migrated v2: %+v", m)
	}

	// Second call must be a no-op with no extra backup.
	if err := MigrateWorkspaceFile(dir); err != nil {
		t.Fatalf("second MigrateWorkspaceFile: %v", err)
	}
	entries2, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, e := range entries2 {
		if strings.HasPrefix(e.Name(), ".dev0.v1.") && strings.HasSuffix(e.Name(), ".bak.json") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected still 1 backup after idempotent migrate, got %d", count)
	}
}
