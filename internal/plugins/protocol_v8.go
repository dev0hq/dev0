package plugins

import (
	"context"
	"errors"
)

const (
	// ProtocolVersionV8 is the v10.0.0 Plugin Protocol v8 with mandatory signed/TOFU registries,
	// cross-OS sandbox enforcement (incl. macOS setrlimit + process-group watchdog), and retired v5.
	ProtocolVersionV8 = 8
)

// ErrPluginProtocolV5Retired is returned when a plugin only speaks retired Protocol v5 (or lower).
var ErrPluginProtocolV5Retired = errors.New("plugin protocol v5 was retired in v10.0.0; minimum supported protocolVersion is 8")

// NegotiateProtocolV8 delegates to NegotiateProtocolV10 (supports v10/v9/v8, rejects <= v7).
func (s *Supervisor) NegotiateProtocolV8(ctx context.Context, id string) (int, []string, error) {
	return s.NegotiateProtocolV10(ctx, id)
}

// StreamDBQueryViaPluginV8 invokes `db.query.stream` using incremental notification frames,
// host flow-control credits (`db.query.stream.credit`), and cancellation (`db.query.stream.cancel`).
func (s *Supervisor) StreamDBQueryViaPluginV8(
	ctx context.Context,
	id string,
	req DBQueryStreamRequest,
	onChunk func(DBQueryStreamChunk) error,
) (int, error) {
	return s.StreamDBQueryViaPluginV7(ctx, id, req, onChunk)
}
