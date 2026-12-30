package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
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
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Version         string            `json:"version"`
	ProtocolVersion int               `json:"protocolVersion,omitempty"`
	Features        []string          `json:"features,omitempty"`
	SessionToken    *SessionTokenInfo `json:"sessionToken,omitempty"`
	State           PluginState       `json:"state"`
	PID             int               `json:"pid,omitempty"`
	StartedAt       string            `json:"startedAt,omitempty"`
	Capabilities    []string          `json:"capabilities,omitempty"`
	LastStderr      string            `json:"lastStderr,omitempty"`
	LastError       string            `json:"lastError,omitempty"`
}

// TabUpdateHandler receives validated streaming `ui.tab.update` notifications from a v4+ plugin.
type TabUpdateHandler func(pluginID string, tab PluginTabSpec)

// SupervisorConfig configures out-of-process plugin supervision, Protocol v3+ hooks, and OS resource caps.
type SupervisorConfig struct {
	Redact         func(string) string
	OnLog          func(pluginID, level, message string)
	OnHostQuery    HostQueryHandler
	OnPanelUpdate  PanelUpdateHandler
	OnTabUpdate    TabUpdateHandler
	SandboxLimits  SandboxLimits
	RPCTimeout     time.Duration
	StopTimeout    time.Duration
	MaxStderrBytes int
}

type managedPlugin struct {
	plugin    DiscoveredPlugin
	cmd       *exec.Cmd
	sandbox   *Sandbox
	client    *RPCClient
	stderr    *redactingWriter
	startedAt string
	done      chan struct{}

	mu                  sync.Mutex
	state               PluginState
	protocolVersion     int
	features            []string
	sessionToken        *SessionToken
	sessionTokenRevoked bool
	latestPanel         *PluginPanelSchema
	latestTab           *PluginTabSpec
	lastError           string

	streamSeq atomic.Int64
	streamMu  sync.Mutex
	streams   map[string]*activeDBStream
}

// Supervisor launches, isolates, queries, and stops Tier B stdio JSON-RPC plugins.
type Supervisor struct {
	cfg      SupervisorConfig
	tokens   *SessionTokenManager
	mu       sync.Mutex
	plugins  map[string]*managedPlugin
	starting map[string]struct{}
}

// NewSupervisor creates a plugin Supervisor with safe defaults and ephemeral session tokens.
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
	tokens, _ := NewSessionTokenManager(DefaultSessionTokenTTL, MaxSessionTokenTTL)
	return &Supervisor{
		cfg:      cfg,
		tokens:   tokens,
		plugins:  make(map[string]*managedPlugin),
		starting: make(map[string]struct{}),
	}
}

// VerifySessionToken validates a short-lived capability-scoped plugin session token issued by s.
func (s *Supervisor) VerifySessionToken(encodedToken, expectedPluginID, requiredCap string) (SessionToken, error) {
	if s == nil || s.tokens == nil {
		return SessionToken{}, ErrSessionTokenInvalid
	}
	return s.tokens.Verify(encodedToken, expectedPluginID, requiredCap)
}

