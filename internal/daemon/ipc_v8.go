package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

const (
	// DefaultStreamInitialCredits is the default per-stream flow-control credit window for IPC v8.
	DefaultStreamInitialCredits = 64
	maxStreamCredits            = 4096
)

// ErrStreamClosed is returned when acquiring or granting credits on a closed stream.
var ErrStreamClosed = errors.New("ipc stream closed")

// ValidateIPCv8Version reports whether v is a supported IPC wire version (v8 or v9; v7 retired).
func ValidateIPCv8Version(v int) bool {
	return v >= MinProtocolVersion && v <= ProtocolVersion
}

// NegotiateConnVersion enforces connection-level IPC v8 version negotiation.
// When current is 0, the incoming version is negotiated against MinProtocolVersion..ProtocolVersion
// and locked for the lifetime of the connection. Subsequent frames on the same connection must
// match the locked version (preventing mid-connection downgrades).
func NegotiateConnVersion(current, incoming int) (int, error) {
	if current == 0 {
		return NegotiateProtocolVersion(incoming)
	}
	if incoming == 0 {
		return current, nil
	}
	if incoming < MinProtocolVersion {
		return 0, fmt.Errorf("%w: client protocol version %d is retired (supported: %d..%d); upgrade via dev0 v10.x (IPC v%d or newer)", ErrInvalidFrame, incoming, MinProtocolVersion, ProtocolVersion, MinProtocolVersion)
	}
	if incoming != current {
		return 0, fmt.Errorf("%w: connection version mismatch (negotiated v%d, got v%d)", ErrInvalidFrame, current, incoming)
	}
	return current, nil
}

// StreamFlowController coordinates per-stream credit-based flow control for IPC v8 streams.
type StreamFlowController struct {
	mu      sync.Mutex
	cond    *sync.Cond
	credits int
	closed  bool
}

// NewStreamFlowController creates a credit controller initialized with initial credits.
// Non-positive initial values default to DefaultStreamInitialCredits.
func NewStreamFlowController(initial int) *StreamFlowController {
	if initial <= 0 {
		initial = DefaultStreamInitialCredits
	}
	if initial > maxStreamCredits {
		initial = maxStreamCredits
	}
	fc := &StreamFlowController{credits: initial}
	fc.cond = sync.NewCond(&fc.mu)
	return fc
}

// Available returns the current available credit count.
func (fc *StreamFlowController) Available() int {
	if fc == nil {
		return 0
	}
	fc.mu.Lock()
	n := fc.credits
	fc.mu.Unlock()
	return n
}

// Grant adds n credits (capped at maxStreamCredits) and wakes any blocked sender.
func (fc *StreamFlowController) Grant(n int) (int, error) {
	if fc == nil {
		return 0, ErrStreamClosed
	}
	if n <= 0 {
		return 0, errors.New("credits must be positive")
	}
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if fc.closed {
		return 0, ErrStreamClosed
	}
	fc.credits += n
	if fc.credits > maxStreamCredits {
		fc.credits = maxStreamCredits
	}
	avail := fc.credits
	fc.cond.Broadcast()
	return avail, nil
}

// Acquire consumes one send credit, blocking until a credit is granted, the stream closes,
// or ctx is cancelled.
func (fc *StreamFlowController) Acquire(ctx context.Context) error {
	if fc == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	stop := context.AfterFunc(ctx, func() {
		fc.mu.Lock()
		fc.cond.Broadcast()
		fc.mu.Unlock()
	})
	defer stop()

	fc.mu.Lock()
	defer fc.mu.Unlock()
	for fc.credits <= 0 && !fc.closed && ctx.Err() == nil {
		fc.cond.Wait()
	}
	if fc.closed {
		return ErrStreamClosed
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	fc.credits--
	return nil
}

// Close unblocks any waiters and prevents further sends/grants.
func (fc *StreamFlowController) Close() {
	if fc == nil {
		return
	}
	fc.mu.Lock()
	fc.closed = true
	fc.cond.Broadcast()
	fc.mu.Unlock()
}

// IPCv8Deps wires IPC Protocol v8 extensions (DBPoolBroker v3 shared data plane,
// WindowSyncHub v3, and MCP Hub v4).
//
// INTEGRATOR SEAM (config.v8): pass cfg.Daemon.OwnDataPlane into
// NewDataPlaneBroker(broker, ownDataPlane) when wiring IPCv8Deps.
type IPCv8Deps struct {
	Hub       *WindowSyncHub
	Broker    *DBPoolBroker
	DataPlane *DataPlaneBroker
	MCP       MCPDaemonHandler
}

// RegisterIPCv8Handlers registers IPC Protocol v8 RPC handlers on s.
// It keeps RegisterIPCv7Handlers separate so existing callers can compose cleanly;
// calling RegisterIPCv8Handlers registers DataPlane (DBPoolBroker v3) and v8 MCP session helpers.
func RegisterIPCv8Handlers(s *Server, deps IPCv8Deps) error {
	if s == nil {
		return errors.New("daemon server cannot be nil")
	}
	if deps.DataPlane != nil {
		if err := RegisterDBPoolBrokerV3Handlers(s, deps.DataPlane); err != nil {
			return err
		}
	}
	if deps.MCP != nil {
		if err := s.Register("mcp.hub.v4.status", func(_ context.Context, _ json.RawMessage) (any, error) {
			st := deps.MCP.Status()
			if s4, ok := deps.MCP.(MCPHubV4StatusProvider); ok {
				return s4.StatusV4(), nil
			}
			return MCPHubV4Status{
				MCPDaemonStatus: st,
				ProtocolVersion: MCPProtocolVersionV4,
			}, nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// MCPHubV4Status extends MCPDaemonStatus with Streamable HTTP 2025-03-26 session telemetry.
type MCPHubV4Status struct {
	MCPDaemonStatus
	ProtocolVersion string `json:"protocolVersion"`
	ActiveSessions  int    `json:"activeSessions"`
}

// MCPHubV4StatusProvider is optionally implemented by MCPHubV3 to expose v4 session counts.
type MCPHubV4StatusProvider interface {
	StatusV4() MCPHubV4Status
}

// isRetiredVersionError reports whether err describes an unsupported/retired IPC protocol version.
func isRetiredVersionError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "protocol version") || strings.Contains(msg, "version mismatch")
}
