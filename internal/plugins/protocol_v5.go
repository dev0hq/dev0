package plugins

import (
	"context"
	"encoding/json"
	"fmt"
)

const (
	// ProtocolVersionV5 is the v7.0.0 Plugin Protocol v5 supporting log parsing and streaming DB queries.
	ProtocolVersionV5 = 5
	// MinPluginProtocolVersion is the lowest supported plugin protocol version in v9.0.0 (v4 retired).
	MinPluginProtocolVersion = ProtocolVersionV5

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

// ParseLogsViaPlugin invokes `log.parse` on a running v5+ plugin holding `log:parser`.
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
// using v7 incremental streaming notification frames with flow-control credits and cancellation.
func (s *Supervisor) StreamDBQueryViaPlugin(
	ctx context.Context,
	id string,
	req DBQueryStreamRequest,
	onChunk func(DBQueryStreamChunk) error,
) (int, error) {
	return s.StreamDBQueryViaPluginV7(ctx, id, req, onChunk)
}