// RevokePluginTokens immediately invalidates all active session tokens issued to plugin id.
func (s *Supervisor) RevokePluginTokens(id string) bool {
	if s == nil || strings.TrimSpace(id) == "" {
		return false
	}
	if s.tokens != nil {
		s.tokens.RevokePlugin(id)
	}
	if mp, ok := s.get(id); ok {
		mp.mu.Lock()
		had := mp.sessionToken != nil && !mp.sessionTokenRevoked
		mp.sessionTokenRevoked = true
		mp.mu.Unlock()
		return had
	}
	return false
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
	if s.starting == nil {
		s.starting = make(map[string]struct{})
	}
	if _, busy := s.starting[plugin.Manifest.ID]; busy {
		s.mu.Unlock()
		return PluginStatus{}, fmt.Errorf("plugin %q is already starting", plugin.Manifest.ID)
	}
	if existing, ok := s.plugins[plugin.Manifest.ID]; ok {
		existing.mu.Lock()
		running := existing.state == StateRunning
		existing.mu.Unlock()
		if running {
			s.mu.Unlock()
			return PluginStatus{}, fmt.Errorf("plugin %q is already running", plugin.Manifest.ID)
		}
	}
	s.starting[plugin.Manifest.ID] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.starting, plugin.Manifest.ID)
		s.mu.Unlock()
	}()

	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return PluginStatus{}, err
	}

	// Background context: plugin process is long-lived and must outlive the Start RPC context.
	cmd := exec.CommandContext(context.Background(), entryPath)
	cmd.Dir = plugin.Dir
	cmd.Env = minimalPluginEnv()

	sandbox, err := NewSandbox(s.cfg.SandboxLimits)
	if err != nil {
		return PluginStatus{}, fmt.Errorf("plugin %q sandbox: %w", plugin.Manifest.ID, err)
	}
	cmd.Env = append(cmd.Env,
		fmt.Sprintf("DEV0_PLUGIN_MEMORY_LIMIT_BYTES=%d", sandbox.Limits().MemoryLimitBytes),
		fmt.Sprintf("DEV0_PLUGIN_MAX_PROCESSES=%d", sandbox.Limits().MaxProcesses),
		fmt.Sprintf("DEV0_PLUGIN_CPU_TIME_LIMIT_SEC=%d", sandbox.Limits().CPUTimeLimitSec),
	)
	var issuedClaims *SessionToken
	if s.tokens != nil {
		if tok, claims, tErr := s.tokens.Issue(plugin.Manifest.ID, plugin.Manifest.Capabilities, DefaultSessionTokenTTL); tErr == nil {
			c := claims
			issuedClaims = &c
			cmd.Env = append(cmd.Env, EnvPluginSessionToken+"="+tok)
		}
	}
	sandbox.ConfigureCmd(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = sandbox.Close()
		return PluginStatus{}, fmt.Errorf("plugin %q stdin pipe: %w", plugin.Manifest.ID, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = sandbox.Close()
		_ = stdin.Close()
		return PluginStatus{}, fmt.Errorf("plugin %q stdout pipe: %w", plugin.Manifest.ID, err)
	}

	stderrWriter := newRedactingWriter(plugin.Manifest.ID, s.cfg.MaxStderrBytes, s.cfg.Redact, s.cfg.OnLog)
	cmd.Stderr = stderrWriter

	if err := cmd.Start(); err != nil {
		_ = sandbox.Close()
		_ = stdin.Close()
		_ = stdout.Close()
		return PluginStatus{}, fmt.Errorf("start plugin %q: %w", plugin.Manifest.ID, err)
	}

	if err := sandbox.Assign(cmd); err != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		_ = sandbox.Close()
		_ = stdin.Close()
		_ = stdout.Close()
		return PluginStatus{}, fmt.Errorf("assign plugin %q to sandbox: %w", plugin.Manifest.ID, err)
	}

	client := NewRPCClient(stdin, stdout, s.cfg.RPCTimeout, s.cfg.Redact)
	mp := &managedPlugin{
		plugin:          plugin,
		cmd:             cmd,
		sandbox:         sandbox,
		client:          client,
		stderr:          stderrWriter,
		startedAt:       time.Now().UTC().Format(time.RFC3339),
		done:            make(chan struct{}),
		state:           StateRunning,
		protocolVersion: plugin.Manifest.EffectiveProtocolVersion(),
		sessionToken:    issuedClaims,
	}
	client.SetHandlers(
		func(callCtx context.Context, req RPCRequest) (any, *RPCError) {
			return s.handleInboundRequest(callCtx, mp, req)
		},
		func(method string, params json.RawMessage) {
			s.handleInboundNotification(mp, method, params)
		},
	)

	s.mu.Lock()
	s.plugins[plugin.Manifest.ID] = mp
	s.mu.Unlock()

	go s.waitProcess(mp)

	negTimeout := min(s.cfg.RPCTimeout, 2*time.Second)
	if negTimeout <= 0 {
		negTimeout = 2 * time.Second
	}
	negCtx, negCancel := context.WithTimeout(ctx, negTimeout)
	protoVer, features, negErr := s.NegotiateProtocolV10(negCtx, mp.plugin.Manifest.ID)
	negCancel()
	if negErr != nil {
		if s.cfg.OnLog != nil {
			s.cfg.OnLog(mp.plugin.Manifest.ID, "warn", fmt.Sprintf("plugin protocol v10 negotiation failed (stopping plugin): %s", s.cfg.Redact(negErr.Error())))
		}
		_ = s.stopManaged(mp)
		s.mu.Lock()
		if s.plugins[mp.plugin.Manifest.ID] == mp {
			delete(s.plugins, mp.plugin.Manifest.ID)
		}
		s.mu.Unlock()
		return PluginStatus{}, fmt.Errorf("plugin %q protocol negotiation failed: %w", mp.plugin.Manifest.ID, negErr)
	}
	if s.cfg.OnLog != nil {
		s.cfg.OnLog(mp.plugin.Manifest.ID, "info", fmt.Sprintf("negotiated plugin protocol v%d (features=%v)", protoVer, features))
	}

	return s.snapshot(mp), nil
}

