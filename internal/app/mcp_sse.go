package app

import (
	"crypto/subtle"
	"net/http"

	"github.com/dev0hq/dev0/internal/mcpcore"
)

const (
	maxInProcessMCPNotifySubs   = 32
	inProcessMCPNotifyQueueSize = 32
)

func (a *App) newMCPEventsHandler(token string) http.Handler {
	expected := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !mcpcore.IsLoopbackRemoteAddr(r.RemoteAddr) {
			http.Error(w, "forbidden: loopback only", http.StatusForbidden)
			return
		}
		if err := mcpcore.ValidateLoopbackHostOrigin(r); err != nil {
			http.Error(w, "forbidden: "+err.Error(), http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		presented, ok := mcpcore.ParseBearerToken(r.Header.Get("Authorization"))
		if !ok || subtle.ConstantTimeCompare([]byte(presented), expected) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		a.serveInProcessMCPSSE(w, r)
	})
}
