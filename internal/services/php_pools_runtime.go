package services

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dev0hq/dev0/internal/winproc"
)

const phpPoolConnIdleTimeout = 60 * time.Second

type phpPoolRuntime struct {
	workers     int
	workerPorts []int
	cmds        []*exec.Cmd
	extraCmds   []*exec.Cmd
	lbListener  net.Listener
}

var (
	phpPoolMetaMu      sync.Mutex
	phpPoolRuntimes    = make(map[*Manager]map[string]*phpPoolRuntime)
	phpPoolWorkerPrefs = make(map[*Manager]map[string]int)
)

func normalizePHPVersionKey(ver string) string { return strings.ToLower(strings.TrimSpace(ver)) }
func phpPoolGenKey(key string) string          { return "php-pool:" + key }

func setEnvVar(base []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(base)+1)
	replaced := false
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok && (k == key || (runtime.GOOS == "windows" && strings.EqualFold(k, key))) {
			if !replaced {
				out = append(out, prefix+value)
				replaced = true
			}
			continue
		}
		out = append(out, kv)
	}
	if !replaced {
		out = append(out, prefix+value)
	}
	return out
}

func phpPoolEnv(base []string) []string {
	return setEnvVar(base, "PHP_FCGI_MAX_REQUESTS", "0")
}

func phpPoolEnvWithWorkers(base []string, workers int) []string {
	return setEnvVar(phpPoolEnv(base), "PHP_FCGI_CHILDREN", strconv.Itoa(ClampPHPPoolWorkers(workers)))
}

// SetPHPPoolWorkers records the desired worker count (clamped to 1..4) for version.
func (m *Manager) SetPHPPoolWorkers(version string, workers int) int {
	clamped := ClampPHPPoolWorkers(workers)
	if key := normalizePHPVersionKey(version); key != "" {
		phpPoolMetaMu.Lock()
		if phpPoolWorkerPrefs[m] == nil {
			phpPoolWorkerPrefs[m] = make(map[string]int)
		}
		phpPoolWorkerPrefs[m][key] = clamped
		phpPoolMetaMu.Unlock()
	}
	return clamped
}

// GetPHPPoolWorkers returns the configured worker count (1..4) for version.
func (m *Manager) GetPHPPoolWorkers(version string) int {
	key := normalizePHPVersionKey(version)
	if key == "" {
		return MinPHPPoolWorkers
	}
	phpPoolMetaMu.Lock()
	n := phpPoolWorkerPrefs[m][key]
	phpPoolMetaMu.Unlock()
	return ClampPHPPoolWorkers(n)
}

func (m *Manager) setPoolRuntime(key string, rt *phpPoolRuntime) {
	phpPoolMetaMu.Lock()
	defer phpPoolMetaMu.Unlock()
	if rt == nil {
		if sub := phpPoolRuntimes[m]; sub != nil {
			delete(sub, key)
			if len(sub) == 0 {
				delete(phpPoolRuntimes, m)
			}
		}
		return
	}
	if phpPoolRuntimes[m] == nil {
		phpPoolRuntimes[m] = make(map[string]*phpPoolRuntime)
	}
	phpPoolRuntimes[m][key] = rt
}

func (m *Manager) getPoolRuntime(key string) *phpPoolRuntime {
	phpPoolMetaMu.Lock()
	defer phpPoolMetaMu.Unlock()
	return phpPoolRuntimes[m][key]
}

func (m *Manager) popPoolRuntime(key string) *phpPoolRuntime {
	phpPoolMetaMu.Lock()
	defer phpPoolMetaMu.Unlock()
	sub := phpPoolRuntimes[m]
	if sub == nil {
		return nil
	}
	rt := sub[key]
	delete(sub, key)
	if len(sub) == 0 {
		delete(phpPoolRuntimes, m)
	}
	return rt
}

