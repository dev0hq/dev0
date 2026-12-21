package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	defaultMaxStderrBytes = 64 << 10
	defaultStopTimeout    = 3 * time.Second
	maxStderrLineBytes    = 4 << 10
)

// PluginState reports the lifecycle status of a supervised Tier B plugin process.
type PluginState string

const (
	StateStopped PluginState = "stopped"
	StateRunning PluginState = "running"
	StateErrored PluginState = "errored"
)

// PluginStatus captures live status and redacted stderr diagnostics for a plugin.
type PluginStatus struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	Version      string      `json:"version"`
	State        PluginState `json:"state"`
	PID          int         `json:"pid,omitempty"`
	StartedAt    string      `json:"startedAt,omitempty"`
	Capabilities []string    `json:"capabilities,omitempty"`
	LastStderr   string      `json:"lastStderr,omitempty"`
	LastError    string      `json:"lastError,omitempty"`
}

// SupervisorConfig configures out-of-process plugin supervision and redaction.
type SupervisorConfig struct {
	Redact         func(string) string
	OnLog          func(pluginID, level, message string)
	RPCTimeout     time.Duration
	StopTimeout    time.Duration
	MaxStderrBytes int
}

type managedPlugin struct {
	plugin    DiscoveredPlugin
	cmd       *exec.Cmd
	job       *winproc.JobObject
	client    *RPCClient
	stderr    *redactingWriter
	startedAt string
	done      chan struct{}

	mu        sync.Mutex
	state     PluginState
	lastError string
}

// Supervisor launches, isolates, queries, and stops Tier B stdio JSON-RPC plugins.
type Supervisor struct {
	cfg     SupervisorConfig
	mu      sync.Mutex
	plugins map[string]*managedPlugin
}

// NewSupervisor creates a plugin Supervisor with safe defaults.
func NewSupervisor(cfg SupervisorConfig) *Supervisor {
	if cfg.Redact == nil {
		cfg.Redact = func(s string) string { return s }
	}
	if cfg.RPCTimeout <= 0 {
		cfg.RPCTimeout = DefaultRPCTimeout
	}
	if cfg.StopTimeout <= 0 {
		cfg.StopTimeout = defaultStopTimeout
	}
	if cfg.MaxStderrBytes <= 0 {
		cfg.MaxStderrBytes = defaultMaxStderrBytes
	}
	return &Supervisor{
		cfg:     cfg,
		plugins: make(map[string]*managedPlugin),
	}
}

// Start verifies the plugin binary SHA-256 digest and launches it inside a hidden Windows Job Object.
func (s *Supervisor) Start(ctx context.Context, plugin DiscoveredPlugin) (PluginStatus, error) {
	if err := VerifyPluginBinarySHA256(plugin.Dir, plugin.Manifest); err != nil {
		return PluginStatus{}, err
	}
	entryPath, err := ResolvePluginEntry(plugin.Dir, plugin.Manifest)
	if err != nil {
		return PluginStatus{}, err
	}
	plugin.EntryPath = entryPath

	s.mu.Lock()
	if existing, ok := s.plugins[plugin.Manifest.ID]; ok {
		existing.mu.Lock()
		running := existing.state == StateRunning
		existing.mu.Unlock()
		if running {
			s.mu.Unlock()
			return PluginStatus{}, fmt.Errorf("plugin %q is already running", plugin.Manifest.ID)
		}
	}
	s.mu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return PluginStatus{}, err
	}

	cmd := exec.Command(entryPath)
	cmd.Dir = plugin.Dir
	cmd.Env = minimalPluginEnv()
	winproc.ConfigureHiddenWindow(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return PluginStatus{}, fmt.Errorf("plugin %q stdin pipe: %w", plugin.Manifest.ID, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return PluginStatus{}, fmt.Errorf("plugin %q stdout pipe: %w", plugin.Manifest.ID, err)
	}

	stderrWriter := newRedactingWriter(plugin.Manifest.ID, s.cfg.MaxStderrBytes, s.cfg.Redact, s.cfg.OnLog)
	cmd.Stderr = stderrWriter

	job, err := winproc.NewJobObject()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return PluginStatus{}, fmt.Errorf("plugin %q job object: %w", plugin.Manifest.ID, err)
	}

	if err := cmd.Start(); err != nil {
		_ = job.Close()
		_ = stdin.Close()
		_ = stdout.Close()
		return PluginStatus{}, fmt.Errorf("start plugin %q: %w", plugin.Manifest.ID, err)
	}

	if err := job.Assign(cmd); err != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		_ = job.Close()
		_ = stdin.Close()
		_ = stdout.Close()
		return PluginStatus{}, fmt.Errorf("assign plugin %q to job object: %w", plugin.Manifest.ID, err)
	}

	mp := &managedPlugin{
		plugin:    plugin,
		cmd:       cmd,
		job:       job,
		client:    NewRPCClient(stdin, stdout, s.cfg.RPCTimeout, s.cfg.Redact),
		stderr:    stderrWriter,
		startedAt: time.Now().UTC().Format(time.RFC3339),
		done:      make(chan struct{}),
		state:     StateRunning,
	}

	s.mu.Lock()
	s.plugins[plugin.Manifest.ID] = mp
	s.mu.Unlock()

	go s.waitProcess(mp)

	return s.snapshot(mp), nil
}