func (s *Supervisor) handleInboundRequest(ctx context.Context, mp *managedPlugin, req RPCRequest) (any, *RPCError) {
	switch req.Method {
	case MethodHostQuery:
		queryReq, _, rpcErr := AuthorizeHostQuery(mp.plugin.Manifest.Capabilities, req.Params)
		if rpcErr != nil {
			return nil, rpcErr
		}
		if s.cfg.OnHostQuery == nil {
			return nil, &RPCError{Code: rpcErrInternal, Message: "host.query handler is not configured"}
		}
		mp.mu.Lock()
		if mp.protocolVersion < ProtocolVersion {
			mp.protocolVersion = ProtocolVersion
		}
		mp.mu.Unlock()
		res, err := s.cfg.OnHostQuery(ctx, mp.plugin.Manifest.ID, queryReq)
		if err != nil {
			return nil, &RPCError{Code: rpcErrInternal, Message: s.cfg.Redact(err.Error())}
		}
		return res, nil
	default:
		return nil, &RPCError{Code: rpcErrMethodNotFound, Message: fmt.Sprintf("unknown host method %q", req.Method)}
	}
}

func (s *Supervisor) handleInboundNotification(mp *managedPlugin, method string, params json.RawMessage) {
	switch method {
	case MethodUIPanelUpdate:
		if !slices.Contains(mp.plugin.Manifest.Capabilities, CapUIPanel) {
			if s.cfg.OnLog != nil {
				s.cfg.OnLog(mp.plugin.Manifest.ID, "warn", "rejected ui.panel.update notification: ui:panel capability not granted")
			}
			return
		}
		schema, err := ParseAndValidatePanelSchema(params)
		if err != nil {
			if s.cfg.OnLog != nil {
				s.cfg.OnLog(mp.plugin.Manifest.ID, "warn", fmt.Sprintf("rejected invalid ui.panel.update schema: %v", err))
			}
			return
		}
		mp.mu.Lock()
		if mp.protocolVersion < ProtocolVersion {
			mp.protocolVersion = ProtocolVersion
		}
		schemaCopy := schema
		mp.latestPanel = &schemaCopy
		mp.mu.Unlock()
		if s.cfg.OnPanelUpdate != nil {
			s.cfg.OnPanelUpdate(mp.plugin.Manifest.ID, schema)
		}
	case MethodUITabUpdate:
		if !slices.Contains(mp.plugin.Manifest.Capabilities, CapUITab) {
			if s.cfg.OnLog != nil {
				s.cfg.OnLog(mp.plugin.Manifest.ID, "warn", "rejected ui.tab.update notification: ui:tab capability not granted")
			}
			return
		}
		var spec PluginTabSpec
		if err := json.Unmarshal(params, &spec); err != nil {
			if s.cfg.OnLog != nil {
				s.cfg.OnLog(mp.plugin.Manifest.ID, "warn", fmt.Sprintf("rejected invalid ui.tab.update params: %v", err))
			}
			return
		}
		if err := spec.Validate(); err != nil {
			if s.cfg.OnLog != nil {
				s.cfg.OnLog(mp.plugin.Manifest.ID, "warn", fmt.Sprintf("rejected invalid ui.tab.update spec: %v", err))
			}
			return
		}
		mp.mu.Lock()
		if mp.protocolVersion < ProtocolVersionV7 {
			mp.protocolVersion = ProtocolVersionV7
		}
		tabCopy := spec
		mp.latestTab = &tabCopy
		mp.mu.Unlock()
		if s.cfg.OnTabUpdate != nil {
			s.cfg.OnTabUpdate(mp.plugin.Manifest.ID, spec)
		}
	case MethodDBQueryStreamChunk, MethodDBQueryStreamEnd:
		s.handleDBStreamNotification(mp, method, params)
	}
}

