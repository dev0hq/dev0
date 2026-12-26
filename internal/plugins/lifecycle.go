package plugins

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	// OfficialRegistryName is the display name of the built-in official dev0 registry preset.
	OfficialRegistryName = "Official dev0 Registry"
	// OfficialRegistryURL is the opt-in HTTPS index URL for the official dev0 plugin & pack registry.
	OfficialRegistryURL = "https://dev0hq.github.io/plugin-registry/index.json"
	// OfficialRegistryPublicKey holds the pinned, rotatable Ed25519 public key (hex or base64)
	// for verifying OfficialRegistryURL. Empty placeholder until the official plugin-registry
	// signing key is published; callers should treat empty as unpinned (embedded-sig-only check).
	// Override at build time with: -ldflags "-X github.com/dev0hq/dev0/internal/plugins.OfficialRegistryPublicKey=<hex>"
	OfficialRegistryPublicKeyPlaceholder = true
)

// OfficialRegistryPublicKey is a var (not const) so release builds can pin/rotate it via -ldflags.
var OfficialRegistryPublicKey = ""

// RegistryEntryStatus pairs a RegistryEntry with local installation and update diff metadata.
type RegistryEntryStatus struct {
	Entry               RegistryEntry `json:"entry"`
	Installed           bool          `json:"installed"`
	InstalledVersion    string        `json:"installedVersion,omitempty"`
	InstalledSHA256     string        `json:"installedSha256,omitempty"`
	UpdateAvailable     bool          `json:"updateAvailable"`
	SHAChanged          bool          `json:"shaChanged"`
	AddedCapabilities   []string      `json:"addedCapabilities,omitempty"`
	RemovedCapabilities []string      `json:"removedCapabilities,omitempty"`
}

// UninstallPlugin removes <baseDir>/plugins.d/<id> after strict symlink and containment checks.
func UninstallPlugin(baseDir, id string) error {
	cleanID := strings.TrimSpace(id)
	if err := ValidateID(cleanID); err != nil {
		return err
	}
	if strings.TrimSpace(baseDir) == "" {
		return fmt.Errorf("base directory is required")
	}
	pluginsDir := filepath.Join(baseDir, PluginsDirName)
	pluginsCanon, err := validateLocalDir(pluginsDir)
	if err != nil {
		return fmt.Errorf("invalid %s directory: %w", PluginsDirName, err)
	}
	target := filepath.Join(pluginsCanon, cleanID)
	info, err := os.Lstat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("plugin %q is not installed", cleanID)
		}
		return fmt.Errorf("stat plugin %q: %w", cleanID, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to uninstall symlinked plugin directory %q", cleanID)
	}
	if !info.IsDir() {
		return fmt.Errorf("refusing to uninstall non-directory plugin target %q", cleanID)
	}
	targetCanon, err := canonicalPath(target)
	if err != nil {
		return fmt.Errorf("resolve plugin %q path: %w", cleanID, err)
	}
	if !isWithinDir(pluginsCanon, targetCanon) {
		return fmt.Errorf("refusing to uninstall plugin %q outside %s", cleanID, PluginsDirName)
	}
	if err := os.RemoveAll(targetCanon); err != nil {
		return fmt.Errorf("remove plugin %q: %w", cleanID, err)
	}
	return nil
}

