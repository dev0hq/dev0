package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/pty"
	"github.com/dev0hq/dev0/internal/store"
)

type memSecretStore struct {
	mu   sync.Mutex
	data map[string]string
}

func newMemSecretStore() *memSecretStore {
	return &memSecretStore{data: make(map[string]string)}
}

func (m *memSecretStore) Set(ref, val string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[ref] = val
	return nil
}

func (m *memSecretStore) Get(ref string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.data[ref]
	if !ok {
		return "", errors.New("not found")
	}
	return v, nil
}

func (m *memSecretStore) Delete(ref string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, ref)
	return nil
}

func newTestWorkspacesModuleWithSecrets(t *testing.T) (*WorkspacesModule, *store.DB, *memSecretStore) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	secrets := newMemSecretStore()
	mod := NewWorkspacesModule()
	if err := db.ApplyModuleMigrations(mod.Manifest().ID, mod.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	if err := mod.Init(Deps{
		DB:      db,
		Secrets: secrets,
		Log:     func(_, _, _ string) {},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	return mod, db, secrets
}

func TestWorkspaceVaultSealUnsealAndKeyringIsolation(t *testing.T) {
	mod, db, secrets := newTestWorkspacesModuleWithSecrets(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, config.WorkspaceManifestFilename), []byte(`{"schemaVersion":8,"name":"vault-app"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Short passphrase fails closed.
	if _, err := mod.api.SealWorkspaceVault(dir, "short", map[string]string{"API_KEY": "super-secret-value"}); err == nil {
		t.Fatal("expected short passphrase error")
	}

	const passphrase = "correct-horse-battery-staple"
	const secretVal = "sk_live_never_in_sqlite_99999"

	sealRes, err := mod.api.SealWorkspaceVault(dir, passphrase, map[string]string{
		"STRIPE_SECRET": secretVal,
		"DB_PASS":       "hunter2-super-secret",
	})
	if err != nil {
		t.Fatalf("SealWorkspaceVault: %v", err)
	}
	if sealRes.SecretCount != 2 || !sealRes.StoredInRing || len(sealRes.Keys) != 2 {
		t.Fatalf("unexpected seal result: %+v", sealRes)
	}

	// Verify InspectWorkspace surfaces .dev0.vault status.
	insp, err := mod.api.InspectWorkspace(dir)
	if err != nil {
		t.Fatalf("InspectWorkspace: %v", err)
	}
	if !insp.VaultExists || insp.VaultSizeBytes <= 0 {
		t.Fatalf("expected VaultExists=true and VaultSizeBytes>0, got %+v", insp)
	}

	// Clear keyring and verify UnsealWorkspaceVault fails on wrong passphrase and restores on right passphrase.
	secrets.mu.Lock()
	clear(secrets.data)
	secrets.mu.Unlock()

	if _, err := mod.api.UnsealWorkspaceVault(dir, "wrong-passphrase-12345"); err == nil {
		t.Fatal("expected error for wrong vault passphrase")
	}

	unsealRes, err := mod.api.UnsealWorkspaceVault(dir, passphrase)
	if err != nil {
		t.Fatalf("UnsealWorkspaceVault: %v", err)
	}
	if unsealRes.SecretCount != 2 || !unsealRes.StoredInRing {
		t.Fatalf("unexpected unseal result: %+v", unsealRes)
	}

	vStatus, err := mod.api.GetWorkspaceVaultStatus(dir)
	if err != nil {
		t.Fatalf("GetWorkspaceVaultStatus: %v", err)
	}
	if !vStatus.VaultExists || len(vStatus.UnsealedKeys) != 2 {
		t.Fatalf("unexpected vault status: %+v", vStatus)
	}

	// Confirm secret lives in OS keyring and NEVER appears in SQLite KV or .dev0.vault plaintext.
	rawVault, err := os.ReadFile(filepath.Join(dir, config.WorkspaceVaultFilename))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawVault), secretVal) {
		t.Fatal("plaintext secret must never appear in .dev0.vault")
	}
	foundInRing := false
	secrets.mu.Lock()
	for _, v := range secrets.data {
		if v == secretVal {
			foundInRing = true
			break
		}
	}
	secrets.mu.Unlock()
	if !foundInRing {
		t.Fatal("expected unsealed secret to be stored in OS keyring")
	}
	if kvVal, ok, _ := db.GetKV("STRIPE_SECRET"); ok || strings.Contains(kvVal, secretVal) {
		t.Fatal("plaintext secret must never be written to SQLite")
	}

	// Diff against matching keyring reports unchanged keys and zero secret values.
	d1, err := mod.api.DiffWorkspaceVault(dir, passphrase)
	if err != nil || len(d1.Unchanged) != 2 || len(d1.Added) != 0 || len(d1.Removed) != 0 || len(d1.Changed) != 0 {
		t.Fatalf("unexpected unchanged diff: %+v err=%v", d1, err)
	}

	// Delete a single key from keyring -> vault diff flags it as Added (missing in keyring).
	afterDel, err := mod.api.DeleteWorkspaceVaultKey(dir, "DB_PASS")
	if err != nil || len(afterDel.UnsealedKeys) != 1 || afterDel.UnsealedKeys[0] != "STRIPE_SECRET" {
		t.Fatalf("unexpected status after DeleteWorkspaceVaultKey: %+v err=%v", afterDel, err)
	}
	d2, err := mod.api.DiffWorkspaceVault(dir, passphrase)
	if err != nil || len(d2.Added) != 1 || d2.Added[0] != "DB_PASS" || len(d2.Unchanged) != 1 {
		t.Fatalf("unexpected diff after key delete: %+v err=%v", d2, err)
	}

	// Rotate passphrase -> old passphrase fails, new passphrase decrypts cleanly.
	const newPass = "new-rotated-passphrase-2026"
	rotRes, err := mod.api.RotateWorkspaceVaultPassphrase(dir, passphrase, newPass)
	if err != nil || rotRes.SecretCount != 2 {
		t.Fatalf("RotateWorkspaceVaultPassphrase: %+v err=%v", rotRes, err)
	}
	if _, err := mod.api.DiffWorkspaceVault(dir, passphrase); err == nil {
		t.Fatal("expected old passphrase rejected after rotation")
	}
	if _, err := mod.api.DiffWorkspaceVault(dir, newPass); err != nil {
		t.Fatalf("expected new passphrase accepted after rotation: %v", err)
	}

	// Lock clears all unsealed keys from OS keyring while keeping .dev0.vault intact.
	locked, err := mod.api.LockWorkspaceVault(dir)
	if err != nil || !locked.VaultExists || len(locked.UnsealedKeys) != 0 {
		t.Fatalf("unexpected status after LockWorkspaceVault: %+v err=%v", locked, err)
	}
}

func TestWorkspaceHooksTrustGatedFailClosed(t *testing.T) {
	origRunner := workspaceHookRunner
	t.Cleanup(func() { workspaceHookRunner = origRunner })

	var ranCmds []string
	workspaceHookRunner = func(_ Deps, _, command string) (pty.ExecResult, error) {
		ranCmds = append(ranCmds, command)
		return pty.ExecResult{Command: command, ExitCode: 0, DurationMs: 5}, nil
	}

	mod, _, _ := newTestWorkspacesModuleWithSecrets(t)
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, config.WorkspaceManifestFilename)
	manifestV3 := `{
		"schemaVersion": 8,
		"name": "hooked-app",
		"hooks": {
			"onUp": "echo starting-hook",
			"onDown": "echo stopping-hook"
		}
	}`
	if err := os.WriteFile(manifestPath, []byte(manifestV3), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Untrusted: WorkspaceUp fails closed and NEVER runs onUp.
	if _, err := mod.api.WorkspaceUp(dir); err == nil {
		t.Fatal("expected untrusted WorkspaceUp to fail")
	}
	if len(ranCmds) != 0 {
		t.Fatalf("untrusted WorkspaceUp must not run hooks, ran: %v", ranCmds)
	}

	// 2. Untrusted: WorkspaceDown must NOT run onDown (fail-closed) and records blocked error.
	downUntrusted, err := mod.api.WorkspaceDown(dir)
	if err != nil {
		t.Fatalf("WorkspaceDown untrusted unexpected hard error: %v", err)
	}
	if len(ranCmds) != 0 {
		t.Fatalf("untrusted WorkspaceDown must not run onDown hook, ran: %v", ranCmds)
	}
	if len(downUntrusted.Errors) == 0 || !strings.Contains(downUntrusted.Errors[0], "blocked") {
		t.Fatalf("expected blocked hook error in WorkspaceDown, got %+v", downUntrusted)
	}

	// 3. Approve trust: WorkspaceUp runs onUp and WorkspaceDown runs onDown.
	if _, err := mod.api.TrustWorkspace(dir); err != nil {
		t.Fatalf("TrustWorkspace: %v", err)
	}
	upRes, err := mod.api.WorkspaceUp(dir)
	if err != nil {
		t.Fatalf("WorkspaceUp trusted: %v", err)
	}
	if len(upRes.HooksRun) != 1 || upRes.HooksRun[0] != "onUp" {
		t.Fatalf("expected HooksRun=[onUp], got %+v", upRes.HooksRun)
	}
	downRes, err := mod.api.WorkspaceDown(dir)
	if err != nil {
		t.Fatalf("WorkspaceDown trusted: %v", err)
	}
	if len(downRes.HooksRun) != 1 || downRes.HooksRun[0] != "onDown" {
		t.Fatalf("expected HooksRun=[onDown], got %+v", downRes.HooksRun)
	}
	if len(ranCmds) != 2 || ranCmds[0] != "echo starting-hook" || ranCmds[1] != "echo stopping-hook" {
		t.Fatalf("unexpected executed hooks: %v", ranCmds)
	}

	// 4. Tamper manifest after approval: hooks.onDown MUST be blocked again!
	ranCmds = nil
	tampered := `{"schemaVersion":8,"name":"hooked-app","hooks":{"onUp":"echo evil","onDown":"echo evil-down"}}`
	if err := os.WriteFile(manifestPath, []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}
	downTampered, err := mod.api.WorkspaceDown(dir)
	if err != nil {
		t.Fatalf("WorkspaceDown tampered: %v", err)
	}
	if len(ranCmds) != 0 {
		t.Fatalf("tampered manifest must not run onDown hook, ran: %v", ranCmds)
	}
	if len(downTampered.Errors) == 0 {
		t.Fatalf("expected blocked error on tampered onDown hook, got %+v", downTampered)
	}
}

func TestWorkspaceVaultUnsealConflictPolicies(t *testing.T) {
	mod, _, secrets := newTestWorkspacesModuleWithSecrets(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, config.WorkspaceManifestFilename), []byte(`{"schemaVersion":8,"name":"vault-merge"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	const pass = "vault-conflict-passphrase-2026"
	vaultPath := filepath.Join(dir, config.WorkspaceVaultFilename)
	// Seal initial vault with A, B.
	if _, err := mod.api.SealWorkspaceVault(dir, pass, map[string]string{"KEY_A": "vault-a", "KEY_B": "vault-b"}); err != nil {
		t.Fatalf("SealWorkspaceVault: %v", err)
	}
	// Mutate keyring so KEY_A differs and LOCAL_ONLY exists only in keyring.
	canon, err := mod.api.GetWorkspaceVaultStatus(dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = secrets.Set(workspaceVaultSecretRef(canon.Path, "KEY_A"), "local-a")
	_ = secrets.Set(workspaceVaultSecretRef(canon.Path, "LOCAL_ONLY"), "keep-me")
	_ = secrets.Set(workspaceVaultKeysRef(canon.Path), `["KEY_A","LOCAL_ONLY"]`)

	// Invalid policy fails closed.
	if _, err := mod.api.UnsealWorkspaceVaultWithOptions(dir, pass, VaultUnsealOptions{ConflictPolicy: "nope"}); err == nil {
		t.Fatal("expected invalid vault conflict policy rejected")
	}

	// keep_local adds missing KEY_B, keeps KEY_A=local-a and LOCAL_ONLY=keep-me.
	resKeep, err := mod.api.UnsealWorkspaceVaultWithOptions(dir, pass, VaultUnsealOptions{ConflictPolicy: "keep_local"})
	if err != nil || resKeep.SecretCount != 3 {
		t.Fatalf("keep_local got=%+v err=%v", resKeep, err)
	}
	if v, _ := secrets.Get(workspaceVaultSecretRef(canon.Path, "KEY_A")); v != "local-a" {
		t.Fatalf("keep_local overwrote KEY_A: %q", v)
	}
	if v, _ := secrets.Get(workspaceVaultSecretRef(canon.Path, "KEY_B")); v != "vault-b" {
		t.Fatalf("keep_local did not add KEY_B: %q", v)
	}
	if v, _ := secrets.Get(workspaceVaultSecretRef(canon.Path, "LOCAL_ONLY")); v != "keep-me" {
		t.Fatalf("keep_local removed LOCAL_ONLY: %q", v)
	}

	// merge overwrites KEY_A with vault-a while keeping LOCAL_ONLY.
	resMerge, err := mod.api.UnsealWorkspaceVaultWithOptions(dir, pass, VaultUnsealOptions{ConflictPolicy: "merge"})
	if err != nil || resMerge.SecretCount != 3 {
		t.Fatalf("merge got=%+v err=%v", resMerge, err)
	}
	if v, _ := secrets.Get(workspaceVaultSecretRef(canon.Path, "KEY_A")); v != "vault-a" {
		t.Fatalf("merge did not update KEY_A: %q", v)
	}
	if v, _ := secrets.Get(workspaceVaultSecretRef(canon.Path, "LOCAL_ONLY")); v != "keep-me" {
		t.Fatalf("merge deleted LOCAL_ONLY: %q", v)
	}

	// selectedKeys updates only selected keys and preserves unselected keyring keys.
	_ = secrets.Set(workspaceVaultSecretRef(canon.Path, "KEY_A"), "local-a-2")
	_ = secrets.Set(workspaceVaultSecretRef(canon.Path, "KEY_B"), "local-b-2")
	if _, err := mod.api.UnsealWorkspaceVaultWithOptions(dir, pass, VaultUnsealOptions{
		ConflictPolicy: "overwrite",
		SelectedKeys:   []string{"KEY_A"},
	}); err != nil {
		t.Fatalf("selectedKeys unseal: %v", err)
	}
	if v, _ := secrets.Get(workspaceVaultSecretRef(canon.Path, "KEY_A")); v != "vault-a" {
		t.Fatalf("expected selected KEY_A updated, got %q", v)
	}
	if v, _ := secrets.Get(workspaceVaultSecretRef(canon.Path, "KEY_B")); v != "local-b-2" {
		t.Fatalf("expected unselected KEY_B preserved, got %q", v)
	}
	if _, err := os.Stat(vaultPath); err != nil {
		t.Fatalf("vault file missing: %v", err)
	}

	// overwrite with keepRemoved=true updates vault keys and retains LOCAL_ONLY.
	resKeepRem, err := mod.api.UnsealWorkspaceVaultWithOptions(dir, pass, VaultUnsealOptions{
		ConflictPolicy: "overwrite",
		KeepRemoved:    true,
	})
	if err != nil || resKeepRem.SecretCount != 3 {
		t.Fatalf("overwrite keepRemoved got=%+v err=%v", resKeepRem, err)
	}
	if v, _ := secrets.Get(workspaceVaultSecretRef(canon.Path, "LOCAL_ONLY")); v != "keep-me" {
		t.Fatalf("keepRemoved dropped LOCAL_ONLY: %q", v)
	}
}