func (m *Manager) reservedWorkerPorts(excludeKey string) map[int]bool {
	phpPoolMetaMu.Lock()
	defer phpPoolMetaMu.Unlock()
	used := make(map[int]bool)
	for k, rt := range phpPoolRuntimes[m] {
		if k == excludeKey || rt == nil {
			continue
		}
		for _, p := range rt.workerPorts {
			used[p] = true
		}
	}
	return used
}

func allocatePoolWorkerPorts(bindAddr string, count int, reserved map[int]bool) ([]int, error) {
	lns := make([]net.Listener, 0, count)
	ports := make([]int, 0, count)
	defer func() {
		for _, ln := range lns {
			_ = ln.Close()
		}
	}()
	var lc net.ListenConfig
	for len(ports) < count {
		ln, err := lc.Listen(context.Background(), "tcp", net.JoinHostPort(bindAddr, "0"))
		if err != nil {
			return nil, fmt.Errorf("allocate worker port: %w", err)
		}
		lns = append(lns, ln)
		if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok && tcpAddr.Port >= 1024 && !reserved[tcpAddr.Port] {
			reserved[tcpAddr.Port] = true
			ports = append(ports, tcpAddr.Port)
		}
	}
	return ports, nil
}

func servePoolRoundRobin(ln net.Listener, bindAddr string, workerPorts []int) {
	var rr atomic.Uint64
	for {
		client, err := ln.Accept()
		if err != nil {
			return
		}
		go forwardPoolConn(client, bindAddr, workerPorts, int((rr.Add(1)-1)%uint64(len(workerPorts))))
	}
}

type idleDeadlineReader struct {
	r       io.Reader
	c1      net.Conn
	c2      net.Conn
	timeout time.Duration
}

func (dr idleDeadlineReader) Read(p []byte) (int, error) {
	deadline := time.Now().Add(dr.timeout)
	_ = dr.c1.SetReadDeadline(deadline)
	_ = dr.c2.SetWriteDeadline(deadline)
	n, err := dr.r.Read(p)
	if n > 0 {
		deadline = time.Now().Add(dr.timeout)
		_ = dr.c1.SetDeadline(deadline)
		_ = dr.c2.SetDeadline(deadline)
	}
	return n, err
}

func forwardPoolConn(client net.Conn, bindAddr string, workerPorts []int, startIdx int) {
	defer func() { _ = client.Close() }()
	var backend net.Conn
	d := net.Dialer{Timeout: 2 * time.Second}
	for i := 0; i < len(workerPorts); i++ {
		addr := net.JoinHostPort(bindAddr, strconv.Itoa(workerPorts[(startIdx+i)%len(workerPorts)]))
		if conn, err := d.DialContext(context.Background(), "tcp", addr); err == nil {
			backend = conn
			break
		}
	}
	if backend == nil {
		return
	}
	defer func() { _ = backend.Close() }()
	initDeadline := time.Now().Add(phpPoolConnIdleTimeout)
	_ = client.SetDeadline(initDeadline)
	_ = backend.SetDeadline(initDeadline)
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(backend, idleDeadlineReader{r: client, c1: client, c2: backend, timeout: phpPoolConnIdleTimeout})
		if tc, ok := backend.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		close(done)
	}()
	_, _ = io.Copy(client, idleDeadlineReader{r: backend, c1: backend, c2: client, timeout: phpPoolConnIdleTimeout})
	if tc, ok := client.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	<-done
}

func safePHPPoolLogName(ver string) string {
	r := strings.NewReplacer(":", "-", "/", "-", "\\", "-", " ", "_", "..", "_")
	return "php-pool-" + r.Replace(ver) + ".log"
}

