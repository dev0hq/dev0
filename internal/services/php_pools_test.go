package services

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
)

func TestPHPPoolValidationAndListing(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{
		BaseDir:     dir,
		LogsDir:     filepath.Join(dir, "logs"),
		RuntimesDir: filepath.Join(dir, "runtimes"),
	}
	mgr, err := NewManager(paths, "127.0.0.1", nil, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	if _, err := mgr.StartPHPPool("", "php-cgi.exe", 9080); err == nil {
		t.Fatalf("expected error for empty version")
	}
	if _, err := mgr.StartPHPPool("8.3", "php-cgi.exe", 80); err == nil {
		t.Fatalf("expected error for privileged port < 1024")
	}
	if _, err := mgr.StartPHPPool("8.3", `\\evil\share\php-cgi.exe`, 9080); err == nil {
		t.Fatalf("expected error for UNC path")
	}
	fakeMissing := filepath.Join(dir, "missing-php-cgi.exe")
	if _, err := mgr.StartPHPPool("8.3", fakeMissing, 9080); err == nil {
		t.Fatalf("expected error for missing executable")
	}

	specs := []PHPPoolSpec{
		{Version: "8.3", CGIExe: filepath.Join(dir, "php83.exe"), Port: 9083, SiteCount: 2},
		{Version: "8.2", CGIExe: "", Port: 9082, SiteCount: 0},
	}
	if err := os.WriteFile(specs[0].CGIExe, []byte("stub"), 0o644); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	pools := mgr.ListPHPPools(specs)
	if len(pools) != 2 {
		t.Fatalf("expected 2 pools, got %d", len(pools))
	}
	if pools[0].Version != "8.2" || pools[0].Status != "missing" {
		t.Fatalf("unexpected pool[0]: %+v", pools[0])
	}
	if pools[1].Version != "8.3" || pools[1].Status != "stopped" || pools[1].SiteCount != 2 {
		t.Fatalf("unexpected pool[1]: %+v", pools[1])
	}
}

func TestRotateServiceLogWithKeep(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "nginx.log")
	payload := make([]byte, 1024)
	for i := range payload {
		payload[i] = 'a'
	}
	for i := 0; i < 4; i++ {
		if err := os.WriteFile(logPath, payload, 0o644); err != nil {
			t.Fatalf("write log: %v", err)
		}
		f, err := openServiceLogWithRotation(logPath, 512, 2)
		if err != nil {
			t.Fatalf("openServiceLogWithRotation: %v", err)
		}
		_ = f.Close()
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	baks := 0
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".log" {
			baks++
		}
	}
	if baks > 2 {
		t.Fatalf("expected at most 2 rotated backups, found %d", baks)
	}
}

