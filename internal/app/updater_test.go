package app

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

func TestDecodeUpdaterPublicKey(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pkixDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pkixPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkixDER})

	// Empty key returns nil, nil (unsigned checksum-only mode).
	got, err := decodeUpdaterPublicKey("   ")
	if err != nil || got != nil {
		t.Fatalf("empty key: got=(%v,%v), want=(nil,nil)", got, err)
	}

	// Valid raw 32-byte Ed25519 key (base64).
	got, err = decodeUpdaterPublicKey(base64.StdEncoding.EncodeToString(pub))
	if err != nil || !bytes.Equal(got, pub) {
		t.Fatalf("raw32 key: err=%v match=%v", err, bytes.Equal(got, pub))
	}

	// Valid PKIX DER Ed25519 key (base64).
	got, err = decodeUpdaterPublicKey(base64.StdEncoding.EncodeToString(pkixDER))
	if err != nil || !bytes.Equal(got, pub) {
		t.Fatalf("pkix DER key: err=%v match=%v", err, bytes.Equal(got, pub))
	}

	// Valid PKIX PEM Ed25519 key (base64).
	got, err = decodeUpdaterPublicKey(base64.StdEncoding.EncodeToString(pkixPEM))
	if err != nil || !bytes.Equal(got, pub) {
		t.Fatalf("pkix PEM key: err=%v match=%v", err, bytes.Equal(got, pub))
	}

	// Reject invalid base64.
	if _, err := decodeUpdaterPublicKey("not-valid-base64!!!"); err == nil {
		t.Fatal("expected error for invalid base64, got nil")
	}

	// Reject wrong key lengths (fail closed).
	for _, length := range []int{1, 16, 31, 33, 64} {
		bad := base64.StdEncoding.EncodeToString(make([]byte, length))
		if _, err := decodeUpdaterPublicKey(bad); err == nil {
			t.Fatalf("expected error for %d-byte key, got nil", length)
		}
	}

	// Reject non-Ed25519 PKIX public key (ECDSA P-256).
	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, err := x509.MarshalPKIXPublicKey(&ecPriv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeUpdaterPublicKey(base64.StdEncoding.EncodeToString(ecDER)); err == nil {
		t.Fatal("expected error for ECDSA PKIX key, got nil")
	}
}

func TestBuildUpdaterConfig(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	// Empty key uses unsigned GitHub provider.
	cfg, err := buildUpdaterConfig("v1.2.0", true, "")
	if err != nil {
		t.Fatalf("empty key config: %v", err)
	}
	if cfg.CurrentVersion != "1.2.0" {
		t.Fatalf("CurrentVersion = %q, want %q", cfg.CurrentVersion, "1.2.0")
	}
	if len(cfg.PublicKey) != 0 {
		t.Fatalf("expected empty PublicKey, got %d bytes", len(cfg.PublicKey))
	}
	if len(cfg.Providers) != 1 || cfg.Providers[0].Name() != "github" {
		t.Fatalf("expected github provider for unsigned build, got %v", cfg.Providers)
	}
	if cfg.CheckInterval != updaterCheckInterval {
		t.Fatalf("expected CheckInterval=%v, got %v", updaterCheckInterval, cfg.CheckInterval)
	}

	// Valid key uses Wails endpoint provider with pinned Ed25519 key (no unsigned fallback).
	cfg, err = buildUpdaterConfig("1.3.0", false, base64.StdEncoding.EncodeToString(pub))
	if err != nil {
		t.Fatalf("signed key config: %v", err)
	}
	if !bytes.Equal(cfg.PublicKey, pub) {
		t.Fatalf("PublicKey mismatch")
	}
	if len(cfg.Providers) != 1 || cfg.Providers[0].Name() != "endpoint" {
		t.Fatalf("expected single endpoint provider for signed build, got %v", cfg.Providers)
	}
	if cfg.CheckInterval != 0 {
		t.Fatalf("expected zero CheckInterval when autoCheck=false, got %v", cfg.CheckInterval)
	}

	// Invalid key fails closed (must not fall back to unsigned github provider).
	if _, err := buildUpdaterConfig("1.3.0", false, "%%%bad%%%"); err == nil {
		t.Fatal("expected error for invalid base64 key, got nil")
	}
	shortKey := base64.StdEncoding.EncodeToString(make([]byte, 24))
	if _, err := buildUpdaterConfig("1.3.0", false, shortKey); err == nil {
		t.Fatal("expected error for wrong-length key, got nil")
	}
}

