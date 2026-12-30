package main

import (
	"crypto"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
)

// manifestSchemaVersion matches Wails v3.1.0 pkg/updater/providers/endpoint.
const manifestSchemaVersion = 1

type updateManifest struct {
	SchemaVersion int               `json:"schemaVersion"`
	Version       string            `json:"version"`
	Channel       string            `json:"channel,omitempty"`
	Name          string            `json:"name,omitempty"`
	Notes         string            `json:"notes,omitempty"`
	PublishedAt   string            `json:"publishedAt"`
	Artifacts     []manifestObject  `json:"artifacts"`
	Metadata      *manifestMetadata `json:"metadata,omitempty"`
}

type manifestMetadata struct {
	CoUpdate []coUpdatePair `json:"coUpdate,omitempty"`
}

type coUpdatePair struct {
	Platform string         `json:"platform"`
	Arch     string         `json:"arch"`
	App      manifestObject `json:"app"`
	Daemon   manifestObject `json:"daemon"`
}

type manifestObject struct {
	URL           string `json:"url"`
	Platform      string `json:"platform,omitempty"`
	Arch          string `json:"arch,omitempty"`
	Filename      string `json:"filename,omitempty"`
	Filetype      string `json:"filetype,omitempty"`
	Size          int64  `json:"size,omitempty"`
	DigestAlgo    string `json:"digestAlgo,omitempty"`
	Digest        string `json:"digest,omitempty"`
	SignatureAlgo string `json:"signatureAlgo,omitempty"`
	Signature     string `json:"signature,omitempty"`
	SHA256        string `json:"sha256,omitempty"`
}

