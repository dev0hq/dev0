package share

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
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

var allowedTunnelEnvKeys = map[string]struct{}{
	"PATH":         {},
	"PATHEXT":      {},
	"COMSPEC":      {},
	"SYSTEMROOT":   {},
	"WINDIR":       {},
	"OS":           {},
	"USERPROFILE":  {},
	"HOMEDRIVE":    {},
	"HOMEPATH":     {},
	"HOME":         {},
	"APPDATA":      {},
	"LOCALAPPDATA": {},
	"PROGRAMDATA":  {},
	"TEMP":         {},
	"TMP":          {},
	"HTTP_PROXY":   {},
	"HTTPS_PROXY":  {},
	"NO_PROXY":     {},
}

func filteredTunnelEnv(base []string) []string {
	out := make([]string, 0, len(allowedTunnelEnvKeys))
	for _, kv := range base {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		if _, ok := allowedTunnelEnvKeys[strings.ToUpper(kv[:eq])]; ok {
			out = append(out, kv)
		}
	}
	return out
}

var (
	subdomainRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
)

// StartOptions configures optional named/reserved tunnel settings and secret auth tokens.
// AuthToken is passed strictly via provider environment variables and never in CLI argv.
type StartOptions struct {
	Subdomain  string `json:"subdomain,omitempty"`
	Domain     string `json:"domain,omitempty"`
	HostHeader string `json:"hostHeader,omitempty"`
	AuthToken  string `json:"-"`
}

// ValidateSubdomain validates an optional tunnel subdomain label (rejecting leading '-', dots, and spaces).
func ValidateSubdomain(raw string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if clean == "" {
		return "", nil
	}
	if strings.HasPrefix(clean, "-") || !subdomainRe.MatchString(clean) {
		return "", fmt.Errorf("invalid tunnel subdomain %q (use lowercase letters, digits, hyphens; no leading/trailing hyphen)", raw)
	}
	return clean, nil
}

// ValidateDomain validates an optional custom/reserved tunnel FQDN.
func ValidateDomain(raw string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if clean == "" {
		return "", nil
	}
	if len(clean) > 253 || strings.HasPrefix(clean, "-") || strings.HasSuffix(clean, ".") {
		return "", fmt.Errorf("invalid tunnel domain %q", raw)
	}
	if strings.ContainsAny(clean, " \t\r\n\x00/:@\\") {
		return "", fmt.Errorf("invalid tunnel domain %q", raw)
	}
	labels := strings.Split(clean, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("invalid tunnel domain %q (must include a dot)", raw)
	}
	for _, lbl := range labels {
		if !subdomainRe.MatchString(lbl) {
			return "", fmt.Errorf("invalid tunnel domain label %q in %q", lbl, raw)
		}
	}
	return clean, nil
}

// ValidateAuthToken validates an optional provider auth token for safe env-var injection.
func ValidateAuthToken(raw string) (string, error) {
	if strings.ContainsAny(raw, "\x00\r\n") {
		return "", fmt.Errorf("tunnel auth token contains invalid control characters")
	}
	return strings.TrimSpace(raw), nil
}

// ValidateLocalURL ensures tunnel target URLs use http/https, carry no userinfo or leading '-',
// and target strictly loopback hosts or an allowed local TLD (defaults to "test").
func ValidateLocalURL(localURL string, allowedTLDs ...string) error {
	raw := strings.TrimSpace(localURL)
	if raw == "" {
		return fmt.Errorf("local URL cannot be empty")
	}
	if strings.HasPrefix(raw, "-") {
		return fmt.Errorf("local URL must not start with '-'")
	}
	if strings.ContainsAny(raw, " \t\r\n\x00") {
		return fmt.Errorf("local URL contains invalid whitespace or control characters")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid local URL %q: %w", localURL, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("local URL must use http or https: %q", localURL)
	}
	if u.User != nil {
		return fmt.Errorf("local URL must not contain userinfo")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("local URL is missing hostname: %q", localURL)
	}
	if strings.HasPrefix(host, "-") {
		return fmt.Errorf("local URL hostname must not start with '-'")
	}
	if host == "127.0.0.1" || host == "::1" || host == "localhost" {
		return nil
	}
	tlds := make([]string, 0, len(allowedTLDs))
	for _, t := range allowedTLDs {
		clean := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(t)), ".")
		if clean != "" {
			tlds = append(tlds, clean)
		}
	}
	if len(tlds) == 0 {
		tlds = []string{"test"}
	}
	for _, tld := range tlds {
		suffix := "." + tld
		if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
			return nil
		}
	}
	return fmt.Errorf("local URL host %q must be loopback or end with .%s", host, strings.Join(tlds, "/."))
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

func resolveURLRegex(base *regexp.Regexp, domain string) *regexp.Regexp {
	if domain == "" {
		return base
	}
	custom := `https://` + regexp.QuoteMeta(domain)
	if base == nil {
		return regexp.MustCompile(custom)
	}
	return regexp.MustCompile(`(?:` + custom + `|` + base.String() + `)`)
}

