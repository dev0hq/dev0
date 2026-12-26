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

type rpcCallResult struct {
	resp RPCResponse
	err  error
}

// RPCClient sends and receives bounded newline-delimited JSON-RPC 2.0 frames over stdio
// with full bidirectional support (Plugin Protocol v3) and v2 request-response compatibility.
type RPCClient struct {
	writeMu        sync.Mutex
	mu             sync.Mutex
	stdin          io.WriteCloser
	stdout         *bufio.Reader
	nextID         atomic.Int64
	timeout        time.Duration
	redact         func(string) string
	closed         bool
	closeErr       error
	readStarted    bool
	pending        map[int64]chan rpcCallResult
	onRequest      InboundRequestHandler
	onNotification InboundNotificationHandler
	inboundSem     chan struct{}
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
		stdin:      stdin,
		stdout:     bufio.NewReaderSize(stdout, 32<<10),
		timeout:    timeout,
		redact:     redact,
		pending:    make(map[int64]chan rpcCallResult),
		inboundSem: make(chan struct{}, 8),
	}
}

// SetHandlers registers bidirectional Plugin Protocol v3 inbound request and notification
// handlers and starts the background stdout reader loop immediately.
func (c *RPCClient) SetHandlers(onReq InboundRequestHandler, onNotif InboundNotificationHandler) {
	c.mu.Lock()
	c.onRequest = onReq
	c.onNotification = onNotif
	c.ensureReaderLocked()
	c.mu.Unlock()
}

func (c *RPCClient) ensureReaderLocked() {
	if c.readStarted || c.closed || c.stdout == nil {
		return
	}
	c.readStarted = true
	go c.readLoop()
}

