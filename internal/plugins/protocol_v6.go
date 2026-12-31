package plugins

import "context"

const (
	// ProtocolVersionV6 is the retired v8.0.0 Plugin Protocol v6 with incremental DB query streaming frames.
	ProtocolVersionV6 = 6
	// MinPluginProtocolVersion is the lowest supported plugin protocol version in v12.0.0 (v7 retired).
	MinPluginProtocolVersion = ProtocolVersionV8

	// Protocol v6 streaming notification methods (replacing single-shot {chunks:[...]} RPC responses).
	MethodDBQueryStreamChunk = "db.query.stream.chunk"
	MethodDBQueryStreamEnd   = "db.query.stream.end"
)

// NegotiateProtocolV6 delegates to NegotiateProtocolV10 (supports v10/v9/v8, rejects <= v7).
func (s *Supervisor) NegotiateProtocolV6(ctx context.Context, id string) (int, []string, error) {
	return s.NegotiateProtocolV10(ctx, id)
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
