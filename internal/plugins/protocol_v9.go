package plugins

import (
	"context"
	"errors"
)

const (
	// ProtocolVersionV9 is the v11.0.0 Zero-Trust Plugin Protocol v9 with capability-scoped
	// short-lived session tokens, hardened cross-OS sandbox caps (incl. Linux PR_SET_NO_NEW_PRIVS),
	// mandatory Ed25519/Cosign registry verification, and retired v6.
	ProtocolVersionV9 = 9
)

// ErrPluginProtocolV6Retired is returned when a plugin only speaks retired Protocol v6 (or lower).
var ErrPluginProtocolV6Retired = errors.New("plugin protocol v6 was retired in v11.0.0; minimum supported protocolVersion is 8")

// NegotiateProtocolV9 delegates to NegotiateProtocolV10 (supports v10/v9/v8, rejects <= v7).
func (s *Supervisor) NegotiateProtocolV9(ctx context.Context, id string) (int, []string, error) {
	return s.NegotiateProtocolV10(ctx, id)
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