func TestGetUpdateStatusSigned(t *testing.T) {
	orig := UpdaterPublicKeyBase64
	t.Cleanup(func() { UpdaterPublicKeyBase64 = orig })

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{}

	UpdaterPublicKeyBase64 = ""
	if st := a.GetUpdateStatus(); st.Signed || st.Error != "" {
		t.Fatalf("empty key: expected Signed=false Error=\"\", got %+v", st)
	}

	UpdaterPublicKeyBase64 = base64.StdEncoding.EncodeToString(pub)
	if st := a.GetUpdateStatus(); !st.Signed || st.Error != "" {
		t.Fatalf("valid key: expected Signed=true Error=\"\", got %+v", st)
	}

	UpdaterPublicKeyBase64 = base64.StdEncoding.EncodeToString(make([]byte, 12))
	if st := a.GetUpdateStatus(); st.Signed || st.Error == "" || !st.SignatureFailed || st.RecoveryHint == "" {
		t.Fatalf("invalid key: expected Signed=false, SignatureFailed=true, non-empty Error & RecoveryHint, got %+v", st)
	}
}

type mockUpdaterHost struct{}

func (mockUpdaterHost) Emit(string, ...any) bool                              { return true }
func (mockUpdaterHost) OnEvent(string, func(any)) func()                      { return func() {} }
func (mockUpdaterHost) OpenWindow(updater.WindowOptions) updater.WindowHandle { return nil }
func (mockUpdaterHost) Quit()                                                 {}

type stubUpdaterProvider struct {
	name    string
	channel string
	version string
}

func (s *stubUpdaterProvider) Name() string { return s.name }
func (s *stubUpdaterProvider) Check(context.Context, updater.CheckRequest) (*updater.Release, error) {
	return &updater.Release{
		Version: s.version,
		Channel: s.channel,
		Artifact: updater.Artifact{
			Filename: "dev0.exe",
		},
	}, nil
}
func (s *stubUpdaterProvider) Download(_ context.Context, _ *updater.Release, dst io.Writer, _ func(int64, int64)) error {
	_, err := dst.Write([]byte("payload-" + s.channel))
	return err
}

