package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// MinProtocolVersion is the lowest IPC protocol version accepted by dev0d v12 (v9 retired).
const MinProtocolVersion = 10

// ValidateIPCv5Version reports whether v is a supported IPC wire version (v10 or v11; v9 retired).
func ValidateIPCv5Version(v int) bool {
	return v >= MinProtocolVersion && v <= ProtocolVersion
}

// NegotiateProtocolVersion chooses the highest mutually supported IPC version between
// a connecting client and this server (v10..v11). A value of 0 selects ProtocolVersion (v11).
// Clients speaking retired v9 or older receive an explicit upgrade-via-v11.x error.
func NegotiateProtocolVersion(clientProto int) (int, error) {
	if clientProto == 0 {
		return ProtocolVersion, nil
	}
	if clientProto < MinProtocolVersion {
		return 0, fmt.Errorf("%w: client protocol version %d is retired (supported: %d..%d); upgrade via dev0 v11.x (IPC v%d or newer)", ErrInvalidFrame, clientProto, MinProtocolVersion, ProtocolVersion, MinProtocolVersion)
	}
	if clientProto > ProtocolVersion {
		return 0, fmt.Errorf("%w: unsupported client protocol version %d (supported: %d..%d)", ErrInvalidFrame, clientProto, MinProtocolVersion, ProtocolVersion)
	}
	return clientProto, nil
}

// RegisterIPCv5Handlers registers IPC v5 DB pool broker and window sync RPC methods on s.
func RegisterIPCv5Handlers(s *Server, broker *DBPoolBroker, hub *WindowSyncHub) error {
	if s == nil {
		return errors.New("daemon server cannot be nil")
	}
	if broker != nil {
		if err := s.Register("db.pool.list", func(_ context.Context, _ json.RawMessage) (any, error) {
			return broker.List(), nil
		}); err != nil {
			return err
		}
		if err := s.Register("db.pool.evict", func(_ context.Context, params json.RawMessage) (any, error) {
			var req struct {
				PoolID string `json:"poolId"`
			}
			if len(params) == 0 || json.Unmarshal(params, &req) != nil || strings.TrimSpace(req.PoolID) == "" {
				return nil, errors.New("poolId is required")
			}
			evicted := broker.Evict(strings.TrimSpace(req.PoolID))
			return map[string]any{"poolId": strings.TrimSpace(req.PoolID), "evicted": evicted}, nil
		}); err != nil {
			return err
		}
		if err := s.Register("db.pool.stats", func(_ context.Context, _ json.RawMessage) (any, error) {
			return broker.Stats(), nil
		}); err != nil {
			return err
		}
	}
	if hub != nil {
		if err := s.Register("window.register", func(_ context.Context, params json.RawMessage) (any, error) {
			var rec WindowRecord
			if len(params) == 0 || json.Unmarshal(params, &rec) != nil {
				return nil, errors.New("invalid window.register params")
			}
			if err := hub.Register(rec); err != nil {
				return nil, err
			}
			return map[string]any{"registered": true, "windowId": strings.TrimSpace(rec.WindowID)}, nil
		}); err != nil {
			return err
		}
		if err := s.Register("window.list", func(_ context.Context, _ json.RawMessage) (any, error) {
			return hub.List(), nil
		}); err != nil {
			return err
		}
		if err := s.Register("window.broadcast", func(_ context.Context, params json.RawMessage) (any, error) {
			var msg WindowSyncMessage
			if len(params) == 0 || json.Unmarshal(params, &msg) != nil {
				return nil, errors.New("invalid window.broadcast params")
			}
			sent, delivered, err := hub.Broadcast(msg)
			if err != nil {
				return nil, err
			}
			_ = s.Publish("window.sync", sent)
			return map[string]any{
				"topic":     sent.Topic,
				"seq":       sent.Seq,
				"delivered": delivered,
				"sentAt":    sent.SentAt,
			}, nil
		}); err != nil {
			return err
		}
	}
	return nil
}