func validatePHPPoolArgs(version, cgiExe string, port int) (key, cleanExe string, err error) {
	key = normalizePHPVersionKey(version)
	if key == "" {
		return "", "", fmt.Errorf("PHP pool version cannot be empty")
	}
	if port < 1024 || port > 65535 {
		return "", "", fmt.Errorf("PHP pool port %d must be between 1024 and 65535", port)
	}
	rawExe := strings.TrimSpace(cgiExe)
	if rawExe == "" {
		return "", "", fmt.Errorf("PHP %s cgi executable path is empty", version)
	}
	cleanExe = filepath.Clean(rawExe)
	if isUNCOrDevicePath(rawExe) || isUNCOrDevicePath(cleanExe) {
		return "", "", fmt.Errorf("UNC or device paths are not allowed: %q", cgiExe)
	}
	info, statErr := os.Stat(cleanExe)
	if statErr != nil {
		return "", "", fmt.Errorf("PHP %s cgi executable not accessible: %w", version, statErr)
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("PHP %s cgi executable must be a regular file: %q", version, cgiExe)
	}
	return key, cleanExe, nil
}

func cleanupPoolProcs(lbLn net.Listener, job *winproc.JobObject, cmds []*exec.Cmd, wait bool) {
	if lbLn != nil {
		_ = lbLn.Close()
	}
	if job != nil {
		_ = job.Close()
	}
	for _, c := range cmds {
		if c != nil && c.Process != nil {
			_ = c.Process.Kill()
		}
		if wait && c != nil {
			_ = c.Wait()
		}
	}
}

func (m *Manager) replacePoolWorkerCmd(key string, idx int, cmd *exec.Cmd) {
	phpPoolMetaMu.Lock()
	if rt := phpPoolRuntimes[m][key]; rt != nil {
		if idx >= 0 && idx < len(rt.cmds) {
			rt.cmds[idx] = cmd
		}
		if idx >= 1 && idx-1 < len(rt.extraCmds) {
			rt.extraCmds[idx-1] = cmd
		}
	}
	phpPoolMetaMu.Unlock()
}

func (m *Manager) poolWorkerCmdsSnapshot(rt *phpPoolRuntime) []*exec.Cmd {
	if rt == nil {
		return nil
	}
	phpPoolMetaMu.Lock()
	defer phpPoolMetaMu.Unlock()
	out := make([]*exec.Cmd, 0, len(rt.cmds)+len(rt.extraCmds))
	out = append(out, rt.cmds...)
	for _, c := range rt.extraCmds {
		if c != nil {
			out = append(out, c)
		}
	}
	return out
}

func (m *Manager) startPoolWorkerCmd(key, cleanExe, bindAddr string, workerPort int, maxBytes int64, keep int, job *winproc.JobObject) (*exec.Cmd, error) {
	var lf *os.File
	if f, lerr := openServiceLogWithRotation(filepath.Join(m.paths.LogsDir, safePHPPoolLogName(key)), maxBytes, keep); lerr == nil {
		lf = f
	}
	defer func() {
		if lf != nil {
			_ = lf.Close()
		}
	}()
	c := exec.CommandContext(context.Background(), cleanExe, "-b", net.JoinHostPort(bindAddr, strconv.Itoa(workerPort)))
	winproc.ConfigureHiddenProcessGroup(c)
	c.Dir = filepath.Dir(cleanExe)
	c.Env = phpPoolEnvWithWorkers(os.Environ(), 1)
	if lf != nil {
		c.Stdout, c.Stderr = lf, lf
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	if job != nil {
		_ = job.Assign(c)
	}
	return c, nil
}

func waitPoolCmds(cmds []*exec.Cmd) error {
	if len(cmds) == 0 {
		return nil
	}
	if len(cmds) == 1 {
		return cmds[0].Wait()
	}
	errCh := make(chan error, len(cmds))
	for _, c := range cmds {
		go func(proc *exec.Cmd) { errCh <- proc.Wait() }(c)
	}
	var firstErr error
	for range cmds {
		if e := <-errCh; e != nil && firstErr == nil {
			firstErr = e
		}
	}
	return firstErr
}
