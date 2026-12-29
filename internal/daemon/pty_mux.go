package daemon

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/pty"
)

const (
	// PTYScrollbackCap caps retained scrollback per detachable PTY session at 64 KiB.
	PTYScrollbackCap = 64 << 10
	// EventPTYData is published when a detachable PTY session emits stdout/stderr bytes.
	EventPTYData = "pty:data"
	// EventPTYExit is published when a detachable PTY session exits.
	EventPTYExit        = "pty:exit"
	maxMuxPTYs          = pty.MaxSessions
	maxRetainedPTYExits = 64
	defaultPTYExitedTTL = 5 * time.Minute
)

// ErrPTYMuxDisabled is returned when pty.create is called while daemon.ownPTY is false.
var ErrPTYMuxDisabled = errors.New("pty mux is disabled (enable daemon.ownPTY)")

// PTYBackend abstracts the OS PTY session manager so PTYMux is testable cross-platform.
type PTYBackend interface {
	StartWithShellBytes(id, workDir, shellID string, env []string, cols, rows int, onData func([]byte), onExit func(uint32, error)) error
	Write(id, data string) error
	Resize(id string, cols, rows int) error
	Close(id string)
	CloseAll()
}

// PTYSessionInfo describes a detachable PTY session hosted by dev0d.
type PTYSessionInfo struct {
	ID              string `json:"id"`
	Shell           string `json:"shell"`
	WorkDir         string `json:"workDir"`
	Overlay         string `json:"overlay,omitempty"`
	SafeMode        bool   `json:"safeMode,omitempty"`
	Cols            int    `json:"cols"`
	Rows            int    `json:"rows"`
	CreatedAt       string `json:"createdAt"`
	AttachedCount   int    `json:"attachedCount"`
	Running         bool   `json:"running"`
	ExitCode        uint32 `json:"exitCode,omitempty"`
	ExitError       string `json:"exitError,omitempty"`
	ScrollbackBytes int    `json:"scrollbackBytes"`
}

// PTYCreateParams configures pty.create.
type PTYCreateParams struct {
	ID       string   `json:"id,omitempty"`
	Shell    string   `json:"shell,omitempty"`
	WorkDir  string   `json:"workDir,omitempty"`
	Overlay  string   `json:"overlay,omitempty"`
	SafeMode bool     `json:"safeMode,omitempty"`
	Cols     int      `json:"cols,omitempty"`
	Rows     int      `json:"rows,omitempty"`
	Env      []string `json:"env,omitempty"`
}

// PTYAttachParams configures pty.attach and pty.detach.
type PTYAttachParams struct {
	ID       string `json:"id"`
	ClientID string `json:"clientId,omitempty"`
	Cols     int    `json:"cols,omitempty"`
	Rows     int    `json:"rows,omitempty"`
}

// PTYAttachResult returns the attached session metadata plus up to 64 KiB of base64 scrollback.
type PTYAttachResult struct {
	Session          PTYSessionInfo `json:"session"`
	ClientID         string         `json:"clientId"`
	ScrollbackBase64 string         `json:"scrollbackBase64,omitempty"`
}

// PTYWriteParams sends raw bytes to a hosted PTY session.
type PTYWriteParams struct {
	ID         string `json:"id"`
	Data       string `json:"data,omitempty"`
	DataBase64 string `json:"dataBase64,omitempty"`
}

