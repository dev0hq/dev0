package plugins

import "context"

const (
	// ProtocolVersionV6 is the v8.0.0 Plugin Protocol v6 with incremental DB query streaming frames.
	ProtocolVersionV6 = 6
	// MinPluginProtocolVersion is the lowest supported plugin protocol version in v10.0.0 (v5 retired).
	MinPluginProtocolVersion = ProtocolVersionV6

	// Protocol v6 streaming notification methods (replacing single-shot {chunks:[...]} RPC responses).
	MethodDBQueryStreamChunk = "db.query.stream.chunk"
	MethodDBQueryStreamEnd   = "db.query.stream.end"
)

// NegotiateProtocolV6 delegates to NegotiateProtocolV8 (supports v8/v7/v6, rejects <= v5).
func (s *Supervisor) NegotiateProtocolV6(ctx context.Context, id string) (int, []string, error) {
	return s.NegotiateProtocolV8(ctx, id)
}

// StreamDBQueryViaPluginV6 delegates to StreamDBQueryViaPluginV7.
func (s *Supervisor) StreamDBQueryViaPluginV6(
	ctx context.Context,
	id string,
	req DBQueryStreamRequest,
	onChunk func(DBQueryStreamChunk) error,
) (int, error) {
	return s.StreamDBQueryViaPluginV7(ctx, id, req, onChunk)
}
