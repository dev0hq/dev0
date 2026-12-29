package daemon

import (
	"context"
	"encoding/json"
	"errors"
)

// ValidateIPCv9Version reports whether v is a supported IPC wire version (v8 or v9; v7 retired).
func ValidateIPCv9Version(v int) bool {
	return v >= MinProtocolVersion && v <= ProtocolVersion
}

// IPCv9Status reports IPC Protocol v9 daemon capabilities and v10.0.0 runtime defaults.
type IPCv9Status struct {
	ProtocolVersion           int      `json:"protocolVersion"`
	MinProtocolVersion        int      `json:"minProtocolVersion"`
	MandatoryStreamCredits    bool     `json:"mandatoryStreamCredits"`
	LegacyMCPEventsRetired    bool     `json:"legacyMcpEventsRetired"`
	MCPStreamableHTTPVersions []string `json:"mcpStreamableHttpVersions"`
}

// IPCv9Deps wires IPC Protocol v9 extensions (DataPlane, MCP Hub v5 Streamable HTTP status).
type IPCv9Deps struct {
	Hub       *WindowSyncHub
	Broker    *DBPoolBroker
	DataPlane *DataPlaneBroker
	MCP       MCPDaemonHandler
}

// MCPHubV5Status extends MCPHubV4Status with unified Streamable HTTP 2025-06-18 / 2025-03-26 details.
type MCPHubV5Status struct {
	MCPHubV4Status
	SupportedProtocolVersions []string `json:"supportedProtocolVersions"`
	LegacyEventsRetired       bool     `json:"legacyEventsRetired"`
}

// RegisterIPCv9Handlers registers IPC Protocol v9 metadata and status handlers on s.
func RegisterIPCv9Handlers(s *Server, deps IPCv9Deps) error {
	if s == nil {
		return errors.New("daemon server cannot be nil")
	}
	if err := s.Register("ipc.v9.status", func(_ context.Context, _ json.RawMessage) (any, error) {
		return IPCv9Status{
			ProtocolVersion:           ProtocolVersion,
			MinProtocolVersion:        MinProtocolVersion,
			MandatoryStreamCredits:    true,
			LegacyMCPEventsRetired:    true,
			MCPStreamableHTTPVersions: SupportedMCPProtocolVersions(),
		}, nil
	}); err != nil {
		return err
	}
	if deps.MCP != nil {
		if err := s.Register("mcp.hub.v5.status", func(_ context.Context, _ json.RawMessage) (any, error) {
			var v4 MCPHubV4Status
			if s4, ok := deps.MCP.(MCPHubV4StatusProvider); ok {
				v4 = s4.StatusV4()
			} else {
				v4 = MCPHubV4Status{
					MCPDaemonStatus: deps.MCP.Status(),
					ProtocolVersion: MCPProtocolVersionV5,
				}
			}
			return MCPHubV5Status{
				MCPHubV4Status:            v4,
				SupportedProtocolVersions: SupportedMCPProtocolVersions(),
				LegacyEventsRetired:       true,
			}, nil
		}); err != nil {
			return err
		}
	}
	return nil
}
