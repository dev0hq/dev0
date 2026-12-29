package share

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/registry"
	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	maxTunnelLineBytes    = 1 << 20 // 1 MiB
	tunnelURLOverlapBytes = 256
	maxRecentTunnels      = 20
	maxDiagLines          = 12
	tunnelWaitTimeout     = 2 * time.Second
)

// StartOptions configures optional named/reserved tunnel settings and secret auth tokens.
// AuthToken is passed strictly via provider environment variables and never in CLI argv.
type StartOptions struct {
	Subdomain  string `json:"subdomain,omitempty"`
	Domain     string `json:"domain,omitempty"`
	HostHeader string `json:"hostHeader,omitempty"`
	AuthToken  string `json:"-"`
}

// TunnelInfo describes an active temporary HTTPS share tunnel for a local .test site.
type TunnelInfo struct {
	Site      string `json:"site"`
	Provider  string `json:"provider"`
	LocalURL  string `json:"localUrl"`
	PublicURL string `json:"publicUrl"`
	Subdomain string `json:"subdomain,omitempty"`
	Domain    string `json:"domain,omitempty"`
	PID       int    `json:"pid"`
	StartedAt string `json:"startedAt"`
	Status    string `json:"status"` // starting, live, stopped, error
	LastError string `json:"lastError,omitempty"`
}

// ProviderSpec defines how a share tunnel CLI binary is invoked and its public URL extracted.
type ProviderSpec struct {
	Name              string
	BinaryName        string
	InstallHint       string
	BuildArgs         func(localURL string) []string
	BuildArgsWithOpts func(localURL string, opts StartOptions) ([]string, error)
	BuildEnv          func(authToken string) []string
	URLRegex          *regexp.Regexp
	ReadyRegex        *regexp.Regexp
}

var providers = registry.New[ProviderSpec]()

// RegisterProvider allows adding additional tunnel CLIs (e.g., localtunnel, zrok).
func RegisterProvider(spec ProviderSpec) error {
	if strings.TrimSpace(spec.Name) == "" {
		return fmt.Errorf("share provider name cannot be empty")
	}
	if strings.TrimSpace(spec.BinaryName) == "" {
		return fmt.Errorf("share provider %q binary name cannot be empty", spec.Name)
	}
	if spec.BuildArgs == nil {
		return fmt.Errorf("share provider %q requires non-nil BuildArgs", spec.Name)
	}
	if spec.URLRegex == nil {
		return fmt.Errorf("share provider %q requires non-nil URLRegex", spec.Name)
	}
	return providers.Register(spec.Name, spec)
}

// ListProviders returns all registered share tunnel provider keys.
func ListProviders() []string { return providers.Keys() }

type runningTunnel struct {
	info      TunnelInfo
	cmd       *exec.Cmd
	job       *winproc.JobObject
	done      chan struct{}
	diagLines []string
	closeOnce sync.Once
	stopped   bool
}

func (rt *runningTunnel) closeJob() {
	rt.closeOnce.Do(func() {
		if rt.job != nil {
			_ = rt.job.Close()
		}
	})
}

func (rt *runningTunnel) terminate() error {
	jobAssigned := rt.job != nil
	rt.closeJob()
	if !jobAssigned && rt.cmd != nil && rt.cmd.Process != nil {
		if err := rt.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return err
		}
	}
	if rt.done != nil {
		timer := time.NewTimer(tunnelWaitTimeout)
		defer timer.Stop()
		select {
		case <-rt.done:
			return nil
		case <-timer.C:
			if jobAssigned && rt.cmd != nil && rt.cmd.Process != nil {
				if err := rt.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
					return err
				}
			}
		}
	}
	return nil
}

// Manager tracks active and recent share tunnels.
type Manager struct {
	mu       sync.RWMutex
	tunnels  map[string]*runningTunnel
	recent   []TunnelInfo
	onChange func(changed TunnelInfo, all []TunnelInfo)
}

// NewManager creates an empty share tunnel manager.
func NewManager() *Manager {
	return &Manager{tunnels: make(map[string]*runningTunnel)}
}

