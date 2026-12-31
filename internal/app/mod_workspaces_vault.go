package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/pty"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/workspace"
)

// WorkspaceVaultStatus reports read-only presence of .dev0.vault and unsealed keyring key names.
type WorkspaceVaultStatus struct {
	Path         string   `json:"path"`
	VaultExists  bool     `json:"vaultExists"`
	SizeBytes    int64    `json:"sizeBytes,omitempty"`
	UnsealedKeys []string `json:"unsealedKeys"`
}

// WorkspaceVaultResult summarizes a seal or unseal operation without exposing plaintext secret values.
type WorkspaceVaultResult struct {
	Path         string   `json:"path"`
	VaultPath    string   `json:"vaultPath"`
	SecretCount  int      `json:"secretCount"`
	Keys         []string `json:"keys"`
	StoredInRing bool     `json:"storedInRing"`
}

func workspaceVaultHash(canon string) string {
	sum := sha256.Sum256([]byte(canon))
	return hex.EncodeToString(sum[:8])
}

func workspaceVaultKeysRef(canon string) string {
	return "workspace-vault-keys:" + workspaceVaultHash(canon)
}

func workspaceVaultSecretRef(canon, key string) string {
	return "workspace-vault:" + workspaceVaultHash(canon) + ":" + key
}

// GetWorkspaceVaultStatus checks .dev0.vault existence and lists key names currently unsealed in OS keyring.
func (api *WorkspacesAPI) GetWorkspaceVaultStatus(projectDir string) (WorkspaceVaultStatus, error) {
	deps, err := api.m.state()
	if err != nil {
		return WorkspaceVaultStatus{}, err
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return WorkspaceVaultStatus{}, err
	}
	canon, err := workspace.CanonicalProjectPath(clean)
	if err != nil {
		return WorkspaceVaultStatus{}, err
	}
	exists, sizeBytes, err := config.InspectVaultFile(canon)
	if err != nil {
		return WorkspaceVaultStatus{}, err
	}
	out := WorkspaceVaultStatus{
		Path:         canon,
		VaultExists:  exists,
		SizeBytes:    sizeBytes,
		UnsealedKeys: []string{},
	}
	if deps.Secrets != nil {
		if raw, gErr := deps.Secrets.Get(workspaceVaultKeysRef(canon)); gErr == nil && strings.TrimSpace(raw) != "" {
			var keys []string
			if json.Unmarshal([]byte(raw), &keys) == nil && len(keys) > 0 {
				sort.Strings(keys)
				out.UnsealedKeys = keys
			}
		}
	}
	return out, nil
}

// SealWorkspaceVault encrypts secrets into <projectDir>/.dev0.vault (scrypt + AES-256-GCM)
// and persists secret values strictly in the OS keyring (never in config.json or SQLite).
func (api *WorkspacesAPI) SealWorkspaceVault(projectDir, passphrase string, secrets map[string]string) (WorkspaceVaultResult, error) {
	deps, err := api.m.state()
	if err != nil {
		return WorkspaceVaultResult{}, err
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return WorkspaceVaultResult{}, err
	}
	canon, err := workspace.CanonicalProjectPath(clean)
	if err != nil {
		return WorkspaceVaultResult{}, err
	}
	if len(secrets) == 0 {
		return WorkspaceVaultResult{}, errors.New("at least one secret key/value is required to seal vault")
	}

	cleanSecrets := make(map[string]string, len(secrets))
	keys := make([]string, 0, len(secrets))
	for rawKey, val := range secrets {
		k := strings.TrimSpace(rawKey)
		if k == "" || strings.ContainsAny(k, "\x00\r\n=") {
			return WorkspaceVaultResult{}, fmt.Errorf("invalid vault secret key %q", rawKey)
		}
		cleanSecrets[k] = val
		keys = append(keys, k)
	}
	defer func() {
		for k := range cleanSecrets {
			delete(cleanSecrets, k)
		}
	}()
	sort.Strings(keys)

	vaultPath := filepath.Join(canon, config.WorkspaceVaultFilename)
	if err := config.SaveVaultFile(vaultPath, passphrase, cleanSecrets); err != nil {
		return WorkspaceVaultResult{}, err
	}

	storedInRing := false
	if deps.Secrets != nil {
		if err := storeWorkspaceVaultInKeyring(deps, canon, keys, cleanSecrets); err != nil {
			return WorkspaceVaultResult{}, fmt.Errorf("vault sealed to disk, but OS keyring sync failed: %w", err)
		}
		storedInRing = true
	}

	if deps.Log != nil {
		deps.Log("workspaces", "ok", fmt.Sprintf("sealed %d secret(s) into %s", len(keys), config.WorkspaceVaultFilename))
	}
	return WorkspaceVaultResult{
		Path:         canon,
		VaultPath:    vaultPath,
		SecretCount:  len(keys),
		Keys:         keys,
		StoredInRing: storedInRing,
	}, nil
}

