package daemon

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

const (
	// ProtocolVersion is the IPC Protocol v11 wire version (backward compatible with v10 via handshake; v9 retired).
	ProtocolVersion = 11
	// MaxFrameBytes is the hard upper bound (1 MiB) on a single encoded JSON frame payload.
	MaxFrameBytes = 1 << 20
	// DefaultDialTimeout bounds IPC client connection attempts so UI/CLI calls never stall.
	DefaultDialTimeout = 300 * time.Millisecond

	// FrameTypeRequest identifies a client-to-daemon RPC request frame.
	FrameTypeRequest = "request"
	// FrameTypeResponse identifies a daemon-to-client RPC response frame.
	FrameTypeResponse = "response"
	// FrameTypeEvent identifies a daemon-to-client asynchronous event frame.
	FrameTypeEvent = "event"
	// FrameTypeStream identifies a multiplexed stream data/EOF frame in IPC Protocol v4.
	FrameTypeStream = "stream"

	// Error codes carried in IPCError.Code.
	ErrCodeInvalidFrame   = "INVALID_FRAME"
	ErrCodeFrameTooLarge  = "FRAME_TOO_LARGE"
	ErrCodeBadVersion     = "BAD_VERSION"
	ErrCodeMethodNotFound = "METHOD_NOT_FOUND"
	ErrCodeInvalidParams  = "INVALID_PARAMS"
	ErrCodeInternal       = "INTERNAL_ERROR"
	ErrCodeShutdown       = "SHUTTING_DOWN"
	ErrCodeSlowClient     = "SLOW_CLIENT"

	maxFrameIDLen     = 128
	maxFrameMethodLen = 64
	maxFrameEventLen  = 128
)

var (
	// ErrFrameTooLarge is returned when an IPC frame exceeds MaxFrameBytes.
	ErrFrameTooLarge = errors.New("daemon ipc frame exceeds 1 MiB limit")
	// ErrInvalidFrame is returned when an IPC frame is malformed or fails validation.
	ErrInvalidFrame = errors.New("invalid daemon ipc frame")
	// ErrEndpointInvalid is returned when a daemon IPC endpoint path fails safety validation.
	ErrEndpointInvalid = errors.New("invalid daemon ipc endpoint")
	// ErrEndpointInUse is returned when another live daemon already owns the endpoint.
	ErrEndpointInUse = errors.New("daemon ipc endpoint already in use")
	// ErrUnauthorizedPeer is returned when the peer does not belong to the current OS user.
	ErrUnauthorizedPeer = errors.New("unauthorized daemon ipc peer")

	validMethodRe = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
	validEventRe  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)
)

// IPCError represents a structured RPC error returned over the IPC protocol.
type IPCError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *IPCError) Error() string {
	if e == nil {
		return ""
	}
	if e.Code == "" {
		return e.Message
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Frame is the single JSON envelope for IPC Protocol v4 requests, responses, events, and multiplexed streams.
type Frame struct {
	Version  int             `json:"v"`
	Type     string          `json:"type"`
	ID       string          `json:"id,omitempty"`
	StreamID string          `json:"streamId,omitempty"`
	Method   string          `json:"method,omitempty"`
	Event    string          `json:"event,omitempty"`
	Params   json.RawMessage `json:"params,omitempty"`
	Result   json.RawMessage `json:"result,omitempty"`
	Error    *IPCError       `json:"error,omitempty"`
	Seq      uint64          `json:"seq,omitempty"`
	EOF      bool            `json:"eof,omitempty"`
}

// NewRequest constructs a validated request Frame with ProtocolVersion set.
func NewRequest(id, method string, params any) (Frame, error) {
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return Frame{}, fmt.Errorf("marshal request params: %w", err)
		}
		raw = b
	}
	f := Frame{
		Version: ProtocolVersion,
		Type:    FrameTypeRequest,
		ID:      id,
		Method:  method,
		Params:  raw,
	}
	if err := f.Validate(); err != nil {
		return Frame{}, err
	}
	return f, nil
}

// NewResponse constructs a validated success response Frame.
func NewResponse(id string, result any) (Frame, error) {
	var raw json.RawMessage
	if result != nil {
		b, err := json.Marshal(result)
		if err != nil {
			return Frame{}, fmt.Errorf("marshal response result: %w", err)
		}
		raw = b
	}
	f := Frame{
		Version: ProtocolVersion,
		Type:    FrameTypeResponse,
		ID:      id,
		Result:  raw,
	}
	if err := f.Validate(); err != nil {
		return Frame{}, err
	}
	return f, nil
}

// NewErrorResponse constructs a validated error response Frame.
func NewErrorResponse(id, code, message string) Frame {
	return Frame{
		Version: ProtocolVersion,
		Type:    FrameTypeResponse,
		ID:      id,
		Error:   &IPCError{Code: code, Message: message},
	}
}

// NewEvent constructs a validated asynchronous event Frame.
func NewEvent(event string, seq uint64, payload any) (Frame, error) {
	var raw json.RawMessage
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return Frame{}, fmt.Errorf("marshal event payload: %w", err)
		}
		raw = b
	}
	f := Frame{
		Version: ProtocolVersion,
		Type:    FrameTypeEvent,
		Event:   event,
		Seq:     seq,
		Params:  raw,
	}
	if err := f.Validate(); err != nil {
		return Frame{}, err
	}
	return f, nil
}

