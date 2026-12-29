package app

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/workspace"
)

const (
	// #nosec G101 -- Environment variable name, not a credential.
	defaultVaultPassphraseEnv = "DEV0_VAULT_PASSPHRASE"
	maxVaultPassphraseBytes   = 4 << 10 // 4 KiB
)

// CLIVaultResult reports the redacted outcome of `dev0 --cli vault seal|unseal`.
// Plaintext secret values and passphrases are never included in this struct.
type CLIVaultResult struct {
	Action       string   `json:"action"`
	Path         string   `json:"path"`
	VaultPath    string   `json:"vaultPath"`
	SecretCount  int      `json:"secretCount"`
	Keys         []string `json:"keys"`
	StoredInRing bool     `json:"storedInRing"`
}

// CLIVaultStatus reports read-only vault presence and unsealed keyring key names.
type CLIVaultStatus struct {
	Action       string   `json:"action"`
	Path         string   `json:"path"`
	VaultPath    string   `json:"vaultPath"`
	VaultExists  bool     `json:"vaultExists"`
	SizeBytes    int64    `json:"sizeBytes,omitempty"`
	UnsealedKeys []string `json:"unsealedKeys"`
}

type cliVaultIO struct {
	stdin  io.Reader
	getenv func(string) string
}

func defaultCLIVaultIO() cliVaultIO {
	return cliVaultIO{
		stdin:  os.Stdin,
		getenv: os.Getenv,
	}
}

func (a *App) runCLIVault(args []string) (any, error) {
	return runCLIVaultWithIO(args, a.secrets, defaultCLIVaultIO())
}

func runCLIVaultWithIO(args []string, secrets store.SecretStore, ioDeps cliVaultIO) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("usage: dev0 --cli vault <seal|unseal|status|rotate|lock|diff|delete-key> [--dir <path>] [--from-env <file>|--from-json <file>|--key <ENV_KEY>] [--passphrase-env <VAR>|--passphrase-file <file>|--passphrase-stdin]")
	}
	sub := strings.ToLower(strings.TrimSpace(args[0]))
	rest := args[1:]

	switch sub {
	case "seal":
		return runCLIVaultSeal(rest, secrets, ioDeps)
	case "unseal":
		return runCLIVaultUnseal(rest, secrets, ioDeps)
	case "status":
		return runCLIVaultStatus(rest, secrets)
	case "rotate":
		return runCLIVaultRotate(rest, secrets, ioDeps)
	case "lock":
		return runCLIVaultLock(rest, secrets)
	case "diff":
		return runCLIVaultDiff(rest, secrets, ioDeps)
	case "delete-key":
		return runCLIVaultDeleteKey(rest, secrets)
	default:
		return nil, fmt.Errorf("unknown vault subcommand %q (use seal, unseal, status, rotate, lock, diff, or delete-key)", args[0])
	}
}

type vaultCLIFlags struct {
	dir               string
	fromEnv           string
	fromJSON          string
	envKeys           []string
	passphraseEnv     string
	passphraseFile    string
	passphraseStdin   bool
	newPassphraseEnv  string
	newPassphraseFile string
	syncKeyring       bool
}