// VaultUnsealOptions controls conflict handling when applying .dev0.vault secrets to the OS keyring.
type VaultUnsealOptions struct {
	ConflictPolicy string   `json:"conflictPolicy,omitempty"` // overwrite | keep_local | merge
	KeepRemoved    bool     `json:"keepRemoved,omitempty"`
	SelectedKeys   []string `json:"selectedKeys,omitempty"`
}

func normalizeVaultConflictPolicy(raw string) (string, error) {
	switch p := strings.ToLower(strings.TrimSpace(raw)); p {
	case "", "overwrite":
		return "overwrite", nil
	case "keep_local", "merge":
		return p, nil
	default:
		return "", fmt.Errorf("unsupported vault conflict policy %q (expected overwrite, keep_local, or merge)", raw)
	}
}

// UnsealWorkspaceVault decrypts <projectDir>/.dev0.vault with passphrase and imports the decrypted
// secret values directly into the OS keyring (never returning plaintext values or writing config/SQLite).
func (api *WorkspacesAPI) UnsealWorkspaceVault(projectDir, passphrase string) (WorkspaceVaultResult, error) {
	return api.UnsealWorkspaceVaultWithOptions(projectDir, passphrase, VaultUnsealOptions{ConflictPolicy: "overwrite"})
}

// UnsealWorkspaceVaultWithOptions decrypts <projectDir>/.dev0.vault and reconciles keys with the
// OS keyring according to opts (overwrite | keep_local | merge, keepRemoved, selectedKeys).
func (api *WorkspacesAPI) UnsealWorkspaceVaultWithOptions(projectDir, passphrase string, opts VaultUnsealOptions) (WorkspaceVaultResult, error) {
	policy, err := normalizeVaultConflictPolicy(opts.ConflictPolicy)
	if err != nil {
		return WorkspaceVaultResult{}, err
	}
	deps, err := api.m.state()
	if err != nil {
		return WorkspaceVaultResult{}, err
	}
	if deps.Secrets == nil {
		return WorkspaceVaultResult{}, errors.New("OS keyring secret store unavailable")
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return WorkspaceVaultResult{}, err
	}
	canon, err := workspace.CanonicalProjectPath(clean)
	if err != nil {
		return WorkspaceVaultResult{}, err
	}

	vaultPath := filepath.Join(canon, config.WorkspaceVaultFilename)
	secrets, err := config.LoadVaultFile(vaultPath, passphrase)
	if err != nil {
		return WorkspaceVaultResult{}, err
	}
	defer func() {
		for k := range secrets {
			delete(secrets, k)
		}
	}()

	selectedSet := makeIDFilterSet(opts.SelectedKeys)
	finalKeys, err := applyWorkspaceVaultToKeyring(deps, canon, secrets, policy, opts.KeepRemoved, selectedSet)
	if err != nil {
		return WorkspaceVaultResult{}, fmt.Errorf("store unsealed secrets in OS keyring: %w", err)
	}

	if deps.Log != nil {
		deps.Log("workspaces", "ok", fmt.Sprintf("unsealed %s into OS keyring (%d key(s), policy=%s)", config.WorkspaceVaultFilename, len(finalKeys), policy))
	}
	return WorkspaceVaultResult{
		Path:         canon,
		VaultPath:    vaultPath,
		SecretCount:  len(finalKeys),
		Keys:         finalKeys,
		StoredInRing: true,
	}, nil
}

