package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	// ProtocolVersionV9 is the v11.0.0 Zero-Trust Plugin Protocol v9 with capability-scoped
	// short-lived session tokens, hardened cross-OS sandbox caps (incl. Linux PR_SET_NO_NEW_PRIVS),
	// mandatory Ed25519/Cosign registry verification, and retired v6.
	ProtocolVersionV9 = 9
	// PluginProtocolVersion is the current active Plugin Protocol version in v11.0.0.
	PluginProtocolVersion = ProtocolVersionV9
)

// ErrPluginProtocolV6Retired is returned when a plugin only speaks retired Protocol v6 (or lower).
var ErrPluginProtocolV6Retired = errors.New("plugin protocol v6 was retired in v11.0.0; minimum supported protocolVersion is 7")

// NegotiateProtocolV9 negotiates Plugin Protocol v9 with a running plugin, falling back
// cleanly to v8 or v7 while rejecting retired v6 and lower plugins with explicit errors.
func (s *Supervisor) NegotiateProtocolV9(ctx context.Context, id string) (int, []string, error) {
	mp, ok := s.get(id)
	if !ok {
		return 0, nil, fmt.Errorf("plugin %q is not running", id)
	}
	raw, err := mp.client.CallRaw(ctx, MethodPluginHello, HelloParams{
		ProtocolVersion:    PluginProtocolVersion,
		MinProtocolVersion: MinPluginProtocolVersion,
		Capabilities:       append([]string(nil), mp.plugin.Manifest.Capabilities...),
	})
	if err != nil {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) && rpcErr.Code == rpcErrMethodNotFound {
			return 0, nil, ErrPluginProtocolV6Retired
		}
		return 0, nil, err
	}
	var res HelloResult
	if uerr := json.Unmarshal(raw, &res); uerr != nil {
		return 0, nil, fmt.Errorf("decode plugin.hello result: %w", uerr)
	}
	switch res.ProtocolVersion {
	case ProtocolVersionV9, ProtocolVersionV8, ProtocolVersionV7:
		mp.mu.Lock()
		mp.protocolVersion = res.ProtocolVersion
		mp.features = append([]string(nil), res.Features...)
		mp.mu.Unlock()
		return res.ProtocolVersion, res.Features, nil
	default:
		if res.ProtocolVersion == ProtocolVersionV6 {
			return 0, nil, ErrPluginProtocolV6Retired
		}
		if res.ProtocolVersion == ProtocolVersionV5 {
			return 0, nil, ErrPluginProtocolV5Retired
		}
		if res.ProtocolVersion == ProtocolVersionV4 {
			return 0, nil, ErrPluginProtocolV4Retired
		}
		if res.ProtocolVersion <= ProtocolVersionV3 {
			return 0, nil, ErrPluginProtocolV3Retired
		}
		return 0, nil, fmt.Errorf("unsupported plugin protocolVersion %d (supported: %d..%d)", res.ProtocolVersion, MinPluginProtocolVersion, PluginProtocolVersion)
	}
}

// StreamDBQueryViaPluginV9 invokes `db.query.stream` using incremental notification frames,
// host flow-control credits (`db.query.stream.credit`), and cancellation (`db.query.stream.cancel`).
func (s *Supervisor) StreamDBQueryViaPluginV9(
	ctx context.Context,
	id string,
	req DBQueryStreamRequest,
	onChunk func(DBQueryStreamChunk) error,
) (int, error) {
	return s.StreamDBQueryViaPluginV7(ctx, id, req, onChunk)
}
