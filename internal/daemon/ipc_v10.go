package daemon

import (
	"context"
	"encoding/json"
	"errors"
)

// ValidateIPCv10Version reports whether v is a supported IPC wire version (v9 or v10; v8 retired).
func ValidateIPCv10Version(v int) bool {
	return v >= MinProtocolVersion && v <= ProtocolVersion
}

// IPCv10Status reports IPC Protocol v10 daemon capabilities and v11.0.0 runtime floor.
type IPCv10Status struct {
	ProtocolVersion           int      `json:"protocolVersion"`
	MinProtocolVersion        int      `json:"minProtocolVersion"`
	MandatoryStreamCredits    bool     `json:"mandatoryStreamCredits"`
	LegacyIPCv8Retired        bool     `json:"legacyIpcV8Retired"`
	LegacyMCPEventsRetired    bool     `json:"legacyMcpEventsRetired"`
	PluginProtocolMin         int      `json:"pluginProtocolMin"`
	PluginProtocolCurrent     int      `json:"pluginProtocolCurrent"`
	SchemaVersion             int      `json:"schemaVersion"`
	CLIVersion                int      `json:"cliVersion"`
	MCPStreamableHTTPVersions []string `json:"mcpStreamableHttpVersions"`
	Capabilities              []string `json:"capabilities"`
}

// IPCv10Deps wires IPC Protocol v10 extensions (DataPlane v3, WindowSync v3, MCP Hub v5).
//
// INTEGRATOR SEAM (cmd/dev0d/main.go): call RegisterIPCv10Handlers(srv, IPCv10Deps{...})
// alongside existing daemon handler registrations.
type IPCv10Deps struct {
	Hub       *WindowSyncHub
	Broker    *DBPoolBroker
	DataPlane *DataPlaneBroker
	MCP       MCPDaemonHandler
}

var ipcV10Capabilities = []string{
	"stream-credits",
	"dataplane-v3",
	"mcp-streamable-http",
	"plugin-v9-zero-trust",
	"cdc-streams",
	"h2c-proxy",
}

// IPCv10Capabilities returns a copy of the capability flags advertised by IPC Protocol v10.
func IPCv10Capabilities() []string {
	out := make([]string, len(ipcV10Capabilities))
	copy(out, ipcV10Capabilities)
	return out
}

// RegisterIPCv10Handlers registers IPC Protocol v10 metadata and capability handlers on srv.
func RegisterIPCv10Handlers(srv *Server, deps IPCv10Deps) error {
	if srv == nil {
		return errors.New("daemon server cannot be nil")
	}
	if err := srv.Register("ipc.v10.status", func(_ context.Context, _ json.RawMessage) (any, error) {
		return IPCv10Status{
			ProtocolVersion:           ProtocolVersion,
			MinProtocolVersion:        MinProtocolVersion,
			MandatoryStreamCredits:    true,
			LegacyIPCv8Retired:        true,
			LegacyMCPEventsRetired:    true,
			PluginProtocolMin:         7,
			PluginProtocolCurrent:     9,
			SchemaVersion:             10,
			CLIVersion:                6,
			MCPStreamableHTTPVersions: SupportedMCPProtocolVersions(),
			Capabilities:              IPCv10Capabilities(),
		}, nil
	}); err != nil {
		return err
	}
	if err := srv.Register("ipc.v10.capabilities", func(_ context.Context, _ json.RawMessage) (any, error) {
		return map[string]any{
			"protocolVersion":    ProtocolVersion,
			"minProtocolVersion": MinProtocolVersion,
			"capabilities":       IPCv10Capabilities(),
		}, nil
	}); err != nil {
		return err
	}
	if deps.MCP != nil {
		if err := srv.Register("mcp.hub.v5.status", func(_ context.Context, _ json.RawMessage) (any, error) {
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
