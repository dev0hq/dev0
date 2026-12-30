package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	// ProtocolVersionV10 is the v12.0.0 Zero-Trust Plugin Protocol v10 requiring v8+
	// (retiring v7 and lower) with session token audit metadata and registry trust verification.
	ProtocolVersionV10 = 10
	// PluginProtocolVersion is the current active Plugin Protocol version in v12.0.0.
	PluginProtocolVersion = ProtocolVersionV10
)

// ErrPluginProtocolV7Retired is returned when a plugin only speaks retired Protocol v7 (or lower).
var ErrPluginProtocolV7Retired = errors.New("plugin protocol v7 was retired in v12.0.0; minimum supported protocolVersion is 8")

// NegotiateProtocolV10 negotiates Plugin Protocol v10 with a running plugin, falling back
// cleanly to v9 or v8 while rejecting retired v7 and lower plugins with explicit errors.
func (s *Supervisor) NegotiateProtocolV10(ctx context.Context, id string) (int, []string, error) {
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
			return 0, nil, ErrPluginProtocolV7Retired
		}
		return 0, nil, err
	}
	var res HelloResult
	if uerr := json.Unmarshal(raw, &res); uerr != nil {
		return 0, nil, fmt.Errorf("decode plugin.hello result: %w", uerr)
	}
	switch res.ProtocolVersion {
	case ProtocolVersionV10, ProtocolVersionV9, ProtocolVersionV8:
		mp.mu.Lock()
		mp.protocolVersion = res.ProtocolVersion
		mp.features = append([]string(nil), res.Features...)
		mp.mu.Unlock()
		return res.ProtocolVersion, res.Features, nil
	default:
		if res.ProtocolVersion == ProtocolVersionV7 {
			return 0, nil, ErrPluginProtocolV7Retired
		}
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

// StreamDBQueryViaPluginV10 invokes `db.query.stream` using incremental notification frames,
// host flow-control credits (`db.query.stream.credit`), and cancellation (`db.query.stream.cancel`).
func (s *Supervisor) StreamDBQueryViaPluginV10(
	ctx context.Context,
	id string,
	req DBQueryStreamRequest,
	onChunk func(DBQueryStreamChunk) error,
) (int, error) {
	return s.StreamDBQueryViaPluginV7(ctx, id, req, onChunk)
}