// UninstallPack removes a declarative pack JSON file from <baseDir>/packs.d/ with strict symlink
// and containment checks.
func UninstallPack(baseDir, id string) error {
	cleanID := strings.TrimSpace(id)
	if err := ValidateID(cleanID); err != nil {
		return err
	}
	if strings.TrimSpace(baseDir) == "" {
		return fmt.Errorf("base directory is required")
	}
	packsDir := filepath.Join(baseDir, PacksDirName)
	packsCanon, err := validateLocalDir(packsDir)
	if err != nil {
		return fmt.Errorf("invalid %s directory: %w", PacksDirName, err)
	}

	target := filepath.Join(packsCanon, cleanID+".json")
	if _, err := os.Lstat(target); os.IsNotExist(err) {
		// Fallback: locate a pack file whose JSON id matches cleanID.
		packs, lerr := LoadPacks(baseDir)
		if lerr != nil {
			return lerr
		}
		found := ""
		for _, p := range packs {
			if p.ID == cleanID && p.FilePath != "" {
				found = p.FilePath
				break
			}
		}
		if found == "" {
			return fmt.Errorf("pack %q is not installed", cleanID)
		}
		target = found
	}

	info, err := os.Lstat(target)
	if err != nil {
		return fmt.Errorf("stat pack %q: %w", cleanID, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to uninstall symlink or non-regular pack %q", cleanID)
	}
	targetCanon, err := canonicalPath(target)
	if err != nil {
		return fmt.Errorf("resolve pack %q path: %w", cleanID, err)
	}
	if !isWithinDir(packsCanon, targetCanon) {
		return fmt.Errorf("refusing to uninstall pack %q outside %s", cleanID, PacksDirName)
	}
	if err := os.Remove(targetCanon); err != nil {
		return fmt.Errorf("remove pack %q: %w", cleanID, err)
	}
	return nil
}

// UpdateRegistryEntry downloads, verifies SHA-256 in constant time, and atomically replaces an
// installed pack or plugin (leaving plugins strictly unapproved for explicit re-approval).
func UpdateRegistryEntry(ctx context.Context, baseDir string, entry RegistryEntry) (RegistryInstallResult, error) {
	if strings.TrimSpace(baseDir) == "" {
		return RegistryInstallResult{}, fmt.Errorf("base directory is required")
	}
	entry.SHA256 = strings.ToLower(strings.TrimSpace(entry.SHA256))
	if err := ValidateRegistryEntry(entry); err != nil {
		return RegistryInstallResult{}, err
	}

	maxBytes := int64(MaxRegistryArtifactBytes)
	if entry.Kind == RegistryKindPack {
		maxBytes = MaxPackFileBytes
	}
	data, err := fetchRegistryBytes(ctx, entry.DownloadURL, maxBytes)
	if err != nil {
		return RegistryInstallResult{}, fmt.Errorf("download registry entry %q: %w", entry.ID, err)
	}
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(actual), []byte(entry.SHA256)) != 1 {
		return RegistryInstallResult{}, fmt.Errorf("%w for %q: expected %s, got %s", ErrRegistryDigestMismatch, entry.ID, entry.SHA256, actual)
	}

	if entry.Kind == RegistryKindPack {
		pack, err := ParsePackJSON(data)
		if err != nil {
			return RegistryInstallResult{}, fmt.Errorf("validate downloaded pack %q: %w", entry.ID, err)
		}
		if pack.ID != entry.ID {
			return RegistryInstallResult{}, fmt.Errorf("downloaded pack id %q does not match registry entry id %q", pack.ID, entry.ID)
		}
		packsDir := filepath.Join(baseDir, PacksDirName)
		if err := os.MkdirAll(packsDir, 0o755); err != nil {
			return RegistryInstallResult{}, fmt.Errorf("create %s: %w", PacksDirName, err)
		}
		target := filepath.Join(packsDir, entry.ID+".json")
		if info, err := os.Lstat(target); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return RegistryInstallResult{}, fmt.Errorf("refusing to overwrite symlink %s", target)
		}
		if err := fsutil.WriteAtomicTemp(packsDir, ".pack-update-*.tmp", target, data, 0o600); err != nil {
			return RegistryInstallResult{}, fmt.Errorf("write pack %q: %w", entry.ID, err)
		}
		return RegistryInstallResult{
			ID:       entry.ID,
			Kind:     RegistryKindPack,
			Version:  entry.Version,
			Path:     target,
			SHA256:   actual,
			Approved: false,
		}, nil
	}

	// Stage, extract, and verify the replacement BEFORE touching the existing installation.
	pluginsDir, stageDir, destDir, err := stagePluginBytes(baseDir, entry, data, actual)
	if err != nil {
		return RegistryInstallResult{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(stageDir)
		}
	}()

	var backupDir string
	if info, serr := os.Lstat(destDir); serr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return RegistryInstallResult{}, fmt.Errorf("refusing to replace symlink or non-directory plugin target %q", entry.ID)
		}
		pluginsCanon, cerr := validateLocalDir(pluginsDir)
		if cerr != nil {
			return RegistryInstallResult{}, fmt.Errorf("invalid %s directory: %w", PluginsDirName, cerr)
		}
		targetCanon, cerr := canonicalPath(destDir)
		if cerr != nil || !isWithinDir(pluginsCanon, targetCanon) {
			return RegistryInstallResult{}, fmt.Errorf("refusing to replace plugin %q outside %s", entry.ID, PluginsDirName)
		}
		backupDir = filepath.Join(pluginsDir, fmt.Sprintf(".backup-%s-%d", entry.ID, os.Getpid()))
		_ = os.RemoveAll(backupDir)
		if rerr := os.Rename(destDir, backupDir); rerr != nil {
			return RegistryInstallResult{}, fmt.Errorf("stage backup for plugin %q: %w", entry.ID, rerr)
		}
	} else if !os.IsNotExist(serr) {
		return RegistryInstallResult{}, fmt.Errorf("stat plugin target %q: %w", entry.ID, serr)
	}

	if err := os.Rename(stageDir, destDir); err != nil {
		if backupDir != "" {
			_ = os.Rename(backupDir, destDir)
		}
		return RegistryInstallResult{}, fmt.Errorf("finalize atomic plugin update %q: %w", entry.ID, err)
	}
	committed = true
	if backupDir != "" {
		_ = os.RemoveAll(backupDir)
	}
	return RegistryInstallResult{
		ID:       entry.ID,
		Kind:     RegistryKindPlugin,
		Version:  entry.Version,
		Path:     destDir,
		SHA256:   actual,
		Approved: false,
	}, nil
}

