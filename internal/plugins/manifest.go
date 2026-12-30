package plugins

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	// PluginsDirName is the subdirectory under BaseDir containing Tier B out-of-process plugins.
	PluginsDirName = "plugins.d"
	// ManifestFileName is the required manifest filename inside each plugin directory.
	ManifestFileName = "plugin.json"
	// MaxManifestBytes caps plugin.json reads at 64 KiB.
	MaxManifestBytes = 64 << 10
	// MaxPluginDirs caps the number of plugin directories scanned under plugins.d/.
	MaxPluginDirs = 200
)

// Supported Tier B plugin capability identifiers.
const (
	CapReadSites    = "read:sites"
	CapReadServices = "read:services"
	CapReadLogs     = "read:logs"
	CapHTTPLoopback = "http:loopback"
	CapDBDriver     = "db:driver"
	CapUIPanel      = "ui:panel"
)

var (
	pluginIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	versionPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+\-]{0,63}$`)
	sha256Pattern   = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

	allowedCapabilities = map[string]struct{}{
		CapReadSites:      {},
		CapReadServices:   {},
		CapReadLogs:       {},
		CapHTTPLoopback:   {},
		CapDBDriver:       {},
		CapUIPanel:        {},
		CapUITab:          {},
		CapFormatterSQL:   {},
		CapFormatterRedis: {},
		CapMCPTool:        {},
		CapLogParser:      {},
		CapDBDriverStream: {},
	}
)

// AllowedCapabilities returns the sorted allowlist of valid plugin capabilities.
func AllowedCapabilities() []string {
	out := make([]string, 0, len(allowedCapabilities))
	for capName := range allowedCapabilities {
		out = append(out, capName)
	}
	sort.Strings(out)
	return out
}

// PluginManifest describes a Tier B out-of-process stdio JSON-RPC plugin.
type PluginManifest struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Version         string   `json:"version"`
	ProtocolVersion int      `json:"protocolVersion,omitempty"`
	Entry           string   `json:"entry"`
	SHA256          string   `json:"sha256"`
	Capabilities    []string `json:"capabilities"`
	Description     string   `json:"description,omitempty"`
}

// EffectiveProtocolVersion returns the declared protocol version (8, 9, or 10), defaulting to v8 when omitted.
func (m PluginManifest) EffectiveProtocolVersion() int {
	switch m.ProtocolVersion {
	case ProtocolVersionV10:
		return ProtocolVersionV10
	case ProtocolVersionV9:
		return ProtocolVersionV9
	case ProtocolVersionV8, 0:
		return ProtocolVersionV8
	default:
		return m.ProtocolVersion
	}
}

// DiscoveredPlugin pairs a validated PluginManifest with its resolved local directory and entry path.
type DiscoveredPlugin struct {
	Manifest  PluginManifest `json:"manifest"`
	Dir       string         `json:"dir"`
	EntryPath string         `json:"entryPath"`
}

// ValidateID enforces lowercase safe identifiers without path separators or traversal characters.
func ValidateID(id string) error {
	if !pluginIDPattern.MatchString(id) {
		return fmt.Errorf("invalid id %q (use lowercase alphanumeric, hyphen, underscore; max 64 chars)", id)
	}
	return nil
}

// ValidateManifest checks all required manifest fields, entry safety, SHA-256 format, and capability allowlist.
func ValidateManifest(m PluginManifest) error {
	if err := ValidateID(m.ID); err != nil {
		return err
	}
	if strings.TrimSpace(m.Name) == "" || hasControlChars(m.Name) {
		return fmt.Errorf("plugin %q has invalid or missing name", m.ID)
	}
	if !isSafeVersion(m.Version) {
		return fmt.Errorf("plugin %q has invalid version %q", m.ID, m.Version)
	}
	if m.ProtocolVersion != 0 && m.ProtocolVersion != ProtocolVersionV8 && m.ProtocolVersion != ProtocolVersionV9 && m.ProtocolVersion != ProtocolVersionV10 {
		if m.ProtocolVersion == ProtocolVersionV7 {
			return fmt.Errorf("plugin %q: %w", m.ID, ErrPluginProtocolV7Retired)
		}
		if m.ProtocolVersion == ProtocolVersionV6 {
			return fmt.Errorf("plugin %q: %w", m.ID, ErrPluginProtocolV6Retired)
		}
		if m.ProtocolVersion == ProtocolVersionV5 {
			return fmt.Errorf("plugin %q: %w", m.ID, ErrPluginProtocolV5Retired)
		}
		if m.ProtocolVersion == ProtocolVersionV4 {
			return fmt.Errorf("plugin %q: %w", m.ID, ErrPluginProtocolV4Retired)
		}
		if m.ProtocolVersion <= ProtocolVersionV3 {
			return fmt.Errorf("plugin %q: %w", m.ID, ErrPluginProtocolV3Retired)
		}
		return fmt.Errorf("plugin %q has unsupported protocolVersion %d (supported: %d, %d, or %d)", m.ID, m.ProtocolVersion, ProtocolVersionV8, ProtocolVersionV9, ProtocolVersionV10)
	}
	if err := validateRelativeEntry(m.Entry); err != nil {
		return fmt.Errorf("plugin %q entry: %w", m.ID, err)
	}
	if !sha256Pattern.MatchString(strings.TrimSpace(m.SHA256)) {
		return fmt.Errorf("plugin %q has invalid sha256 digest (expected 64 hex chars)", m.ID)
	}
	if strings.ContainsRune(m.Description, '\x00') {
		return fmt.Errorf("plugin %q description contains null byte", m.ID)
	}
	seenCaps := make(map[string]struct{}, len(m.Capabilities))
	for _, c := range m.Capabilities {
		if _, ok := allowedCapabilities[c]; !ok {
			return fmt.Errorf("plugin %q requests disallowed capability %q", m.ID, c)
		}
		if _, dup := seenCaps[c]; dup {
			return fmt.Errorf("plugin %q lists duplicate capability %q", m.ID, c)
		}
		seenCaps[c] = struct{}{}
	}
	return nil
}

// ParseManifestJSON strictly decodes and validates a plugin.json payload.
func ParseManifestJSON(data []byte) (PluginManifest, error) {
	var m PluginManifest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return PluginManifest{}, fmt.Errorf("decode plugin manifest: %w", err)
	}
	if err := ensureEOF(dec); err != nil {
		return PluginManifest{}, fmt.Errorf("decode plugin manifest: %w", err)
	}
	m.SHA256 = strings.ToLower(strings.TrimSpace(m.SHA256))
	if err := ValidateManifest(m); err != nil {
		return PluginManifest{}, err
	}
	return m, nil
}

// ResolvePluginEntry verifies that manifest.Entry resolves to a non-UNC, non-symlink regular file
// strictly contained inside dir.
func ResolvePluginEntry(dir string, manifest PluginManifest) (string, error) {
	if err := ValidateManifest(manifest); err != nil {
		return "", err
	}
	baseCanon, err := validateLocalDir(dir)
	if err != nil {
		return "", fmt.Errorf("invalid plugin directory: %w", err)
	}
	candidate := filepath.Join(baseCanon, filepath.FromSlash(manifest.Entry))
	if isUNCOrDevicePath(candidate) {
		return "", fmt.Errorf("plugin entry path cannot be a network or device path")
	}
	info, err := os.Lstat(candidate)
	if err != nil {
		return "", fmt.Errorf("stat plugin entry: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("plugin entry cannot be a symlink")
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("plugin entry must be a regular file")
	}
	entryCanon, err := canonicalPath(candidate)
	if err != nil {
		return "", fmt.Errorf("resolve plugin entry: %w", err)
	}
	if !isWithinDir(baseCanon, entryCanon) {
		return "", fmt.Errorf("plugin entry escapes plugin directory")
	}
	return entryCanon, nil
}

// VerifyPluginBinarySHA256 streams the resolved plugin executable and checks its SHA-256 digest
// against manifest.SHA256 using constant-time comparison.
func VerifyPluginBinarySHA256(dir string, manifest PluginManifest) error {
	entryPath, err := ResolvePluginEntry(dir, manifest)
	if err != nil {
		return err
	}
	actual, err := fileSHA256(entryPath)
	if err != nil {
		return err
	}
	expected := strings.ToLower(strings.TrimSpace(manifest.SHA256))
	if subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) != 1 {
		return fmt.Errorf("plugin %q sha256 mismatch: expected %s, got %s", manifest.ID, expected, actual)
	}
	return nil
}

// LoadPluginManifest reads and validates plugin.json from dir without launching the binary.
func LoadPluginManifest(dir string) (DiscoveredPlugin, error) {
	baseCanon, err := validateLocalDir(dir)
	if err != nil {
		return DiscoveredPlugin{}, fmt.Errorf("invalid plugin directory: %w", err)
	}
	manifestPath := filepath.Join(baseCanon, ManifestFileName)
	info, err := os.Lstat(manifestPath)
	if err != nil {
		return DiscoveredPlugin{}, fmt.Errorf("stat %s: %w", ManifestFileName, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return DiscoveredPlugin{}, fmt.Errorf("%s must be a regular non-symlink file", ManifestFileName)
	}
	data, err := fsutil.ReadFileCapped(manifestPath, MaxManifestBytes)
	if err != nil {
		return DiscoveredPlugin{}, fmt.Errorf("read %s: %w", ManifestFileName, err)
	}
	manifest, err := ParseManifestJSON(data)
	if err != nil {
		return DiscoveredPlugin{}, err
	}
	entryPath, err := ResolvePluginEntry(baseCanon, manifest)
	if err != nil {
		return DiscoveredPlugin{}, err
	}
	return DiscoveredPlugin{
		Manifest:  manifest,
		Dir:       baseCanon,
		EntryPath: entryPath,
	}, nil
}

// DiscoverPlugins scans <baseDir>/plugins.d/<subdir>/plugin.json and returns validated plugin manifests.
// Directories without plugin.json or symlinked entries are skipped.
func DiscoverPlugins(baseDir string) ([]DiscoveredPlugin, error) {
	if strings.TrimSpace(baseDir) == "" {
		return []DiscoveredPlugin{}, nil
	}
	pluginsDir := filepath.Join(baseDir, PluginsDirName)
	entries, err := fsutil.ReadDirCapped(pluginsDir, MaxPluginDirs+1)
	if err != nil {
		if os.IsNotExist(err) {
			return []DiscoveredPlugin{}, nil
		}
		return nil, fmt.Errorf("read %s dir %s: %w", PluginsDirName, pluginsDir, err)
	}
	if len(entries) > MaxPluginDirs {
		return nil, fmt.Errorf("too many entries in %s (max %d)", pluginsDir, MaxPluginDirs)
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	out := make([]DiscoveredPlugin, 0, len(entries))
	seen := make(map[string]string, len(entries))
	for _, entry := range entries {
		subDir := filepath.Join(pluginsDir, entry.Name())
		info, err := os.Lstat(subDir)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			continue
		}
		if _, err := os.Lstat(filepath.Join(subDir, ManifestFileName)); os.IsNotExist(err) {
			continue
		}
		plugin, err := LoadPluginManifest(subDir)
		if err != nil {
			return nil, fmt.Errorf("plugin dir %s: %w", entry.Name(), err)
		}
		if prev, dup := seen[plugin.Manifest.ID]; dup {
			return nil, fmt.Errorf("duplicate plugin id %q in %s and %s", plugin.Manifest.ID, prev, entry.Name())
		}
		seen[plugin.Manifest.ID] = entry.Name()
		out = append(out, plugin)
	}
	return out, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open plugin entry: %w", err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("stat plugin entry: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("plugin entry must be a regular file")
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash plugin entry: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func validateRelativeEntry(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed != raw {
		return fmt.Errorf("path must be non-empty without surrounding whitespace")
	}
	if hasControlChars(trimmed) || isUNCOrDevicePath(trimmed) {
		return fmt.Errorf("invalid or network path %q", raw)
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, `\`) || filepath.IsAbs(trimmed) {
		return fmt.Errorf("path %q must be relative", raw)
	}
	if len(trimmed) >= 2 && trimmed[1] == ':' {
		return fmt.Errorf("path %q must not include a drive prefix", raw)
	}
	normalized := strings.ReplaceAll(trimmed, `\`, "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("path %q contains invalid segment %q", raw, seg)
		}
	}
	return nil
}

func validateLocalDir(dir string) (string, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" || hasControlChars(trimmed) || isUNCOrDevicePath(trimmed) {
		return "", fmt.Errorf("invalid or network directory path")
	}
	clean := filepath.Clean(trimmed)
	info, err := os.Lstat(clean)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("directory cannot be a symlink")
	}
	if !info.IsDir() {
		return "", fmt.Errorf("path is not a directory")
	}
	return canonicalPath(clean)
}

func canonicalPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	return filepath.Clean(resolved), nil
}

func isWithinDir(base, target string) bool {
	b := filepath.Clean(base)
	t := filepath.Clean(target)
	if runtime.GOOS == "windows" {
		b = strings.ToLower(b)
		t = strings.ToLower(t)
	}
	rel, err := filepath.Rel(b, t)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func isUNCOrDevicePath(p string) bool {
	return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, `//`)
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func isSafeVersion(v string) bool {
	return versionPattern.MatchString(strings.TrimSpace(v))
}