func TestDynamicUpdaterProviderHotSwitch(t *testing.T) {
	dyn, err := newDynamicUpdaterProvider("endpoint", UpdateChannelStable, func(ch string) (updater.Provider, error) {
		if ch == UpdateChannelPrerelease {
			return &stubUpdaterProvider{name: "endpoint", channel: ch, version: "8.1.0-rc.1"}, nil
		}
		return &stubUpdaterProvider{name: "endpoint", channel: ch, version: "8.0.1"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	u := updater.New(mockUpdaterHost{})
	if err := u.Init(updater.Config{CurrentVersion: "8.0.0", Providers: []updater.Provider{dyn}}); err != nil {
		t.Fatal(err)
	}
	// Confirm Wails itself rejects a second Init (the original bug).
	if err := u.Init(updater.Config{CurrentVersion: "8.0.0", Providers: []updater.Provider{dyn}}); !errors.Is(err, updater.ErrAlreadyConfigured) {
		t.Fatalf("expected ErrAlreadyConfigured on second Init, got %v", err)
	}

	relStable, err := u.Check(context.Background())
	if err != nil || relStable == nil || relStable.Version != "8.0.1" {
		t.Fatalf("expected stable 8.0.1, got rel=%+v err=%v", relStable, err)
	}

	// Switch to prerelease without re-initializing u.
	if err := dyn.SetChannel(UpdateChannelPrerelease); err != nil {
		t.Fatal(err)
	}
	// Stale stable release must be refused by Download after switching channel.
	var buf bytes.Buffer
	if err := dyn.Download(context.Background(), relStable, &buf, nil); err == nil || !strings.Contains(err.Error(), "channel changed") {
		t.Fatalf("expected stale-channel download rejected, got %v", err)
	}

	relPre, err := u.Check(context.Background())
	if err != nil || relPre == nil || relPre.Version != "8.1.0-rc.1" || relPre.Channel != UpdateChannelPrerelease {
		t.Fatalf("expected prerelease 8.1.0-rc.1, got rel=%+v err=%v", relPre, err)
	}
	if err := dyn.Download(context.Background(), relPre, &buf, nil); err != nil || buf.String() != "payload-prerelease" {
		t.Fatalf("expected prerelease payload, got %q err=%v", buf.String(), err)
	}
}

type rtRoundTripFunc func(*http.Request) (*http.Response, error)

func (f rtRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPrereleaseManifestProviderEd25519ph(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("signed-prerelease-dev0-binary")
	digest512 := sha512.Sum512(payload)
	sig, err := priv.Sign(rand.Reader, digest512[:], &ed25519.Options{Hash: crypto.SHA512})
	if err != nil {
		t.Fatal(err)
	}

	manifest := map[string]any{
		"schemaVersion": 1,
		"version":       "8.1.0-rc.1",
		"channel":       "prerelease",
		"artifacts": []map[string]any{
			{
				"url":           "https://github.com/dev0hq/dev0/releases/download/v8.1.0-rc.1/dev0.exe",
				"filename":      "dev0.exe",
				"platform":      "windows",
				"arch":          "amd64",
				"digestAlgo":    "sha512",
				"digest":        base64.StdEncoding.EncodeToString(digest512[:]),
				"signatureAlgo": "ed25519ph",
				"signature":     base64.StdEncoding.EncodeToString(sig),
			},
		},
	}
	manifestJSON, _ := json.Marshal(manifest)

	releasesAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte(`[{"draft":false,"prerelease":false,"assets":[{"name":"manifest.json","browser_download_url":"https://github.com/dev0hq/dev0/releases/download/v8.0.0/manifest.json"}]},{"draft":false,"prerelease":true,"assets":[{"name":"manifest.json","browser_download_url":"https://github.com/dev0hq/dev0/releases/download/v8.1.0-rc.1/manifest.json"}]}]`))
		case "/none":
			_, _ = w.Write([]byte(`[{"draft":false,"prerelease":false,"assets":[]}]`))
		case "/badhost":
			_, _ = w.Write([]byte(`[{"draft":false,"prerelease":true,"assets":[{"name":"manifest.json","browser_download_url":"https://evil.example/manifest.json"}]}]`))
		}
	}))
	defer releasesAPI.Close()

	baseRT := http.DefaultTransport
	client := &http.Client{
		Transport: rtRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "github.com" {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewReader(manifestJSON)),
					Header:     http.Header{"Content-Type": []string{"application/json"}},
				}, nil
			}
			return baseRT.RoundTrip(req)
		}),
	}

	prv := newPrereleaseManifestProvider(releasesAPI.URL+"/ok", client)
	rel, err := prv.Check(context.Background(), updater.CheckRequest{CurrentVersion: "8.0.0", Platform: "windows", Arch: "amd64"})
	if err != nil {
		t.Fatalf("prerelease check failed: %v", err)
	}
	if rel == nil || rel.Version != "8.1.0-rc.1" || rel.Verification == nil || rel.Verification.SignatureAlgo != "ed25519ph" {
		t.Fatalf("unexpected prerelease metadata: %+v", rel)
	}
	if err := ed25519.VerifyWithOptions(pub, rel.Verification.Digest, rel.Verification.Signature, &ed25519.Options{Hash: crypto.SHA512}); err != nil {
		t.Fatalf("ed25519ph verification failed: %v", err)
	}

	// No prerelease returns nil, nil.
	prvNone := newPrereleaseManifestProvider(releasesAPI.URL+"/none", client)
	if rel, err := prvNone.Check(context.Background(), updater.CheckRequest{CurrentVersion: "8.0.0", Platform: "windows", Arch: "amd64"}); err != nil || rel != nil {
		t.Fatalf("expected nil,nil when no prerelease exists, got rel=%+v err=%v", rel, err)
	}

	// Untrusted manifest host fails closed.
	prvBad := newPrereleaseManifestProvider(releasesAPI.URL+"/badhost", client)
	if _, err := prvBad.Check(context.Background(), updater.CheckRequest{CurrentVersion: "8.0.0", Platform: "windows", Arch: "amd64"}); err == nil {
		t.Fatal("expected untrusted prerelease manifest host rejected")
	}
}