// PTYResizeParams updates dimensions of a hosted PTY session.
type PTYResizeParams struct {
	ID   string `json:"id"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

// PTYDataEvent carries live PTY output chunks over IPC v4 events/streams.
type PTYDataEvent struct {
	ID         string `json:"id"`
	DataBase64 string `json:"dataBase64"`
}

// PTYExitEvent notifies clients that a hosted PTY session exited.
type PTYExitEvent struct {
	ID       string `json:"id"`
	ExitCode uint32 `json:"exitCode"`
	Error    string `json:"error,omitempty"`
}

// scrollbackRing is a bounded 64 KiB circular byte ring buffer.
type scrollbackRing struct {
	buf  []byte
	cap  int
	head int
	size int
}

func newScrollbackRing(capBytes int) *scrollbackRing {
	if capBytes <= 0 {
		capBytes = PTYScrollbackCap
	}
	return &scrollbackRing{
		buf: make([]byte, capBytes),
		cap: capBytes,
	}
}

func (r *scrollbackRing) Write(p []byte) {
	if len(p) == 0 || r.cap <= 0 {
		return
	}
	if len(p) >= r.cap {
		copy(r.buf, p[len(p)-r.cap:])
		r.head = 0
		r.size = r.cap
		return
	}
	writePos := (r.head + r.size) % r.cap
	first := min(len(p), r.cap-writePos)
	copy(r.buf[writePos:writePos+first], p[:first])
	if rem := len(p) - first; rem > 0 {
		copy(r.buf[:rem], p[first:])
	}
	if r.size+len(p) > r.cap {
		overflow := r.size + len(p) - r.cap
		r.head = (r.head + overflow) % r.cap
		r.size = r.cap
	} else {
		r.size += len(p)
	}
}

func (r *scrollbackRing) Snapshot() []byte {
	if r.size == 0 {
		return nil
	}
	out := make([]byte, r.size)
	first := min(r.size, r.cap-r.head)
	copy(out[:first], r.buf[r.head:r.head+first])
	if rem := r.size - first; rem > 0 {
		copy(out[first:], r.buf[:rem])
	}
	return out
}

func (r *scrollbackRing) Len() int { return r.size }

type muxPTYSession struct {
	id        string
	shell     string
	workDir   string
	overlay   string
	safeMode  bool
	cols      int
	rows      int
	createdAt time.Time
	exitedAt  time.Time
	running   bool
	exitCode  uint32
	exitErr   string
	ring      *scrollbackRing
	clients   map[string]struct{}
	subs      map[uint64]chan []byte
	subSeq    uint64
}

func (s *muxPTYSession) info() PTYSessionInfo {
	return PTYSessionInfo{
		ID:              s.id,
		Shell:           s.shell,
		WorkDir:         s.workDir,
		Overlay:         s.overlay,
		SafeMode:        s.safeMode,
		Cols:            s.cols,
		Rows:            s.rows,
		CreatedAt:       s.createdAt.Format(time.RFC3339),
		AttachedCount:   len(s.clients),
		Running:         s.running,
		ExitCode:        s.exitCode,
		ExitError:       s.exitErr,
		ScrollbackBytes: s.ring.Len(),
	}
}

// PTYMux owns detachable PTY sessions inside dev0d with a 64 KiB scrollback ring per session.
type PTYMux struct {
	mu         sync.Mutex
	enabled    bool
	backend    PTYBackend
	srv        *Server
	exitedTTL  time.Duration
	sessions   map[string]*muxPTYSession
	lastExits  map[string]PTYExitEvent
	exitOrder  []string
	reaperStop chan struct{}
	reaperDone chan struct{}
}

// NewPTYMux constructs a detachable PTY registry backed by backend (defaults to pty.NewStreamManager).
func NewPTYMux(backend PTYBackend, srv *Server) *PTYMux {
	if backend == nil {
		backend = pty.NewStreamManager()
	}
	return &PTYMux{
		enabled:   true,
		backend:   backend,
		srv:       srv,
		exitedTTL: defaultPTYExitedTTL,
		sessions:  make(map[string]*muxPTYSession),
		lastExits: make(map[string]PTYExitEvent),
	}
}

// SetEnabled controls whether new hosted PTY sessions may be created (tied to daemon.ownPTY).
func (m *PTYMux) SetEnabled(enabled bool) {
	m.mu.Lock()
	m.enabled = enabled
	m.mu.Unlock()
}

// IsEnabled reports whether PTYMux accepts new hosted PTY sessions.
func (m *PTYMux) IsEnabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enabled
}

// ExitEvent returns the recorded exit code/error for session id if it has exited.
func (m *PTYMux) ExitEvent(id string) (PTYExitEvent, bool) {
	cleanID := strings.TrimSpace(id)
	m.mu.Lock()
	defer m.mu.Unlock()
	if sess, ok := m.sessions[cleanID]; ok && !sess.running {
		return PTYExitEvent{ID: cleanID, ExitCode: sess.exitCode, Error: sess.exitErr}, true
	}
	if ev, ok := m.lastExits[cleanID]; ok {
		return ev, true
	}
	return PTYExitEvent{}, false
}

// DecodePTYExitEvent extracts a PTYExitEvent from an EOF pty.stream frame payload.
// Empty or non-exit payloads fall back to exit code 0 for sessionID.
func DecodePTYExitEvent(raw json.RawMessage, sessionID string) PTYExitEvent {
	fallback := PTYExitEvent{ID: strings.TrimSpace(sessionID)}
	if len(raw) == 0 {
		return fallback
	}
	var ev PTYExitEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return fallback
	}
	if ev.ID == "" {
		ev.ID = fallback.ID
	}
	return ev
}

func (m *PTYMux) recordExitLocked(ev PTYExitEvent) {
	if m.lastExits == nil {
		m.lastExits = make(map[string]PTYExitEvent)
	}
	if _, exists := m.lastExits[ev.ID]; !exists {
		m.exitOrder = append(m.exitOrder, ev.ID)
	}
	m.lastExits[ev.ID] = ev
	for len(m.exitOrder) > maxRetainedPTYExits {
		oldest := m.exitOrder[0]
		m.exitOrder = m.exitOrder[1:]
		delete(m.lastExits, oldest)
	}
}

// SetExitedTTL configures how long an exited session with attached clients/subscribers is retained.
// Exited sessions with zero clients and zero subscribers are pruned immediately.
func (m *PTYMux) SetExitedTTL(d time.Duration) {
	m.mu.Lock()
	if d <= 0 {
		m.exitedTTL = defaultPTYExitedTTL
	} else {
		m.exitedTTL = d
	}
	m.mu.Unlock()
}

func (m *PTYMux) pruneExitedLocked(now time.Time) int {
	ttl := m.exitedTTL
	if ttl <= 0 {
		ttl = defaultPTYExitedTTL
	}
	reaped := 0
	for id, sess := range m.sessions {
		if sess.running {
			continue
		}
		if len(sess.clients) == 0 && len(sess.subs) == 0 {
			delete(m.sessions, id)
			reaped++
			continue
		}
		if !sess.exitedAt.IsZero() && now.Sub(sess.exitedAt) >= ttl {
			for sid, ch := range sess.subs {
				close(ch)
				delete(sess.subs, sid)
			}
			delete(m.sessions, id)
			reaped++
		}
	}
	return reaped
}

// PruneExited enforces the exited-session TTL immediately and returns the number of reaped sessions.
func (m *PTYMux) PruneExited() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pruneExitedLocked(time.Now().UTC())
}

// StartReaper starts a background TTL reaper that cleans up exited PTY sessions even when no RPCs arrive.
// Safe to call once; exits cleanly when CloseAll is called.
func (m *PTYMux) StartReaper(interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	m.mu.Lock()
	if m.reaperStop != nil {
		m.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	m.reaperStop = stop
	m.reaperDone = done
	m.mu.Unlock()

	go func() {
		defer close(done)
		tk := time.NewTicker(interval)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				m.PruneExited()
			}
		}
	}()
}

func newRandomID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "-" + hex.EncodeToString(b[:])
}

func sanitizePTYEnv(env []string) []string {
	if len(env) == 0 {
		return nil
	}
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if strings.ContainsAny(entry, "\x00\r\n") {
			continue
		}
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		switch strings.ToUpper(strings.TrimSpace(k)) {
		case "LD_PRELOAD", "LD_LIBRARY_PATH", "DYLD_INSERT_LIBRARIES", "DYLD_LIBRARY_PATH":
			continue
		}
		out = append(out, entry)
	}
	return out
}

// Create starts a new detachable PTY session and registers its 64 KiB scrollback ring.
func (m *PTYMux) Create(p PTYCreateParams) (PTYSessionInfo, error) {
	id := strings.TrimSpace(p.ID)
	if id == "" {
		id = newRandomID("pty")
	}
	if err := validateID(id); err != nil {
		return PTYSessionInfo{}, fmt.Errorf("invalid pty session id: %w", err)
	}
	shell := strings.TrimSpace(p.Shell)
	if shell == "" {
		shell = pty.DefaultShellID()
	}
	cols, rows := p.Cols, p.Rows
	if cols <= 0 {
		cols = 100
	}
	if rows <= 0 {
		rows = 28
	}

	m.mu.Lock()
	if !m.enabled {
		m.mu.Unlock()
		return PTYSessionInfo{}, ErrPTYMuxDisabled
	}
	m.pruneExitedLocked(time.Now().UTC())
	if _, dup := m.sessions[id]; dup {
		m.mu.Unlock()
		return PTYSessionInfo{}, fmt.Errorf("pty session %q already exists", id)
	}
	if len(m.sessions) >= maxMuxPTYs {
		m.mu.Unlock()
		return PTYSessionInfo{}, fmt.Errorf("maximum hosted PTY sessions (%d) reached", maxMuxPTYs)
	}
	overlay := strings.TrimSpace(p.Overlay)
	if hasControlChars(overlay) {
		m.mu.Unlock()
		return PTYSessionInfo{}, errors.New("invalid pty overlay name")
	}
	sess := &muxPTYSession{
		id:        id,
		shell:     shell,
		workDir:   strings.TrimSpace(p.WorkDir),
		overlay:   overlay,
		safeMode:  p.SafeMode,
		cols:      cols,
		rows:      rows,
		createdAt: time.Now().UTC(),
		running:   true,
		ring:      newScrollbackRing(PTYScrollbackCap),
		clients:   make(map[string]struct{}),
		subs:      make(map[uint64]chan []byte),
	}
	m.sessions[id] = sess
	m.mu.Unlock()

	onData := func(chunk []byte) {
		if len(chunk) == 0 {
			return
		}
		copied := append([]byte(nil), chunk...)
		m.mu.Lock()
		if cur := m.sessions[id]; cur == sess {
			cur.ring.Write(copied)
			for _, ch := range cur.subs {
				select {
				case ch <- copied:
				default:
				}
			}
		}
		m.mu.Unlock()
		if m.srv != nil {
			_ = m.srv.Publish(EventPTYData+":"+id, PTYDataEvent{
				ID:         id,
				DataBase64: base64.StdEncoding.EncodeToString(copied),
			})
		}
	}
	onExit := func(code uint32, err error) {
		now := time.Now().UTC()
		ev := PTYExitEvent{ID: id, ExitCode: code}
		if err != nil {
			ev.Error = err.Error()
		}
		m.mu.Lock()
		m.recordExitLocked(ev)
		if cur := m.sessions[id]; cur == sess {
			cur.running = false
			cur.exitCode = code
			cur.exitErr = ev.Error
			cur.exitedAt = now
			for sid, ch := range cur.subs {
				close(ch)
				delete(cur.subs, sid)
			}
			if len(cur.clients) == 0 {
				delete(m.sessions, id)
			}
		}
		m.pruneExitedLocked(now)
		m.mu.Unlock()
		if m.srv != nil {
			_ = m.srv.Publish(EventPTYExit+":"+id, ev)
		}
	}

	if err := m.backend.StartWithShellBytes(id, sess.workDir, shell, sanitizePTYEnv(p.Env), cols, rows, onData, onExit); err != nil {
		m.mu.Lock()
		delete(m.sessions, id)
		m.mu.Unlock()
		return PTYSessionInfo{}, err
	}
	m.mu.Lock()
	info := sess.info()
	m.mu.Unlock()
	return info, nil
}

// Attach attaches a client to session p.ID and returns its 64 KiB scrollback snapshot.
func (m *PTYMux) Attach(p PTYAttachParams) (PTYAttachResult, error) {
	id := strings.TrimSpace(p.ID)
	if id == "" {
		return PTYAttachResult{}, errors.New("pty session id is required")
	}
	clientID := strings.TrimSpace(p.ClientID)
	if clientID == "" {
		clientID = newRandomID("cli")
	}
	m.mu.Lock()
	sess, ok := m.sessions[id]
	if !ok {
		m.mu.Unlock()
		return PTYAttachResult{}, fmt.Errorf("pty session %q not found", id)
	}
	sess.clients[clientID] = struct{}{}
	if p.Cols > 0 && p.Rows > 0 {
		sess.cols = p.Cols
		sess.rows = p.Rows
	}
	snap := sess.ring.Snapshot()
	info := sess.info()
	m.mu.Unlock()

	if p.Cols > 0 && p.Rows > 0 {
		_ = m.backend.Resize(id, p.Cols, p.Rows)
	}
	return PTYAttachResult{
		Session:          info,
		ClientID:         clientID,
		ScrollbackBase64: base64.StdEncoding.EncodeToString(snap),
	}, nil
}

// Detach detaches a client while keeping the PTY process running inside dev0d.
func (m *PTYMux) Detach(p PTYAttachParams) (PTYSessionInfo, error) {
	id := strings.TrimSpace(p.ID)
	if id == "" {
		return PTYSessionInfo{}, errors.New("pty session id is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[id]
	if !ok {
		return PTYSessionInfo{}, fmt.Errorf("pty session %q not found", id)
	}
	clientID := strings.TrimSpace(p.ClientID)
	if clientID != "" {
		delete(sess.clients, clientID)
	} else {
		clear(sess.clients)
	}
	info := sess.info()
	if !sess.running && len(sess.clients) == 0 && len(sess.subs) == 0 {
		delete(m.sessions, id)
	}
	return info, nil
}

// Write forwards input bytes into the hosted PTY session.
func (m *PTYMux) Write(p PTYWriteParams) error {
	id := strings.TrimSpace(p.ID)
	if id == "" {
		return errors.New("pty session id is required")
	}
	payload := p.Data
	if p.DataBase64 != "" {
		decoded, err := base64.StdEncoding.DecodeString(p.DataBase64)
		if err != nil {
			return fmt.Errorf("decode pty dataBase64: %w", err)
		}
		payload = string(decoded)
	}
	m.mu.Lock()
	_, ok := m.sessions[id]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("pty session %q not found", id)
	}
	return m.backend.Write(id, payload)
}

// Resize updates dimensions of a hosted PTY session.
func (m *PTYMux) Resize(p PTYResizeParams) error {
	id := strings.TrimSpace(p.ID)
	if id == "" {
		return errors.New("pty session id is required")
	}
	m.mu.Lock()
	sess, ok := m.sessions[id]
	if ok && p.Cols > 0 && p.Rows > 0 {
		sess.cols = p.Cols
		sess.rows = p.Rows
	}
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("pty session %q not found", id)
	}
	return m.backend.Resize(id, p.Cols, p.Rows)
}

// List returns metadata for all hosted PTY sessions sorted by creation time.
func (m *PTYMux) List() []PTYSessionInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneExitedLocked(time.Now().UTC())
	out := make([]PTYSessionInfo, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, s.info())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Kill terminates and removes a hosted PTY session.
func (m *PTYMux) Kill(id string) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return errors.New("pty session id is required")
	}
	m.mu.Lock()
	sess, ok := m.sessions[cleanID]
	if ok {
		delete(m.sessions, cleanID)
		for sid, ch := range sess.subs {
			close(ch)
			delete(sess.subs, sid)
		}
	}
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("pty session %q not found", cleanID)
	}
	m.backend.Close(cleanID)
	return nil
}

// CloseAll terminates every hosted PTY session and stops the background TTL reaper on daemon shutdown.
func (m *PTYMux) CloseAll() {
	m.mu.Lock()
	stop := m.reaperStop
	done := m.reaperDone
	m.reaperStop = nil
	m.reaperDone = nil
	for id, sess := range m.sessions {
		for sid, ch := range sess.subs {
			close(ch)
			delete(sess.subs, sid)
		}
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
	if m.backend != nil {
		m.backend.CloseAll()
	}
}

func (m *PTYMux) subscribeOutput(id string) (uint64, []byte, <-chan []byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[id]
	if !ok {
		return 0, nil, nil, fmt.Errorf("pty session %q not found", id)
	}
	sess.subSeq++
	subID := sess.subSeq
	ch := make(chan []byte, 64)
	if sess.running {
		sess.subs[subID] = ch
	} else {
		close(ch)
	}
	return subID, sess.ring.Snapshot(), ch, nil
}

func (m *PTYMux) unsubscribeOutput(id string, subID uint64) {
	m.mu.Lock()
	if sess, ok := m.sessions[id]; ok {
		delete(sess.subs, subID)
		if !sess.running && len(sess.clients) == 0 && len(sess.subs) == 0 {
			delete(m.sessions, id)
		}
	}
	m.mu.Unlock()
}
