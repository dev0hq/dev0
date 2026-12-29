package app

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dev0hq/dev0/internal/logs"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

func signCoUpdateTestBytes(t *testing.T, priv ed25519.PrivateKey, data []byte, name, plat, arch, url string) CoUpdateArtifact {
	t.Helper()
	d512 := sha512.Sum512(data)
	d256 := sha256.Sum256(data)
	sig, err := priv.Sign(rand.Reader, d512[:], &ed25519.Options{Hash: crypto.SHA512})
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return CoUpdateArtifact{
		URL:           url,
		Platform:      plat,
		Arch:          arch,
		Filename:      name,
		Filetype:      strings.TrimPrefix(filepath.Ext(name), "."),
		Size:          int64(len(data)),
		DigestAlgo:    "sha512",
		Digest:        base64.StdEncoding.EncodeToString(d512[:]),
		SignatureAlgo: "ed25519ph",
		Signature:     base64.StdEncoding.EncodeToString(sig),
		SHA256:        hex.EncodeToString(d256[:]),
	}
}

func makeTarGz(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, body := range entries {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar header: %v", err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatalf("tar write: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestSelectCoUpdatePair(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	appArt := signCoUpdateTestBytes(t, priv, []byte("app"), "dev0-v10.2.0-windows-amd64.exe", "windows", "amd64", "https://github.com/dev0hq/dev0/releases/download/v10.2.0/dev0-v10.2.0-windows-amd64.exe")
	daemonArt := signCoUpdateTestBytes(t, priv, []byte("daemon"), "dev0d-v10.2.0-windows-amd64.exe", "windows", "amd64", "https://github.com/dev0hq/dev0/releases/download/v10.2.0/dev0d-v10.2.0-windows-amd64.exe")

	// Missing metadata falls back cleanly.
	if p, found, err := selectCoUpdatePair(nil, "windows", "amd64", false); p != nil || found || err != nil {
		t.Fatalf("nil metadata: got (%v,%v,%v)", p, found, err)
	}
	if p, found, err := selectCoUpdatePair(map[string]any{"other": true}, "windows", "amd64", false); p != nil || found || err != nil {
		t.Fatalf("no coUpdate key: got (%v,%v,%v)", p, found, err)
	}

	meta := map[string]any{
		"coUpdate": []map[string]any{
			{
				"platform": "windows",
				"arch":     "amd64",
				"app":      appArt,
				"daemon":   daemonArt,
			},
		},
	}
	pair, found, err := selectCoUpdatePair(meta, "windows", "amd64", false)
	if err != nil || !found || pair == nil || pair.Daemon.Filename != daemonArt.Filename {
		t.Fatalf("expected matching pair, got pair=%+v found=%v err=%v", pair, found, err)
	}
	// Alias match (x64 -> amd64, win64 -> windows)
	if _, found, err := selectCoUpdatePair(map[string]any{"coUpdate": []CoUpdatePair{{Platform: "win64", Arch: "x64", App: appArt, Daemon: daemonArt}}}, "windows", "amd64", false); err != nil || !found {
		t.Fatalf("expected alias match, found=%v err=%v", found, err)
	}
	// Unlisted platform falls back cleanly.
	if p, found, err := selectCoUpdatePair(meta, "linux", "arm64", false); p != nil || found || err != nil {
		t.Fatalf("unlisted arch should fall back, got (%v,%v,%v)", p, found, err)
	}

	// Disallowed host fails closed.
	badHost := daemonArt
	badHost.URL = "https://evil.example/dev0d.exe"
	if _, _, err := selectCoUpdatePair(map[string]any{"coUpdate": []CoUpdatePair{{Platform: "windows", Arch: "amd64", App: appArt, Daemon: badHost}}}, "windows", "amd64", false); err == nil {
		t.Fatal("expected disallowed host rejected")
	}

	// Path traversal filename fails closed.
	badName := daemonArt
	badName.Filename = "../dev0d.exe"
	if _, _, err := selectCoUpdatePair(map[string]any{"coUpdate": []CoUpdatePair{{Platform: "windows", Arch: "amd64", App: appArt, Daemon: badName}}}, "windows", "amd64", false); err == nil {
		t.Fatal("expected traversal filename rejected")
	}

	// Invalid daemon SHA-256 fails closed.
	badSHA := daemonArt
	badSHA.SHA256 = "not-hex"
	if _, _, err := selectCoUpdatePair(map[string]any{"coUpdate": []CoUpdatePair{{Platform: "windows", Arch: "amd64", App: appArt, Daemon: badSHA}}}, "windows", "amd64", false); err == nil {
		t.Fatal("expected invalid sha256 rejected")
	}
}

func TestDownloadAndVerifyCoUpdateDaemon(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	rawDaemon := []byte("signed-dev0d-windows-binary")
	tarDaemon := makeTarGz(t, map[string][]byte{"dev0d": []byte("signed-dev0d-unix-binary")})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dev0d.exe":
			_, _ = w.Write(rawDaemon)
		case "/dev0d.tar.gz":
			_, _ = w.Write(tarDaemon)
		case "/tampered":
			_, _ = w.Write([]byte("tampered-payload"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Happy path: raw executable.
	art := signCoUpdateTestBytes(t, priv, rawDaemon, "dev0d-v10.2.0-windows-amd64.exe", "windows", "amd64", srv.URL+"/dev0d.exe")
	pair := &CoUpdatePair{Platform: "windows", Arch: "amd64", App: art, Daemon: art}
	stagedPath, binSHA, stageDir, err := downloadAndVerifyCoUpdateDaemon(context.Background(), pair, pub, srv.Client(), true)
	if err != nil {
		t.Fatalf("downloadAndVerifyCoUpdateDaemon raw: %v", err)
	}
	defer func() { _ = os.RemoveAll(stageDir) }()
	if binSHA != art.SHA256 {
		t.Fatalf("sha256 = %s, want %s", binSHA, art.SHA256)
	}
	got, err := os.ReadFile(stagedPath)
	if err != nil || !bytes.Equal(got, rawDaemon) {
		t.Fatalf("staged bytes mismatch: err=%v", err)
	}

	// Happy path: .tar.gz archive extracts single dev0d binary and computes extracted SHA-256.
	tarArt := signCoUpdateTestBytes(t, priv, tarDaemon, "dev0d-v10.2.0-linux-amd64.tar.gz", "linux", "amd64", srv.URL+"/dev0d.tar.gz")
	tarPair := &CoUpdatePair{Platform: "linux", Arch: "amd64", App: tarArt, Daemon: tarArt}
	tarStaged, tarBinSHA, tarDir, err := downloadAndVerifyCoUpdateDaemon(context.Background(), tarPair, pub, srv.Client(), true)
	if err != nil {
		t.Fatalf("downloadAndVerifyCoUpdateDaemon tar.gz: %v", err)
	}
	defer func() { _ = os.RemoveAll(tarDir) }()
	wantUnixSum := sha256.Sum256([]byte("signed-dev0d-unix-binary"))
	if tarBinSHA != hex.EncodeToString(wantUnixSum[:]) {
		t.Fatalf("extracted tar binary sha256 = %s, want %s", tarBinSHA, hex.EncodeToString(wantUnixSum[:]))
	}
	if filepath.Base(tarStaged) != "dev0d" {
		t.Fatalf("expected extracted filename dev0d, got %s", filepath.Base(tarStaged))
	}

	// Wrong public key fails closed.
	if _, _, _, err := downloadAndVerifyCoUpdateDaemon(context.Background(), pair, otherPub, srv.Client(), true); err == nil || !strings.Contains(err.Error(), "Ed25519ph") {
		t.Fatalf("expected Ed25519ph error, got %v", err)
	}

	// Tampered body fails closed.
	tampered := *pair
	tampered.Daemon.URL = srv.URL + "/tampered"
	tampered.Daemon.Size = 0
	if _, _, _, err := downloadAndVerifyCoUpdateDaemon(context.Background(), &tampered, pub, srv.Client(), true); err == nil || !strings.Contains(err.Error(), "SHA-512") {
		t.Fatalf("expected SHA-512 mismatch, got %v", err)
	}

	// Tampered SHA-256 (even with valid Ed25519ph over SHA-512) fails closed.
	badSHA := *pair
	badSHA.Daemon.SHA256 = strings.Repeat("a", 64)
	if _, _, _, err := downloadAndVerifyCoUpdateDaemon(context.Background(), &badSHA, pub, srv.Client(), true); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected SHA-256 mismatch, got %v", err)
	}
}

func TestStageAndApplyCoUpdateWiring(t *testing.T) {
	origKey := UpdaterPublicKeyBase64
	t.Cleanup(func() { UpdaterPublicKeyBase64 = origKey })

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	UpdaterPublicKeyBase64 = base64.StdEncoding.EncodeToString(pub)

	newApp := []byte("new-dev0-binary")
	newDaemon := []byte("new-dev0d-binary")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(newDaemon)
	}))
	defer srv.Close()

	appFilename := "dev0-v10.2.0-" + runtime.GOOS + "-" + runtime.GOARCH
	daemonFilename := "dev0d-v10.2.0-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		appFilename += ".exe"
		daemonFilename += ".exe"
	}
	appArt := signCoUpdateTestBytes(t, priv, newApp, appFilename, runtime.GOOS, runtime.GOARCH, srv.URL+"/"+appFilename)
	daemonArt := signCoUpdateTestBytes(t, priv, newDaemon, daemonFilename, runtime.GOOS, runtime.GOARCH, srv.URL+"/"+daemonFilename)

	targetDir := t.TempDir()
	stageDir := t.TempDir()
	appTarget := filepath.Join(targetDir, appFilename)
	daemonTarget := filepath.Join(targetDir, daemonBinaryName(runtime.GOOS))
	appStaged := filepath.Join(stageDir, appFilename)
	_ = os.WriteFile(appTarget, []byte("old-app"), 0o755)
	_ = os.WriteFile(daemonTarget, []byte("old-daemon"), 0o755)
	_ = os.WriteFile(appStaged, newApp, 0o755)

	a := &App{logBuf: logs.NewRingBuffer(50)}
	a.setPendingUpdateRelease(&updater.Release{
		Version: "10.2.0",
		Metadata: map[string]any{
			"coUpdate": []CoUpdatePair{{
				Platform: runtime.GOOS,
				Arch:     runtime.GOARCH,
				App:      appArt,
				Daemon:   daemonArt,
			}},
		},
	})

	// Stage succeeds and stores stagedCoUpdateState.
	if err := a.stageCoUpdateForPending(context.Background(), appStaged, srv.Client(), true); err != nil {
		t.Fatalf("stageCoUpdateForPending: %v", err)
	}
	staged := a.getStagedCoUpdate()
	if staged == nil || staged.Version != "10.2.0" {
		t.Fatalf("expected staged co-update 10.2.0, got %+v", staged)
	}

	// Partial failure during ApplyCoUpdate rolls back both binaries and skips fallbackRestart.
	var fallbackCalls atomic.Int32
	var renameCalls int
	err = a.applyStagedCoUpdateOrFallback(context.Background(), appTarget, appStaged, CoUpdateOps{
		RenameFunc: func(oldp, newp string) error {
			renameCalls++
			if renameCalls == 4 {
				return errors.New("simulated replace failure")
			}
			return os.Rename(oldp, newp)
		},
	}, func() error {
		fallbackCalls.Add(1)
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "swap daemon binary") {
		t.Fatalf("expected swap daemon rollback error, got %v", err)
	}
	if fallbackCalls.Load() != 0 {
		t.Fatalf("fallbackRestart must not run after co-update rollback")
	}
	if b, _ := os.ReadFile(appTarget); string(b) != "old-app" {
		t.Fatalf("app target not rolled back: %q", string(b))
	}
	if b, _ := os.ReadFile(daemonTarget); string(b) != "old-daemon" {
		t.Fatalf("daemon target not rolled back: %q", string(b))
	}

	// Happy path swaps both, cleans up staging dir, and invokes fallbackRestart.
	err = a.applyStagedCoUpdateOrFallback(context.Background(), appTarget, appStaged, CoUpdateOps{
		StartDaemon:   func(context.Context, string) error { return nil },
		DaemonVersion: func(context.Context) (string, error) { return "v10.2.0", nil },
	}, func() error {
		fallbackCalls.Add(1)
		return nil
	})
	if err != nil {
		t.Fatalf("applyStagedCoUpdateOrFallback happy path: %v", err)
	}
	if fallbackCalls.Load() != 1 {
		t.Fatalf("expected fallbackRestart called once, got %d", fallbackCalls.Load())
	}
	if b, _ := os.ReadFile(appTarget); !bytes.Equal(b, newApp) {
		t.Fatalf("app target not updated: %q", string(b))
	}
	if b, _ := os.ReadFile(daemonTarget); !bytes.Equal(b, newDaemon) {
		t.Fatalf("daemon target not updated: %q", string(b))
	}
	if _, err := os.Stat(staged.StagingDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected staging dir %s cleaned up, err=%v", staged.StagingDir, err)
	}

	// Missing metadata.coUpdate falls back cleanly without error.
	a.setPendingUpdateRelease(&updater.Release{Version: "10.1.0"})
	if err := a.stageCoUpdateForPending(context.Background(), appStaged, srv.Client(), true); err != nil {
		t.Fatalf("expected fallback when no coUpdate entry, got %v", err)
	}
	if a.getStagedCoUpdate() != nil {
		t.Fatal("expected nil staged co-update when metadata.coUpdate is absent")
	}

	// Bad app SHA-256 fails closed.
	badApp := appArt
	badApp.SHA256 = strings.Repeat("b", 64)
	a.setPendingUpdateRelease(&updater.Release{
		Version: "10.2.1",
		Metadata: map[string]any{
			"coUpdate": []CoUpdatePair{{
				Platform: runtime.GOOS,
				Arch:     runtime.GOARCH,
				App:      badApp,
				Daemon:   daemonArt,
			}},
		},
	})
	if err := a.stageCoUpdateForPending(context.Background(), appStaged, srv.Client(), true); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected app SHA-256 failure, got %v", err)
	}
}
