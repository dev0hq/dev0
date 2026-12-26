package daemon

import (
	"context"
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
	maxMuxPTYs          = 32
	defaultPTYExitedTTL = 5 * time.Minute
)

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
		ScrollbackBytes: s.ring.Len(),
	}
}

// PTYMux owns detachable PTY sessions inside dev0d with a 64 KiB scrollback ring per session.
type PTYMux struct {
	mu        sync.Mutex
	backend   PTYBackend
	srv       *Server
	exitedTTL time.Duration
	sessions  map[string]*muxPTYSession
}

// NewPTYMux constructs a detachable PTY registry backed by backend (defaults to pty.NewStreamManager).
func NewPTYMux(backend PTYBackend, srv *Server) *PTYMux {
	if backend == nil {
		backend = pty.NewStreamManager()
	}
	return &PTYMux{
		backend:   backend,
		srv:       srv,
		exitedTTL: defaultPTYExitedTTL,
		sessions:  make(map[string]*muxPTYSession),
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

func (m *PTYMux) pruneExitedLocked(now time.Time) {
	ttl := m.exitedTTL
	if ttl <= 0 {
		ttl = defaultPTYExitedTTL
	}
	for id, sess := range m.sessions {
		if sess.running {
			continue
		}
		if len(sess.clients) == 0 && len(sess.subs) == 0 {
			delete(m.sessions, id)
			continue
		}
		if !sess.exitedAt.IsZero() && now.Sub(sess.exitedAt) >= ttl {
			for sid, ch := range sess.subs {
				close(ch)
				delete(sess.subs, sid)
			}
			delete(m.sessions, id)
		}
	}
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
		m.mu.Lock()
		if cur := m.sessions[id]; cur == sess {
			cur.running = false
			cur.exitCode = code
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
			ev := PTYExitEvent{ID: id, ExitCode: code}
			if err != nil {
				ev.Error = err.Error()
			}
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

// CloseAll terminates every hosted PTY session on daemon shutdown.
func (m *PTYMux) CloseAll() {
	m.mu.Lock()
	for id, sess := range m.sessions {
		for sid, ch := range sess.subs {
			close(ch)
			delete(sess.subs, sid)
		}
		delete(m.sessions, id)
	}
	m.mu.Unlock()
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

// RegisterPTYHandlers registers pty.create/attach/detach/write/resize/list/kill RPCs
// and multiplexed pty.stream on srv.
func RegisterPTYHandlers(srv *Server, mux *PTYMux) error {
	if srv == nil || mux == nil {
		return errors.New("server and pty mux are required")
	}
	regs := []struct {
		method string
		fn     HandlerFunc
	}{
		{
			method: "pty.create",
			fn: func(_ context.Context, raw json.RawMessage) (any, error) {
				var p PTYCreateParams
				if len(raw) > 0 {
					if err := json.Unmarshal(raw, &p); err != nil {
						return nil, fmt.Errorf("invalid pty.create params: %w", err)
					}
				}
				return mux.Create(p)
			},
		},
		{
			method: "pty.attach",
			fn: func(_ context.Context, raw json.RawMessage) (any, error) {
				var p PTYAttachParams
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, fmt.Errorf("invalid pty.attach params: %w", err)
				}
				return mux.Attach(p)
			},
		},
		{
			method: "pty.detach",
			fn: func(_ context.Context, raw json.RawMessage) (any, error) {
				var p PTYAttachParams
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, fmt.Errorf("invalid pty.detach params: %w", err)
				}
				return mux.Detach(p)
			},
		},
		{
			method: "pty.write",
			fn: func(_ context.Context, raw json.RawMessage) (any, error) {
				var p PTYWriteParams
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, fmt.Errorf("invalid pty.write params: %w", err)
				}
				if err := mux.Write(p); err != nil {
					return nil, err
				}
				return map[string]bool{"ok": true}, nil
			},
		},
		{
			method: "pty.resize",
			fn: func(_ context.Context, raw json.RawMessage) (any, error) {
				var p PTYResizeParams
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, fmt.Errorf("invalid pty.resize params: %w", err)
				}
				if err := mux.Resize(p); err != nil {
					return nil, err
				}
				return map[string]bool{"ok": true}, nil
			},
		},
		{
			method: "pty.list",
			fn: func(_ context.Context, _ json.RawMessage) (any, error) {
				return mux.List(), nil
			},
		},
		{
			method: "pty.kill",
			fn: func(_ context.Context, raw json.RawMessage) (any, error) {
				var p struct {
					ID string `json:"id"`
				}
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, fmt.Errorf("invalid pty.kill params: %w", err)
				}
				if err := mux.Kill(p.ID); err != nil {
					return nil, err
				}
				return map[string]any{"killed": true, "id": p.ID}, nil
			},
		},
	}
	for _, reg := range regs {
		if err := srv.Register(reg.method, reg.fn); err != nil {
			return err
		}
	}
	return srv.RegisterStream("pty.stream", func(ctx context.Context, raw json.RawMessage, send func(payload any, eof bool) error) error {
		var p PTYAttachParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return fmt.Errorf("invalid pty.stream params: %w", err)
		}
		id := strings.TrimSpace(p.ID)
		subID, snap, ch, err := mux.subscribeOutput(id)
		if err != nil {
			return err
		}
		defer mux.unsubscribeOutput(id, subID)
		if len(snap) > 0 {
			if err := send(PTYDataEvent{ID: id, DataBase64: base64.StdEncoding.EncodeToString(snap)}, false); err != nil {
				return err
			}
		}
		for {
			select {
			case <-ctx.Done():
				return nil
			case chunk, ok := <-ch:
				if !ok {
					return send(nil, true)
				}
				if err := send(PTYDataEvent{ID: id, DataBase64: base64.StdEncoding.EncodeToString(chunk)}, false); err != nil {
					return err
				}
			}
		}
	})
}

