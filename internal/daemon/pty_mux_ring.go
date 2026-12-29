package daemon

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
)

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