type resolvedProviderCmd struct {
	binName     string
	installHint string
	args        []string
	env         []string
	urlRe       *regexp.Regexp
	readyRe     *regexp.Regexp
	cleanSub    string
	cleanDomain string
	cleanToken  string
}

func buildProviderCommandFull(providerName, localURL string, opts StartOptions, baseEnv []string, allowedTLDs ...string) (resolvedProviderCmd, error) {
	trimmedURL := strings.TrimSpace(localURL)
	if err := ValidateLocalURL(trimmedURL, allowedTLDs...); err != nil {
		return resolvedProviderCmd{}, err
	}
	cleanSub, err := ValidateSubdomain(opts.Subdomain)
	if err != nil {
		return resolvedProviderCmd{}, err
	}
	cleanDomain, err := ValidateDomain(opts.Domain)
	if err != nil {
		return resolvedProviderCmd{}, err
	}
	cleanHostHeader, err := ValidateHostHeader(opts.HostHeader)
	if err != nil {
		return resolvedProviderCmd{}, err
	}
	cleanToken, err := ValidateAuthToken(opts.AuthToken)
	if err != nil {
		return resolvedProviderCmd{}, err
	}
	cleanOpts := StartOptions{
		Subdomain:  cleanSub,
		Domain:     cleanDomain,
		HostHeader: cleanHostHeader,
		AuthToken:  cleanToken,
	}
	spec, ok := providers.Get(providerName)
	if !ok {
		return resolvedProviderCmd{}, fmt.Errorf("unknown share provider %q", providerName)
	}
	if spec.BuildArgs == nil || spec.URLRegex == nil {
		return resolvedProviderCmd{}, fmt.Errorf("share provider %q is misconfigured", providerName)
	}
	var args []string
	if spec.BuildArgsWithOpts != nil {
		args, err = spec.BuildArgsWithOpts(trimmedURL, cleanOpts)
		if err != nil {
			return resolvedProviderCmd{}, err
		}
	} else {
		args = spec.BuildArgs(trimmedURL)
	}
	env := filteredTunnelEnv(baseEnv)
	if cleanToken != "" && spec.BuildEnv != nil {
		env = append(env, spec.BuildEnv(cleanToken)...)
	}
	return resolvedProviderCmd{
		binName:     spec.BinaryName,
		installHint: spec.InstallHint,
		args:        args,
		env:         env,
		urlRe:       resolveURLRegex(spec.URLRegex, cleanDomain),
		readyRe:     spec.ReadyRegex,
		cleanSub:    cleanSub,
		cleanDomain: cleanDomain,
		cleanToken:  cleanToken,
	}, nil
}

// BuildProviderCommand validates localURL/opts and returns the executable name, argv, filtered env
// (with secret auth tokens placed strictly in env vars), and public URL regex for providerName.
func BuildProviderCommand(providerName, localURL string, opts StartOptions, baseEnv []string, allowedTLDs ...string) (binName string, args []string, env []string, urlRe *regexp.Regexp, err error) {
	rc, err := buildProviderCommandFull(providerName, localURL, opts, baseEnv, allowedTLDs...)
	if err != nil {
		return "", nil, nil, nil, err
	}
	return rc.binName, rc.args, rc.env, rc.urlRe, nil
}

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

func scanPipe(r io.Reader, re *regexp.Regexp, onMatch func(string), onLine ...func(string)) {
	if r == nil {
		return
	}
	var lineCB func(string)
	if len(onLine) > 0 {
		lineCB = onLine[0]
	}
	br := bufio.NewReaderSize(r, 64<<10)
	var lineBuf []byte
	for {
		chunk, isPrefix, err := br.ReadLine()
		if len(chunk) > 0 && (re != nil || lineCB != nil) {
			if len(lineBuf)+len(chunk) <= maxTunnelLineBytes {
				lineBuf = append(lineBuf, chunk...)
			} else {
				if re != nil {
					if m := re.Find(lineBuf); len(m) > 0 {
						onMatch(string(m))
					}
				}
				if len(lineBuf) > tunnelURLOverlapBytes {
					lineBuf = append(lineBuf[:0], lineBuf[len(lineBuf)-tunnelURLOverlapBytes:]...)
				}
				rem := chunk
				for len(rem) > 0 {
					take := maxTunnelLineBytes - len(lineBuf)
					if take > len(rem) {
						take = len(rem)
					}
					lineBuf = append(lineBuf, rem[:take]...)
					rem = rem[take:]
					if re != nil {
						if m := re.Find(lineBuf); len(m) > 0 {
							onMatch(string(m))
						}
					}
					if len(rem) > 0 && len(lineBuf) > tunnelURLOverlapBytes {
						lineBuf = append(lineBuf[:0], lineBuf[len(lineBuf)-tunnelURLOverlapBytes:]...)
					}
				}
			}
		}
		if (!isPrefix || err != nil) && len(lineBuf) > 0 {
			if re != nil {
				if m := re.Find(lineBuf); len(m) > 0 {
					onMatch(string(m))
				}
			}
			if lineCB != nil {
				lineCB(string(lineBuf))
			}
			lineBuf = lineBuf[:0]
		}
		if err != nil {
			return
		}
	}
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