// NewStreamChunk constructs a validated IPC Protocol v4 multiplexed stream chunk frame.
func NewStreamChunk(streamID string, seq uint64, payload any, eof bool) (Frame, error) {
	var raw json.RawMessage
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return Frame{}, fmt.Errorf("marshal stream payload: %w", err)
		}
		raw = b
	}
	f := Frame{
		Version:  ProtocolVersion,
		Type:     FrameTypeStream,
		StreamID: streamID,
		Seq:      seq,
		Params:   raw,
		EOF:      eof,
	}
	if err := f.Validate(); err != nil {
		return Frame{}, err
	}
	return f, nil
}

// Validate enforces strict IPC Protocol v10/v11 invariants on f.
func (f Frame) Validate() error {
	if !ValidateIPCv11Version(f.Version) {
		return fmt.Errorf("%w: unsupported protocol version %d (supported: %d..%d); upgrade via dev0 v11.x", ErrInvalidFrame, f.Version, MinProtocolVersion, ProtocolVersion)
	}
	switch f.Type {
	case FrameTypeRequest:
		if err := validateID(f.ID); err != nil {
			return err
		}
		if len(f.Method) == 0 || len(f.Method) > maxFrameMethodLen || !validMethodRe.MatchString(f.Method) {
			return fmt.Errorf("%w: invalid request method %q", ErrInvalidFrame, f.Method)
		}
		if f.Event != "" || f.StreamID != "" || f.EOF || f.Error != nil || len(f.Result) > 0 || f.Seq != 0 {
			return fmt.Errorf("%w: unexpected response/event/stream fields in request frame", ErrInvalidFrame)
		}
	case FrameTypeResponse:
		if err := validateID(f.ID); err != nil {
			return err
		}
		if f.Method != "" || f.Event != "" || f.StreamID != "" || f.EOF || len(f.Params) > 0 || f.Seq != 0 {
			return fmt.Errorf("%w: unexpected request/event/stream fields in response frame", ErrInvalidFrame)
		}
		if f.Error != nil && len(f.Result) > 0 {
			return fmt.Errorf("%w: response frame cannot contain both result and error", ErrInvalidFrame)
		}
		if f.Error != nil && strings.TrimSpace(f.Error.Code) == "" {
			return fmt.Errorf("%w: error response requires non-empty code", ErrInvalidFrame)
		}
	case FrameTypeEvent:
		if len(f.Event) == 0 || len(f.Event) > maxFrameEventLen || !validEventRe.MatchString(f.Event) {
			return fmt.Errorf("%w: invalid event name %q", ErrInvalidFrame, f.Event)
		}
		if f.ID != "" || f.StreamID != "" || f.EOF || f.Method != "" || f.Error != nil || len(f.Result) > 0 {
			return fmt.Errorf("%w: unexpected request/response/stream fields in event frame", ErrInvalidFrame)
		}
	case FrameTypeStream:
		if err := validateID(f.StreamID); err != nil {
			return err
		}
		if f.ID != "" || f.Method != "" || f.Event != "" || f.Error != nil || len(f.Result) > 0 {
			return fmt.Errorf("%w: unexpected request/response/event fields in stream frame", ErrInvalidFrame)
		}
	default:
		return fmt.Errorf("%w: unknown frame type %q", ErrInvalidFrame, f.Type)
	}
	return nil
}

func validateID(id string) error {
	if id == "" || len(id) > maxFrameIDLen {
		return fmt.Errorf("%w: frame id must be 1..%d bytes", ErrInvalidFrame, maxFrameIDLen)
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x21 || id[i] > 0x7e {
			return fmt.Errorf("%w: frame id contains invalid byte 0x%02x", ErrInvalidFrame, id[i])
		}
	}
	return nil
}

func hasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// EncodeFrame validates f, marshals it to JSON, checks the 1 MiB cap, and writes a
// 4-byte big-endian length prefix followed by the JSON payload.
func EncodeFrame(w io.Writer, f Frame) error {
	if w == nil {
		return fmt.Errorf("%w: nil writer", ErrInvalidFrame)
	}
	if err := f.Validate(); err != nil {
		return err
	}
	payload, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidFrame, err)
	}
	if len(payload) == 0 || len(payload) > MaxFrameBytes {
		return fmt.Errorf("%w: encoded size %d", ErrFrameTooLarge, len(payload))
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err = w.Write(payload)
	return err
}

// DecodeFrame reads one length-prefixed IPC Protocol v3 frame from r, enforcing
// the 1 MiB hard cap before allocating the payload buffer.
func DecodeFrame(r io.Reader) (Frame, error) {
	if r == nil {
		return Frame{}, fmt.Errorf("%w: nil reader", ErrInvalidFrame)
	}
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Frame{}, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 {
		return Frame{}, fmt.Errorf("%w: zero-length frame", ErrInvalidFrame)
	}
	if n > MaxFrameBytes {
		return Frame{}, fmt.Errorf("%w: declared size %d", ErrFrameTooLarge, n)
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return Frame{}, err
	}
	return DecodeFramePayload(payload)
}

// DecodeFramePayload strictly parses and validates a raw JSON frame payload.
func DecodeFramePayload(payload []byte) (Frame, error) {
	if len(payload) == 0 {
		return Frame{}, fmt.Errorf("%w: empty payload", ErrInvalidFrame)
	}
	if len(payload) > MaxFrameBytes {
		return Frame{}, fmt.Errorf("%w: payload size %d", ErrFrameTooLarge, len(payload))
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	var f Frame
	if err := dec.Decode(&f); err != nil {
		return Frame{}, fmt.Errorf("%w: %w", ErrInvalidFrame, err)
	}
	// Reject trailing JSON values or garbage bytes after the envelope.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return Frame{}, fmt.Errorf("%w: trailing data after frame object", ErrInvalidFrame)
	}
	if err := f.Validate(); err != nil {
		return Frame{}, err
	}
	return f, nil
}