func parseVaultCLIFlags(args []string) (vaultCLIFlags, error) {
	f := vaultCLIFlags{
		dir:           ".",
		passphraseEnv: defaultVaultPassphraseEnv,
		syncKeyring:   true,
	}
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		nextVal := func(flagName string) (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("flag %s requires a value", flagName)
			}
			i++
			return args[i], nil
		}
		switch {
		case arg == "--dir" || arg == "-d":
			v, err := nextVal(arg)
			if err != nil {
				return f, err
			}
			f.dir = v
		case strings.HasPrefix(arg, "--dir="):
			f.dir = strings.TrimPrefix(arg, "--dir=")
		case arg == "--from-env":
			v, err := nextVal(arg)
			if err != nil {
				return f, err
			}
			f.fromEnv = v
		case strings.HasPrefix(arg, "--from-env="):
			f.fromEnv = strings.TrimPrefix(arg, "--from-env=")
		case arg == "--from-json":
			v, err := nextVal(arg)
			if err != nil {
				return f, err
			}
			f.fromJSON = v
		case strings.HasPrefix(arg, "--from-json="):
			f.fromJSON = strings.TrimPrefix(arg, "--from-json=")
		case arg == "--key" || arg == "-k":
			v, err := nextVal(arg)
			if err != nil {
				return f, err
			}
			f.envKeys = append(f.envKeys, v)
		case strings.HasPrefix(arg, "--key="):
			f.envKeys = append(f.envKeys, strings.TrimPrefix(arg, "--key="))
		case arg == "--passphrase-env":
			v, err := nextVal(arg)
			if err != nil {
				return f, err
			}
			f.passphraseEnv = v
		case strings.HasPrefix(arg, "--passphrase-env="):
			f.passphraseEnv = strings.TrimPrefix(arg, "--passphrase-env=")
		case arg == "--passphrase-file":
			v, err := nextVal(arg)
			if err != nil {
				return f, err
			}
			f.passphraseFile = v
		case strings.HasPrefix(arg, "--passphrase-file="):
			f.passphraseFile = strings.TrimPrefix(arg, "--passphrase-file=")
		case arg == "--passphrase-stdin":
			f.passphraseStdin = true
		case arg == "--new-passphrase-env":
			v, err := nextVal(arg)
			if err != nil {
				return f, err
			}
			f.newPassphraseEnv = v
		case strings.HasPrefix(arg, "--new-passphrase-env="):
			f.newPassphraseEnv = strings.TrimPrefix(arg, "--new-passphrase-env=")
		case arg == "--new-passphrase-file":
			v, err := nextVal(arg)
			if err != nil {
				return f, err
			}
			f.newPassphraseFile = v
		case strings.HasPrefix(arg, "--new-passphrase-file="):
			f.newPassphraseFile = strings.TrimPrefix(arg, "--new-passphrase-file=")
		case arg == "--no-keyring":
			f.syncKeyring = false
		case arg == "--passphrase" || strings.HasPrefix(arg, "--passphrase=") || arg == "--new-passphrase" || strings.HasPrefix(arg, "--new-passphrase="):
			return f, errors.New("passing plaintext passphrase directly on argv is not allowed; use DEV0_VAULT_PASSPHRASE, --passphrase-env, --passphrase-file, or --passphrase-stdin")
		case strings.HasPrefix(arg, "-"):
			return f, fmt.Errorf("unknown vault flag %q", arg)
		default:
			if f.dir == "." && arg != "" {
				f.dir = arg
			} else {
				return f, fmt.Errorf("unexpected positional argument %q", arg)
			}
		}
	}
	return f, nil
}

func readVaultPassphrase(f vaultCLIFlags, ioDeps cliVaultIO) (string, error) {
	if f.passphraseStdin {
		if ioDeps.stdin == nil {
			return "", errors.New("stdin unavailable for --passphrase-stdin")
		}
		reader := bufio.NewReader(io.LimitReader(ioDeps.stdin, maxVaultPassphraseBytes))
		line, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("read passphrase from stdin: %w", err)
		}
		pass := strings.TrimRight(line, "\r\n")
		if pass == "" {
			return "", errors.New("vault passphrase from stdin is empty")
		}
		return pass, nil
	}
	if strings.TrimSpace(f.passphraseFile) != "" {
		cleanPath, err := canonicalPath(f.passphraseFile)
		if err != nil {
			return "", fmt.Errorf("resolve passphrase file: %w", err)
		}
		info, err := os.Lstat(cleanPath)
		if err != nil {
			return "", fmt.Errorf("stat passphrase file: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return "", errors.New("passphrase file must be a regular non-symlink file")
		}
		raw, err := fsutil.ReadFileCapped(cleanPath, maxVaultPassphraseBytes)
		if err != nil {
			return "", fmt.Errorf("read passphrase file: %w", err)
		}
		defer clear(raw)
		pass := strings.TrimRight(string(raw), "\r\n")
		if pass == "" {
			return "", errors.New("vault passphrase file is empty")
		}
		return pass, nil
	}
	envName := strings.TrimSpace(f.passphraseEnv)
	if envName == "" {
		envName = defaultVaultPassphraseEnv
	}
	getenv := ioDeps.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	pass := getenv(envName)
	if pass == "" {
		return "", fmt.Errorf("vault passphrase not provided (set %s, --passphrase-file, or --passphrase-stdin)", envName)
	}
	return pass, nil
}

