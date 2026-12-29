package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

const maxEnvFileBytes = 512 << 10 // 512 KiB

// Inspection summarizes a workspace's manifest, lockfile, and trust status.
type Inspection struct {
	Path           string                      `json:"path"`
	HasManifest    bool                        `json:"hasManifest"`
	NeedsMigration bool                        `json:"needsMigration"`
	ManifestSHA256 string                      `json:"manifestSha256,omitempty"`
	Manifest       *config.WorkspaceManifestV8 `json:"manifest,omitempty"`
	LockExists     bool                        `json:"lockExists"`
	Lock           *Lockfile                   `json:"lock,omitempty"`
	VaultExists    bool                        `json:"vaultExists"`
	VaultSizeBytes int64                       `json:"vaultSizeBytes,omitempty"`
	Deprecations   []config.DeprecationNotice  `json:"deprecations,omitempty"`
	Trust          TrustStatus                 `json:"trust"`
}

// DoctorCheck represents a single read-only diagnostic check result.
type DoctorCheck struct {
	ID      string `json:"id"`
	Status  string `json:"status"` // ok, warn, error
	Message string `json:"message"`
}

// DoctorReport summarizes read-only workspace checks without executing any commands.
type DoctorReport struct {
	Path           string          `json:"path"`
	OK             bool            `json:"ok"`
	Checks         []DoctorCheck   `json:"checks"`
	Drift          LockDriftReport `json:"drift"`
	MissingEnvKeys []string        `json:"missingEnvKeys,omitempty"`
	ExtraEnvKeys   []string        `json:"extraEnvKeys,omitempty"`
}

func workspaceSourceVersion(raw []byte) int {
	var hdr struct {
		SchemaVersion int `json:"schemaVersion"`
	}
	if err := json.Unmarshal(raw, &hdr); err != nil {
		return 0
	}
	return hdr.SchemaVersion
}

// Inspect loads manifest, lockfile, and fail-closed trust status for projectDir.
func Inspect(projectDir string, trust *TrustStore) (Inspection, error) {
	canon, err := CanonicalProjectPath(projectDir)
	if err != nil {
		return Inspection{}, err
	}
	res := Inspection{
		Path:  canon,
		Trust: TrustStatus{Path: canon, Trusted: false, Reason: "trust store unavailable"},
	}
	manifest, needsMigration, err := config.LoadWorkspaceManifestV9(canon)
	if err != nil {
		return res, err
	}
	if manifest != nil {
		res.HasManifest = true
		res.NeedsMigration = needsMigration
		res.Manifest = manifest.ToV8()
		if raw, rerr := fsutil.ReadFileCapped(filepath.Join(canon, config.WorkspaceManifestFilename), maxEnvFileBytes); rerr == nil {
			res.NeedsMigration = workspaceSourceVersion(raw) < config.WorkspaceSchemaVersionV8
			if notices, nerr := config.CheckWorkspaceDeprecations(raw); nerr == nil && len(notices) > 0 {
				res.Deprecations = notices
			}
		}
		sha, err := config.ManifestSHA256(canon)
		if err != nil {
			return res, err
		}
		res.ManifestSHA256 = sha
	}
	lf, err := ReadLockfile(canon)
	if err != nil {
		return res, err
	}
	if lf != nil {
		res.LockExists = true
		res.Lock = lf
	}
	if vExists, vSize, vErr := config.InspectVaultFile(canon); vErr == nil {
		res.VaultExists = vExists
		res.VaultSizeBytes = vSize
	}
	if trust != nil {
		status, verr := trust.Verify(canon)
		if verr != nil {
			return res, verr
		}
		res.Trust = status
	}
	return res, nil
}

// Validate checks that projectDir contains a valid .dev0.json manifest.
func Validate(projectDir string) error {
	canon, err := CanonicalProjectPath(projectDir)
	if err != nil {
		return err
	}
	manifest, _, err := config.LoadWorkspaceManifestV9(canon)
	if err != nil {
		return err
	}
	if manifest == nil {
		return errors.New("no .dev0.json manifest found")
	}
	return manifest.Validate()
}

