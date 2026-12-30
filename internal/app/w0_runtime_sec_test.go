package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/ssh"
)

func TestInspectSSHKeyRejectsUNCAndInvalidPaths(t *testing.T) {
	a, _ := newTestApp(t)
	mod := NewSSHModule()
	if err := mod.Init(Deps{
		DB:      a.db,
		Paths:   a.paths,
		Secrets: a.secrets,
		Config:  func() config.Config { return a.getConfig() },
	}); err != nil {
		t.Fatalf("SSHModule.Init: %v", err)
	}
	t.Cleanup(func() { _ = mod.Close() })

	dir := t.TempDir()
	for _, bad := range []string{
		"",
		"   ",
		`\\evil.example\share\id_ed25519`,
		`//evil.example/share/id_ed25519`,
		`\\?\UNC\evil.example\share\id_ed25519`,
		`\\.\pipe\dev0-secret`,
		`\??\C:\Users\foo\.ssh\id_ed25519`,
		filepath.Join(dir, "bad\x00key"),
		dir,
	} {
		if _, err := mod.api.InspectSSHKey(bad); err == nil {
			t.Errorf("InspectSSHKey(%q) expected error, got nil", bad)
		}
	}

	// Valid local regular key file should succeed.
	gen, err := ssh.GenerateEd25519Key(dir, "id_ed25519", "", "test@dev0")
	if err != nil {
		t.Fatalf("GenerateEd25519Key: %v", err)
	}
	info, err := mod.api.InspectSSHKey(gen.PrivatePath)
	if err != nil {
		t.Fatalf("InspectSSHKey valid key: %v", err)
	}
	if info.Fingerprint == "" {
		t.Fatalf("expected non-empty fingerprint, got %+v", info)
	}
}

func TestRunCLISiteTaskRequiresTrustStore(t *testing.T) {
	a, _ := newTestApp(t)
	wwwRoot := t.TempDir()
	siteDir := filepath.Join(wwwRoot, "untrusted-app")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "package.json"), []byte(`{"scripts":{"build":"echo hi"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := a.getConfig()
	cfg.WWWRoots = []string{wwwRoot}
	a.setConfig(cfg)

	_, err := a.runCLISiteTask([]string{"untrusted-app", "build"})
	if err == nil || !strings.Contains(err.Error(), "untrusted") {
		t.Fatalf("expected runCLISiteTask to reject untrusted site, got err=%v", err)
	}
}

func TestMCPLoopbackHandlersRejectBadHostAndOrigin(t *testing.T) {
	a, _ := newTestApp(t)
	handler := a.NewMCPLoopbackHandler("tok")

	for _, tc := range []struct {
		name   string
		method string
		accept string
		host   string
		origin string
	}{
		{"rpc_bad_host", http.MethodPost, "", "evil.example.com", ""},
		{"rpc_bad_origin", http.MethodPost, "", "127.0.0.1:9999", "https://evil.example.com"},
		{"rpc_null_origin", http.MethodPost, "", "127.0.0.1:9999", "null"},
		{"events_bad_host", http.MethodGet, "text/event-stream", "evil.example.com", ""},
		{"events_bad_origin", http.MethodGet, "text/event-stream", "127.0.0.1:9999", "https://evil.example.com"},
		{"events_null_origin", http.MethodGet, "text/event-stream", "127.0.0.1:9999", "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/mcp", nil)
			req.RemoteAddr = "127.0.0.1:54321"
			req.Host = tc.host
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			req.Header.Set("Authorization", "Bearer tok")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("expected 403, got %d (body=%q)", rec.Code, rec.Body.String())
			}
		})
	}
}
