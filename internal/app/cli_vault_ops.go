package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/workspace"
)

func readVaultPassphraseFromFlags(passEnv, passFile string, ioDeps cliVaultIO) (string, error) {
	if strings.TrimSpace(passFile) != "" {
		return readVaultPassphrase(vaultCLIFlags{passphraseFile: passFile}, ioDeps)
	}
	envName := strings.TrimSpace(passEnv)
	if envName == "" {
		return "", errors.New("new vault passphrase not provided (use --new-passphrase-env or --new-passphrase-file)")
	}
	getenv := ioDeps.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	pass := getenv(envName)
	if pass == "" {
		return "", fmt.Errorf("environment variable %q is empty or unset", envName)
	}
	return pass, nil
}

func runCLIVaultRotate(args []string, secrets store.SecretStore, ioDeps cliVaultIO) (CLIVaultResult, error) {
	f, err := parseVaultCLIFlags(args)
	if err != nil {
		return CLIVaultResult{}, err
	}
	cleanDir, err := validateExistingLocalDir(f.dir)
	if err != nil {
		return CLIVaultResult{}, err
	}
	canon, err := workspace.CanonicalProjectPath(cleanDir)
	if err != nil {
		return CLIVaultResult{}, err
	}
	oldPass, err := readVaultPassphrase(f, ioDeps)
	if err != nil {
		return CLIVaultResult{}, err
	}
	newEnv := f.newPassphraseEnv
	if newEnv == "" && f.newPassphraseFile == "" {
		newEnv = "DEV0_VAULT_NEW_PASSPHRASE"
	}
	newPass, err := readVaultPassphraseFromFlags(newEnv, f.newPassphraseFile, ioDeps)
	if err != nil {
		return CLIVaultResult{}, err
	}
	if len(newPass) < 12 {
		return CLIVaultResult{}, errors.New("new vault passphrase must be at least 12 characters")
	}
	vaultPath := filepath.Join(canon, config.WorkspaceVaultFilename)
	decrypted, err := config.LoadVaultFile(vaultPath, oldPass)
	if err != nil {
		return CLIVaultResult{}, err
	}
	defer func() {
		for k := range decrypted {
			delete(decrypted, k)
		}
	}()
	if err := config.SaveVaultFile(vaultPath, newPass, decrypted); err != nil {
		return CLIVaultResult{}, err
	}
	keys := make([]string, 0, len(decrypted))
	for k := range decrypted {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return CLIVaultResult{
		Action:       "rotate",
		Path:         canon,
		VaultPath:    vaultPath,
		SecretCount:  len(keys),
		Keys:         keys,
		StoredInRing: len(readVaultKeyIndex(Deps{Secrets: secrets}, canon)) > 0,
	}, nil
}

func runCLIVaultLock(args []string, secrets store.SecretStore) (CLIVaultStatus, error) {
	f, err := parseVaultCLIFlags(args)
	if err != nil {
		return CLIVaultStatus{}, err
	}
	if secrets == nil {
		return CLIVaultStatus{}, errors.New("OS keyring secret store unavailable")
	}
	cleanDir, err := validateExistingLocalDir(f.dir)
	if err != nil {
		return CLIVaultStatus{}, err
	}
	canon, err := workspace.CanonicalProjectPath(cleanDir)
	if err != nil {
		return CLIVaultStatus{}, err
	}
	deps := Deps{Secrets: secrets}
	for _, k := range readVaultKeyIndex(deps, canon) {
		_ = secrets.Delete(workspaceVaultSecretRef(canon, k))
	}
	_ = secrets.Delete(workspaceVaultKeysRef(canon))
	st, err := runCLIVaultStatus([]string{"--dir", canon}, secrets)
	if err != nil {
		return CLIVaultStatus{}, err
	}
	st.Action = "lock"
	return st, nil
}

func runCLIVaultDeleteKey(args []string, secrets store.SecretStore) (CLIVaultStatus, error) {
	f, err := parseVaultCLIFlags(args)
	if err != nil {
		return CLIVaultStatus{}, err
	}
	if secrets == nil {
		return CLIVaultStatus{}, errors.New("OS keyring secret store unavailable")
	}
	if len(f.envKeys) == 0 {
		return CLIVaultStatus{}, errors.New("usage: dev0 --cli vault delete-key --key <ENV_KEY> [--dir <path>]")
	}
	cleanDir, err := validateExistingLocalDir(f.dir)
	if err != nil {
		return CLIVaultStatus{}, err
	}
	canon, err := workspace.CanonicalProjectPath(cleanDir)
	if err != nil {
		return CLIVaultStatus{}, err
	}
	deps := Deps{Secrets: secrets}
	remove := make(map[string]bool, len(f.envKeys))
	for _, rawKey := range f.envKeys {
		k := strings.TrimSpace(rawKey)
		if k == "" || strings.ContainsAny(k, "\x00\r\n=") {
			return CLIVaultStatus{}, fmt.Errorf("invalid vault secret key %q", rawKey)
		}
		remove[k] = true
		_ = secrets.Delete(workspaceVaultSecretRef(canon, k))
	}
	prev := readVaultKeyIndex(deps, canon)
	next := make([]string, 0, len(prev))
	for _, k := range prev {
		if !remove[k] {
			next = append(next, k)
		}
	}
	if len(next) == 0 {
		_ = secrets.Delete(workspaceVaultKeysRef(canon))
	} else if encoded, merr := json.Marshal(next); merr == nil {
		if serr := secrets.Set(workspaceVaultKeysRef(canon), string(encoded)); serr != nil {
			return CLIVaultStatus{}, serr
		}
	}
	st, err := runCLIVaultStatus([]string{"--dir", canon}, secrets)
	if err != nil {
		return CLIVaultStatus{}, err
	}
	st.Action = "delete-key"
	return st, nil
}

func runCLIVaultDiff(args []string, secrets store.SecretStore, ioDeps cliVaultIO) (WorkspaceVaultDiff, error) {
	f, err := parseVaultCLIFlags(args)
	if err != nil {
		return WorkspaceVaultDiff{}, err
	}
	cleanDir, err := validateExistingLocalDir(f.dir)
	if err != nil {
		return WorkspaceVaultDiff{}, err
	}
	canon, err := workspace.CanonicalProjectPath(cleanDir)
	if err != nil {
		return WorkspaceVaultDiff{}, err
	}
	passphrase, err := readVaultPassphrase(f, ioDeps)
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
	for _, k := range readVaultKeyIndex(Deps{Secrets: secrets}, canon) {
		ringSet[k] = true
		vVal, inVault := vaultSecrets[k]
		if !inVault {
			diff.Removed = append(diff.Removed, k)
			continue
		}
		if secrets == nil {
			diff.Added = append(diff.Added, k)
			continue
		}
		rVal, rerr := secrets.Get(workspaceVaultSecretRef(canon, k))
		if rerr != nil {
			diff.Added = append(diff.Added, k)
			continue
		}
		if rVal == vVal {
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
