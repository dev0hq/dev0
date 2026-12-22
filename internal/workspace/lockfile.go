package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	// LockfileName is the deterministic lockfile written alongside .dev0.json.
	LockfileName = ".dev0.lock"
	// LockfileVersionV1 is the legacy .dev0.lock format version supported for read compatibility.
	LockfileVersionV1 = 1
	// LockfileVersion is the current path-free cross-OS .dev0.lock format version.
	LockfileVersion = 2
	maxLockBytes    = 512 << 10 // 512 KiB
)

// ResolvedRuntime captures the resolved version and optional SHA-256 digest of a runtime binary.
type ResolvedRuntime struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256,omitempty"`
	Path    string `json:"path,omitempty"`
}

// Lockfile records the approved manifest digest and resolved runtime versions for a workspace.
type Lockfile struct {
	Version        int                        `json:"version"`
	Portable       bool                       `json:"portable,omitempty"`
	ManifestSHA256 string                     `json:"manifestSha256"`
	GeneratedAt    string                     `json:"generatedAt"`
	Runtimes       map[string]ResolvedRuntime `json:"runtimes"`
}

// LockfileOptions controls lockfile generation behavior.
type LockfileOptions struct {
	// Portable omits OS-specific binary SHA-256 digests so .dev0.lock can be committed cleanly
	// across teammates and operating systems. Lockfile v2 is always path-free and portable by default.
	Portable bool
	// IncludeBinarySHA256 records optional binary SHA-256 digests while keeping lockfiles path-free.
	IncludeBinarySHA256 bool
}

