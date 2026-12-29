package app

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	maxCoUpdateBinaryBytes    int64 = 256 << 20 // 256 MiB per binary
	defaultCoUpdateShutdown         = 10 * time.Second
	defaultCoUpdateRestart          = 15 * time.Second
	coUpdateVersionPollPeriod       = 100 * time.Millisecond
)

// ErrDaemonNotRunning signals that no dev0d instance is currently reachable on the IPC endpoint.
var ErrDaemonNotRunning = errors.New("dev0d daemon is not running")

var (
	coUpdateSHA256Re = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	processAliveFn   = isProcessAlive
)

// CoUpdateSpec describes an atomic dual-binary (dev0 + dev0d) update swap.
type CoUpdateSpec struct {
	AppTargetPath        string
	DaemonTargetPath     string
	AppStagedPath        string
	DaemonStagedPath     string
	AppExpectedSHA256    string
	DaemonExpectedSHA256 string
	ExpectedVersion      string
	ShutdownTimeout      time.Duration
	RestartTimeout       time.Duration
}

// CoUpdateOps injects daemon lifecycle and rename hooks for deterministic testing.
type CoUpdateOps struct {
	ShutdownDaemon func(ctx context.Context) error
	WaitDaemonStop func(ctx context.Context) error
	StartDaemon    func(ctx context.Context, daemonPath string) error
	DaemonVersion  func(ctx context.Context) (string, error)
	RenameFunc     func(oldpath, newpath string) error
}

// CoUpdateResult summarizes a completed atomic dual-binary swap.
type CoUpdateResult struct {
	SwappedApp    bool   `json:"swappedApp"`
	SwappedDaemon bool   `json:"swappedDaemon"`
	DaemonVersion string `json:"daemonVersion,omitempty"`
}

func validateCoUpdatePath(label, p string, mustExistRegular bool) (string, error) {
	clean := strings.TrimSpace(p)
	if clean == "" {
		return "", fmt.Errorf("co-update %s path is required", label)
	}
	if strings.ContainsRune(clean, '\x00') {
		return "", fmt.Errorf("co-update %s path contains NUL byte", label)
	}
	for _, r := range clean {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("co-update %s path contains control character", label)
		}
	}
	abs, err := filepath.Abs(clean)
	if err != nil {
		return "", fmt.Errorf("resolve co-update %s path: %w", label, err)
	}
	info, err := os.Lstat(abs)
	if err != nil {
		if mustExistRegular {
			return "", fmt.Errorf("stat co-update %s %s: %w", label, abs, err)
		}
		if errors.Is(err, os.ErrNotExist) {
			return abs, nil
		}
		return "", fmt.Errorf("lstat co-update %s %s: %w", label, abs, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("co-update %s %s must not be a symlink", label, abs)
	}
	if info.IsDir() {
		return "", fmt.Errorf("co-update %s %s must be a file, not a directory", label, abs)
	}
	if mustExistRegular && !info.Mode().IsRegular() {
		return "", fmt.Errorf("co-update %s %s must be a regular file", label, abs)
	}
	return abs, nil
}

func stageBinaryCopy(srcPath, targetPath, expectedSHA256 string) (string, error) {
	wantHex := strings.ToLower(strings.TrimSpace(expectedSHA256))
	if wantHex != "" && !coUpdateSHA256Re.MatchString(wantHex) {
		return "", fmt.Errorf("invalid expected SHA-256 digest for staged binary %s", srcPath)
	}
	srcInfo, err := os.Lstat(srcPath)
	if err != nil {
		return "", fmt.Errorf("stat staged binary %s: %w", srcPath, err)
	}
	if srcInfo.Size() > maxCoUpdateBinaryBytes {
		return "", fmt.Errorf("staged binary %s exceeds max size (%d bytes)", srcPath, maxCoUpdateBinaryBytes)
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return "", fmt.Errorf("open staged binary %s: %w", srcPath, err)
	}
	defer func() { _ = src.Close() }()

	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create target dir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".dev0-coupdate-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create staged copy in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }

	h := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(src, maxCoUpdateBinaryBytes+1))
	if err != nil {
		_ = tmp.Close()
		cleanup()
		return "", fmt.Errorf("copy staged binary %s: %w", srcPath, err)
	}
	if written > maxCoUpdateBinaryBytes {
		_ = tmp.Close()
		cleanup()
		return "", fmt.Errorf("staged binary %s exceeds max size (%d bytes)", srcPath, maxCoUpdateBinaryBytes)
	}
	if wantHex != "" {
		gotHex := hex.EncodeToString(h.Sum(nil))
		if subtle.ConstantTimeCompare([]byte(gotHex), []byte(wantHex)) != 1 {
			_ = tmp.Close()
			cleanup()
			return "", fmt.Errorf("staged binary %s SHA-256 mismatch: got %s, want %s", filepath.Base(srcPath), gotHex, wantHex)
		}
	}
	if err := tmp.Chmod(0o755); err != nil {
		// Best-effort on Windows where chmod only toggles readonly.
		_ = err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return "", fmt.Errorf("fsync staged binary %s: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return "", fmt.Errorf("close staged binary %s: %w", tmpPath, err)
	}
	return tmpPath, nil
}

