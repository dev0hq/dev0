package app

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

// CoUpdateArtifact describes one signed binary entry inside manifest.json metadata.coUpdate.
type CoUpdateArtifact struct {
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

// CoUpdatePair links the signed dev0 and dev0d artifacts for a single OS/arch target.
type CoUpdatePair struct {
	Platform string           `json:"platform"`
	Arch     string           `json:"arch"`
	App      CoUpdateArtifact `json:"app"`
	Daemon   CoUpdateArtifact `json:"daemon"`
}

type stagedCoUpdateState struct {
	Version              string
	AppStagedPath        string
	DaemonStagedPath     string
	StagingDir           string
	AppExpectedSHA256    string
	DaemonExpectedSHA256 string
}

func (s *stagedCoUpdateState) cleanup() {
	if s != nil && strings.TrimSpace(s.StagingDir) != "" {
		_ = os.RemoveAll(s.StagingDir)
	}
}

func (a *App) setPendingUpdateRelease(rel *updater.Release) {
	st := a.updaterRuntime()
	updaterStateMu.Lock()
	var old *stagedCoUpdateState
	if rel == nil || (st.pendingRelease != nil && st.pendingRelease.Version != rel.Version) {
		old = st.stagedCoUpdate
		st.stagedCoUpdate = nil
		st.coUpdateFailed = false
	}
	if rel == nil {
		st.pendingRelease = nil
	} else {
		cp := *rel
		st.pendingRelease = &cp
	}
	updaterStateMu.Unlock()
	old.cleanup()
}

func (a *App) pendingUpdateRelease() *updater.Release {
	updaterStateMu.Lock()
	defer updaterStateMu.Unlock()
	if a == nil {
		return nil
	}
	st, ok := updaterStateMap[a]
	if !ok || st.pendingRelease == nil {
		return nil
	}
	cp := *st.pendingRelease
	return &cp
}

func (a *App) setStagedCoUpdate(staged *stagedCoUpdateState) {
	st := a.updaterRuntime()
	updaterStateMu.Lock()
	old := st.stagedCoUpdate
	st.stagedCoUpdate = staged
	updaterStateMu.Unlock()
	if old != staged {
		old.cleanup()
	}
}

func (a *App) getStagedCoUpdate() *stagedCoUpdateState {
	updaterStateMu.Lock()
	defer updaterStateMu.Unlock()
	if a == nil {
		return nil
	}
	st, ok := updaterStateMap[a]
	if !ok || st.stagedCoUpdate == nil {
		return nil
	}
	cp := *st.stagedCoUpdate
	return &cp
}

func (a *App) clearStagedCoUpdate() {
	a.setStagedCoUpdate(nil)
}

func (a *App) setCoUpdateFailed(failed bool) {
	st := a.updaterRuntime()
	updaterStateMu.Lock()
	st.coUpdateFailed = failed
	updaterStateMu.Unlock()
}

func (a *App) isCoUpdateFailed() bool {
	updaterStateMu.Lock()
	defer updaterStateMu.Unlock()
	if a == nil {
		return false
	}
	st, ok := updaterStateMap[a]
	return ok && st.coUpdateFailed
}

func coUpdatePlatformMatches(published, want string) bool {
	p := strings.ToLower(strings.TrimSpace(published))
	w := strings.ToLower(strings.TrimSpace(want))
	if p == w {
		return true
	}
	switch w {
	case "darwin":
		return p == "macos" || p == "mac" || p == "osx"
	case "windows":
		return p == "win" || p == "win32" || p == "win64"
	}
	return false
}

func coUpdateArchMatches(published, want string) bool {
	p := strings.ToLower(strings.TrimSpace(published))
	w := strings.ToLower(strings.TrimSpace(want))
	if p == w {
		return true
	}
	switch w {
	case "amd64":
		return p == "x86_64" || p == "x64"
	case "arm64":
		return p == "aarch64"
	case "386":
		return p == "i386" || p == "x86" || p == "ia32"
	}
	return false
}

func isSafeCoUpdateFilename(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return filepath.Base(name) == name
}

func isCoUpdateArchiveFilename(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	return strings.HasSuffix(low, ".tar.gz") || strings.HasSuffix(low, ".tgz") || strings.HasSuffix(low, ".zip")
}

func isCoUpdateTarGzFilename(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	return strings.HasSuffix(low, ".tar.gz") || strings.HasSuffix(low, ".tgz")
}

func decodeCoUpdateBase64(s string) ([]byte, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil, errors.New("empty base64 value")
	}
	if b, err := base64.StdEncoding.DecodeString(trimmed); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(trimmed)
}

