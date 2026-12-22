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

// UnsealWorkspaceVault decrypts <projectDir>/.dev0.vault with passphrase and imports the decrypted
// secret values directly into the OS keyring (never returning plaintext values or writing config/SQLite).
func (api *WorkspacesAPI) UnsealWorkspaceVault(projectDir, passphrase string) (WorkspaceVaultResult, error) {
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

	keys := make([]string, 0, len(secrets))
	for k := range secrets {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	if err := storeWorkspaceVaultInKeyring(deps, canon, keys, secrets); err != nil {
		return WorkspaceVaultResult{}, fmt.Errorf("store unsealed secrets in OS keyring: %w", err)
	}

	if deps.Log != nil {
		deps.Log("workspaces", "ok", fmt.Sprintf("unsealed %d secret(s) from %s into OS keyring", len(keys), config.WorkspaceVaultFilename))
	}
	return WorkspaceVaultResult{
		Path:         canon,
		VaultPath:    vaultPath,
		SecretCount:  len(keys),
		Keys:         keys,
		StoredInRing: true,
	}, nil
}

func storeWorkspaceVaultInKeyring(deps Deps, canon string, keys []string, secrets map[string]string) error {
	for _, k := range keys {
		if err := deps.Secrets.Set(workspaceVaultSecretRef(canon, k), secrets[k]); err != nil {
			return err
		}
	}
	encodedKeys, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	return deps.Secrets.Set(workspaceVaultKeysRef(canon), string(encodedKeys))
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

func (m *WorkspacesModule) runTrustedHook(deps Deps, canon, hookName string, manifest *config.WorkspaceManifestV4) (ran bool, err error) {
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