func (c *RPCClient) readLoop() {
	for {
		line, err := ReadBoundedLine(c.stdout, MaxRPCMessageBytes)
		if err != nil {
			c.failAllPending(fmt.Errorf("read json-rpc response: %w", err))
			return
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		var probe struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      *int64          `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if uerr := json.Unmarshal(trimmed, &probe); uerr != nil {
			c.failAllPending(fmt.Errorf("%w: %w", ErrInvalidFrame, uerr))
			return
		}

		// Inbound plugin-initiated request or notification (Protocol v3).
		if probe.Method != "" {
			if probe.JSONRPC != JSONRPCVersion || hasControlChars(probe.Method) {
				c.failAllPending(fmt.Errorf("%w: invalid inbound method frame", ErrInvalidFrame))
				return
			}
			if probe.ID == nil {
				c.mu.Lock()
				notifFn := c.onNotification
				c.mu.Unlock()
				if notifFn != nil {
					paramsCopy := append(json.RawMessage(nil), probe.Params...)
					methodCopy := probe.Method
					// Ordered synchronous dispatch for v6 incremental DB query stream notifications
					// guarantees FIFO chunk order and prevents drops under high throughput.
					if methodCopy == MethodDBQueryStreamChunk || methodCopy == MethodDBQueryStreamEnd {
						notifFn(methodCopy, paramsCopy)
						continue
					}
					select {
					case c.inboundSem <- struct{}{}:
						go func() {
							defer func() { <-c.inboundSem }()
							notifFn(methodCopy, paramsCopy)
						}()
					default:
						// Drop notification under extreme saturation to protect host responsiveness.
					}
				}
				continue
			}

			req, perr := ParseRPCRequest(trimmed)
			if perr != nil {
				c.writeInboundResponse(*probe.ID, nil, &RPCError{Code: rpcErrInvalidParams, Message: "invalid json-rpc request"})
				continue
			}
			c.mu.Lock()
			reqFn := c.onRequest
			c.mu.Unlock()
			select {
			case c.inboundSem <- struct{}{}:
				go func(r RPCRequest) {
					defer func() { <-c.inboundSem }()
					if reqFn == nil {
						c.writeInboundResponse(r.ID, nil, &RPCError{Code: rpcErrMethodNotFound, Message: "host method not supported"})
						return
					}
					ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
					defer cancel()
					result, rpcErr := reqFn(ctx, r)
					c.writeInboundResponse(r.ID, result, rpcErr)
				}(req)
			default:
				c.writeInboundResponse(req.ID, nil, &RPCError{Code: rpcErrInternal, Message: "host request concurrency limit reached"})
			}
			continue
		}

		// Outbound response matching a pending host request.
		resp, perr := ParseRPCResponse(trimmed)
		if perr != nil {
			c.failAllPending(perr)
			return
		}
		if resp.ID == nil {
			c.failAllPending(fmt.Errorf("%w: missing response id", ErrInvalidFrame))
			return
		}
		c.mu.Lock()
		ch, ok := c.pending[*resp.ID]
		if ok {
			delete(c.pending, *resp.ID)
		}
		c.mu.Unlock()
		if ok {
			ch <- rpcCallResult{resp: resp}
		}
	}
}

func (c *RPCClient) writeInboundResponse(id int64, result any, rpcErr *RPCError) {
	resp := RPCResponse{
		JSONRPC: JSONRPCVersion,
		ID:      &id,
	}
	if rpcErr != nil {
		resp.Error = &RPCError{
			Code:    rpcErr.Code,
			Message: c.redact(rpcErr.Message),
			Data:    rpcErr.Data,
		}
	} else {
		raw, err := json.Marshal(result)
		if err != nil {
			resp.Error = &RPCError{Code: rpcErrInternal, Message: "marshal host response failed"}
		} else {
			resp.Result = raw
		}
	}
	frame, err := EncodeRPCFrame(resp)
	if err != nil {
		return
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	closed := c.closed
	stdin := c.stdin
	c.mu.Unlock()
	if closed || stdin == nil {
		return
	}
	_, _ = stdin.Write(frame)
}

func (c *RPCClient) failAllPending(err error) {
	c.mu.Lock()
	if c.closeErr == nil {
		c.closeErr = err
	}
	pending := c.pending
	c.pending = make(map[int64]chan rpcCallResult)
	c.mu.Unlock()

	for _, ch := range pending {
		select {
		case ch <- rpcCallResult{err: err}:
		default:
		}
	}
	_ = c.Close()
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

	ch := make(chan rpcCallResult, 1)
	c.mu.Lock()
	if c.closed || c.stdin == nil || c.stdout == nil {
		c.mu.Unlock()
		return nil, ErrClientClosed
	}
	c.pending[id] = ch
	c.ensureReaderLocked()
	stdin := c.stdin
	c.mu.Unlock()

	c.writeMu.Lock()
	werr := writeAllContext(ctx, stdin, frame)
	c.writeMu.Unlock()
	if werr != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		_ = c.Close()
		return nil, fmt.Errorf("write json-rpc request: %w", werr)
	}

	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("plugin rpc call timed out: %w", ctx.Err())
	case res := <-ch:
		if res.err != nil {
			return nil, res.err
		}
		if res.resp.Error != nil {
			return nil, &RPCError{
				Code:    res.resp.Error.Code,
				Message: c.redact(res.resp.Error.Message),
				Data:    res.resp.Error.Data,
			}
		}
		return res.resp.Result, nil
	}
}

// Notify sends a fire-and-forget JSON-RPC 2.0 notification (no ID) over stdin.
func (c *RPCClient) Notify(method string, params any) error {
	if strings.TrimSpace(method) == "" || hasControlChars(method) {
		return fmt.Errorf("%w: invalid method", ErrInvalidFrame)
	}
	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("marshal plugin rpc notification params: %w", err)
		}
		rawParams = b
	}
	frame, err := EncodeRPCFrame(RPCNotification{
		JSONRPC: JSONRPCVersion,
		Method:  method,
		Params:  rawParams,
	})
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	closed := c.closed
	stdin := c.stdin
	c.mu.Unlock()
	if closed || stdin == nil {
		return ErrClientClosed
	}
	_, err = stdin.Write(frame)
	return err
}

// Close closes the underlying stdin pipe and marks the client closed.
func (c *RPCClient) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	stdin := c.stdin
	pending := c.pending
	c.pending = make(map[int64]chan rpcCallResult)
	c.mu.Unlock()

	for _, ch := range pending {
		select {
		case ch <- rpcCallResult{err: ErrClientClosed}:
		default:
		}
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if stdin != nil {
		return stdin.Close()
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