func validateCoUpdatePair(pair *CoUpdatePair, allowAnyURL bool) error {
	if pair == nil {
		return errors.New("co-update pair is nil")
	}
	if !isSafeCoUpdateFilename(pair.App.Filename) {
		return fmt.Errorf("co-update app filename %q is invalid", pair.App.Filename)
	}
	if !isSafeCoUpdateFilename(pair.Daemon.Filename) {
		return fmt.Errorf("co-update daemon filename %q is invalid", pair.Daemon.Filename)
	}
	if strings.TrimSpace(pair.Daemon.URL) == "" {
		return errors.New("co-update daemon artifact URL is missing")
	}
	if !allowAnyURL && !isAllowedUpdaterAssetURL(pair.Daemon.URL) {
		return fmt.Errorf("co-update daemon artifact URL host not allowed: %q", pair.Daemon.URL)
	}
	if !strings.EqualFold(pair.Daemon.DigestAlgo, "sha512") {
		return fmt.Errorf("co-update daemon digestAlgo %q is unsupported (expected sha512)", pair.Daemon.DigestAlgo)
	}
	if !strings.EqualFold(pair.Daemon.SignatureAlgo, "ed25519ph") {
		return fmt.Errorf("co-update daemon signatureAlgo %q is unsupported (expected ed25519ph)", pair.Daemon.SignatureAlgo)
	}
	if _, err := decodeCoUpdateBase64(pair.Daemon.Digest); err != nil {
		return fmt.Errorf("co-update daemon digest is invalid base64: %w", err)
	}
	if _, err := decodeCoUpdateBase64(pair.Daemon.Signature); err != nil {
		return fmt.Errorf("co-update daemon signature is invalid base64: %w", err)
	}
	if !coUpdateSHA256Re.MatchString(strings.TrimSpace(pair.Daemon.SHA256)) {
		return errors.New("co-update daemon entry requires a valid 64-hex sha256 digest")
	}
	if appSHA := strings.TrimSpace(pair.App.SHA256); appSHA != "" && !coUpdateSHA256Re.MatchString(appSHA) {
		return errors.New("co-update app entry has invalid sha256 digest")
	}
	return nil
}

// selectCoUpdatePair extracts and validates the metadata.coUpdate entry matching goos/goarch.
// Returns (nil, false, nil) when metadata contains no coUpdate section or no entry for goos/goarch,
// allowing safe fallback to single-binary app updates on older releases.
func selectCoUpdatePair(metadata map[string]any, goos, goarch string, allowAnyURL bool) (*CoUpdatePair, bool, error) {
	if len(metadata) == 0 {
		return nil, false, nil
	}
	rawVal, ok := metadata["coUpdate"]
	if !ok || rawVal == nil {
		return nil, false, nil
	}
	rawJSON, err := json.Marshal(rawVal)
	if err != nil {
		return nil, true, fmt.Errorf("encode metadata.coUpdate: %w", err)
	}
	var pairs []CoUpdatePair
	if err := json.Unmarshal(rawJSON, &pairs); err != nil {
		return nil, true, fmt.Errorf("decode metadata.coUpdate: %w", err)
	}
	if len(pairs) == 0 {
		return nil, false, nil
	}
	for i := range pairs {
		p := &pairs[i]
		if !coUpdatePlatformMatches(p.Platform, goos) || !coUpdateArchMatches(p.Arch, goarch) {
			continue
		}
		if err := validateCoUpdatePair(p, allowAnyURL); err != nil {
			return nil, true, err
		}
		return p, true, nil
	}
	return nil, false, nil
}

