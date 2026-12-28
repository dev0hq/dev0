package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/netguard"
)

const (
	// RegistryKindPack identifies a Tier A declarative JSON pack entry.
	RegistryKindPack = "pack"
	// RegistryKindPlugin identifies a Tier B out-of-process stdio JSON-RPC plugin entry.
	RegistryKindPlugin = "plugin"

	// MaxRegistryIndexBytes caps fetched registry index JSON payloads at 1 MiB.
	MaxRegistryIndexBytes = 1 << 20
	// MaxRegistryArtifactBytes caps downloaded registry pack/plugin payloads at 64 MiB.
	MaxRegistryArtifactBytes = 64 << 20
	// MaxRegistryEntries caps the number of entries accepted in a registry index.
	MaxRegistryEntries = 500
	// MaxZipEntries caps extracted entries inside a plugin zip archive.
	MaxZipEntries = 64

	registryFetchTimeout = 15 * time.Second
	registryMaxRedirects = 3
)

// ErrRegistryDigestMismatch indicates a downloaded registry artifact failed SHA-256 verification.
var ErrRegistryDigestMismatch = errors.New("registry artifact sha256 mismatch")

// RegistryIndex wraps a read-only plugin/pack registry index document.
// Optional Ed25519 signature fields (Signature, PublicKey, KeyID) are verified fail-closed when present.
type RegistryIndex struct {
	SchemaVersion int             `json:"schemaVersion,omitempty"`
	Name          string          `json:"name,omitempty"`
	UpdatedAt     string          `json:"updatedAt,omitempty"`
	KeyID         string          `json:"keyId,omitempty"`
	PublicKey     string          `json:"publicKey,omitempty"`
	Signature     string          `json:"signature,omitempty"`
	Entries       []RegistryEntry `json:"entries"`
}