// CreatePTY starts a detachable PTY session inside dev0d.
func (c *Client) CreatePTY(ctx context.Context, p PTYCreateParams) (PTYSessionInfo, error) {
	var out PTYSessionInfo
	err := c.Call(ctx, "pty.create", p, &out)
	return out, err
}

// AttachPTY attaches to a detachable PTY session inside dev0d and fetches scrollback.
func (c *Client) AttachPTY(ctx context.Context, p PTYAttachParams) (PTYAttachResult, error) {
	var out PTYAttachResult
	err := c.Call(ctx, "pty.attach", p, &out)
	return out, err
}

// DetachPTY detaches from a hosted PTY session without killing it.
func (c *Client) DetachPTY(ctx context.Context, p PTYAttachParams) (PTYSessionInfo, error) {
	var out PTYSessionInfo
	err := c.Call(ctx, "pty.detach", p, &out)
	return out, err
}

// WritePTY sends raw terminal input to a hosted PTY session.
func (c *Client) WritePTY(ctx context.Context, id string, data []byte) error {
	return c.Call(ctx, "pty.write", PTYWriteParams{
		ID:         id,
		DataBase64: base64.StdEncoding.EncodeToString(data),
	}, nil)
}

// ResizePTY updates dimensions for a hosted PTY session.
func (c *Client) ResizePTY(ctx context.Context, id string, cols, rows int) error {
	return c.Call(ctx, "pty.resize", PTYResizeParams{ID: id, Cols: cols, Rows: rows}, nil)
}

// ListPTYs returns all active detachable PTY sessions hosted by dev0d.
func (c *Client) ListPTYs(ctx context.Context) ([]PTYSessionInfo, error) {
	var out []PTYSessionInfo
	err := c.Call(ctx, "pty.list", nil, &out)
	return out, err
}

// KillPTY terminates and removes a hosted PTY session.
func (c *Client) KillPTY(ctx context.Context, id string) error {
	return c.Call(ctx, "pty.kill", map[string]string{"id": id}, nil)
}

// StreamPTY opens a multiplexed IPC v7 `pty.stream` for session id. Callers must close
// both the returned MuxStream and MuxConn when detaching.
func (c *Client) StreamPTY(ctx context.Context, p PTYAttachParams) (*MuxConn, *MuxStream, error) {
	muxConn, err := c.DialMux(ctx)
	if err != nil {
		return nil, nil, err
	}
	st, err := muxConn.OpenStream(ctx, "pty.stream", p)
	if err != nil {
		_ = muxConn.Close()
		return nil, nil, err
	}
	return muxConn, st, nil
}