func TestUpdateChannelPersistenceAndSignatureRecovery(t *testing.T) {
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(paths)
	a := &App{paths: paths}
	a.setConfig(cfg)
	shell := &ShellAPI{a: a}

	if _, err := shell.SetUpdateChannel("nightly"); err == nil {
		t.Fatal("expected unsupported update channel rejected")
	}

	st, err := shell.SetUpdateChannel(UpdateChannelPrerelease)
	if err != nil || st.Channel != UpdateChannelPrerelease {
		t.Fatalf("expected prerelease channel set, got st=%+v err=%v", st, err)
	}
	reloaded, err := config.Load(paths)
	if err != nil || reloaded.UpdateChannel != UpdateChannelPrerelease {
		t.Fatalf("expected desktop.updateChannel persisted, got %q err=%v", reloaded.UpdateChannel, err)
	}

	builtCfg, err := buildUpdaterConfigWithChannel("1.0.0", false, "", UpdateChannelPrerelease)
	if err != nil || builtCfg.Channel != UpdateChannelPrerelease {
		t.Fatalf("expected prerelease config, got cfg=%+v err=%v", builtCfg, err)
	}

	sigFailed, hint := classifyUpdateError("verify: Ed25519 signature mismatch")
	if !sigFailed || !strings.Contains(strings.ToLower(hint), "do not install") {
		t.Fatalf("expected actionable signature recovery hint, got sigFailed=%v hint=%q", sigFailed, hint)
	}
	nonSig, _ := classifyUpdateError("network timeout reaching api.github.com")
	if nonSig {
		t.Fatal("network timeout should not be classified as signature failure")
	}

	prog := normalizeUpdateProgressEvent(map[string]any{"written": 50, "total": 200, "rate": 1024})
	if pct, _ := prog["percent"].(float64); pct != 25 {
		t.Fatalf("expected 25%% progress, got %+v", prog)
	}
}