// SetOnChange registers a callback invoked outside the manager lock whenever tunnel state changes.
func (m *Manager) SetOnChange(fn func(changed TunnelInfo, all []TunnelInfo)) {
	m.mu.Lock()
	m.onChange = fn
	m.mu.Unlock()
}

func (m *Manager) listLocked() []TunnelInfo {
	out := make([]TunnelInfo, 0, len(m.tunnels)+len(m.recent))
	for _, rt := range m.tunnels {
		out = append(out, rt.info)
	}
	out = append(out, m.recent...)
	return out
}

func (m *Manager) emitChange(changed TunnelInfo) {
	m.mu.RLock()
	fn := m.onChange
	if fn == nil {
		m.mu.RUnlock()
		return
	}
	snapshot := m.listLocked()
	m.mu.RUnlock()
	fn(changed, snapshot)
}

func (m *Manager) recordRecentLocked(info TunnelInfo) {
	filtered := m.recent[:0]
	for _, r := range m.recent {
		if r.Site != info.Site {
			filtered = append(filtered, r)
		}
	}
	m.recent = append([]TunnelInfo{info}, filtered...)
	if len(m.recent) > maxRecentTunnels {
		m.recent = append([]TunnelInfo(nil), m.recent[:maxRecentTunnels]...)
	}
}

func (m *Manager) removeRecentLocked(site string) {
	for i, r := range m.recent {
		if r.Site == site {
			m.recent = append(m.recent[:i], m.recent[i+1:]...)
			return
		}
	}
}

// Start launches provider against localURL and captures the public HTTPS URL from stdout/stderr.
func (m *Manager) Start(site, providerName, localURL string, allowedTLDs ...string) (TunnelInfo, error) {
	return m.StartWithOptions(site, providerName, localURL, StartOptions{}, allowedTLDs...)
}