func applyWorkspaceVaultToKeyring(
	deps Deps,
	canon string,
	secrets map[string]string,
	policy string,
	keepRemoved bool,
	selectedSet map[string]bool,
) ([]string, error) {
	prev := readVaultKeyIndex(deps, canon)
	prevSet := make(map[string]bool, len(prev))
	for _, k := range prev {
		prevSet[k] = true
	}

	vaultKeys := make([]string, 0, len(secrets))
	for k := range secrets {
		vaultKeys = append(vaultKeys, k)
	}
	sort.Strings(vaultKeys)

	finalSet := make(map[string]bool, len(prev)+len(vaultKeys))
	for _, k := range vaultKeys {
		if selectedSet != nil && !selectedSet[k] {
			continue
		}
		if policy == "keep_local" && prevSet[k] {
			if _, rErr := deps.Secrets.Get(workspaceVaultSecretRef(canon, k)); rErr == nil {
				finalSet[k] = true
				continue
			}
		}
		if err := deps.Secrets.Set(workspaceVaultSecretRef(canon, k), secrets[k]); err != nil {
			return nil, err
		}
		finalSet[k] = true
	}

	preserveMissing := keepRemoved || policy == "merge" || policy == "keep_local" || selectedSet != nil
	for _, oldKey := range prev {
		if finalSet[oldKey] {
			continue
		}
		if preserveMissing {
			finalSet[oldKey] = true
			continue
		}
		_ = deps.Secrets.Delete(workspaceVaultSecretRef(canon, oldKey))
	}

	finalKeys := make([]string, 0, len(finalSet))
	for k := range finalSet {
		finalKeys = append(finalKeys, k)
	}
	sort.Strings(finalKeys)
	encodedKeys, err := json.Marshal(finalKeys)
	if err != nil {
		return nil, err
	}
	if err := deps.Secrets.Set(workspaceVaultKeysRef(canon), string(encodedKeys)); err != nil {
		return nil, err
	}
	return finalKeys, nil
}

func storeWorkspaceVaultInKeyring(deps Deps, canon string, keys []string, secrets map[string]string) error {
	filtered := make(map[string]string, len(keys))
	for _, k := range keys {
		filtered[k] = secrets[k]
	}
	_, err := applyWorkspaceVaultToKeyring(deps, canon, filtered, "overwrite", false, nil)
	return err
}

func readVaultKeyIndex(deps Deps, canon string) []string {
	if deps.Secrets == nil {
		return nil
	}
	raw, err := deps.Secrets.Get(workspaceVaultKeysRef(canon))
	if err != nil || strings.TrimSpace(raw) == "" {
		return nil
	}
	var keys []string
	if json.Unmarshal([]byte(raw), &keys) != nil {
		return nil
	}
	sort.Strings(keys)
	return keys
}

// WorkspaceVaultDiff reports key-level drift between .dev0.vault and the OS keyring without exposing values.
type WorkspaceVaultDiff struct {
	Path      string   `json:"path"`
	Added     []string `json:"added"`     // present in .dev0.vault, missing in keyring
	Removed   []string `json:"removed"`   // present in keyring, missing in .dev0.vault
	Changed   []string `json:"changed"`   // present in both with different values
	Unchanged []string `json:"unchanged"` // identical
}