// RegistryEntry describes a single installable pack or plugin in a read-only registry index.
type RegistryEntry struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Version      string   `json:"version"`
	Description  string   `json:"description,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	DownloadURL  string   `json:"downloadUrl"`
	SHA256       string   `json:"sha256"`
	Homepage     string   `json:"homepage,omitempty"`
}

// RegistryInstallResult summarizes an installed artifact. Installed plugins are never auto-approved.
type RegistryInstallResult struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Version  string `json:"version"`
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	Approved bool   `json:"approved"`
}

// ValidateRegistryURL enforces HTTPS for remote URLs, allowing plain HTTP only for explicit loopback hosts
// and local file:// paths without remote hosts or UNC/device segments.
func ValidateRegistryURL(rawURL string) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || hasControlChars(trimmed) {
		return nil, fmt.Errorf("invalid or empty registry URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("parse registry URL: %w", err)
	}
	if u.User != nil {
		return nil, fmt.Errorf("registry URL must not contain credentials")
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
		if strings.TrimSpace(u.Hostname()) == "" {
			return nil, fmt.Errorf("registry HTTPS URL missing host")
		}
		return u, nil
	case "http":
		if !netguard.IsLoopbackHost(u.Hostname()) {
			return nil, fmt.Errorf("plain HTTP registry URL rejected for non-loopback host %q (use HTTPS)", u.Hostname())
		}
		return u, nil
	case "file":
		if _, err := fileURLToPath(u); err != nil {
			return nil, err
		}
		return u, nil
	default:
		return nil, fmt.Errorf("unsupported registry URL scheme %q (use https, loopback http, or file)", u.Scheme)
	}
}

// ValidateRegistryEntry verifies all metadata fields, URL safety, digest format, and capabilities.
func ValidateRegistryEntry(e RegistryEntry) error {
	if err := ValidateID(e.ID); err != nil {
		return fmt.Errorf("registry entry id: %w", err)
	}
	if strings.TrimSpace(e.Name) == "" || hasControlChars(e.Name) {
		return fmt.Errorf("registry entry %q has invalid or missing name", e.ID)
	}
	if e.Kind != RegistryKindPack && e.Kind != RegistryKindPlugin {
		return fmt.Errorf("registry entry %q has invalid kind %q (expected %q or %q)", e.ID, e.Kind, RegistryKindPack, RegistryKindPlugin)
	}
	if !isSafeVersion(e.Version) {
		return fmt.Errorf("registry entry %q has invalid version %q", e.ID, e.Version)
	}
	if strings.ContainsRune(e.Description, '\x00') {
		return fmt.Errorf("registry entry %q description contains null byte", e.ID)
	}
	if e.Kind == RegistryKindPack && len(e.Capabilities) > 0 {
		return fmt.Errorf("registry pack %q must not request capabilities", e.ID)
	}
	seenCaps := make(map[string]struct{}, len(e.Capabilities))
	for _, c := range e.Capabilities {
		if _, ok := allowedCapabilities[c]; !ok {
			return fmt.Errorf("registry entry %q requests disallowed capability %q", e.ID, c)
		}
		if _, dup := seenCaps[c]; dup {
			return fmt.Errorf("registry entry %q lists duplicate capability %q", e.ID, c)
		}
		seenCaps[c] = struct{}{}
	}
	if _, err := ValidateRegistryURL(e.DownloadURL); err != nil {
		return fmt.Errorf("registry entry %q downloadUrl: %w", e.ID, err)
	}
	if !sha256Pattern.MatchString(strings.TrimSpace(e.SHA256)) {
		return fmt.Errorf("registry entry %q has invalid sha256 digest (expected 64 hex chars)", e.ID)
	}
	if strings.TrimSpace(e.Homepage) != "" {
		u, err := ValidateRegistryURL(e.Homepage)
		if err != nil {
			return fmt.Errorf("registry entry %q homepage: %w", e.ID, err)
		}
		if strings.EqualFold(u.Scheme, "file") {
			return fmt.Errorf("registry entry %q homepage must be http(s)", e.ID)
		}
	}
	return nil
}

// ParseRegistryIndexJSON strictly decodes and validates a signed RegistryIndex JSON payload
// verified against OfficialRegistryPublicKey (if configured).
func ParseRegistryIndexJSON(data []byte) ([]RegistryEntry, error) {
	var pinned []byte
	if strings.TrimSpace(OfficialRegistryPublicKey) != "" {
		pub, err := ParseEd25519PublicKey(OfficialRegistryPublicKey)
		if err != nil {
			return nil, err
		}
		pinned = pub
	}
	return parseRegistryIndexJSON(data, pinned, false)
}

// ParseRegistryIndexJSONPinned strictly decodes and validates a RegistryIndex verified against pinnedPubKey.
func ParseRegistryIndexJSONPinned(data []byte, pinnedPubKey []byte) ([]RegistryEntry, error) {
	return parseRegistryIndexJSON(data, pinnedPubKey, false)
}

// ParseRegistryIndexJSONWithOptions strictly decodes and validates a RegistryIndex object
// (or bare []RegistryEntry array when allowUnsignedDev=true).
func ParseRegistryIndexJSONWithOptions(data []byte, allowUnsignedDev bool) ([]RegistryEntry, error) {
	return parseRegistryIndexJSON(data, nil, allowUnsignedDev)
}

func parseRegistryIndexJSON(data []byte, pinnedPubKey []byte, allowUnsignedDev bool) ([]RegistryEntry, error) {
	if len(data) > MaxRegistryIndexBytes {
		return nil, fmt.Errorf("registry index exceeds %d byte limit", MaxRegistryIndexBytes)
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("registry index is empty")
	}

	var entries []RegistryEntry
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()

	switch trimmed[0] {
	case '[':
		if !allowUnsignedDev {
			return nil, fmt.Errorf("%w: bare entry array cannot carry an Ed25519 signature", ErrRegistrySignatureMissing)
		}
		if err := dec.Decode(&entries); err != nil {
			return nil, fmt.Errorf("decode registry index array: %w", err)
		}
	case '{':
		if err := VerifyRegistrySignatureWithOptions(trimmed, pinnedPubKey, allowUnsignedDev); err != nil {
			return nil, err
		}
		var idx RegistryIndex
		if err := dec.Decode(&idx); err != nil {
			return nil, fmt.Errorf("decode registry index: %w", err)
		}
		entries = idx.Entries
	default:
		return nil, fmt.Errorf("registry index must be a JSON object or array")
	}
	if err := ensureEOF(dec); err != nil {
		return nil, fmt.Errorf("decode registry index: %w", err)
	}
	if len(entries) > MaxRegistryEntries {
		return nil, fmt.Errorf("registry index exceeds max entries (%d)", MaxRegistryEntries)
	}

	seen := make(map[string]struct{}, len(entries))
	out := make([]RegistryEntry, 0, len(entries))
	for _, e := range entries {
		e.SHA256 = strings.ToLower(strings.TrimSpace(e.SHA256))
		if err := ValidateRegistryEntry(e); err != nil {
			return nil, err
		}
		key := e.Kind + ":" + e.ID
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("duplicate registry entry %s", key)
		}
		seen[key] = struct{}{}
		out = append(out, e)
	}
	return out, nil
}

// FetchRegistryIndex downloads and validates a signed registry index JSON (max 1 MiB)
// from an HTTPS URL, loopback HTTP URL, or local file:// path.
func FetchRegistryIndex(ctx context.Context, indexURL string) ([]RegistryEntry, error) {
	return FetchRegistryIndexWithOptions(ctx, indexURL, false)
}

// FetchRegistryIndexWithOptions downloads and validates a registry index JSON with an explicit
// dev opt-out flag for unsigned indexes.
func FetchRegistryIndexWithOptions(ctx context.Context, indexURL string, allowUnsignedDev bool) ([]RegistryEntry, error) {
	data, err := fetchRegistryBytes(ctx, indexURL, MaxRegistryIndexBytes)
	if err != nil {
		return nil, fmt.Errorf("fetch registry index: %w", err)
	}
	if !allowUnsignedDev {
		return ParseRegistryIndexJSON(data)
	}
	return ParseRegistryIndexJSONWithOptions(data, true)
}

// InstallRegistryEntry downloads the entry artifact, verifies its SHA-256 digest strictly in constant time,
// and installs it into packs.d/ or plugins.d/<id>/ without auto-enabling or auto-approving it.
func InstallRegistryEntry(ctx context.Context, baseDir string, entry RegistryEntry) (RegistryInstallResult, error) {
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
		destPath, err := installPackBytes(baseDir, entry, data)
		if err != nil {
			return RegistryInstallResult{}, err
		}
		return RegistryInstallResult{
			ID:       entry.ID,
			Kind:     RegistryKindPack,
			Version:  entry.Version,
			Path:     destPath,
			SHA256:   actual,
			Approved: false,
		}, nil
	}

	destDir, err := installPluginBytes(baseDir, entry, data, actual)
	if err != nil {
		return RegistryInstallResult{}, err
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

func installPackBytes(baseDir string, entry RegistryEntry, data []byte) (string, error) {
	pack, err := ParsePackJSON(data)
	if err != nil {
		return "", fmt.Errorf("validate downloaded pack %q: %w", entry.ID, err)
	}
	if pack.ID != entry.ID {
		return "", fmt.Errorf("downloaded pack id %q does not match registry entry id %q", pack.ID, entry.ID)
	}
	packsDir := filepath.Join(baseDir, PacksDirName)
	if err := os.MkdirAll(packsDir, 0o755); err != nil {
		return "", fmt.Errorf("create %s: %w", PacksDirName, err)
	}
	target := filepath.Join(packsDir, entry.ID+".json")
	if info, err := os.Lstat(target); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("refusing to overwrite symlink %s", target)
		}
		return "", fmt.Errorf("pack %q is already installed at %s", entry.ID, target)
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("stat pack target: %w", err)
	}
	if err := fsutil.WriteAtomicTemp(packsDir, ".pack-install-*.tmp", target, data, 0o600); err != nil {
		return "", fmt.Errorf("write pack %q: %w", entry.ID, err)
	}
	return target, nil
}

func stagePluginBytes(baseDir string, entry RegistryEntry, data []byte, verifiedSHA string) (pluginsDir, stageDir, destDir string, err error) {
	pluginsDir = filepath.Join(baseDir, PluginsDirName)
	if err = os.MkdirAll(pluginsDir, 0o755); err != nil {
		return "", "", "", fmt.Errorf("create %s: %w", PluginsDirName, err)
	}
	destDir = filepath.Join(pluginsDir, entry.ID)

	stageDir, err = os.MkdirTemp(pluginsDir, ".install-"+entry.ID+"-*")
	if err != nil {
		return "", "", "", fmt.Errorf("create plugin staging dir: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(stageDir)
		}
	}()

	isZip := len(data) >= 4 && data[0] == 'P' && data[1] == 'K' && data[2] == 0x03 && data[3] == 0x04
	if isZip {
		if err = extractPluginZip(stageDir, data); err != nil {
			return "", "", "", fmt.Errorf("extract plugin %q archive: %w", entry.ID, err)
		}
		var discovered DiscoveredPlugin
		discovered, err = LoadPluginManifest(stageDir)
		if err != nil {
			return "", "", "", fmt.Errorf("validate extracted plugin %q: %w", entry.ID, err)
		}
		if discovered.Manifest.ID != entry.ID {
			return "", "", "", fmt.Errorf("archive plugin id %q does not match registry entry id %q", discovered.Manifest.ID, entry.ID)
		}
		if !sameStringSet(discovered.Manifest.Capabilities, entry.Capabilities) {
			return "", "", "", fmt.Errorf("archive plugin %q capabilities do not match registry entry", entry.ID)
		}
		if err = VerifyPluginBinarySHA256(stageDir, discovered.Manifest); err != nil {
			return "", "", "", fmt.Errorf("verify extracted plugin %q binary: %w", entry.ID, err)
		}
	} else {
		entryName := deriveBinaryEntryName(entry)
		binPath := filepath.Join(stageDir, entryName)
		if err = fsutil.WriteAtomicTemp(stageDir, ".plugin-bin-*.tmp", binPath, data, 0o755); err != nil {
			return "", "", "", fmt.Errorf("write plugin binary: %w", err)
		}
		manifest := PluginManifest{
			ID:           entry.ID,
			Name:         entry.Name,
			Version:      entry.Version,
			Entry:        entryName,
			SHA256:       verifiedSHA,
			Capabilities: append([]string{}, entry.Capabilities...),
			Description:  entry.Description,
		}
		if err = ValidateManifest(manifest); err != nil {
			return "", "", "", fmt.Errorf("build plugin manifest: %w", err)
		}
		var raw []byte
		raw, err = json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			return "", "", "", fmt.Errorf("marshal plugin manifest: %w", err)
		}
		if err = fsutil.WriteAtomicTemp(stageDir, ".plugin-manifest-*.tmp", filepath.Join(stageDir, ManifestFileName), raw, 0o600); err != nil {
			return "", "", "", fmt.Errorf("write plugin manifest: %w", err)
		}
		if _, err = LoadPluginManifest(stageDir); err != nil {
			return "", "", "", fmt.Errorf("validate staged plugin %q: %w", entry.ID, err)
		}
	}
	ok = true
	return pluginsDir, stageDir, destDir, nil
}

func installPluginBytes(baseDir string, entry RegistryEntry, data []byte, verifiedSHA string) (string, error) {
	pluginsDir := filepath.Join(baseDir, PluginsDirName)
	destDir := filepath.Join(pluginsDir, entry.ID)
	if _, err := os.Lstat(destDir); err == nil {
		return "", fmt.Errorf("plugin %q is already installed at %s", entry.ID, destDir)
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("stat plugin target: %w", err)
	}
	_, stageDir, finalDest, err := stagePluginBytes(baseDir, entry, data, verifiedSHA)
	if err != nil {
		return "", err
	}
	if err := os.Rename(stageDir, finalDest); err != nil {
		_ = os.RemoveAll(stageDir)
		return "", fmt.Errorf("finalize plugin install %q: %w", entry.ID, err)
	}
	return finalDest, nil
}

func deriveBinaryEntryName(entry RegistryEntry) string {
	if u, err := url.Parse(entry.DownloadURL); err == nil {
		base := path.Base(u.Path)
		if base != "" && base != "." && base != "/" && validateRelativeEntry(base) == nil {
			return base
		}
	}
	if runtime.GOOS == "windows" {
		return entry.ID + ".exe"
	}
	return entry.ID
}

func extractPluginZip(destDir string, archive []byte) error {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return err
	}
	if len(zr.File) > MaxZipEntries {
		return fmt.Errorf("zip archive exceeds max entries (%d)", MaxZipEntries)
	}

	baseCanon, err := validateLocalDir(destDir)
	if err != nil {
		return err
	}

	var total int64
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("zip entry %q cannot be a symlink", f.Name)
		}
		cleanRel := strings.TrimSuffix(strings.ReplaceAll(f.Name, `\`, "/"), "/")
		if cleanRel == "" {
			continue
		}
		if err := validateRelativeEntry(cleanRel); err != nil {
			return fmt.Errorf("unsafe zip entry %q: %w", f.Name, err)
		}
		target := filepath.Join(baseCanon, filepath.FromSlash(cleanRel))
		if !isWithinDir(baseCanon, target) {
			return fmt.Errorf("zip entry %q escapes staging directory", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		written, err := copyZipEntryBounded(f, target, MaxRegistryArtifactBytes-total)
		if err != nil {
			return err
		}
		total += written
	}
	return nil
}

func copyZipEntryBounded(f *zip.File, target string, remaining int64) (int64, error) {
	if remaining < 0 {
		return 0, fmt.Errorf("zip archive exceeds max extracted size (%d bytes)", MaxRegistryArtifactBytes)
	}
	rc, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer func() { _ = rc.Close() }()

	mode := os.FileMode(0o644)
	if f.Mode().Perm()&0o111 != 0 {
		mode = 0o755
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(out, io.LimitReader(rc, remaining+1))
	closeErr := out.Close()
	if copyErr != nil {
		return 0, copyErr
	}
	if closeErr != nil {
		return 0, closeErr
	}
	if n > remaining {
		return 0, fmt.Errorf("zip archive exceeds max extracted size (%d bytes)", MaxRegistryArtifactBytes)
	}
	return n, nil
}

func fetchRegistryBytes(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	u, err := ValidateRegistryURL(rawURL)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(u.Scheme, "file") {
		p, err := fileURLToPath(u)
		if err != nil {
			return nil, err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return nil, fmt.Errorf("stat local registry file: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("local registry path must be a regular non-symlink file")
		}
		return fsutil.ReadFileCapped(p, maxBytes)
	}

	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, registryFetchTimeout)
		defer cancel()
	}

	allowLoopback := netguard.IsLoopbackHost(u.Hostname())
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: netguard.NewDialContext(10*time.Second, 30*time.Second, allowLoopback),
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= registryMaxRedirects {
				return fmt.Errorf("too many redirects")
			}
			redirScheme := strings.ToLower(req.URL.Scheme)
			if redirScheme != "https" && redirScheme != "http" {
				return fmt.Errorf("redirect to disallowed scheme %q", req.URL.Scheme)
			}
			if _, err := ValidateRegistryURL(req.URL.String()); err != nil {
				return err
			}
			if !allowLoopback && netguard.IsLoopbackHost(req.URL.Hostname()) {
				return fmt.Errorf("refusing redirect from remote host to loopback")
			}
			return nil
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, application/octet-stream, application/zip")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response exceeds %d byte limit", maxBytes)
	}
	return data, nil
}

func fileURLToPath(u *url.URL) (string, error) {
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", fmt.Errorf("remote file:// host %q is not allowed", u.Host)
	}
	p := filepath.FromSlash(u.Path)
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '\\' && isASCIIAlpha(p[1]) && p[2] == ':' {
		p = p[1:]
	}
	if strings.TrimSpace(p) == "" || hasControlChars(p) || isUNCOrDevicePath(p) {
		return "", fmt.Errorf("invalid local file:// path")
	}
	return filepath.Clean(p), nil
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	counts := make(map[string]int, len(a))
	for _, s := range a {
		counts[s]++
	}
	for _, s := range b {
		n, ok := counts[s]
		if !ok || n == 0 {
			return false
		}
		counts[s] = n - 1
	}
	return true
}