// LatestTabSpec returns the most recent validated `ui.tab.update` spec streamed by a running v4+ plugin.
func (s *Supervisor) LatestTabSpec(id string) (PluginTabSpec, bool) {
	mp, ok := s.get(id)
	if !ok {
		return PluginTabSpec{}, false
	}
	mp.mu.Lock()
	defer mp.mu.Unlock()
	if mp.latestTab == nil {
		return PluginTabSpec{}, false
	}
	return *mp.latestTab, true
}

func (s *Supervisor) waitProcess(mp *managedPlugin) {
	err := mp.cmd.Wait()
	mp.stderr.Flush()
	if s.tokens != nil {
		s.tokens.RevokePlugin(mp.plugin.Manifest.ID)
	}
	_ = mp.client.Close()
	_ = mp.sandbox.Close()
	mp.streamMu.Lock()
	for id, st := range mp.streams {
		st.cancel()
		delete(mp.streams, id)
	}
	mp.streamMu.Unlock()

	mp.mu.Lock()
	mp.sessionTokenRevoked = true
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
	if s.tokens != nil {
		s.tokens.RevokePlugin(mp.plugin.Manifest.ID)
	}
	mp.mu.Lock()
	mp.sessionTokenRevoked = true
	mp.mu.Unlock()
	_ = mp.client.Close()
	_ = winproc.SendGracefulStop(mp.cmd)

	select {
	case <-mp.done:
		return nil
	case <-time.After(s.cfg.StopTimeout):
	}

	_ = mp.sandbox.Close()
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
	protoVer := mp.protocolVersion
	features := append([]string(nil), mp.features...)
	tokenClaims := mp.sessionToken
	tokenRevoked := mp.sessionTokenRevoked
	mp.mu.Unlock()
	var tokenInfo *SessionTokenInfo
	if tokenClaims != nil {
		nowUnix := time.Now().UTC().Unix()
		ttl := max(tokenClaims.ExpiresAt-nowUnix, 0)
		if tokenRevoked {
			ttl = 0
		}
		tokenInfo = &SessionTokenInfo{
			TokenID:      tokenClaims.TokenID,
			IssuedAt:     time.Unix(tokenClaims.IssuedAt, 0).UTC().Format(time.RFC3339),
			ExpiresAt:    time.Unix(tokenClaims.ExpiresAt, 0).UTC().Format(time.RFC3339),
			Capabilities: append([]string(nil), tokenClaims.Capabilities...),
			Revoked:      tokenRevoked,
			TTLSeconds:   ttl,
		}
	}
	pid := 0
	if state == StateRunning && mp.cmd.Process != nil {
		pid = mp.cmd.Process.Pid
	}
	caps := append([]string(nil), mp.plugin.Manifest.Capabilities...)
	return PluginStatus{
		ID:              mp.plugin.Manifest.ID,
		Name:            mp.plugin.Manifest.Name,
		Version:         mp.plugin.Manifest.Version,
		ProtocolVersion: protoVer,
		Features:        features,
		SessionToken:    tokenInfo,
		State:           state,
		PID:             pid,
		StartedAt:       mp.startedAt,
		Capabilities:    caps,
		LastStderr:      mp.stderr.String(),
		LastError:       lastErr,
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