func verifyFileSHA256(path, expectedHex string) error {
	want := strings.ToLower(strings.TrimSpace(expectedHex))
	if !coUpdateSHA256Re.MatchString(want) {
		return fmt.Errorf("invalid expected SHA-256 digest %q", expectedHex)
	}
	dir := filepath.Dir(path)
	name := filepath.Base(path)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("open root %s: %w", dir, err)
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(name)
	if err != nil {
		return fmt.Errorf("open %s: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, maxCoUpdateBinaryBytes+1)); err != nil {
		return fmt.Errorf("hash %s: %w", name, err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		return fmt.Errorf("SHA-256 mismatch for %s: got %s, want %s", name, got, want)
	}
	return nil
}

func downloadAndVerifyCoUpdateDaemon(
	ctx context.Context,
	pair *CoUpdatePair,
	pubKey []byte,
	client *http.Client,
	allowAnyURL bool,
) (stagedPath string, binarySHA256 string, stagingDir string, err error) {
	if len(pubKey) != ed25519.PublicKeySize {
		return "", "", "", errors.New("co-update daemon verification requires a 32-byte Ed25519 public key")
	}
	if err := validateCoUpdatePair(pair, allowAnyURL); err != nil {
		return "", "", "", err
	}
	wantDigest, err := decodeCoUpdateBase64(pair.Daemon.Digest)
	if err != nil {
		return "", "", "", fmt.Errorf("co-update daemon digest: %w", err)
	}
	wantSig, err := decodeCoUpdateBase64(pair.Daemon.Signature)
	if err != nil {
		return "", "", "", fmt.Errorf("co-update daemon signature: %w", err)
	}
	wantSHA256 := strings.ToLower(strings.TrimSpace(pair.Daemon.SHA256))

	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pair.Daemon.URL, nil)
	if err != nil {
		return "", "", "", fmt.Errorf("build co-update daemon request: %w", err)
	}
	req.Header.Set("Accept", "application/octet-stream")
	req.Header.Set("User-Agent", "dev0-desktop")

	resp, err := client.Do(req)
	if err != nil {
		return "", "", "", fmt.Errorf("download co-update daemon: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", "", fmt.Errorf("download co-update daemon: HTTP %d", resp.StatusCode)
	}

	dir, err := os.MkdirTemp("", "dev0-coupdate-*")
	if err != nil {
		return "", "", "", fmt.Errorf("create co-update staging dir: %w", err)
	}
	cleanupDir := true
	defer func() {
		if cleanupDir {
			_ = os.RemoveAll(dir)
		}
	}()

	tmp, err := os.CreateTemp(dir, ".daemon-dl-*.tmp")
	if err != nil {
		return "", "", "", fmt.Errorf("create co-update daemon temp file: %w", err)
	}
	tmpPath := tmp.Name()
	h512 := sha512.New()
	h256 := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tmp, h512, h256), io.LimitReader(resp.Body, maxCoUpdateBinaryBytes+1))
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if copyErr != nil {
		return "", "", "", fmt.Errorf("write co-update daemon: %w", copyErr)
	}
	if syncErr != nil {
		return "", "", "", fmt.Errorf("sync co-update daemon: %w", syncErr)
	}
	if closeErr != nil {
		return "", "", "", fmt.Errorf("close co-update daemon: %w", closeErr)
	}
	if written > maxCoUpdateBinaryBytes {
		return "", "", "", fmt.Errorf("co-update daemon exceeds max size (%d bytes)", maxCoUpdateBinaryBytes)
	}
	if pair.Daemon.Size > 0 && written != pair.Daemon.Size {
		return "", "", "", fmt.Errorf("co-update daemon size mismatch: got %d, want %d", written, pair.Daemon.Size)
	}

	gotDigest := h512.Sum(nil)
	if subtle.ConstantTimeCompare(gotDigest, wantDigest) != 1 {
		return "", "", "", fmt.Errorf("co-update daemon SHA-512 digest mismatch for %s", pair.Daemon.Filename)
	}
	if err := ed25519.VerifyWithOptions(ed25519.PublicKey(pubKey), gotDigest, wantSig, &ed25519.Options{Hash: crypto.SHA512}); err != nil {
		return "", "", "", fmt.Errorf("co-update daemon Ed25519ph signature verification failed for %s: %w", pair.Daemon.Filename, err)
	}
	gotSHA256 := hex.EncodeToString(h256.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(gotSHA256), []byte(wantSHA256)) != 1 {
		return "", "", "", fmt.Errorf("co-update daemon SHA-256 mismatch for %s: got %s, want %s", pair.Daemon.Filename, gotSHA256, wantSHA256)
	}

	if isCoUpdateTarGzFilename(pair.Daemon.Filename) {
		outName := daemonBinaryName(pair.Platform)
		outPath, binSum, extErr := extractDaemonFromTarGz(tmpPath, dir, outName)
		_ = os.Remove(tmpPath)
		if extErr != nil {
			return "", "", "", extErr
		}
		cleanupDir = false
		return outPath, binSum, dir, nil
	}

	finalPath := filepath.Join(dir, pair.Daemon.Filename)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return "", "", "", fmt.Errorf("finalize co-update daemon file: %w", err)
	}
	cleanupDir = false
	return finalPath, gotSHA256, dir, nil
}