// DeleteWorkspaceVaultKey deletes a single unsealed secret key from the OS keyring without touching .dev0.vault.
func (api *WorkspacesAPI) DeleteWorkspaceVaultKey(projectDir, key string) (WorkspaceVaultStatus, error) {
	deps, err := api.m.state()
	if err != nil {
		return WorkspaceVaultStatus{}, err
	}
	if deps.Secrets == nil {
		return WorkspaceVaultStatus{}, errors.New("OS keyring secret store unavailable")
	}
	cleanKey := strings.TrimSpace(key)
	if cleanKey == "" || strings.ContainsAny(cleanKey, "\x00\r\n=") {
		return WorkspaceVaultStatus{}, fmt.Errorf("invalid vault secret key %q", key)
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return WorkspaceVaultStatus{}, err
	}
	canon, err := workspace.CanonicalProjectPath(clean)
	if err != nil {
		return WorkspaceVaultStatus{}, err
	}
	_ = deps.Secrets.Delete(workspaceVaultSecretRef(canon, cleanKey))
	prev := readVaultKeyIndex(deps, canon)
	next := make([]string, 0, len(prev))
	for _, k := range prev {
		if k != cleanKey {
			next = append(next, k)
		}
	}
	if len(next) == 0 {
		_ = deps.Secrets.Delete(workspaceVaultKeysRef(canon))
	} else if encoded, merr := json.Marshal(next); merr == nil {
		if serr := deps.Secrets.Set(workspaceVaultKeysRef(canon), string(encoded)); serr != nil {
			return WorkspaceVaultStatus{}, serr
		}
	}
	if deps.Log != nil {
		deps.Log("workspaces", "ok", fmt.Sprintf("deleted vault key %s from OS keyring", cleanKey))
	}
	return api.GetWorkspaceVaultStatus(canon)
}

// LockWorkspaceVault clears all unsealed vault secrets and their key index from the OS keyring,
// leaving the encrypted .dev0.vault file untouched on disk.
func (api *WorkspacesAPI) LockWorkspaceVault(projectDir string) (WorkspaceVaultStatus, error) {
	deps, err := api.m.state()
	if err != nil {
		return WorkspaceVaultStatus{}, err
	}
	if deps.Secrets == nil {
		return WorkspaceVaultStatus{}, errors.New("OS keyring secret store unavailable")
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return WorkspaceVaultStatus{}, err
	}
	canon, err := workspace.CanonicalProjectPath(clean)
	if err != nil {
		return WorkspaceVaultStatus{}, err
	}
	keys := readVaultKeyIndex(deps, canon)
	for _, k := range keys {
		_ = deps.Secrets.Delete(workspaceVaultSecretRef(canon, k))
	}
	_ = deps.Secrets.Delete(workspaceVaultKeysRef(canon))
	if deps.Log != nil {
		deps.Log("workspaces", "ok", fmt.Sprintf("locked workspace vault (%d key(s) cleared from OS keyring)", len(keys)))
	}
	return api.GetWorkspaceVaultStatus(canon)
}

// RotateWorkspaceVaultPassphrase decrypts .dev0.vault with oldPassphrase and re-seals it atomically
// using newPassphrase (scrypt + AES-256-GCM) without modifying OS keyring values or returning secrets.
func (api *WorkspacesAPI) RotateWorkspaceVaultPassphrase(projectDir, oldPassphrase, newPassphrase string) (WorkspaceVaultResult, error) {
	deps, err := api.m.state()
	if err != nil {
		return WorkspaceVaultResult{}, err
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return WorkspaceVaultResult{}, err
	}
	canon, err := workspace.CanonicalProjectPath(clean)
	if err != nil {
		return WorkspaceVaultResult{}, err
	}
	if len(newPassphrase) < 12 {
		return WorkspaceVaultResult{}, errors.New("new vault passphrase must be at least 12 characters")
	}
	vaultPath := filepath.Join(canon, config.WorkspaceVaultFilename)
	secrets, err := config.LoadVaultFile(vaultPath, oldPassphrase)
	if err != nil {
		return WorkspaceVaultResult{}, err
	}
	defer func() {
		for k := range secrets {
			delete(secrets, k)
		}
	}()
	if err := config.SaveVaultFile(vaultPath, newPassphrase, secrets); err != nil {
		return WorkspaceVaultResult{}, err
	}
	keys := make([]string, 0, len(secrets))
	for k := range secrets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if deps.Log != nil {
		deps.Log("workspaces", "ok", fmt.Sprintf("rotated passphrase for %s (%d secret(s))", config.WorkspaceVaultFilename, len(keys)))
	}
	return WorkspaceVaultResult{
		Path:         canon,
		VaultPath:    vaultPath,
		SecretCount:  len(keys),
		Keys:         keys,
		StoredInRing: len(readVaultKeyIndex(deps, canon)) > 0,
	}, nil
}

