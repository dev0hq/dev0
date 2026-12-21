package plugins

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// JSONRPCVersion is the required JSON-RPC protocol version.
	JSONRPCVersion = "2.0"
	// MaxRPCMessageBytes caps every stdio JSON-RPC message frame at 1 MiB.
	MaxRPCMessageBytes = 1 << 20
	// DefaultRPCTimeout is applied when a caller context has no deadline.
	DefaultRPCTimeout = 10 * time.Second
)

var (
	// ErrFrameTooLarge indicates a JSON-RPC message exceeded MaxRPCMessageBytes.
	ErrFrameTooLarge = errors.New("json-rpc frame exceeds 1 MiB limit")
	// ErrInvalidFrame indicates a malformed or non-conforming JSON-RPC 2.0 message.
	ErrInvalidFrame = errors.New("invalid json-rpc 2.0 frame")
	// ErrClientClosed indicates the stdio JSON-RPC transport is closed or desynchronized.
	ErrClientClosed = errors.New("json-rpc client is closed")
)

// RPCRequest represents a newline-delimited JSON-RPC 2.0 request frame.
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// RPCError represents a JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("plugin rpc error (%d): %s", e.Code, e.Message)
}

// RPCResponse represents a newline-delimited JSON-RPC 2.0 response frame.
type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// EncodeRPCFrame marshals v as a single-line JSON-RPC frame bounded by MaxRPCMessageBytes.
func EncodeRPCFrame(v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal json-rpc frame: %w", err)
	}
	if len(data) > MaxRPCMessageBytes {
		return nil, ErrFrameTooLarge
	}
	if bytes.IndexByte(data, '\n') >= 0 || bytes.IndexByte(data, '\r') >= 0 {
		return nil, fmt.Errorf("%w: encoded frame contains newline", ErrInvalidFrame)
	}
	out := make([]byte, len(data)+1)
	copy(out, data)
	out[len(data)] = '\n'
	return out, nil
}

// ParseRPCRequest strictly parses and validates a JSON-RPC 2.0 request frame.
func ParseRPCRequest(frame []byte) (RPCRequest, error) {
	trimmed := bytes.TrimSpace(frame)
	if len(trimmed) == 0 {
		return RPCRequest{}, fmt.Errorf("%w: empty frame", ErrInvalidFrame)
	}
	if len(trimmed) > MaxRPCMessageBytes {
		return RPCRequest{}, ErrFrameTooLarge
	}
	if trimmed[0] != '{' {
		return RPCRequest{}, fmt.Errorf("%w: expected json object", ErrInvalidFrame)
	}
	var req RPCRequest
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return RPCRequest{}, fmt.Errorf("%w: %w", ErrInvalidFrame, err)
	}
	if err := ensureEOF(dec); err != nil {
		return RPCRequest{}, fmt.Errorf("%w: %w", ErrInvalidFrame, err)
	}
	if req.JSONRPC != JSONRPCVersion {
		return RPCRequest{}, fmt.Errorf("%w: version must be %q", ErrInvalidFrame, JSONRPCVersion)
	}
	if req.ID <= 0 {
		return RPCRequest{}, fmt.Errorf("%w: id must be positive", ErrInvalidFrame)
	}
	if strings.TrimSpace(req.Method) == "" || hasControlChars(req.Method) {
		return RPCRequest{}, fmt.Errorf("%w: invalid method", ErrInvalidFrame)
	}
	return req, nil
}

// ParseRPCResponse strictly parses and validates a JSON-RPC 2.0 response frame.
func ParseRPCResponse(frame []byte) (RPCResponse, error) {
	trimmed := bytes.TrimSpace(frame)
	if len(trimmed) == 0 {
		return RPCResponse{}, fmt.Errorf("%w: empty frame", ErrInvalidFrame)
	}
	if len(trimmed) > MaxRPCMessageBytes {
		return RPCResponse{}, ErrFrameTooLarge
	}
	if trimmed[0] != '{' {
		return RPCResponse{}, fmt.Errorf("%w: expected json object", ErrInvalidFrame)
	}
	var resp RPCResponse
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&resp); err != nil {
		return RPCResponse{}, fmt.Errorf("%w: %w", ErrInvalidFrame, err)
	}
	if err := ensureEOF(dec); err != nil {
		return RPCResponse{}, fmt.Errorf("%w: %w", ErrInvalidFrame, err)
	}
	if resp.JSONRPC != JSONRPCVersion {
		return RPCResponse{}, fmt.Errorf("%w: version must be %q", ErrInvalidFrame, JSONRPCVersion)
	}
	if resp.ID == nil {
		return RPCResponse{}, fmt.Errorf("%w: missing response id", ErrInvalidFrame)
	}
	hasResult := len(bytes.TrimSpace(resp.Result)) > 0
	hasError := resp.Error != nil
	if hasResult == hasError {
		return RPCResponse{}, fmt.Errorf("%w: response must contain exactly one of result or error", ErrInvalidFrame)
	}
	if hasError && strings.TrimSpace(resp.Error.Message) == "" {
		return RPCResponse{}, fmt.Errorf("%w: error object missing message", ErrInvalidFrame)
	}
	return resp, nil
}