func (s *Supervisor) waitProcess(mp *managedPlugin) {
	err := mp.cmd.Wait()
	mp.stderr.Flush()
	_ = mp.client.Close()
	_ = mp.job.Close()

	mp.mu.Lock()
	if err != nil {
		mp.state = StateErrored
		mp.lastError = s.cfg.Redact(err.Error())
	} else {
		mp.state = StateStopped
	}
	mp.mu.Unlock()
	close(mp.done)
}

// Call sends a bounded JSON-RPC 2.0 request to a running plugin.
func (s *Supervisor) Call(ctx context.Context, id, method string, params any) (json.RawMessage, error) {
	mp, ok := s.get(id)
	if !ok {
		return nil, fmt.Errorf("plugin %q is not running", id)
	}
	mp.mu.Lock()
	running := mp.state == StateRunning
	mp.mu.Unlock()
	if !running {
		return nil, fmt.Errorf("plugin %q is not running", id)
	}
	return mp.client.CallRaw(ctx, method, params)
}

// Stop gracefully shuts down a running plugin and terminates its job object if it does not exit in time.
func (s *Supervisor) Stop(id string) error {
	mp, ok := s.get(id)
	if !ok {
		return nil
	}
	return s.stopManaged(mp)
}

// StopAll cleanly stops all supervised plugin processes.
func (s *Supervisor) StopAll() {
	s.mu.Lock()
	list := make([]*managedPlugin, 0, len(s.plugins))
	for _, mp := range s.plugins {
		list = append(list, mp)
	}
	s.mu.Unlock()
	for _, mp := range list {
		_ = s.stopManaged(mp)
	}
}

func (s *Supervisor) stopManaged(mp *managedPlugin) error {
	_ = mp.client.Close()
	_ = winproc.SendGracefulStop(mp.cmd)

	select {
	case <-mp.done:
		return nil
	case <-time.After(s.cfg.StopTimeout):
	}

	_ = mp.job.Close()
	if mp.cmd.Process != nil {
		_ = mp.cmd.Process.Kill()
	}
	select {
	case <-mp.done:
	case <-time.After(2 * time.Second):
	}
	return nil
}

// Status returns the current status snapshot for plugin id, if known to the supervisor.
func (s *Supervisor) Status(id string) (PluginStatus, bool) {
	mp, ok := s.get(id)
	if !ok {
		return PluginStatus{}, false
	}
	return s.snapshot(mp), true
}

// Statuses returns sorted status snapshots for all plugins managed by the supervisor.
func (s *Supervisor) Statuses() []PluginStatus {
	s.mu.Lock()
	list := make([]*managedPlugin, 0, len(s.plugins))
	for _, mp := range s.plugins {
		list = append(list, mp)
	}
	s.mu.Unlock()
	out := make([]PluginStatus, 0, len(list))
	for _, mp := range list {
		out = append(out, s.snapshot(mp))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Supervisor) get(id string) (*managedPlugin, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mp, ok := s.plugins[id]
	return mp, ok
}

func (s *Supervisor) snapshot(mp *managedPlugin) PluginStatus {
	mp.mu.Lock()
	state := mp.state
	lastErr := mp.lastError
	mp.mu.Unlock()
	pid := 0
	if state == StateRunning && mp.cmd.Process != nil {
		pid = mp.cmd.Process.Pid
	}
	caps := append([]string(nil), mp.plugin.Manifest.Capabilities...)
	return PluginStatus{
		ID:           mp.plugin.Manifest.ID,
		Name:         mp.plugin.Manifest.Name,
		Version:      mp.plugin.Manifest.Version,
		State:        state,
		PID:          pid,
		StartedAt:    mp.startedAt,
		Capabilities: caps,
		LastStderr:   mp.stderr.String(),
		LastError:    lastErr,
	}
}

func minimalPluginEnv() []string {
	keys := []string{"SystemRoot", "SYSTEMROOT", "WINDIR", "PATH", "Path", "TEMP", "TMP", "HOME"}
	env := make([]string, 0, len(keys)+1)
	seen := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		upper := strings.ToUpper(k)
		if _, dup := seen[upper]; dup {
			continue
		}
		if val, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+val)
			seen[upper] = struct{}{}
		}
	}
	env = append(env, "DEV0_PLUGIN=1")
	return env
}

// redactingWriter line-buffers plugin stderr, redacts secrets before retention/emission,
// and caps stored output using winproc.CappedBuffer.
type redactingWriter struct {
	pluginID string
	redact   func(string) string
	onLog    func(pluginID, level, message string)

	mu   sync.Mutex
	buf  *winproc.CappedBuffer
	line bytes.Buffer
}

func newRedactingWriter(pluginID string, limit int, redact func(string) string, onLog func(string, string, string)) *redactingWriter {
	return &redactingWriter{
		pluginID: pluginID,
		redact:   redact,
		onLog:    onLog,
		buf:      winproc.NewCappedBuffer(limit),
	}
}

func (w *redactingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, b := range p {
		if b == '\n' {
			w.emitLineLocked()
			continue
		}
		if b == '\r' {
			continue
		}
		_ = w.line.WriteByte(b)
		if w.line.Len() >= maxStderrLineBytes {
			w.emitLineLocked()
		}
	}
	return len(p), nil
}

func (w *redactingWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.line.Len() > 0 {
		w.emitLineLocked()
	}
}

func (w *redactingWriter) emitLineLocked() {
	raw := w.line.String()
	w.line.Reset()
	clean := w.redact(raw)
	_, _ = w.buf.Write([]byte(clean + "\n"))
	if w.onLog != nil && strings.TrimSpace(clean) != "" {
		w.onLog(w.pluginID, "warn", clean)
	}
}

func (w *redactingWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}