// StartWithOptions launches provider with optional named subdomain/domain and env-injected auth token.
func (m *Manager) StartWithOptions(site, providerName, localURL string, opts StartOptions, allowedTLDs ...string) (TunnelInfo, error) {
	rc, err := buildProviderCommandFull(providerName, localURL, opts, os.Environ(), allowedTLDs...)
	if err != nil {
		return TunnelInfo{}, err
	}
	binPath, err := exec.LookPath(rc.binName)
	if err != nil {
		if rc.installHint != "" {
			return TunnelInfo{}, fmt.Errorf("%s binary not found in PATH — %s", rc.binName, rc.installHint)
		}
		return TunnelInfo{}, fmt.Errorf("%s binary not found in PATH", rc.binName)
	}

	_ = m.Stop(site)

	cmd := exec.CommandContext(context.Background(), binPath, rc.args...)
	cmd.Env = rc.env
	cmd.WaitDelay = tunnelWaitTimeout
	winproc.ConfigureHiddenProcessGroup(cmd)

	stderr, err := cmd.StderrPipe()
	if err != nil {
		return TunnelInfo{}, fmt.Errorf("stderr pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stderr.Close()
		return TunnelInfo{}, fmt.Errorf("stdout pipe: %w", err)
	}
	job, _ := winproc.NewJobObject()
	if err := cmd.Start(); err != nil {
		_ = stderr.Close()
		_ = stdout.Close()
		if job != nil {
			_ = job.Close()
		}
		return TunnelInfo{}, err
	}
	if job != nil {
		if err := job.Assign(cmd); err != nil {
			_ = job.Close()
			job = nil
		}
	}

	rt := &runningTunnel{
		info: TunnelInfo{
			Site:      site,
			Provider:  providerName,
			LocalURL:  localURL,
			Subdomain: rc.cleanSub,
			Domain:    rc.cleanDomain,
			PID:       cmd.Process.Pid,
			StartedAt: time.Now().UTC().Format(time.RFC3339),
			Status:    "starting",
		},
		cmd:  cmd,
		job:  job,
		done: make(chan struct{}),
	}
	initial := rt.info
	m.mu.Lock()
	old := m.tunnels[site]
	if old != nil {
		old.stopped = true
	}
	m.removeRecentLocked(site)
	m.tunnels[site] = rt
	m.mu.Unlock()
	if old != nil {
		_ = old.terminate()
	}
	m.emitChange(initial)

	var wg sync.WaitGroup
	onMatch := func(match string) {
		var updated TunnelInfo
		notify := false
		m.mu.Lock()
		if m.tunnels[site] == rt && rt.info.PublicURL == "" {
			rt.info.PublicURL = match
			if rt.info.Status == "starting" {
				rt.info.Status = "live"
			}
			updated = rt.info
			notify = true
		}
		m.mu.Unlock()
		if notify {
			m.emitChange(updated)
		}
	}
	onLine := func(rawLine string) {
		ln := redactSecret(strings.TrimSpace(rawLine), rc.cleanToken)
		if ln == "" {
			return
		}
		var updated TunnelInfo
		notify := false
		m.mu.Lock()
		if m.tunnels[site] == rt {
			rt.diagLines = append(rt.diagLines, ln)
			if len(rt.diagLines) > maxDiagLines {
				rt.diagLines = append([]string(nil), rt.diagLines[len(rt.diagLines)-maxDiagLines:]...)
			}
			if rc.readyRe != nil && rt.info.Status == "starting" && rc.readyRe.MatchString(ln) {
				rt.info.Status = "live"
				if rt.info.PublicURL == "" && rt.info.Domain != "" {
					rt.info.PublicURL = "https://" + rt.info.Domain
				}
				updated = rt.info
				notify = true
			}
		}
		m.mu.Unlock()
		if notify {
			m.emitChange(updated)
		}
	}
	if stdout != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			scanPipe(stdout, rc.urlRe, onMatch, onLine)
		}()
	}
	if stderr != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			scanPipe(stderr, rc.urlRe, onMatch, onLine)
		}()
	}
	go func() {
		defer close(rt.done)
		wg.Wait()
		werr := cmd.Wait()
		rt.closeJob()
		var finalInfo TunnelInfo
		notify := false
		m.mu.Lock()
		if m.tunnels[site] == rt {
			rt.info.PID = 0
			delete(m.tunnels, site)
			if !rt.stopped {
				rt.info.Status = "stopped"
				if werr != nil && !strings.Contains(werr.Error(), "killed") {
					rt.info.Status = "error"
					rt.info.LastError = extractDiagnosticError(rt.diagLines, werr.Error(), rc.cleanToken)
				} else if rt.info.PublicURL == "" && rt.info.Status != "live" {
					rt.info.Status = "error"
					rt.info.LastError = extractDiagnosticError(rt.diagLines, "tunnel exited before publishing a public URL", rc.cleanToken)
				}
				m.recordRecentLocked(rt.info)
				finalInfo = rt.info
				notify = true
			}
		}
		m.mu.Unlock()
		if notify {
			m.emitChange(finalInfo)
		}
	}()

	return initial, nil
}

// Stop terminates an active share tunnel.
func (m *Manager) Stop(site string) error {
	var stoppedInfo TunnelInfo
	changed := false
	m.mu.Lock()
	rt := m.tunnels[site]
	if rt != nil {
		rt.stopped = true
		stoppedInfo = rt.info
		stoppedInfo.Status = "stopped"
		stoppedInfo.PID = 0
		delete(m.tunnels, site)
		changed = true
	}
	prevRecent := len(m.recent)
	m.removeRecentLocked(site)
	if !changed && len(m.recent) != prevRecent {
		stoppedInfo = TunnelInfo{Site: site, Status: "stopped"}
		changed = true
	}
	m.mu.Unlock()
	var err error
	if rt != nil {
		err = rt.terminate()
	}
	if changed {
		m.emitChange(stoppedInfo)
	}
	return err
}

// List returns active and recent share tunnels.
func (m *Manager) List() []TunnelInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.listLocked()
}

// Close terminates all running share tunnels.
func (m *Manager) Close() {
	m.mu.Lock()
	active := make([]*runningTunnel, 0, len(m.tunnels))
	for s, rt := range m.tunnels {
		rt.stopped = true
		active = append(active, rt)
		delete(m.tunnels, s)
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, rt := range active {
		wg.Add(1)
		go func(t *runningTunnel) {
			defer wg.Done()
			_ = t.terminate()
		}(rt)
	}
	wg.Wait()
}