func TestStopPHPPoolClearsStaleError(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{
		BaseDir:     dir,
		LogsDir:     filepath.Join(dir, "logs"),
		RuntimesDir: filepath.Join(dir, "runtimes"),
	}
	mgr, err := NewManager(paths, "127.0.0.1", nil, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	mgr.mu.Lock()
	mgr.poolErrs["8.3"] = "stale start error"
	mgr.phpPools["8.3"] = &procEntry{port: 9083}
	mgr.mu.Unlock()

	if err := mgr.StopPHPPool("8.3"); err != nil {
		t.Fatalf("StopPHPPool: %v", err)
	}
	mgr.mu.RLock()
	gotErr := mgr.poolErrs["8.3"]
	mgr.mu.RUnlock()
	if gotErr != "" {
		t.Fatalf("expected stale pool error cleared, got %q", gotErr)
	}
}

func TestPHPPoolEnvSetsUnlimitedMaxRequests(t *testing.T) {
	got := phpPoolEnv([]string{"PATH=/usr/bin", "PHP_FCGI_MAX_REQUESTS=500"})
	count := 0
	for _, kv := range got {
		if strings.HasPrefix(strings.ToUpper(kv), "PHP_FCGI_MAX_REQUESTS=") {
			count++
			if kv != "PHP_FCGI_MAX_REQUESTS=0" {
				t.Fatalf("expected PHP_FCGI_MAX_REQUESTS=0, got %q", kv)
			}
		}
	}
	if count != 1 {
		t.Fatalf("expected exactly 1 PHP_FCGI_MAX_REQUESTS entry, got %d (%v)", count, got)
	}

	added := phpPoolEnv([]string{"PATH=/usr/bin"})
	found := false
	for _, kv := range added {
		if kv == "PHP_FCGI_MAX_REQUESTS=0" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected PHP_FCGI_MAX_REQUESTS=0 appended, got %v", added)
	}
}

func TestPHPPoolAutoRestartBoundedAndStopCancels(t *testing.T) {
	prevBackoff := restartBackoffBase
	restartBackoffBase = 5 * time.Millisecond
	t.Cleanup(func() { restartBackoffBase = prevBackoff })

	dir := t.TempDir()
	paths := config.Paths{
		BaseDir:     dir,
		LogsDir:     filepath.Join(dir, "logs"),
		RuntimesDir: filepath.Join(dir, "runtimes"),
	}
	if err := os.MkdirAll(paths.LogsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mgr, err := NewManager(paths, "127.0.0.1", nil, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	// os.Args[0] (the Go test binary) exits non-zero immediately when given "-b 127.0.0.1:...".
	exePath, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	events := make(chan string, 32)
	mgr.SetOnStateChange(func(id, event, _ string) {
		if id == "php:8.4" {
			events <- event
		}
	})

	if _, err := mgr.StartPHPPool("8.4", exePath, 49284); err != nil {
		t.Fatalf("StartPHPPool: %v", err)
	}

	deadline := time.After(5 * time.Second)
	restarts := 0
	exhausted := false
	for !exhausted {
		select {
		case ev := <-events:
			if ev == "restarted" {
				restarts++
			}
			if ev == "restart-exhausted" {
				exhausted = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for PHP pool restart-exhausted (restarts=%d)", restarts)
		}
	}
	if restarts != maxAutoRestarts {
		t.Fatalf("expected %d auto-restarts before exhaustion, got %d", maxAutoRestarts, restarts)
	}

	// Verify StopPHPPool clears error and prevents any further restarts.
	if err := mgr.StopPHPPool("8.4"); err != nil {
		t.Fatalf("StopPHPPool: %v", err)
	}
	mgr.mu.RLock()
	gotErr := mgr.poolErrs["8.4"]
	mgr.mu.RUnlock()
	if gotErr != "" {
		t.Fatalf("expected StopPHPPool to clear poolErrs, got %q", gotErr)
	}
}

func TestPHPPoolWorkersClampEnvAndRoundRobin(t *testing.T) {
	if got := ClampPHPPoolWorkers(0); got != 1 {
		t.Fatalf("ClampPHPPoolWorkers(0) = %d, want 1", got)
	}
	if got := ClampPHPPoolWorkers(-3); got != 1 {
		t.Fatalf("ClampPHPPoolWorkers(-3) = %d, want 1", got)
	}
	if got := ClampPHPPoolWorkers(3); got != 3 {
		t.Fatalf("ClampPHPPoolWorkers(3) = %d, want 3", got)
	}
	if got := ClampPHPPoolWorkers(99); got != 4 {
		t.Fatalf("ClampPHPPoolWorkers(99) = %d, want 4", got)
	}

	env := phpPoolEnvWithWorkers([]string{"PATH=/bin"}, 6)
	var hasMaxReq, hasChildren bool
	for _, kv := range env {
		if kv == "PHP_FCGI_MAX_REQUESTS=0" {
			hasMaxReq = true
		}
		if kv == "PHP_FCGI_CHILDREN=4" {
			hasChildren = true
		}
	}
	if !hasMaxReq || !hasChildren {
		t.Fatalf("expected PHP_FCGI_MAX_REQUESTS=0 and PHP_FCGI_CHILDREN=4 in %v", env)
	}

	// Verify allocatePoolWorkerPorts allocates distinct non-reserved ports.
	reserved := map[int]bool{9080: true}
	ports, err := allocatePoolWorkerPorts("127.0.0.1", 4, reserved)
	if err != nil {
		t.Fatalf("allocatePoolWorkerPorts: %v", err)
	}
	if len(ports) != 4 {
		t.Fatalf("got %d ports, want 4", len(ports))
	}
	seen := make(map[int]bool)
	for _, p := range ports {
		if p < 1024 || p == 9080 || seen[p] {
			t.Fatalf("invalid or duplicate worker port %d in %v", p, ports)
		}
		seen[p] = true
	}

	// Verify servePoolRoundRobin balances across 2 mock workers and shuts down cleanly.
	var backendPorts []int
	for i := 1; i <= 2; i++ {
		bln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen backend %d: %v", i, err)
		}
		defer func() { _ = bln.Close() }()
		backendPorts = append(backendPorts, bln.Addr().(*net.TCPAddr).Port)
		label := fmt.Sprintf("w%d", i)
		go func(l net.Listener, tag string) {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				_, _ = c.Write([]byte(tag))
				_ = c.Close()
			}
		}(bln, label)
	}
	frontLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen front: %v", err)
	}
	go servePoolRoundRobin(frontLn, "127.0.0.1", backendPorts)
	defer func() { _ = frontLn.Close() }()

	hits := map[string]int{}
	for i := 0; i < 4; i++ {
		conn, err := net.DialTimeout("tcp", frontLn.Addr().String(), time.Second)
		if err != nil {
			t.Fatalf("dial front %d: %v", i, err)
		}
		b, _ := io.ReadAll(conn)
		_ = conn.Close()
		hits[string(b)]++
	}
	if hits["w1"] != 2 || hits["w2"] != 2 {
		t.Fatalf("expected balanced 2/2 round-robin hits, got %v", hits)
	}

	// Verify Manager worker preference clamping and listing.
	dir := t.TempDir()
	mgr, err := NewManager(config.Paths{
		BaseDir:     dir,
		LogsDir:     filepath.Join(dir, "logs"),
		RuntimesDir: filepath.Join(dir, "runtimes"),
	}, "127.0.0.1", nil, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	if got := mgr.SetPHPPoolWorkers("8.3", 8); got != 4 {
		t.Fatalf("SetPHPPoolWorkers(8.3, 8) = %d, want 4", got)
	}
	if got := mgr.GetPHPPoolWorkers("8.3"); got != 4 {
		t.Fatalf("GetPHPPoolWorkers(8.3) = %d, want 4", got)
	}
	stubExe := filepath.Join(dir, "php-cgi-stub.exe")
	if err := os.WriteFile(stubExe, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	listed := mgr.ListPHPPools([]PHPPoolSpec{{Version: "8.3", CGIExe: stubExe, Port: 49283, SiteCount: 1}})
	if len(listed) != 1 || listed[0].Workers != 4 {
		t.Fatalf("expected listed pool workers=4, got %+v", listed)
	}
}

func TestStopPHPPoolAwaitsDoneChannel(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(config.Paths{
		BaseDir:     dir,
		LogsDir:     filepath.Join(dir, "logs"),
		RuntimesDir: filepath.Join(dir, "runtimes"),
	}, "127.0.0.1", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	done := make(chan struct{})
	mgr.mu.Lock()
	mgr.phpPools = map[string]*procEntry{
		"8.3": {done: done, port: 9083},
	}
	mgr.mu.Unlock()

	returned := make(chan error, 1)
	go func() {
		returned <- mgr.StopPHPPool("8.3")
	}()

	select {
	case err := <-returned:
		t.Fatalf("StopPHPPool returned before entry.done closed: %v", err)
	case <-time.After(80 * time.Millisecond):
	}
	close(done)
	select {
	case err := <-returned:
		if err != nil {
			t.Fatalf("StopPHPPool returned error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("StopPHPPool did not return after entry.done closed")
	}
}

func TestDiscoverHomebrewPHPBinsAndFPMArgs(t *testing.T) {
	root := t.TempDir()
	bin83 := filepath.Join(root, "php@8.3", "bin")
	sbin84 := filepath.Join(root, "php@8.4", "sbin")
	for _, d := range []string{bin83, sbin84} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got := discoverHomebrewPHPBinsIn(root)
	if len(got) != 2 || got[0] != sbin84 || got[1] != bin83 {
		t.Fatalf("unexpected Homebrew PHP bins: %v", got)
	}
	if !isPHPFPMBinary("/opt/homebrew/opt/php@8.3/sbin/php-fpm") || !isPHPFPMBinary("php-fpm8.3") || isPHPFPMBinary("php-cgi.exe") {
		t.Fatal("isPHPFPMBinary classification mismatch")
	}
	cgiArgs, err := phpPoolWorkerArgs("8.3", "/usr/bin/php-cgi", "127.0.0.1", 9083, 2, t.TempDir())
	if err != nil || len(cgiArgs) != 2 || cgiArgs[0] != "-b" || cgiArgs[1] != "127.0.0.1:9083" {
		t.Fatalf("unexpected php-cgi args: %v err=%v", cgiArgs, err)
	}
	logsDir := t.TempDir()
	fpmArgs, err := phpPoolWorkerArgs("8.3", "/opt/homebrew/opt/php@8.3/sbin/php-fpm", "127.0.0.1", 9083, 2, logsDir)
	if err != nil || len(fpmArgs) != 3 || fpmArgs[0] != "-F" || fpmArgs[1] != "-y" {
		t.Fatalf("unexpected php-fpm args: %v err=%v", fpmArgs, err)
	}
	confBytes, err := os.ReadFile(fpmArgs[2])
	if err != nil {
		t.Fatalf("read generated php-fpm conf: %v", err)
	}
	conf := string(confBytes)
	if !strings.Contains(conf, "daemonize = no") || !strings.Contains(conf, "listen = 127.0.0.1:9083") || !strings.Contains(conf, "pm.max_children = 2") {
		t.Fatalf("unexpected php-fpm conf:\n%s", conf)
	}
}

func TestResolvePHPPoolBinaryPreservesExplicitPaths(t *testing.T) {
	unc := `\\evil\share\php-cgi.exe`
	if got := ResolvePHPPoolBinary(unc); got != unc {
		t.Fatalf("expected UNC path preserved verbatim, got %q", got)
	}
	missing := filepath.Join(t.TempDir(), "does-not-exist-php-bin")
	if got := ResolvePHPPoolBinary(missing); got != missing {
		t.Fatalf("expected missing explicit path preserved verbatim, got %q", got)
	}
}

func TestDiscoverHomebrewPHPBinsInMultipleRootsAndNoDoubleWaitSpam(t *testing.T) {
	r1 := t.TempDir()
	r2 := t.TempDir()
	b1 := filepath.Join(r1, "php@8.2", "bin")
	b2 := filepath.Join(r2, "php@8.4", "sbin")
	for _, d := range []string{b1, b2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got := discoverHomebrewPHPBinsInRoots([]string{r1, r2, filepath.Join(t.TempDir(), "missing")})
	if len(got) != 2 {
		t.Fatalf("expected 2 discovered bins across roots, got %v", got)
	}

	// Verify restartPoolWorkerWithBackoff retries cleanly without double-Wait() panic or crash spam.
	prevBackoff := restartBackoffBase
	restartBackoffBase = 2 * time.Millisecond
	t.Cleanup(func() { restartBackoffBase = prevBackoff })

	dir := t.TempDir()
	mgr, err := NewManager(config.Paths{
		BaseDir:     dir,
		LogsDir:     filepath.Join(dir, "logs"),
		RuntimesDir: filepath.Join(dir, "runtimes"),
	}, "127.0.0.1", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	var events []string
	mgr.SetOnStateChange(func(id, ev, _ string) {
		if id == "php:8.3" {
			events = append(events, ev)
		}
	})
	entry := &procEntry{gen: 1}
	mgr.mu.Lock()
	mgr.stopGen["php-pool:8.3"] = 1
	mgr.phpPools["8.3"] = entry
	mgr.mu.Unlock()

	restarts := 0
	badExe := filepath.Join(dir, "does-not-exist-php-cgi.exe")
	cmd, ok := mgr.restartPoolWorkerWithBackoff("8.3", "8.3", badExe, entry, 1, 49291, "127.0.0.1", 1024, 1, nil, &restarts)
	if ok || cmd != nil {
		t.Fatalf("expected restart failure to return (nil, false), got (%v, %v)", cmd, ok)
	}
	if restarts != maxAutoRestarts {
		t.Fatalf("expected %d restart attempts, got %d", maxAutoRestarts, restarts)
	}
	if len(events) != 1 || events[0] != "restart-exhausted" {
		t.Fatalf("expected single restart-exhausted event with zero crash spam, got %v", events)
	}
}