// ReadBoundedLine reads a single newline-delimited frame without allocating past maxBytes.
func ReadBoundedLine(r *bufio.Reader, maxBytes int) ([]byte, error) {
	if r == nil {
		return nil, ErrClientClosed
	}
	if maxBytes <= 0 {
		maxBytes = MaxRPCMessageBytes
	}
	var buf bytes.Buffer
	for {
		chunk, err := r.ReadSlice('\n')
		if len(chunk) > 0 {
			if buf.Len()+len(chunk) > maxBytes {
				return nil, ErrFrameTooLarge
			}
			_, _ = buf.Write(chunk)
		}
		if err == nil {
			return buf.Bytes(), nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && buf.Len() > 0 {
			return buf.Bytes(), nil
		}
		return nil, err
	}
}

// RPCClient sends bounded newline-delimited JSON-RPC 2.0 requests over stdio.
type RPCClient struct {
	mu      sync.Mutex
	stdin   io.WriteCloser
	stdout  *bufio.Reader
	nextID  atomic.Int64
	timeout time.Duration
	redact  func(string) string
	closed  bool
}

// NewRPCClient constructs a bounded stdio JSON-RPC 2.0 client.
func NewRPCClient(stdin io.WriteCloser, stdout io.Reader, timeout time.Duration, redact func(string) string) *RPCClient {
	if timeout <= 0 {
		timeout = DefaultRPCTimeout
	}
	if redact == nil {
		redact = func(s string) string { return s }
	}
	return &RPCClient{
		stdin:   stdin,
		stdout:  bufio.NewReaderSize(stdout, 32<<10),
		timeout: timeout,
		redact:  redact,
	}
}

// Call invokes method with optional params and decodes the JSON result into resultOut.
func (c *RPCClient) Call(ctx context.Context, method string, params any, resultOut any) error {
	raw, err := c.CallRaw(ctx, method, params)
	if err != nil {
		return err
	}
	if resultOut == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, resultOut); err != nil {
		return fmt.Errorf("decode plugin rpc result: %w", err)
	}
	return nil
}

// CallRaw invokes method with optional params and returns the raw JSON result payload.
func (c *RPCClient) CallRaw(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if strings.TrimSpace(method) == "" || hasControlChars(method) {
		return nil, fmt.Errorf("%w: invalid method", ErrInvalidFrame)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}

	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("marshal plugin rpc params: %w", err)
		}
		rawParams = b
	}

	id := c.nextID.Add(1)
	frame, err := EncodeRPCFrame(RPCRequest{
		JSONRPC: JSONRPCVersion,
		ID:      id,
		Method:  method,
		Params:  rawParams,
	})
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.stdin == nil || c.stdout == nil {
		return nil, ErrClientClosed
	}

	if err := writeAllContext(ctx, c.stdin, frame); err != nil {
		_ = c.closeLocked()
		return nil, fmt.Errorf("write json-rpc request: %w", err)
	}

	type readResult struct {
		line []byte
		err  error
	}
	ch := make(chan readResult, 1)
	go func() {
		line, rerr := ReadBoundedLine(c.stdout, MaxRPCMessageBytes)
		ch <- readResult{line: line, err: rerr}
	}()

	var rr readResult
	select {
	case <-ctx.Done():
		// Closing stdin interrupts the child and prevents frame desynchronization on future calls.
		_ = c.closeLocked()
		return nil, fmt.Errorf("plugin rpc call timed out: %w", ctx.Err())
	case rr = <-ch:
	}

	if rr.err != nil {
		_ = c.closeLocked()
		return nil, fmt.Errorf("read json-rpc response: %w", rr.err)
	}
	resp, err := ParseRPCResponse(rr.line)
	if err != nil {
		_ = c.closeLocked()
		return nil, err
	}
	if resp.ID == nil || *resp.ID != id {
		_ = c.closeLocked()
		return nil, fmt.Errorf("%w: mismatched response id", ErrInvalidFrame)
	}
	if resp.Error != nil {
		return nil, &RPCError{
			Code:    resp.Error.Code,
			Message: c.redact(resp.Error.Message),
			Data:    resp.Error.Data,
		}
	}
	return resp.Result, nil
}

// Close closes the underlying stdin pipe and marks the client closed.
func (c *RPCClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closeLocked()
}

func (c *RPCClient) closeLocked() error {
	if c.closed {
		return nil
	}
	c.closed = true
	if c.stdin != nil {
		return c.stdin.Close()
	}
	return nil
}

func writeAllContext(ctx context.Context, w io.Writer, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n, err := w.Write(data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	return nil
}