func daemonBinaryName(goos string) string {
	if strings.EqualFold(strings.TrimSpace(goos), "windows") {
		return "dev0d.exe"
	}
	return "dev0d"
}

func extractDaemonFromTarGz(archivePath, outDir, binaryName string) (string, string, error) {
	root, err := os.OpenRoot(outDir)
	if err != nil {
		return "", "", fmt.Errorf("open archive root: %w", err)
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(filepath.Base(archivePath))
	if err != nil {
		return "", "", fmt.Errorf("open verified daemon archive: %w", err)
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", "", fmt.Errorf("open daemon gzip stream: %w", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	var data []byte
	found := false
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", "", fmt.Errorf("read daemon tar stream: %w", err)
		}
		clean := strings.TrimPrefix(strings.ReplaceAll(hdr.Name, "\\", "/"), "./")
		if clean == "" || strings.HasPrefix(clean, "/") || strings.Contains(clean, "..") {
			return "", "", fmt.Errorf("unsafe path %q in daemon archive", hdr.Name)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if filepath.Base(clean) != binaryName {
			continue
		}
		if found {
			return "", "", fmt.Errorf("multiple %s entries found in daemon archive", binaryName)
		}
		b, err := io.ReadAll(io.LimitReader(tr, maxCoUpdateBinaryBytes+1))
		if err != nil {
			return "", "", fmt.Errorf("extract %s from daemon archive: %w", binaryName, err)
		}
		if int64(len(b)) > maxCoUpdateBinaryBytes {
			return "", "", fmt.Errorf("extracted %s exceeds max size (%d bytes)", binaryName, maxCoUpdateBinaryBytes)
		}
		data = b
		found = true
	}
	if !found {
		return "", "", fmt.Errorf("daemon archive does not contain %s", binaryName)
	}
	target := filepath.Join(outDir, binaryName)
	if err := fsutil.WriteAtomicTemp(outDir, ".dev0d-extract-*.tmp", target, data, 0o755); err != nil {
		return "", "", fmt.Errorf("write extracted %s: %w", binaryName, err)
	}
	sum := sha256.Sum256(data)
	return target, hex.EncodeToString(sum[:]), nil
}

func resolveCoUpdateTargets(appExe string) (string, string, error) {
	cleanApp, err := validateCoUpdatePath("app target", appExe, true)
	if err != nil {
		return "", "", err
	}
	daemonName := daemonBinaryName(runtime.GOOS)
	return cleanApp, filepath.Join(filepath.Dir(cleanApp), daemonName), nil
}

func (a *App) stageCoUpdateForPending(ctx context.Context, appStagedPath string, client *http.Client, allowAnyURL bool) error {
	a.clearStagedCoUpdate()
	rel := a.pendingUpdateRelease()
	if rel == nil {
		return nil
	}
	pair, found, err := selectCoUpdatePair(rel.Metadata, runtime.GOOS, runtime.GOARCH, allowAnyURL)
	if err != nil {
		return err
	}
	if !found {
		if a.logBuf != nil {
			a.log("updater", "info", fmt.Sprintf("no coUpdate entry for %s/%s; using app-only update", runtime.GOOS, runtime.GOARCH))
		}
		return nil
	}
	pubKey, keyErr := decodeUpdaterPublicKey(UpdaterPublicKeyBase64)
	if keyErr != nil {
		return fmt.Errorf("invalid embedded updater public key: %w", keyErr)
	}
	if len(pubKey) == 0 {
		if a.logBuf != nil {
			a.log("updater", "warn", "skipping co-update staging on unsigned build")
		}
		return nil
	}
	appExpectedSHA := ""
	if !isCoUpdateArchiveFilename(pair.App.Filename) && strings.TrimSpace(pair.App.SHA256) != "" {
		appExpectedSHA = strings.ToLower(strings.TrimSpace(pair.App.SHA256))
		if strings.TrimSpace(appStagedPath) != "" {
			if err := verifyFileSHA256(appStagedPath, appExpectedSHA); err != nil {
				return fmt.Errorf("co-update app artifact verification failed: %w", err)
			}
		}
	}
	daemonStaged, daemonSHA, stageDir, err := downloadAndVerifyCoUpdateDaemon(ctx, pair, pubKey, client, allowAnyURL)
	if err != nil {
		return err
	}
	st := &stagedCoUpdateState{
		Version:              rel.Version,
		AppStagedPath:        appStagedPath,
		DaemonStagedPath:     daemonStaged,
		StagingDir:           stageDir,
		AppExpectedSHA256:    appExpectedSHA,
		DaemonExpectedSHA256: daemonSHA,
	}
	a.setStagedCoUpdate(st)
	if a.logBuf != nil {
		a.log("updater", "ok", fmt.Sprintf("verified paired dev0 + dev0d %s co-update", rel.Version))
	}
	return nil
}

func (a *App) applyStagedCoUpdateOrFallback(
	ctx context.Context,
	appExe string,
	appStagedPath string,
	ops CoUpdateOps,
	fallbackRestart func() error,
) error {
	staged := a.getStagedCoUpdate()
	if staged == nil {
		return fallbackRestart()
	}
	appTarget, daemonTarget, err := resolveCoUpdateTargets(appExe)
	if err != nil {
		return err
	}
	effectiveAppStaged := staged.AppStagedPath
	if strings.TrimSpace(appStagedPath) != "" {
		effectiveAppStaged = appStagedPath
	}
	spec := CoUpdateSpec{
		AppTargetPath:        appTarget,
		DaemonTargetPath:     daemonTarget,
		AppStagedPath:        effectiveAppStaged,
		DaemonStagedPath:     staged.DaemonStagedPath,
		AppExpectedSHA256:    staged.AppExpectedSHA256,
		DaemonExpectedSHA256: staged.DaemonExpectedSHA256,
		ExpectedVersion:      staged.Version,
	}
	res, err := ApplyCoUpdate(ctx, spec, ops)
	if err != nil {
		sigFailed, hint := classifyUpdateError(err.Error())
		a.setUpdaterError(err.Error(), sigFailed, hint)
		a.emitEvent("shell:update-error", map[string]any{
			"error":           err.Error(),
			"signatureFailed": sigFailed,
			"recoveryHint":    hint,
		})
		if a.logBuf != nil {
			a.log("updater", "err", fmt.Sprintf("co-update failed: %v", err))
		}
		return err
	}
	a.clearStagedCoUpdate()
	a.clearUpdaterError()
	if a.logBuf != nil {
		a.log("updater", "ok", fmt.Sprintf("co-update swapped dev0 + dev0d (daemon=%s); restarting", res.DaemonVersion))
	}
	return fallbackRestart()
}