var (
	semverRe = regexp.MustCompile(`^v?\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)
	sha256Re = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

	platformPatterns = []struct {
		goos string
		re   *regexp.Regexp
	}{
		{"darwin", regexp.MustCompile(`(?:^|[^a-z0-9])(?:darwin|macos|osx|mac)(?:[^a-z0-9]|$)`)},
		{"windows", regexp.MustCompile(`(?:^|[^a-z0-9])(?:windows|win64|win32|win)(?:[^a-z0-9]|$)`)},
		{"linux", regexp.MustCompile(`(?:^|[^a-z0-9])(?:linux64|linux32|linux)(?:[^a-z0-9]|$)`)},
	}

	archPatterns = []struct {
		goarch string
		re     *regexp.Regexp
	}{
		{"amd64", regexp.MustCompile(`(?:^|[^a-z0-9])(?:amd64|x86_64|x64)(?:[^a-z0-9]|$)`)},
		{"arm64", regexp.MustCompile(`(?:^|[^a-z0-9])(?:arm64|aarch64)(?:[^a-z0-9]|$)`)},
		{"386", regexp.MustCompile(`(?:^|[^a-z0-9])(?:i386|386|x86|ia32)(?:[^a-z0-9]|$)`)},
	}

	platformExts = map[string]string{
		".exe": "windows", ".msi": "windows", ".msix": "windows",
		".dmg": "darwin", ".pkg": "darwin",
		".appimage": "linux", ".deb": "linux", ".rpm": "linux",
	}
)

func main() {
	var (
		version    = flag.String("version", "", "Release version (e.g. 1.3.0 or v1.3.0)")
		channel    = flag.String("channel", "stable", "Release channel (stable or prerelease)")
		name       = flag.String("name", "", "Optional release title")
		urlPrefix  = flag.String("url-prefix", "", "Base URL prepended to artifact filenames")
		outPath    = flag.String("out", "manifest.json", "Output manifest path")
		keyEnv     = flag.String("key-env", "DEV0_UPDATER_PRIVKEY", "Environment variable containing the Ed25519 private key (PEM or base64)")
		keyFile    = flag.String("key-file", "", "Optional path to Ed25519 private key file (overrides -key-env)")
		pubKeyEnv  = flag.String("pubkey-env", "DEV0_UPDATER_PUBKEY", "Environment variable containing the Ed25519 public key (PEM or base64)")
		pubKeyFile = flag.String("pubkey-file", "", "Optional path to Ed25519 public key file (overrides -pubkey-env)")
		verifyMode = flag.Bool("verify", false, "Verify an existing manifest against local files and public key")
		manifestIn = flag.String("manifest", "manifest.json", "Manifest path to verify when -verify is set")
		dir        = flag.String("dir", ".", "Directory containing artifact files when -verify is set")
	)
	flag.Parse()

	if *verifyMode {
		pubRaw, err := loadSecretInput(*pubKeyFile, *pubKeyEnv, "public key")
		if err != nil {
			fatalf("%v", err)
		}
		pub, err := parsePublicKey(pubRaw)
		if err != nil {
			fatalf("%v", err)
		}
		if err := verifyManifestFile(*manifestIn, *dir, pub); err != nil {
			fatalf("verify failed: %v", err)
		}
		fmt.Printf("Verified %s against %s\n", *manifestIn, *dir)
		return
	}

	ver := strings.TrimSpace(*version)
	if !semverRe.MatchString(ver) {
		fatalf("invalid -version %q (expected semver like 1.3.0)", ver)
	}
	ver = strings.TrimPrefix(ver, "v")

	args := flag.Args()
	if len(args) == 0 {
		fatalf("expected at least one artifact file or directory")
	}
	files, err := collectArtifacts(args, *outPath)
	if err != nil {
		fatalf("collect artifacts: %v", err)
	}
	if len(files) == 0 {
		fatalf("no signable artifact files found")
	}

	privRaw, err := loadSecretInput(*keyFile, *keyEnv, "private key")
	if err != nil {
		fatalf("%v", err)
	}
	priv, err := parsePrivateKey(privRaw)
	if err != nil {
		fatalf("%v", err)
	}

	m, err := buildManifest(ver, *channel, *name, *urlPrefix, files, priv)
	if err != nil {
		fatalf("build manifest: %v", err)
	}

	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		fatalf("marshal manifest: %v", err)
	}
	data = append(data, '\n')
	if err := writeFileAtomic(*outPath, data, 0o644); err != nil {
		fatalf("write manifest: %v", err)
	}
	fmt.Printf("Wrote signed manifest %s (%d artifact(s), version %s)\n", *outPath, len(m.Artifacts), m.Version)
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "sign-update: "+format+"\n", args...)
	os.Exit(1)
}

func loadSecretInput(filePath, envName, label string) ([]byte, error) {
	if strings.TrimSpace(filePath) != "" {
		b, err := os.ReadFile(filePath)
		if err != nil {
			return nil, fmt.Errorf("read %s file %s: %w", label, filePath, err)
		}
		return b, nil
	}
	if strings.TrimSpace(envName) == "" {
		return nil, fmt.Errorf("no %s file or env var specified", label)
	}
	val := strings.TrimSpace(os.Getenv(envName))
	if val == "" {
		return nil, fmt.Errorf("environment variable %s is empty", envName)
	}
	return []byte(val), nil
}

// parsePrivateKey accepts PKCS#8 PEM (from `wails3 updater genkey`), or base64
// encoding of either a raw 64-byte Ed25519 private key or a 32-byte seed.
func parsePrivateKey(raw []byte) (ed25519.PrivateKey, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, errors.New("empty Ed25519 private key")
	}
	if block, _ := pem.Decode([]byte(trimmed)); block != nil {
		keyAny, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse PKCS#8 private key: %w", err)
		}
		priv, ok := keyAny.(ed25519.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("private key is %T, expected Ed25519", keyAny)
		}
		return priv, nil
	}
	b, err := decodeBase64(trimmed)
	if err != nil {
		return nil, fmt.Errorf("decode base64 private key: %w", err)
	}
	switch len(b) {
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(b), nil
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(b), nil
	default:
		if keyAny, perr := x509.ParsePKCS8PrivateKey(b); perr == nil {
			if priv, ok := keyAny.(ed25519.PrivateKey); ok {
				return priv, nil
			}
			return nil, fmt.Errorf("private key is %T, expected Ed25519", keyAny)
		}
		return nil, fmt.Errorf("invalid Ed25519 private key length %d (expected 32, 64, or PKCS#8 DER/PEM)", len(b))
	}
}

// parsePublicKey accepts raw 32-byte Ed25519 key, PKIX PEM/DER, or base64 of
// either form, matching Wails v3.1.0 parseEd25519Public.
func parsePublicKey(raw []byte) (ed25519.PublicKey, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, errors.New("empty Ed25519 public key")
	}
	if block, _ := pem.Decode([]byte(trimmed)); block != nil {
		return parsePKIXEd25519Public(block.Bytes)
	}
	candidate := raw
	if b, err := decodeBase64(trimmed); err == nil {
		candidate = b
	}
	if len(candidate) == ed25519.PublicKeySize {
		return ed25519.PublicKey(candidate), nil
	}
	if block, _ := pem.Decode(candidate); block != nil {
		return parsePKIXEd25519Public(block.Bytes)
	}
	return parsePKIXEd25519Public(candidate)
}

func parsePKIXEd25519Public(der []byte) (ed25519.PublicKey, error) {
	pubAny, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, fmt.Errorf("parse Ed25519 public key: %w", err)
	}
	pub, ok := pubAny.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("public key is %T, expected Ed25519", pubAny)
	}
	return pub, nil
}

func decodeBase64(s string) ([]byte, error) {
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}

func buildManifest(version, channel, name, urlPrefix string, files []string, priv ed25519.PrivateKey) (*updateManifest, error) {
	if priv == nil {
		return nil, errors.New("private key is required")
	}
	m := &updateManifest{
		SchemaVersion: manifestSchemaVersion,
		Version:       version,
		Channel:       strings.TrimSpace(channel),
		Name:          strings.TrimSpace(name),
		PublishedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	for _, path := range files {
		obj, err := signFile(path, urlPrefix, priv)
		if err != nil {
			return nil, err
		}
		m.Artifacts = append(m.Artifacts, obj)
	}
	return m, nil
}

// signFile computes SHA-512 and signs the digest using Ed25519ph, matching
// Wails v3.1.0 pkg/updater (ed25519phVerifier) and `wails3 updater sign`.
func signFile(path, urlPrefix string, priv ed25519.PrivateKey) (manifestObject, error) {
	digest, size, err := sha512File(path)
	if err != nil {
		return manifestObject{}, err
	}
	sig, err := priv.Sign(nil, digest, &ed25519.Options{Hash: crypto.SHA512})
	if err != nil {
		return manifestObject{}, fmt.Errorf("sign %s: %w", path, err)
	}
	filename := filepath.Base(path)
	lowerName := strings.ToLower(filename)
	ext := strings.TrimPrefix(filepath.Ext(lowerName), ".")
	if strings.HasSuffix(lowerName, ".tar.gz") {
		ext = "tar.gz"
	}
	return manifestObject{
		URL:           joinURL(urlPrefix, filename),
		Platform:      inferPlatform(filename),
		Arch:          inferArch(filename),
		Filename:      filename,
		Filetype:      ext,
		Size:          size,
		DigestAlgo:    "sha512",
		Digest:        base64.StdEncoding.EncodeToString(digest),
		SignatureAlgo: "ed25519ph",
		Signature:     base64.StdEncoding.EncodeToString(sig),
	}, nil
}

func verifyManifestFile(manifestPath, dir string, pub ed25519.PublicKey) error {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}
	var m updateManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("decode manifest: %w", err)
	}
	return verifyManifest(&m, dir, pub)
}

func verifyManifest(m *updateManifest, dir string, pub ed25519.PublicKey) error {
	if m == nil {
		return errors.New("manifest is nil")
	}
	if m.SchemaVersion != manifestSchemaVersion {
		return fmt.Errorf("unsupported schemaVersion %d", m.SchemaVersion)
	}
	if len(m.Artifacts) == 0 {
		return errors.New("manifest contains no artifacts")
	}
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("invalid Ed25519 public key")
	}
	for _, a := range m.Artifacts {
		if err := verifyArtifactObject(a, dir, pub); err != nil {
			return err
		}
	}
	if m.Metadata != nil && len(m.Metadata.CoUpdate) > 0 {
		if err := verifyCoUpdateEntries(m, dir, pub); err != nil {
			return err
		}
	}
	return nil
}

func verifyArtifactObject(a manifestObject, dir string, pub ed25519.PublicKey) error {
	name := a.Filename
	if name == "" {
		name = filenameFromURL(a.URL)
	}
	if name == "" || filepath.Base(name) != name || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("invalid artifact filename %q", name)
	}
	if a.DigestAlgo != "sha512" {
		return fmt.Errorf("%s: unsupported digestAlgo %q (expected sha512)", name, a.DigestAlgo)
	}
	if a.SignatureAlgo != "ed25519ph" {
		return fmt.Errorf("%s: unsupported signatureAlgo %q (expected ed25519ph)", name, a.SignatureAlgo)
	}
	wantDigest, err := decodeBase64(a.Digest)
	if err != nil {
		return fmt.Errorf("%s: invalid base64 digest: %w", name, err)
	}
	sig, err := decodeBase64(a.Signature)
	if err != nil {
		return fmt.Errorf("%s: invalid base64 signature: %w", name, err)
	}
	path := filepath.Join(dir, name)
	gotDigest, gotSHA256, size, err := hashFile(path)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if a.Size > 0 && size != a.Size {
		return fmt.Errorf("%s: size mismatch (got %d, want %d)", name, size, a.Size)
	}
	if subtle.ConstantTimeCompare(gotDigest, wantDigest) != 1 {
		return fmt.Errorf("%s: sha512 digest mismatch", name)
	}
	if err := ed25519.VerifyWithOptions(pub, gotDigest, sig, &ed25519.Options{Hash: crypto.SHA512}); err != nil {
		return fmt.Errorf("%s: ed25519ph signature verification failed: %w", name, err)
	}
	if a.SHA256 != "" {
		wantSHA256 := strings.ToLower(strings.TrimSpace(a.SHA256))
		if !sha256Re.MatchString(wantSHA256) {
			return fmt.Errorf("%s: invalid sha256 digest format", name)
		}
		if subtle.ConstantTimeCompare([]byte(gotSHA256), []byte(wantSHA256)) != 1 {
			return fmt.Errorf("%s: sha256 digest mismatch (got %s, want %s)", name, gotSHA256, wantSHA256)
		}
	}
	return nil
}

func verifyCoUpdateEntries(m *updateManifest, dir string, pub ed25519.PublicKey) error {
	appByKey := make(map[string]manifestObject, len(m.Artifacts))
	for _, a := range m.Artifacts {
		appByKey[a.Platform+"/"+a.Arch] = a
	}
	seen := make(map[string]bool, len(m.Metadata.CoUpdate))
	for _, pair := range m.Metadata.CoUpdate {
		if strings.TrimSpace(pair.Platform) == "" || strings.TrimSpace(pair.Arch) == "" {
			return errors.New("coUpdate pair missing platform or arch")
		}
		key := pair.Platform + "/" + pair.Arch
		if seen[key] {
			return fmt.Errorf("duplicate coUpdate pair for %s", key)
		}
		seen[key] = true
		if pair.App.Platform != pair.Platform || pair.App.Arch != pair.Arch {
			return fmt.Errorf("coUpdate %s: app platform/arch (%s/%s) mismatch", key, pair.App.Platform, pair.App.Arch)
		}
		if pair.Daemon.Platform != pair.Platform || pair.Daemon.Arch != pair.Arch {
			return fmt.Errorf("coUpdate %s: daemon platform/arch (%s/%s) mismatch", key, pair.Daemon.Platform, pair.Daemon.Arch)
		}
		if !sha256Re.MatchString(strings.TrimSpace(pair.App.SHA256)) {
			return fmt.Errorf("coUpdate %s: app missing valid 64-hex sha256 digest", key)
		}
		if !sha256Re.MatchString(strings.TrimSpace(pair.Daemon.SHA256)) {
			return fmt.Errorf("coUpdate %s: daemon missing valid 64-hex sha256 digest", key)
		}
		top, ok := appByKey[key]
		if !ok {
			return fmt.Errorf("coUpdate %s: no matching top-level app artifact", key)
		}
		if pair.App.Filename != top.Filename || pair.App.URL != top.URL || pair.App.Size != top.Size ||
			pair.App.DigestAlgo != top.DigestAlgo || pair.App.Digest != top.Digest ||
			pair.App.SignatureAlgo != top.SignatureAlgo || pair.App.Signature != top.Signature {
			return fmt.Errorf("coUpdate %s: app entry does not match top-level artifact", key)
		}
		if err := verifyArtifactObject(pair.App, dir, pub); err != nil {
			return fmt.Errorf("coUpdate %s app: %w", key, err)
		}
		if err := verifyArtifactObject(pair.Daemon, dir, pub); err != nil {
			return fmt.Errorf("coUpdate %s daemon: %w", key, err)
		}
	}
	return nil
}

func hashFile(path string) ([]byte, string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", 0, err
	}
	defer f.Close()
	h512 := sha512.New()
	h256 := sha256.New()
	n, err := io.Copy(io.MultiWriter(h512, h256), f)
	if err != nil {
		return nil, "", 0, err
	}
	return h512.Sum(nil), hex.EncodeToString(h256.Sum(nil)), n, nil
}

func sha512File(path string) ([]byte, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	h := sha512.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return nil, 0, err
	}
	return h.Sum(nil), n, nil
}

func collectArtifacts(args []string, outPath string) ([]string, error) {
	outAbs, _ := filepath.Abs(outPath)
	var files []string
	for _, arg := range args {
		info, err := os.Stat(arg)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			if shouldSkipArtifact(arg, outAbs) {
				continue
			}
			files = append(files, arg)
			continue
		}
		entries, err := os.ReadDir(arg)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			p := filepath.Join(arg, e.Name())
			if shouldSkipArtifact(p, outAbs) {
				continue
			}
			files = append(files, p)
		}
	}
	return files, nil
}

func shouldSkipArtifact(path, outAbs string) bool {
	if outAbs != "" {
		if abs, err := filepath.Abs(path); err == nil && abs == outAbs {
			return true
		}
	}
	lower := strings.ToLower(filepath.Base(path))
	if strings.HasPrefix(lower, ".") {
		return true
	}
	if strings.Contains(lower, "-installer.") || strings.Contains(lower, "_installer.") || lower == "installer.exe" {
		return true
	}
	for _, ext := range []string{".json", ".key", ".pub", ".pem", ".sig", ".asc", ".txt", ".md"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func joinURL(prefix, filename string) string {
	p := strings.TrimSpace(prefix)
	if p == "" {
		return filename
	}
	return strings.TrimRight(p, "/") + "/" + filename
}

func filenameFromURL(u string) string {
	if i := strings.LastIndex(u, "/"); i >= 0 && i+1 < len(u) {
		name := u[i+1:]
		if j := strings.Index(name, "?"); j >= 0 {
			name = name[:j]
		}
		return name
	}
	return u
}

func inferPlatform(filename string) string {
	lower := strings.ToLower(filename)
	for _, p := range platformPatterns {
		if p.re.MatchString(lower) {
			return p.goos
		}
	}
	if goos, ok := platformExts[strings.ToLower(filepath.Ext(filename))]; ok {
		return goos
	}
	return ""
}

func inferArch(filename string) string {
	lower := strings.ToLower(filename)
	for _, a := range archPatterns {
		if a.re.MatchString(lower) {
			return a.goarch
		}
	}
	return ""
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return fsutil.WriteAtomicTemp(dir, ".sign-update-*.tmp", path, data, mode)
}