// DiffRegistryUpdates compares fetched registry entries against locally installed plugins and packs.
func DiffRegistryUpdates(entries []RegistryEntry, installedPlugins []DiscoveredPlugin, installedPacks []Pack) []RegistryEntryStatus {
	pluginMap := make(map[string]DiscoveredPlugin, len(installedPlugins))
	for _, p := range installedPlugins {
		pluginMap[p.Manifest.ID] = p
	}
	packMap := make(map[string]Pack, len(installedPacks))
	for _, p := range installedPacks {
		packMap[p.ID] = p
	}

	out := make([]RegistryEntryStatus, 0, len(entries))
	for _, e := range entries {
		st := RegistryEntryStatus{Entry: e}
		if e.Kind == RegistryKindPlugin {
			if local, ok := pluginMap[e.ID]; ok {
				st.Installed = true
				st.InstalledVersion = local.Manifest.Version
				st.InstalledSHA256 = strings.ToLower(strings.TrimSpace(local.Manifest.SHA256))
				st.SHAChanged = !strings.EqualFold(st.InstalledSHA256, strings.TrimSpace(e.SHA256))
				st.UpdateAvailable = strings.TrimSpace(local.Manifest.Version) != strings.TrimSpace(e.Version) || st.SHAChanged
				st.AddedCapabilities, st.RemovedCapabilities = diffCapabilities(local.Manifest.Capabilities, e.Capabilities)
			}
		} else if e.Kind == RegistryKindPack {
			if local, ok := packMap[e.ID]; ok {
				st.Installed = true
				st.InstalledVersion = local.Version
				st.UpdateAvailable = strings.TrimSpace(local.Version) != strings.TrimSpace(e.Version)
			}
		}
		out = append(out, st)
	}
	return out
}

func diffCapabilities(oldCaps, newCaps []string) (added, removed []string) {
	oldSet := make(map[string]struct{}, len(oldCaps))
	for _, c := range oldCaps {
		oldSet[c] = struct{}{}
	}
	newSet := make(map[string]struct{}, len(newCaps))
	for _, c := range newCaps {
		newSet[c] = struct{}{}
	}
	for c := range newSet {
		if _, ok := oldSet[c]; !ok {
			added = append(added, c)
		}
	}
	for c := range oldSet {
		if _, ok := newSet[c]; !ok {
			removed = append(removed, c)
		}
	}
	slices.Sort(added)
	slices.Sort(removed)
	return added, removed
}