func fileExistsRegular(p string) (bool, error) {
	info, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("target %s must not be a symlink", p)
	}
	return info.Mode().IsRegular(), nil
}

func normalizeVersionForMatch(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

// VerifyDaemonVersion polls versionFn until it reports expectedVersion or ctx expires.
func VerifyDaemonVersion(ctx context.Context, versionFn func(context.Context) (string, error), expectedVersion string, timeout time.Duration) (string, error) {
	want := normalizeVersionForMatch(expectedVersion)
	if versionFn == nil || want == "" {
		return "", nil
	}
	if timeout <= 0 {
		timeout = defaultCoUpdateRestart
	}
	vCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var lastVer string
	var lastErr error
	for {
		ver, err := versionFn(vCtx)
		if err == nil {
			got := normalizeVersionForMatch(ver)
			lastVer = got
			if got == want {
				return got, nil
			}
			lastErr = fmt.Errorf("daemon version mismatch: got %q, want %q", got, want)
		} else {
			lastErr = err
		}
		timer := time.NewTimer(coUpdateVersionPollPeriod)
		select {
		case <-vCtx.Done():
			timer.Stop()
			if lastErr != nil {
				return lastVer, fmt.Errorf("verify daemon version %q failed: %w", want, lastErr)
			}
			return lastVer, fmt.Errorf("verify daemon version %q timed out: %w", want, vCtx.Err())
		case <-timer.C:
		}
	}
}

// ApplyCoUpdate atomically replaces dev0 and dev0d binaries with graceful daemon shutdown,
// sibling temp staging, rollback on partial failure, and post-restart daemon version verification.
func ApplyCoUpdate(ctx context.Context, spec CoUpdateSpec, ops CoUpdateOps) (CoUpdateResult, error) {
	appTarget, err := validateCoUpdatePath("app target", spec.AppTargetPath, false)
	if err != nil {
		return CoUpdateResult{}, err
	}
	daemonTarget, err := validateCoUpdatePath("daemon target", spec.DaemonTargetPath, false)
	if err != nil {
		return CoUpdateResult{}, err
	}
	appStaged, err := validateCoUpdatePath("app staged", spec.AppStagedPath, true)
	if err != nil {
		return CoUpdateResult{}, err
	}
	daemonStaged, err := validateCoUpdatePath("daemon staged", spec.DaemonStagedPath, true)
	if err != nil {
		return CoUpdateResult{}, err
	}
	if strings.EqualFold(appTarget, daemonTarget) {
		return CoUpdateResult{}, errors.New("co-update app and daemon targets must be distinct files")
	}
	if !coUpdateSHA256Re.MatchString(strings.TrimSpace(spec.DaemonExpectedSHA256)) {
		return CoUpdateResult{}, errors.New("co-update requires a valid 64-hex daemon expected SHA-256 digest")
	}

	rename := ops.RenameFunc
	if rename == nil {
		rename = os.Rename
	}
	shutdownTimeout := spec.ShutdownTimeout
	if shutdownTimeout <= 0 {
		shutdownTimeout = defaultCoUpdateShutdown
	}
	restartTimeout := spec.RestartTimeout
	if restartTimeout <= 0 {
		restartTimeout = defaultCoUpdateRestart
	}

	// Stage both replacement binaries on their target filesystems before stopping dev0d.
	appNew, err := stageBinaryCopy(appStaged, appTarget, spec.AppExpectedSHA256)
	if err != nil {
		return CoUpdateResult{}, err
	}
	defer func() { _ = os.Remove(appNew) }()

	daemonNew, err := stageBinaryCopy(daemonStaged, daemonTarget, spec.DaemonExpectedSHA256)
	if err != nil {
		return CoUpdateResult{}, err
	}
	defer func() { _ = os.Remove(daemonNew) }()

	// Gracefully stop running dev0d via IPC shutdown with bounded timeout.
	if ops.ShutdownDaemon != nil {
		sCtx, sCancel := context.WithTimeout(ctx, shutdownTimeout)
		stopErr := ops.ShutdownDaemon(sCtx)
		if stopErr != nil && !errors.Is(stopErr, ErrDaemonNotRunning) {
			sCancel()
			return CoUpdateResult{}, fmt.Errorf("graceful dev0d shutdown failed: %w", stopErr)
		}
		if ops.WaitDaemonStop != nil && stopErr == nil {
			if waitErr := ops.WaitDaemonStop(sCtx); waitErr != nil {
				sCancel()
				return CoUpdateResult{}, fmt.Errorf("timed out waiting for dev0d exit: %w", waitErr)
			}
		}
		sCancel()
	}

	appHadExisting, err := fileExistsRegular(appTarget)
	if err != nil {
		return CoUpdateResult{}, err
	}
	daemonHadExisting, err := fileExistsRegular(daemonTarget)
	if err != nil {
		return CoUpdateResult{}, err
	}

	stamp := fmt.Sprintf("%d", time.Now().UnixNano())
	appBak := appTarget + ".bak-" + stamp
	daemonBak := daemonTarget + ".bak-" + stamp

	appBackedUp := false
	daemonBackedUp := false
	appSwapped := false
	daemonSwapped := false

	rollback := func() {
		if daemonSwapped {
			_ = os.Remove(daemonTarget)
			daemonSwapped = false
		}
		if appSwapped {
			_ = os.Remove(appTarget)
			appSwapped = false
		}
		if daemonBackedUp {
			if err := rename(daemonBak, daemonTarget); err == nil {
				daemonBackedUp = false
			}
		}
		if appBackedUp {
			if err := rename(appBak, appTarget); err == nil {
				appBackedUp = false
			}
		}
	}

	if appHadExisting {
		if err := rename(appTarget, appBak); err != nil {
			return CoUpdateResult{}, fmt.Errorf("backup app binary: %w", err)
		}
		appBackedUp = true
	}
	if daemonHadExisting {
		if err := rename(daemonTarget, daemonBak); err != nil {
			rollback()
			return CoUpdateResult{}, fmt.Errorf("backup daemon binary: %w", err)
		}
		daemonBackedUp = true
	}

	if err := rename(appNew, appTarget); err != nil {
		rollback()
		return CoUpdateResult{}, fmt.Errorf("swap app binary: %w", err)
	}
	appSwapped = true

	if err := rename(daemonNew, daemonTarget); err != nil {
		rollback()
		return CoUpdateResult{}, fmt.Errorf("swap daemon binary: %w", err)
	}
	daemonSwapped = true

	var gotDaemonVer string
	if ops.StartDaemon != nil {
		rCtx, rCancel := context.WithTimeout(ctx, restartTimeout)
		startErr := ops.StartDaemon(rCtx, daemonTarget)
		if startErr != nil {
			rCancel()
			rollback()
			if daemonHadExisting {
				bestEffortCtx, bc := context.WithTimeout(context.Background(), restartTimeout)
				_ = ops.StartDaemon(bestEffortCtx, daemonTarget)
				bc()
			}
			return CoUpdateResult{}, fmt.Errorf("start updated dev0d failed (rolled back): %w", startErr)
		}
		if ops.DaemonVersion != nil && strings.TrimSpace(spec.ExpectedVersion) != "" {
			ver, verErr := VerifyDaemonVersion(rCtx, ops.DaemonVersion, spec.ExpectedVersion, restartTimeout)
			rCancel()
			if verErr != nil {
				if ops.ShutdownDaemon != nil {
					stopCtx, sc := context.WithTimeout(context.Background(), shutdownTimeout)
					_ = ops.ShutdownDaemon(stopCtx)
					if ops.WaitDaemonStop != nil {
						_ = ops.WaitDaemonStop(stopCtx)
					}
					sc()
				}
				rollback()
				if daemonHadExisting {
					bestEffortCtx, bc := context.WithTimeout(context.Background(), restartTimeout)
					_ = ops.StartDaemon(bestEffortCtx, daemonTarget)
					bc()
				}
				return CoUpdateResult{}, fmt.Errorf("updated dev0d failed version check (rolled back): %w", verErr)
			}
			gotDaemonVer = ver
		} else {
			rCancel()
		}
	} else if ops.DaemonVersion != nil && strings.TrimSpace(spec.ExpectedVersion) != "" {
		ver, verErr := VerifyDaemonVersion(ctx, ops.DaemonVersion, spec.ExpectedVersion, restartTimeout)
		if verErr != nil {
			rollback()
			return CoUpdateResult{}, fmt.Errorf("updated dev0d failed version check (rolled back): %w", verErr)
		}
		gotDaemonVer = ver
	}

	if appBackedUp {
		_ = os.Remove(appBak)
	}
	if daemonBackedUp {
		_ = os.Remove(daemonBak)
	}
	return CoUpdateResult{
		SwappedApp:    true,
		SwappedDaemon: true,
		DaemonVersion: gotDaemonVer,
	}, nil
}

// StartDaemonAtPath launches the explicit dev0d binary at daemonPath detached and waits for IPC readiness.
func StartDaemonAtPath(ctx context.Context, daemonPath, endpoint string) error {
	cleanBin, err := validateCoUpdatePath("daemon executable", daemonPath, true)
	if err != nil {
		return err
	}
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		ep, err = daemon.DefaultEndpoint()
		if err != nil {
			return err
		}
	}
	client := daemon.NewClient(ep, daemon.DefaultDialTimeout)
	if client.Ping(ctx) == nil {
		return nil
	}
	args := []string{}
	if strings.TrimSpace(endpoint) != "" {
		args = append(args, "-socket", ep)
	}
	// #nosec G204 -- cleanBin is validated by validateCoUpdatePath as a regular non-symlink local file.
	cmd := exec.CommandContext(context.Background(), cleanBin, args...)
	winproc.ConfigureHiddenWindow(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch dev0d (%s): %w", cleanBin, err)
	}
	_ = cmd.Process.Release()

	waitBudget := daemonBootWait
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl); rem > 0 && rem < waitBudget {
			waitBudget = rem
		}
	}
	deadline := time.Now().Add(waitBudget)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pCtx, cancel := context.WithTimeout(ctx, daemon.DefaultDialTimeout)
		pErr := client.Ping(pCtx)
		cancel()
		if pErr == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("dev0d (%s) started but did not respond on %s within %s", cleanBin, ep, waitBudget)
}