// Doctor runs read-only drift and consistency checks against .dev0.json, .dev0.lock,
// and .env/.env.example keys. It never executes commands.
func Doctor(projectDir string, currentRuntimes map[string]ResolvedRuntime, trust *TrustStore) (DoctorReport, error) {
	canon, err := CanonicalProjectPath(projectDir)
	if err != nil {
		return DoctorReport{}, err
	}
	report := DoctorReport{
		Path:   canon,
		OK:     true,
		Checks: make([]DoctorCheck, 0, 4),
	}
	addCheck := func(id, status, msg string) {
		report.Checks = append(report.Checks, DoctorCheck{ID: id, Status: status, Message: msg})
		if status == "error" {
			report.OK = false
		}
	}

	manifest, _, err := config.LoadWorkspaceManifestV9(canon)
	currentSHA := ""
	switch {
	case err != nil:
		addCheck("manifest", "error", err.Error())
	case manifest == nil:
		addCheck("manifest", "warn", "no .dev0.json manifest found")
	default:
		if sha, serr := config.ManifestSHA256(canon); serr != nil {
			addCheck("manifest", "error", serr.Error())
		} else {
			currentSHA = sha
		}
		sourceVer := config.WorkspaceSchemaVersionV9
		var rawManifest []byte
		if raw, rerr := fsutil.ReadFileCapped(filepath.Join(canon, config.WorkspaceManifestFilename), maxEnvFileBytes); rerr == nil {
			rawManifest = raw
			if v := workspaceSourceVersion(raw); v > 0 {
				sourceVer = v
			}
		}
		if sourceVer < config.WorkspaceSchemaVersionV8 {
			addCheck("manifest", "warn", "manifest uses legacy format; run migrate to upgrade to schemaVersion 8")
		} else {
			addCheck("manifest", "ok", fmt.Sprintf("valid schemaVersion %d manifest", sourceVer))
		}
		if rawManifest != nil {
			if notices, nerr := config.CheckWorkspaceDeprecations(rawManifest); nerr == nil {
				for _, n := range notices {
					addCheck("deprecation", "warn", fmt.Sprintf("[%s] %s (removed in %s): %s", n.Code, n.Subject, n.RemoveIn, n.MigrationHint))
				}
			}
		}
	}

	if manifest != nil {
		if trust == nil {
			addCheck("trust", "warn", "trust store unavailable (fail-closed: untrusted)")
		} else {
			ts, _ := trust.Verify(canon)
			if ts.Trusted {
				addCheck("trust", "ok", "manifest sha256 matches approved trust record")
			} else {
				addCheck("trust", "warn", fmt.Sprintf("workspace not trusted: %s", ts.Reason))
			}
		}
	}

	lf, lerr := ReadLockfile(canon)
	if lerr != nil {
		addCheck("lockfile", "error", lerr.Error())
	} else {
		report.Drift = CheckLockDrift(lf, currentSHA, currentRuntimes)
		switch {
		case !report.Drift.LockExists:
			addCheck("lockfile", "warn", "no .dev0.lock found")
		case !report.Drift.InSync:
			addCheck("lockfile", "warn", fmt.Sprintf("%d lockfile drift item(s) detected", len(report.Drift.Items)))
		default:
			addCheck("lockfile", "ok", ".dev0.lock is in sync")
		}
	}

	missing, extra, eerr := EnvKeyDiff(canon)
	if eerr != nil {
		addCheck("env", "error", eerr.Error())
	} else {
		report.MissingEnvKeys = missing
		report.ExtraEnvKeys = extra
		if len(missing) > 0 {
			addCheck("env", "warn", fmt.Sprintf("%d key(s) in .env.example missing from .env", len(missing)))
		} else {
			addCheck("env", "ok", ".env covers all .env.example keys")
		}
	}

	return report, nil
}

// EnvKeyDiff compares key names between .env.example and .env without returning any values.
func EnvKeyDiff(projectDir string) (missing []string, extra []string, err error) {
	exampleKeys, err := readEnvKeys(filepath.Join(projectDir, ".env.example"))
	if err != nil {
		return nil, nil, err
	}
	if len(exampleKeys) == 0 {
		return nil, nil, nil
	}
	envKeys, err := readEnvKeys(filepath.Join(projectDir, ".env"))
	if err != nil {
		return nil, nil, err
	}
	for k := range exampleKeys {
		if _, ok := envKeys[k]; !ok {
			missing = append(missing, k)
		}
	}
	for k := range envKeys {
		if _, ok := exampleKeys[k]; !ok {
			extra = append(extra, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	return missing, extra, nil
}

func readEnvKeys(path string) (map[string]struct{}, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]struct{}{}, nil
		}
		return nil, fmt.Errorf("stat %s: %w", filepath.Base(path), err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing to read symlinked %s", filepath.Base(path))
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", filepath.Base(path))
	}
	data, err := fsutil.ReadFileCapped(path, maxEnvFileBytes)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	keys := make(map[string]struct{})
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		if key != "" && !strings.ContainsAny(key, " \t") {
			keys[key] = struct{}{}
		}
	}
	return keys, nil
}