// DriftItem describes a single mismatch between .dev0.lock and the current workspace state.
type DriftItem struct {
	Field    string `json:"field"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
	Reason   string `json:"reason"`
}

// LockDriftReport summarizes lockfile presence and any detected drift items.
type LockDriftReport struct {
	InSync     bool        `json:"inSync"`
	LockExists bool        `json:"lockExists"`
	Items      []DriftItem `json:"items,omitempty"`
}

// ReadLockfile reads <projectDir>/.dev0.lock. Missing files return (nil, nil).
func ReadLockfile(projectDir string) (*Lockfile, error) {
	path := filepath.Join(projectDir, LockfileName)
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("stat lockfile: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("refusing to read symlinked .dev0.lock")
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New(".dev0.lock must be a regular file")
	}
	data, err := fsutil.ReadFileCapped(path, maxLockBytes)
	if err != nil {
		return nil, fmt.Errorf("read lockfile: %w", err)
	}
	var lf Lockfile
	if err := json.Unmarshal(data, &lf); err != nil {
		return nil, fmt.Errorf("parse lockfile: %w", err)
	}
	if lf.Version != LockfileVersion && lf.Version != LockfileVersionV1 {
		return nil, fmt.Errorf("unsupported lockfile version %d (supported: %d, %d)", lf.Version, LockfileVersionV1, LockfileVersion)
	}
	if lf.Version == LockfileVersion {
		// v2 lockfiles are path-free by specification; ensure any stray path is cleared.
		for k, rt := range lf.Runtimes {
			if rt.Path != "" {
				rt.Path = ""
				lf.Runtimes[k] = rt
			}
		}
	}
	if strings.TrimSpace(lf.ManifestSHA256) == "" {
		return nil, errors.New("lockfile missing manifestSha256")
	}
	if lf.Runtimes == nil {
		lf.Runtimes = map[string]ResolvedRuntime{}
	}
	return &lf, nil
}

// WriteLockfile atomically writes <projectDir>/.dev0.lock via fsutil.WriteAtomicTemp.
func WriteLockfile(projectDir string, lf Lockfile) error {
	path := filepath.Join(projectDir, LockfileName)
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("refusing to overwrite symlinked .dev0.lock")
		}
		if !info.Mode().IsRegular() {
			return errors.New(".dev0.lock target must be a regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat lockfile target: %w", err)
	}
	if lf.Version == 0 {
		lf.Version = LockfileVersion
	}
	if lf.Version != LockfileVersion && lf.Version != LockfileVersionV1 {
		return fmt.Errorf("unsupported lockfile version %d (expected %d)", lf.Version, LockfileVersion)
	}
	if lf.Version == LockfileVersion {
		cleaned := make(map[string]ResolvedRuntime, len(lf.Runtimes))
		for k, rt := range lf.Runtimes {
			rt.Path = ""
			cleaned[k] = rt
		}
		lf.Runtimes = cleaned
	}
	if strings.TrimSpace(lf.ManifestSHA256) == "" {
		return errors.New("lockfile missing manifestSha256")
	}
	if strings.TrimSpace(lf.GeneratedAt) == "" {
		lf.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if lf.Runtimes == nil {
		lf.Runtimes = map[string]ResolvedRuntime{}
	}
	data, err := json.MarshalIndent(lf, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal lockfile: %w", err)
	}
	data = append(data, '\n')
	if err := fsutil.WriteAtomicTemp(projectDir, ".dev0.lock-*.tmp", path, data, 0o644); err != nil {
		return fmt.Errorf("write lockfile: %w", err)
	}
	return nil
}

// BuildLockfile constructs a path-free cross-OS v2 Lockfile from the current .dev0.json hash
// and resolved runtimes.
func BuildLockfile(projectDir string, runtimes map[string]ResolvedRuntime) (Lockfile, error) {
	return BuildLockfileWithOptions(projectDir, runtimes, LockfileOptions{Portable: true})
}

// BuildLockfilePortable constructs a team-portable path-free v2 Lockfile omitting machine-local
// binary paths and OS-specific binary SHA-256 hashes.
func BuildLockfilePortable(projectDir string, runtimes map[string]ResolvedRuntime) (Lockfile, error) {
	return BuildLockfileWithOptions(projectDir, runtimes, LockfileOptions{Portable: true})
}

// BuildLockfileWithOptions constructs a v2 path-free Lockfile from the current .dev0.json hash
// and resolved runtimes.
func BuildLockfileWithOptions(projectDir string, runtimes map[string]ResolvedRuntime, opts LockfileOptions) (Lockfile, error) {
	if _, _, err := config.LoadWorkspaceManifest(projectDir); err != nil {
		return Lockfile{}, err
	}
	sha, err := config.ManifestSHA256(projectDir)
	if err != nil {
		return Lockfile{}, err
	}
	portable := opts.Portable || !opts.IncludeBinarySHA256
	copied := make(map[string]ResolvedRuntime, len(runtimes))
	for k, v := range runtimes {
		key := strings.ToLower(strings.TrimSpace(k))
		if key == "" {
			continue
		}
		entry := ResolvedRuntime{
			Version: strings.TrimSpace(v.Version),
		}
		if opts.IncludeBinarySHA256 && !opts.Portable {
			entry.SHA256 = strings.ToLower(strings.TrimSpace(v.SHA256))
		}
		copied[key] = entry
	}
	return Lockfile{
		Version:        LockfileVersion,
		Portable:       portable,
		ManifestSHA256: strings.ToLower(strings.TrimSpace(sha)),
		GeneratedAt:    time.Now().UTC().Format(time.RFC3339),
		Runtimes:       copied,
	}, nil
}

// CheckLockDrift compares a lockfile against the current manifest SHA-256 and resolved runtimes.
func CheckLockDrift(lf *Lockfile, currentManifestSHA string, currentRuntimes map[string]ResolvedRuntime) LockDriftReport {
	if lf == nil {
		return LockDriftReport{
			InSync:     false,
			LockExists: false,
			Items: []DriftItem{
				{
					Field:    "lockfile",
					Expected: "present",
					Actual:   "missing",
					Reason:   "no .dev0.lock found",
				},
			},
		}
	}

	var items []DriftItem
	wantSHA := strings.ToLower(strings.TrimSpace(lf.ManifestSHA256))
	gotSHA := strings.ToLower(strings.TrimSpace(currentManifestSHA))
	if wantSHA != gotSHA {
		items = append(items, DriftItem{
			Field:    "manifestSha256",
			Expected: wantSHA,
			Actual:   gotSHA,
			Reason:   "manifest hash changed since lockfile was generated",
		})
	}

	keysSet := make(map[string]struct{}, len(lf.Runtimes)+len(currentRuntimes))
	normCur := make(map[string]ResolvedRuntime, len(currentRuntimes))
	for k := range lf.Runtimes {
		keysSet[strings.ToLower(strings.TrimSpace(k))] = struct{}{}
	}
	for k, v := range currentRuntimes {
		nk := strings.ToLower(strings.TrimSpace(k))
		if nk == "" {
			continue
		}
		keysSet[nk] = struct{}{}
		normCur[nk] = v
	}

	keys := make([]string, 0, len(keysSet))
	for k := range keysSet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		want, inLock := lf.Runtimes[k]
		got, inCur := normCur[k]
		switch {
		case inLock && !inCur:
			items = append(items, DriftItem{
				Field:    "runtime." + k,
				Expected: want.Version,
				Actual:   "",
				Reason:   "locked runtime is not currently resolved",
			})
		case !inLock && inCur:
			items = append(items, DriftItem{
				Field:    "runtime." + k,
				Expected: "",
				Actual:   got.Version,
				Reason:   "runtime is not recorded in lockfile",
			})
		default:
			// Machine-local Path is intentionally omitted from drift comparisons so
			// lockfiles remain portable across teammates and machines.
			if strings.TrimSpace(want.Version) != strings.TrimSpace(got.Version) {
				items = append(items, DriftItem{
					Field:    "runtime." + k + ".version",
					Expected: want.Version,
					Actual:   got.Version,
					Reason:   "runtime version differs from lockfile",
				})
			}
			if !lf.Portable {
				wantHash := strings.ToLower(strings.TrimSpace(want.SHA256))
				gotHash := strings.ToLower(strings.TrimSpace(got.SHA256))
				if wantHash != "" && wantHash != gotHash {
					items = append(items, DriftItem{
						Field:    "runtime." + k + ".sha256",
						Expected: wantHash,
						Actual:   gotHash,
						Reason:   "runtime binary sha256 differs from lockfile",
					})
				}
			}
		}
	}

	return LockDriftReport{
		InSync:     len(items) == 0,
		LockExists: true,
		Items:      items,
	}
}

// HashFileSHA256 computes the lowercase hex SHA-256 digest of a regular non-symlink file.
func HashFileSHA256(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("stat file to hash: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("refusing to hash symlinked file")
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("cannot hash non-regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open file to hash: %w", err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("read file to hash: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