func TestApplyCoUpdateHappyPathAndRollbacks(t *testing.T) {
	setup := func(t *testing.T) CoUpdateSpec {
		t.Helper()
		dir := t.TempDir()
		stage := t.TempDir()
		daemonSum := sha256.Sum256([]byte("new-daemon"))
		spec := CoUpdateSpec{
			AppTargetPath:        filepath.Join(dir, "dev0.exe"),
			DaemonTargetPath:     filepath.Join(dir, "dev0d.exe"),
			AppStagedPath:        filepath.Join(stage, "dev0.exe"),
			DaemonStagedPath:     filepath.Join(stage, "dev0d.exe"),
			DaemonExpectedSHA256: hex.EncodeToString(daemonSum[:]),
			ExpectedVersion:      "8.1.0",
		}
		_ = os.WriteFile(spec.AppTargetPath, []byte("old-app"), 0o755)
		_ = os.WriteFile(spec.DaemonTargetPath, []byte("old-daemon"), 0o755)
		_ = os.WriteFile(spec.AppStagedPath, []byte("new-app"), 0o755)
		_ = os.WriteFile(spec.DaemonStagedPath, []byte("new-daemon"), 0o755)
		return spec
	}
	readStr := func(t *testing.T, p string) string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		return string(b)
	}

	t.Run("happy-path", func(t *testing.T) {
		spec := setup(t)
		var stopped, waited, started atomic.Bool
		res, err := ApplyCoUpdate(context.Background(), spec, CoUpdateOps{
			ShutdownDaemon: func(context.Context) error { stopped.Store(true); return nil },
			WaitDaemonStop: func(context.Context) error { waited.Store(true); return nil },
			StartDaemon:    func(context.Context, string) error { started.Store(true); return nil },
			DaemonVersion:  func(context.Context) (string, error) { return "v8.1.0", nil },
		})
		if err != nil || !res.SwappedApp || !res.SwappedDaemon || res.DaemonVersion != "8.1.0" {
			t.Fatalf("happy path failed: res=%+v err=%v", res, err)
		}
		if !stopped.Load() || !waited.Load() || !started.Load() {
			t.Fatalf("expected stop/wait/start all called")
		}
		if readStr(t, spec.AppTargetPath) != "new-app" || readStr(t, spec.DaemonTargetPath) != "new-daemon" {
			t.Fatalf("targets not swapped")
		}
	})

	t.Run("daemon-not-running-proceeds", func(t *testing.T) {
		spec := setup(t)
		res, err := ApplyCoUpdate(context.Background(), spec, CoUpdateOps{
			ShutdownDaemon: func(context.Context) error { return ErrDaemonNotRunning },
			StartDaemon:    func(context.Context, string) error { return nil },
			DaemonVersion:  func(context.Context) (string, error) { return "8.1.0", nil },
		})
		if err != nil || !res.SwappedDaemon {
			t.Fatalf("expected not-running daemon to proceed, res=%+v err=%v", res, err)
		}
	})

	t.Run("shutdown-failure-leaves-targets-untouched", func(t *testing.T) {
		spec := setup(t)
		_, err := ApplyCoUpdate(context.Background(), spec, CoUpdateOps{
			ShutdownDaemon: func(context.Context) error { return errors.New("ipc timeout") },
		})
		if err == nil || !strings.Contains(err.Error(), "shutdown") {
			t.Fatalf("expected shutdown error, got %v", err)
		}
		if readStr(t, spec.AppTargetPath) != "old-app" || readStr(t, spec.DaemonTargetPath) != "old-daemon" {
			t.Fatalf("targets should stay untouched on shutdown error")
		}
	})

	t.Run("partial-swap-failure-rolls-back-both", func(t *testing.T) {
		spec := setup(t)
		var calls int
		_, err := ApplyCoUpdate(context.Background(), spec, CoUpdateOps{
			RenameFunc: func(oldp, newp string) error {
				calls++
				// Fail on 4th rename (swap daemonNew -> daemonTarget) after app is already swapped.
				if calls == 4 {
					return errors.New("simulated sharing violation")
				}
				return os.Rename(oldp, newp)
			},
		})
		if err == nil || !strings.Contains(err.Error(), "swap daemon binary") {
			t.Fatalf("expected swap daemon error, got %v", err)
		}
		if readStr(t, spec.AppTargetPath) != "old-app" || readStr(t, spec.DaemonTargetPath) != "old-daemon" {
			t.Fatalf("expected both binaries rolled back, got app=%q daemon=%q", readStr(t, spec.AppTargetPath), readStr(t, spec.DaemonTargetPath))
		}
	})

	t.Run("version-mismatch-rolls-back-and-restarts-old-daemon", func(t *testing.T) {
		spec := setup(t)
		spec.RestartTimeout = 150 * 1e6 // 150ms
		var startCalls atomic.Int32
		_, err := ApplyCoUpdate(context.Background(), spec, CoUpdateOps{
			StartDaemon:   func(context.Context, string) error { startCalls.Add(1); return nil },
			DaemonVersion: func(context.Context) (string, error) { return "8.0.0", nil },
		})
		if err == nil || !strings.Contains(err.Error(), "version check") {
			t.Fatalf("expected version check rollback error, got %v", err)
		}
		if startCalls.Load() < 2 {
			t.Fatalf("expected old daemon restart attempted after rollback, got %d start calls", startCalls.Load())
		}
		if readStr(t, spec.AppTargetPath) != "old-app" || readStr(t, spec.DaemonTargetPath) != "old-daemon" {
			t.Fatalf("expected rollback to old binaries on version mismatch")
		}
	})

	t.Run("missing-or-wrong-daemon-sha256-fails-closed", func(t *testing.T) {
		spec := setup(t)
		spec.DaemonExpectedSHA256 = ""
		if _, err := ApplyCoUpdate(context.Background(), spec, CoUpdateOps{}); err == nil {
			t.Fatal("expected error when DaemonExpectedSHA256 is empty")
		}
		spec.DaemonExpectedSHA256 = strings.Repeat("0", 64)
		if _, err := ApplyCoUpdate(context.Background(), spec, CoUpdateOps{}); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
			t.Fatalf("expected SHA-256 mismatch error, got %v", err)
		}
		if readStr(t, spec.AppTargetPath) != "old-app" || readStr(t, spec.DaemonTargetPath) != "old-daemon" {
			t.Fatalf("targets should stay untouched on digest failure")
		}
	})
}

