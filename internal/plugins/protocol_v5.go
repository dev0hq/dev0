package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	// ProtocolVersionV5 is the v7.0.0 Plugin Protocol v5 supporting log parsing and streaming DB queries.
	ProtocolVersionV5 = 5
	// MinPluginProtocolVersion is the lowest supported plugin protocol version in v8.0.0 (v3 retired).
	MinPluginProtocolVersion = ProtocolVersionV4

	// Tier B Plugin Protocol v5 capability identifiers.
	CapLogParser      = "log:parser"
	CapDBDriverStream = "db:driver:stream"

	// Protocol v5 JSON-RPC method names.
	MethodDBQueryStream = "db.query.stream"
	MethodLogParse      = "log.parse"

	maxLogParseInputLines = 1000
	maxLogParseLineBytes  = 16 << 10
	maxDBStreamBatchSize  = 1000
	maxDBStreamMaxRows    = 50000
	maxDBStreamChunks     = 500
)

// ErrPluginProtocolV2Retired is returned when a plugin only speaks retired Protocol v2.
var ErrPluginProtocolV2Retired = errors.New("plugin protocol v2 was retired in v7.0.0; minimum supported protocolVersion is 3")

// LogParseRequest asks a `log:parser` v5 plugin to parse raw bounded log lines.
type LogParseRequest struct {
	Source string   `json:"source,omitempty"`
	Lines  []string `json:"lines"`
}

// ParsedLogLine is a structured log entry returned by a `log:parser` v5 plugin.
type ParsedLogLine struct {
	Timestamp string            `json:"timestamp,omitempty"`
	Level     string            `json:"level,omitempty"`
	Message   string            `json:"message"`
	Fields    map[string]string `json:"fields,omitempty"`
}

// DBQueryStreamRequest requests chunked read/stream execution via `db.query.stream`.
type DBQueryStreamRequest struct {
	StreamID     string `json:"streamId,omitempty"`
	ConnectionID string `json:"connectionId,omitempty"`
	SQL          string `json:"sql"`
	BatchSize    int    `json:"batchSize,omitempty"`
	MaxRows      int    `json:"maxRows,omitempty"`
	Params       []any  `json:"params,omitempty"`
}

// DBQueryStreamChunk represents one streamed row batch delivered via `db.query.stream.chunk`.
type DBQueryStreamChunk struct {
	StreamID  string   `json:"streamId,omitempty"`
	Columns   []string `json:"columns,omitempty"`
	Rows      [][]any  `json:"rows,omitempty"`
	Seq       int      `json:"seq"`
	Done      bool     `json:"done,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
}

// NegotiateProtocolV5 negotiates Plugin Protocol v5 with a running plugin, falling back
// cleanly to v4 while refusing retired legacy v3 and v2 plugins.
func (s *Supervisor) NegotiateProtocolV5(ctx context.Context, id string) (int, []string, error) {
	mp, ok := s.get(id)
	if !ok {
		return 0, nil, fmt.Errorf("plugin %q is not running", id)
	}
	raw, err := mp.client.CallRaw(ctx, MethodPluginHello, HelloParams{
		ProtocolVersion:    ProtocolVersionV5,
		MinProtocolVersion: MinPluginProtocolVersion,
		Capabilities:       append([]string(nil), mp.plugin.Manifest.Capabilities...),
	})
	if err != nil {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) && rpcErr.Code == rpcErrMethodNotFound {
			return 0, nil, ErrPluginProtocolV3Retired
		}
		return 0, nil, err
	}
	var res HelloResult
	if uerr := json.Unmarshal(raw, &res); uerr != nil {
		return 0, nil, fmt.Errorf("decode plugin.hello result: %w", uerr)
	}
	switch res.ProtocolVersion {
	case ProtocolVersionV5, ProtocolVersionV4:
		mp.mu.Lock()
		mp.protocolVersion = res.ProtocolVersion
		mp.features = append([]string(nil), res.Features...)
		mp.mu.Unlock()
		return res.ProtocolVersion, res.Features, nil
	default:
		if res.ProtocolVersion == 3 {
			return 0, nil, ErrPluginProtocolV3Retired
		}
		if res.ProtocolVersion <= 2 {
			return 0, nil, ErrPluginProtocolV2Retired
		}
		return 0, nil, fmt.Errorf("unsupported plugin protocolVersion %d (supported: %d..%d)", res.ProtocolVersion, MinPluginProtocolVersion, PluginProtocolVersion)
	}
}

// ParseLogsViaPlugin invokes `log.parse` on a running v5 plugin holding `log:parser`.
func (s *Supervisor) ParseLogsViaPlugin(ctx context.Context, id string, req LogParseRequest) ([]ParsedLogLine, error) {
	if len(req.Lines) > maxLogParseInputLines {
		return nil, fmt.Errorf("log.parse input exceeds %d lines", maxLogParseInputLines)
	}
	for i, line := range req.Lines {
		if len(line) > maxLogParseLineBytes {
			return nil, fmt.Errorf("log.parse line %d exceeds %d bytes", i, maxLogParseLineBytes)
		}
	}
	mp, err := s.requirePluginCap(id, CapLogParser)
	if err != nil {
		return nil, err
	}
	raw, err := mp.client.CallRaw(ctx, MethodLogParse, req)
	if err != nil {
		return nil, err
	}
	var res struct {
		Entries []ParsedLogLine `json:"entries"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("decode log.parse result: %w", err)
	}
	if len(res.Entries) > maxLogParseInputLines {
		return nil, fmt.Errorf("log.parse output exceeds %d entries", maxLogParseInputLines)
	}
	for i := range res.Entries {
		res.Entries[i].Message = s.cfg.Redact(res.Entries[i].Message)
		for k, v := range res.Entries[i].Fields {
			res.Entries[i].Fields[k] = s.cfg.Redact(v)
		}
	}
	return res.Entries, nil
}

// StreamDBQueryViaPlugin invokes `db.query.stream` on a running plugin holding `db:driver:stream`
// using v6 incremental streaming notification frames.
func (s *Supervisor) StreamDBQueryViaPlugin(
	ctx context.Context,
	id string,
	req DBQueryStreamRequest,
	onChunk func(DBQueryStreamChunk) error,
) (int, error) {
	return s.StreamDBQueryViaPluginV6(ctx, id, req, onChunk)
}