func runCLIVaultSeal(args []string, secrets store.SecretStore, ioDeps cliVaultIO) (CLIVaultResult, error) {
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
	passphrase, err := readVaultPassphrase(f, ioDeps)
	if err != nil {
		return CLIVaultResult{}, err
	}

	collected := make(map[string]string)
	defer func() {
		for k := range collected {
			delete(collected, k)
		}
	}()

	if strings.TrimSpace(f.fromEnv) != "" {
		envMap, err := readVaultEnvFile(f.fromEnv)
		if err != nil {
			return CLIVaultResult{}, err
		}
		for k, v := range envMap {
			collected[k] = v
		}
	}
	if strings.TrimSpace(f.fromJSON) != "" {
		jsonMap, err := readVaultJSONFile(f.fromJSON)
		if err != nil {
			return CLIVaultResult{}, err
		}
		for k, v := range jsonMap {
			collected[k] = v
		}
	}
	getenv := ioDeps.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	for _, rawKey := range f.envKeys {
		k := strings.TrimSpace(rawKey)
		if k == "" || strings.ContainsAny(k, "\x00\r\n=") {
			return CLIVaultResult{}, fmt.Errorf("invalid vault secret key %q", rawKey)
		}
		val := getenv(k)
		if val == "" {
			return CLIVaultResult{}, fmt.Errorf("environment variable %q is empty or unset", k)
		}
		collected[k] = val
	}
	if len(collected) == 0 {
		return CLIVaultResult{}, errors.New("no secrets supplied to seal (use --from-env <file>, --from-json <file>, or --key <ENV_KEY>)")
	}

	keys := make([]string, 0, len(collected))
	for k := range collected {
		if k == "" || strings.ContainsAny(k, "\x00\r\n=") {
			return CLIVaultResult{}, fmt.Errorf("invalid vault secret key %q", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	vaultPath := filepath.Join(canon, config.WorkspaceVaultFilename)
	if err := config.SaveVaultFile(vaultPath, passphrase, collected); err != nil {
		return CLIVaultResult{}, err
	}

	storedInRing := false
	if f.syncKeyring && secrets != nil {
		if err := storeWorkspaceVaultInKeyring(Deps{Secrets: secrets}, canon, keys, collected); err != nil {
			return CLIVaultResult{}, fmt.Errorf("vault sealed to disk, but OS keyring sync failed: %w", err)
		}
		storedInRing = true
	}

	return CLIVaultResult{
		Action:       "seal",
		Path:         canon,
		VaultPath:    vaultPath,
		SecretCount:  len(keys),
		Keys:         keys,
		StoredInRing: storedInRing,
	}, nil
}

func runCLIVaultUnseal(args []string, secrets store.SecretStore, ioDeps cliVaultIO) (CLIVaultResult, error) {
	f, err := parseVaultCLIFlags(args)
	if err != nil {
		return CLIVaultResult{}, err
	}
	if secrets == nil {
		return CLIVaultResult{}, errors.New("OS keyring secret store unavailable")
	}
	cleanDir, err := validateExistingLocalDir(f.dir)
	if err != nil {
		return CLIVaultResult{}, err
	}
	canon, err := workspace.CanonicalProjectPath(cleanDir)
	if err != nil {
		return CLIVaultResult{}, err
	}
	passphrase, err := readVaultPassphrase(f, ioDeps)
	if err != nil {
		return CLIVaultResult{}, err
	}

	vaultPath := filepath.Join(canon, config.WorkspaceVaultFilename)
	decrypted, err := config.LoadVaultFile(vaultPath, passphrase)
	if err != nil {
		return CLIVaultResult{}, err
	}
	defer func() {
		for k := range decrypted {
			delete(decrypted, k)
		}
	}()

	keys := make([]string, 0, len(decrypted))
	for k := range decrypted {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	if err := storeWorkspaceVaultInKeyring(Deps{Secrets: secrets}, canon, keys, decrypted); err != nil {
		return CLIVaultResult{}, fmt.Errorf("store unsealed secrets in OS keyring: %w", err)
	}

	return CLIVaultResult{
		Action:       "unseal",
		Path:         canon,
		VaultPath:    vaultPath,
		SecretCount:  len(keys),
		Keys:         keys,
		StoredInRing: true,
	}, nil
}

func runCLIVaultStatus(args []string, secrets store.SecretStore) (CLIVaultStatus, error) {
	f, err := parseVaultCLIFlags(args)
	if err != nil {
		return CLIVaultStatus{}, err
	}
	cleanDir, err := validateExistingLocalDir(f.dir)
	if err != nil {
		return CLIVaultStatus{}, err
	}
	canon, err := workspace.CanonicalProjectPath(cleanDir)
	if err != nil {
		return CLIVaultStatus{}, err
	}
	exists, sizeBytes, err := config.InspectVaultFile(canon)
	if err != nil {
		return CLIVaultStatus{}, err
	}
	out := CLIVaultStatus{
		Action:       "status",
		Path:         canon,
		VaultPath:    filepath.Join(canon, config.WorkspaceVaultFilename),
		VaultExists:  exists,
		SizeBytes:    sizeBytes,
		UnsealedKeys: []string{},
	}
	if secrets != nil {
		if raw, gErr := secrets.Get(workspaceVaultKeysRef(canon)); gErr == nil && strings.TrimSpace(raw) != "" {
			var keys []string
			if json.Unmarshal([]byte(raw), &keys) == nil && len(keys) > 0 {
				sort.Strings(keys)
				out.UnsealedKeys = keys
			}
		}
	}
	return out, nil
}

func readVaultEnvFile(path string) (map[string]string, error) {
	clean, err := canonicalPath(path)
	if err != nil {
		return nil, fmt.Errorf("resolve env file: %w", err)
	}
	info, err := os.Lstat(clean)
	if err != nil {
		return nil, fmt.Errorf("stat env file: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errors.New("env file must be a regular non-symlink file")
	}
	raw, err := fsutil.ReadFileCapped(clean, config.MaxVaultBytes)
	if err != nil {
		return nil, fmt.Errorf("read env file: %w", err)
	}
	defer clear(raw)

	out := make(map[string]string)
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		trimmed = strings.TrimPrefix(trimmed, "export ")
		idx := strings.IndexByte(trimmed, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:idx])
		val := strings.TrimSpace(trimmed[idx+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if key != "" {
			out[key] = val
		}
	}
	return out, nil
}

func readVaultJSONFile(path string) (map[string]string, error) {
	clean, err := canonicalPath(path)
	if err != nil {
		return nil, fmt.Errorf("resolve json file: %w", err)
	}
	info, err := os.Lstat(clean)
	if err != nil {
		return nil, fmt.Errorf("stat json file: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errors.New("json file must be a regular non-symlink file")
	}
	raw, err := fsutil.ReadFileCapped(clean, config.MaxVaultBytes)
	if err != nil {
		return nil, fmt.Errorf("read json file: %w", err)
	}
	defer clear(raw)

	var out map[string]string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("parse vault json file (expected string map): %w", err)
	}
	if out == nil {
		return nil, errors.New("vault json file must contain a JSON object")
	}
	return out, nil
}