// DiffWorkspaceVault compares the encrypted .dev0.vault contents against the currently unsealed
// OS keyring entries, returning only key names (never secret values).
func (api *WorkspacesAPI) DiffWorkspaceVault(projectDir, passphrase string) (WorkspaceVaultDiff, error) {
	deps, err := api.m.state()
	if err != nil {
		return WorkspaceVaultDiff{}, err
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return WorkspaceVaultDiff{}, err
	}
	canon, err := workspace.CanonicalProjectPath(clean)
	if err != nil {
		return WorkspaceVaultDiff{}, err
	}
	vaultPath := filepath.Join(canon, config.WorkspaceVaultFilename)
	vaultSecrets, err := config.LoadVaultFile(vaultPath, passphrase)
	if err != nil {
		return WorkspaceVaultDiff{}, err
	}
	defer func() {
		for k := range vaultSecrets {
			delete(vaultSecrets, k)
		}
	}()
	diff := WorkspaceVaultDiff{
		Path:      canon,
		Added:     []string{},
		Removed:   []string{},
		Changed:   []string{},
		Unchanged: []string{},
	}
	ringSet := make(map[string]bool)
	for _, k := range readVaultKeyIndex(deps, canon) {
		ringSet[k] = true
		vVal, inVault := vaultSecrets[k]
		if !inVault {
			diff.Removed = append(diff.Removed, k)
			continue
		}
		rVal, rerr := deps.Secrets.Get(workspaceVaultSecretRef(canon, k))
		if rerr != nil {
			diff.Added = append(diff.Added, k)
			continue
		}
		if sha256.Sum256([]byte(rVal)) == sha256.Sum256([]byte(vVal)) {
			diff.Unchanged = append(diff.Unchanged, k)
		} else {
			diff.Changed = append(diff.Changed, k)
		}
	}
	for k := range vaultSecrets {
		if !ringSet[k] {
			diff.Added = append(diff.Added, k)
		}
	}
	sort.Strings(diff.Added)
	sort.Strings(diff.Removed)
	sort.Strings(diff.Changed)
	sort.Strings(diff.Unchanged)
	return diff, nil
}

// workspaceHookRunner executes a workspace lifecycle hook command in canon with bounded timeout.
// Overridable in unit tests.
var workspaceHookRunner = defaultRunWorkspaceHook

func defaultRunWorkspaceHook(deps Deps, canon, command string) (pty.ExecResult, error) {
	sh := pty.NewLocalShell()
	sh.SetEnvResolver(func(workDir string) []string {
		return buildTerminalEnvForDeps(deps, workDir)
	})
	return sh.Run(canon, command)
}

func (m *WorkspacesModule) runTrustedHook(deps Deps, canon, hookName string, manifest *config.WorkspaceManifestV8) (ran bool, err error) {
	if manifest == nil || len(manifest.Hooks) == 0 {
		return false, nil
	}
	hookCmd := strings.TrimSpace(manifest.Hooks[hookName])
	if hookCmd == "" {
		return false, nil
	}
	if _, tErr := m.RequireTrusted(canon); tErr != nil {
		return false, fmt.Errorf("hook %q blocked: %w", hookName, tErr)
	}
	execRes, rErr := workspaceHookRunner(deps, canon, hookCmd)
	if rErr != nil {
		return true, fmt.Errorf("hook %q failed: %w", hookName, rErr)
	}
	if execRes.ExitCode != 0 {
		detail := strings.TrimSpace(store.Redact(execRes.Output))
		if len(detail) > 200 {
			detail = detail[:200] + "..."
		}
		if detail != "" {
			return true, fmt.Errorf("hook %q exited with code %d: %s", hookName, execRes.ExitCode, detail)
		}
		return true, fmt.Errorf("hook %q exited with code %d", hookName, execRes.ExitCode)
	}
	if deps.Log != nil {
		deps.Log("workspaces", "ok", fmt.Sprintf("ran workspace hook %s (%dms)", hookName, execRes.DurationMs))
	}
	return true, nil
}
