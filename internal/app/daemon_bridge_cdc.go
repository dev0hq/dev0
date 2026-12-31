package app

import (
	"context"
	"strings"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
)

// DaemonCDCStartRequest mirrors dev0d's db.cdc.start IPC request payload.
type DaemonCDCStartRequest struct {
	SessionID         string `json:"sessionId,omitempty"`
	ConnID            string `json:"connId,omitempty"`
	Engine            string `json:"engine"`
	Table             string `json:"table"`
	PKColumn          string `json:"pkColumn,omitempty"`
	CursorColumn      string `json:"cursorColumn,omitempty"`
	PollIntervalMs    int    `json:"pollIntervalMs,omitempty"`
	MaxBatch          int    `json:"maxBatch,omitempty"`
	RedactSecrets     *bool  `json:"redactSecrets,omitempty"`
	StreamKey         string `json:"streamKey,omitempty"`
	SlotName          string `json:"slotName,omitempty"`
	PublicationName   string `json:"publicationName,omitempty"`
	AllowPollFallback *bool  `json:"allowPollFallback,omitempty"`
}

// DaemonCDCPollResponse matches dev0d's db.cdc.poll IPC response payload.
type DaemonCDCPollResponse struct {
	Events []daemon.CDCStreamEvent `json:"events"`
	Status db.CDCHybridStatus      `json:"status"`
}

// StartDaemonCDCSession starts a daemon-owned CDC session via IPC `db.cdc.start`.
func StartDaemonCDCSession(ctx context.Context, endpoint string, req DaemonCDCStartRequest) (db.CDCHybridStatus, error) {
	return daemonCall[db.CDCHybridStatus](ctx, endpoint, "db.cdc.start", req)
}

// StopDaemonCDCSession stops a daemon-owned CDC session via IPC `db.cdc.stop`.
func StopDaemonCDCSession(ctx context.Context, endpoint, sessionID string) (bool, error) {
	ack, err := daemonCall[struct {
		Stopped bool `json:"stopped"`
	}](ctx, endpoint, "db.cdc.stop", map[string]string{
		"sessionId": strings.TrimSpace(sessionID),
	})
	return ack.Stopped, err
}

// PollDaemonCDCSession triggers an immediate serialized poll cycle via IPC `db.cdc.poll`.
func PollDaemonCDCSession(ctx context.Context, endpoint, sessionID string) (DaemonCDCPollResponse, error) {
	return daemonCall[DaemonCDCPollResponse](ctx, endpoint, "db.cdc.poll", map[string]string{
		"sessionId": strings.TrimSpace(sessionID),
	})
}

// ListDaemonCDCSessions lists active daemon-owned CDC sessions via IPC `db.cdc.list`.
func ListDaemonCDCSessions(ctx context.Context, endpoint string) ([]db.CDCHybridStatus, error) {
	return daemonCall[[]db.CDCHybridStatus](ctx, endpoint, "db.cdc.list", nil)
}

// ListDaemonCDCEvents queries buffered daemon CDC events via IPC `db.cdc.events`.
func ListDaemonCDCEvents(ctx context.Context, endpoint, sessionID, table string, sinceSeq uint64, limit int) ([]daemon.CDCStreamEvent, error) {
	return daemonCall[[]daemon.CDCStreamEvent](ctx, endpoint, "db.cdc.events", map[string]any{
		"sessionId": strings.TrimSpace(sessionID),
		"table":     strings.TrimSpace(table),
		"sinceSeq":  sinceSeq,
		"limit":     limit,
	})
}

// StreamDaemonCDCEvents opens a credit-flow-controlled IPC `db.cdc.event` stream.
func StreamDaemonCDCEvents(ctx context.Context, endpoint string, params daemon.CDCStreamOpenParams, initialCredits int) (*daemon.MuxConn, *daemon.MuxStream, error) {
	return daemonCreditStream(ctx, endpoint, daemon.CDCStreamMethod, params, initialCredits)
}