// DefaultCoUpdateOps returns CoUpdateOps wired to explicit daemonPath launches and PID-verified shutdown.
func DefaultCoUpdateOps(endpoint string) CoUpdateOps {
	return CoUpdateOps{
		ShutdownDaemon: func(ctx context.Context) error {
			return stopDaemonGracefully(ctx, endpoint, defaultCoUpdateShutdown)
		},
		StartDaemon: func(ctx context.Context, daemonPath string) error {
			return StartDaemonAtPath(ctx, daemonPath, endpoint)
		},
		DaemonVersion: func(ctx context.Context) (string, error) {
			ep := strings.TrimSpace(endpoint)
			if ep == "" {
				var err error
				ep, err = daemon.DefaultEndpoint()
				if err != nil {
					return "", err
				}
			}
			st, err := daemon.NewClient(ep, daemon.DefaultDialTimeout).Status(ctx)
			if err != nil {
				return "", err
			}
			return st.Version, nil
		},
	}
}

// CleanupOrphanedBackupExecutables removes orphaned `<prefix>.bak-<digits>` files left behind
// after Windows/POSIX binary swaps (best-effort; files still held open by the OS are skipped).
func CleanupOrphanedBackupExecutables(targetDir string, prefixes ...string) (int, error) {
	dir := strings.TrimSpace(targetDir)
	if dir == "" {
		return 0, nil
	}
	if len(prefixes) == 0 {
		prefixes = []string{"dev0.exe", "dev0d.exe", "dev0", "dev0d"}
	}
	normPrefixes := make([]string, 0, len(prefixes))
	for _, p := range prefixes {
		if clean := strings.ToLower(strings.TrimSpace(p)); clean != "" {
			normPrefixes = append(normPrefixes, clean+".bak-")
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := entry.Name()
		low := strings.ToLower(name)
		matched := false
		for _, pref := range normPrefixes {
			if strings.HasPrefix(low, pref) {
				stamp := low[len(pref):]
				if isAllASCIIDigits(stamp) {
					matched = true
					break
				}
			}
		}
		if !matched {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err == nil {
			removed++
		}
	}
	return removed, nil
}

func isAllASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func stopDaemonGracefully(ctx context.Context, endpoint string, timeout time.Duration) error {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		var err error
		ep, err = daemon.DefaultEndpoint()
		if err != nil {
			return err
		}
	}
	if timeout <= 0 {
		timeout = defaultCoUpdateShutdown
	}
	sCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := daemon.NewClient(ep, daemon.DefaultDialTimeout)
	status, err := client.Status(sCtx)
	if err != nil {
		return nil // not running or unreachable; safe to proceed
	}
	pid := status.PID
	if err := client.Shutdown(sCtx); err != nil {
		return fmt.Errorf("shutdown dev0d: %w", err)
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		_, statusErr := client.Status(sCtx)
		pidAlive := pid > 0 && processAliveFn(pid)
		if statusErr != nil && !pidAlive {
			return nil
		}
		select {
		case <-sCtx.Done():
			return fmt.Errorf("dev0d (pid %d) did not exit within %s", pid, timeout)
		case <-ticker.C:
		}
	}
}
