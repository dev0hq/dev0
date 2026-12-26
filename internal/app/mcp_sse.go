package app

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"
)

const (
	maxInProcessMCPNotifySubs   = 32
	inProcessMCPNotifyQueueSize = 32
)

func (h *mcpHubState) subscribeNotify() (<-chan mcpNotification, func(), error) {
	if h == nil {
		return nil, nil, errors.New("mcp hub unavailable")
	}
	h.mu.Lock()
	if h.notifySubs == nil {
		h.notifySubs = make(map[uint64]chan mcpNotification)
	}
	if len(h.notifySubs) >= maxInProcessMCPNotifySubs {
		h.mu.Unlock()
		return nil, nil, errors.New("too many mcp event subscribers")
	}
	h.notifySeq++
	id := h.notifySeq
	ch := make(chan mcpNotification, inProcessMCPNotifyQueueSize)
	h.notifySubs[id] = ch
	h.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			h.mu.Lock()
			if cur, ok := h.notifySubs[id]; ok {
				delete(h.notifySubs, id)
				close(cur)
			}
			h.mu.Unlock()
		})
	}, nil
}

func (a *App) newMCPEventsHandler(token string) http.Handler {
	expected := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !isLoopbackRemoteAddr(r.RemoteAddr) {
			http.Error(w, "forbidden: loopback only", http.StatusForbidden)
			return
		}
		if err := validateMCPLoopbackHostOrigin(r); err != nil {
			http.Error(w, "forbidden: "+err.Error(), http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		presented, ok := bearerToken(r.Header.Get("Authorization"))
		if !ok || subtle.ConstantTimeCompare([]byte(presented), expected) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		h := a.mcpHub()
		ch, cancel, err := h.subscribeNotify()
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		defer cancel()

		// Clear the server-level WriteTimeout so SSE remains open until client disconnect or shutdown.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(http.StatusOK)
		flusher.Flush()

		for {
			select {
			case <-r.Context().Done():
				return
			case note, ok := <-ch:
				if !ok {
					return
				}
				raw, err := json.Marshal(note)
				if err != nil {
					continue
				}
				if _, err := fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
					return
				}
				flusher.Flush()
			}
		}
	})
}
