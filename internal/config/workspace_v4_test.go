package config

import (
	"crypto/sha256"
	"encoding/hex"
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

func TestWorkspaceLoadBelowV4RejectedInV8(t *testing.T) {
	for _, raw := range []string{
		`{"name": "legacy-app", "domain": "legacy.test", "phpVersion": "8.3"}`,
		`{"schemaVersion": 1, "name": "legacy-app"}`,
		`{"schemaVersion": 2, "name": "v2-app", "runtimes": {"php": "8.3"}}`,
		`{"schemaVersion": 3, "name": "v3-app", "runtimes": {"php": "8.3"}}`,
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, WorkspaceManifestFilename)
		if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadWorkspaceManifest(dir); err == nil || !strings.Contains(err.Error(), "upgrade via v7.x") {
			t.Fatalf("expected upgrade via v7.x rejection for %s, got %v", raw, err)
		}
		if err := MigrateWorkspaceFile(dir); err == nil || !strings.Contains(err.Error(), "upgrade via v7.x") {
			t.Fatalf("expected migrate rejection for %s, got %v", raw, err)
		}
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
		`{"schemaVersion":2,"name":"v2"}`,
		`{"schemaVersion":3,"name":"v3"}`,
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
