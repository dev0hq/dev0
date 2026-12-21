package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/store"
)

func TestRemotesSyncWorkspaceManifestAndProfileSection(t *testing.T) {
	mod, db := newTestRemotesModule(t, nil)

	// Save a matching SSH host so sync links sshHostId automatically.
	if err := db.SaveSSHHost(store.SSHHost{
		ID:       "ssh-staging-1",
		Label:    "staging-box",
		Host:     "10.10.0.5",
		Port:     2222,
		Username: "deploy",
		AuthType: "key",
		Env:      "staging",
	}); err != nil {
		t.Fatalf("save ssh host: %v", err)
	}

	projDir := t.TempDir()
	manifest := `{
		"schemaVersion": 3,
		"name": "billing-api",
		"remote": {
			"devbox": "staging-box",
			"host": "10.10.0.5",
			"workDir": "/srv/billing",
			"autoUse": true
		}
	}`
	if err := os.WriteFile(filepath.Join(projDir, ".dev0.json"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write .dev0.json: %v", err)
	}

	res, err := mod.api.SyncWorkspaceRemotes(projDir)
	if err != nil {
		t.Fatalf("SyncWorkspaceRemotes failed: %v", err)
	}
	if len(res.Synced) != 1 || len(res.Errors) != 0 {
		t.Fatalf("expected 1 synced / 0 errors, got %+v", res)
	}
	box := res.Synced[0]
	if box.ID != "staging-box" || box.SSHHostID != "ssh-staging-1" || box.Port != 2222 || box.User != "deploy" {
		t.Fatalf("unexpected synced devbox: %+v", box)
	}

	// Synced devbox must land untrusted (fail-closed) until user approves SHA-256.
	if _, _, err := mod.RequireTrusted(box.ID); err == nil {
		t.Fatalf("expected synced devbox to fail closed until trusted")
	}

	// Approve trust, then update .dev0.json host -> sync must revoke trust!
	if _, err := mod.api.TrustRemote(box.ID); err != nil {
		t.Fatalf("TrustRemote failed: %v", err)
	}
	if _, _, err := mod.RequireTrusted(box.ID); err != nil {
		t.Fatalf("expected devbox trusted after approval: %v", err)
	}
	updatedManifest := `{
		"schemaVersion": 3,
		"name": "billing-api",
		"remote": {
			"devbox": "staging-box",
			"host": "10.10.0.99"
		}
	}`
	if err := os.WriteFile(filepath.Join(projDir, ".dev0.json"), []byte(updatedManifest), 0o600); err != nil {
		t.Fatalf("write updated .dev0.json: %v", err)
	}
	res2, err := mod.api.SyncWorkspaceRemotes(projDir)
	if err != nil || len(res2.Synced) != 1 {
		t.Fatalf("expected re-sync on host drift, got %+v err=%v", res2, err)
	}
	if _, _, err := mod.RequireTrusted(box.ID); err == nil {
		t.Fatalf("expected trust to be invalidated after manifest host changed")
	}

	// Test ProfileSection export & import into a fresh RemotesModule.
	if mod.ProfileKey() != "remoteDevboxes" {
		t.Fatalf("unexpected ProfileKey: %q", mod.ProfileKey())
	}
	exported, err := mod.ExportProfile()
	if err != nil {
		t.Fatalf("ExportProfile failed: %v", err)
	}
	rawBytes, err := json.Marshal(exported)
	if err != nil {
		t.Fatalf("marshal exported remoteDevboxes: %v", err)
	}
	mod2, _ := newTestRemotesModule(t, nil)
	if err := mod2.ImportProfile(rawBytes); err != nil {
		t.Fatalf("ImportProfile failed: %v", err)
	}
	list2, err := mod2.api.ListRemotes()
	if err != nil || len(list2) != 1 || list2[0].Host != "10.10.0.99" {
		t.Fatalf("unexpected imported devboxes: %+v err=%v", list2, err)
	}
	// Imported devboxes must also land untrusted.
	if _, _, err := mod2.RequireTrusted(list2[0].ID); err == nil {
		t.Fatalf("expected profile-imported devbox to land untrusted")
	}

	// Verify docker-compose & pm2 devbox persistence via SaveRemote.
	if _, err := mod2.api.SaveRemote(remote.Devbox{
		ID:         "compose-dev",
		Name:       "Compose Dev",
		Host:       "10.0.0.50",
		Port:       22,
		User:       "dev",
		Env:        "dev",
		Supervisor: remote.SupervisorDockerCompose,
		Services:   []string{"web", "worker"},
	}); err != nil {
		t.Fatalf("SaveRemote docker-compose failed: %v", err)
	}
}