func TestCleanupOrphanedBackupExecutables(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{
		"dev0.exe.bak-1735440000123456789",
		"dev0d.exe.bak-1735440000987654321",
		"dev0.exe.bak-keepme",
		"other.exe.bak-1735440000111111111",
		"dev0.exe",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "dev0.exe.bak-1735440000222222222"), 0o755); err != nil {
		t.Fatal(err)
	}
	removed, err := CleanupOrphanedBackupExecutables(dir, "dev0.exe", "dev0d.exe")
	if err != nil {
		t.Fatalf("CleanupOrphanedBackupExecutables: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2", removed)
	}
	for _, keep := range []string{"dev0.exe", "dev0.exe.bak-keepme", "other.exe.bak-1735440000111111111", "dev0.exe.bak-1735440000222222222"} {
		if _, err := os.Stat(filepath.Join(dir, keep)); err != nil {
			t.Fatalf("expected %s kept, got err=%v", keep, err)
		}
	}
}

func TestStopDaemonGracefullyWaitsForPIDExit(t *testing.T) {
	origAlive := processAliveFn
	t.Cleanup(func() { processAliveFn = origAlive })

	var tmpEp string
	if runtime.GOOS == "windows" {
		tmpEp = `\\.\pipe\dev0-test-coupdate-` + strings.ReplaceAll(filepath.Base(t.TempDir()), " ", "")
	} else {
		dir, err := os.MkdirTemp("", "d0u-*")
		if err != nil {
			t.Fatalf("mkdtemp: %v", err)
		}
		tmpEp = filepath.Join(dir, "d.sock")
		if len(tmpEp) > 95 {
			_ = os.RemoveAll(dir)
			dir, err = os.MkdirTemp("/tmp", "d0u-*")
			if err != nil {
				t.Fatalf("mkdtemp /tmp: %v", err)
			}
			tmpEp = filepath.Join(dir, "d.sock")
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
	}
	ln, err := daemon.Listen(tmpEp)
	if err != nil {
		t.Fatalf("daemon.Listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := daemon.NewServer(daemon.ServerConfig{Version: "9.1.0", Endpoint: tmpEp})
	if err := srv.Register("daemon.shutdown", func(context.Context, json.RawMessage) (any, error) {
		go func() { time.Sleep(10 * time.Millisecond); cancel() }()
		return map[string]bool{"ok": true}, nil
	}); err != nil {
		t.Fatalf("Register daemon.shutdown: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	var checks atomic.Int32
	processAliveFn = func(pid int) bool {
		if pid != os.Getpid() {
			return false
		}
		return checks.Add(1) <= 2
	}
	if err := stopDaemonGracefully(context.Background(), tmpEp, 2*time.Second); err != nil {
		t.Fatalf("stopDaemonGracefully: %v", err)
	}
	if checks.Load() < 3 {
		t.Fatalf("expected stopDaemonGracefully to wait until PID exited, checks=%d", checks.Load())
	}
	cancel()
	<-done //nolint:errcheck

	if err := StartDaemonAtPath(context.Background(), filepath.Join(t.TempDir(), "missing-dev0d"), tmpEp); err == nil {
		t.Fatal("expected StartDaemonAtPath to fail for missing binary")
	}
}
