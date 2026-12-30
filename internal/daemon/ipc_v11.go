package daemon

import (
	"context"
	"encoding/json"
	"errors"
)

// ValidateIPCv11Version reports whether v is a supported IPC wire version (v10 or v11; v9 retired).
func ValidateIPCv11Version(v int) bool {
	return v >= MinProtocolVersion && v <= ProtocolVersion
}

// IPCv11Status reports IPC Protocol v11 daemon capabilities and v12.0.0 runtime floor.
type IPCv11Status struct {
	ProtocolVersion           int      `json:"protocolVersion"`
	MinProtocolVersion        int      `json:"minProtocolVersion"`
	MandatoryStreamCredits    bool     `json:"mandatoryStreamCredits"`
	LegacyIPCv9Retired        bool     `json:"legacyIpcV9Retired"`
	LegacyMCPEventsRetired    bool     `json:"legacyMcpEventsRetired"`
	PluginProtocolMin         int      `json:"pluginProtocolMin"`
	PluginProtocolCurrent     int      `json:"pluginProtocolCurrent"`
	SchemaVersion             int      `json:"schemaVersion"`
	CLIVersion                int      `json:"cliVersion"`
	MCPStreamableHTTPVersions []string `json:"mcpStreamableHttpVersions"`
	Capabilities              []string `json:"capabilities"`
}

// IPCv11Deps wires IPC Protocol v11 extensions (DataPlane v3, WindowSync v3, MCP Hub v5).
//
// Call RegisterIPCv11Handlers alongside RegisterIPCv10Handlers on the daemon server.
type IPCv11Deps struct {
	Hub       *WindowSyncHub
	Broker    *DBPoolBroker
	DataPlane *DataPlaneBroker
	MCP       MCPDaemonHandler
}

var ipcV11Capabilities = []string{
	"stream-credits",
	"dataplane-v3",
	"mcp-streamable-http",
	"plugin-v10-zero-trust",
	"cdc-streams",
	"h2c-proxy",
}

// IPCv11Capabilities returns a copy of the capability flags advertised by IPC Protocol v11.
func IPCv11Capabilities() []string {
	out := make([]string, len(ipcV11Capabilities))
	copy(out, ipcV11Capabilities)
	return out
}

// RegisterIPCv11Handlers registers IPC Protocol v11 metadata and capability handlers on srv.
// mcp.hub.v5.status is already registered by RegisterIPCv10Handlers and is intentionally not duplicated here.
func RegisterIPCv11Handlers(srv *Server, _ IPCv11Deps) error {
	if srv == nil {
		return errors.New("daemon server cannot be nil")
	}
	if err := srv.Register("ipc.v11.status", func(_ context.Context, _ json.RawMessage) (any, error) {
		return IPCv11Status{
			ProtocolVersion:           ProtocolVersion,
			MinProtocolVersion:        MinProtocolVersion,
			MandatoryStreamCredits:    true,
			LegacyIPCv9Retired:        true,
			LegacyMCPEventsRetired:    true,
			PluginProtocolMin:         8,
			PluginProtocolCurrent:     10,
			SchemaVersion:             11,
			CLIVersion:                6,
			MCPStreamableHTTPVersions: SupportedMCPProtocolVersions(),
			Capabilities:              IPCv11Capabilities(),
		}, nil
	}); err != nil {
		return err
	}
	if err := srv.Register("ipc.v11.capabilities", func(_ context.Context, _ json.RawMessage) (any, error) {
		return map[string]any{
			"protocolVersion":    ProtocolVersion,
			"minProtocolVersion": MinProtocolVersion,
			"capabilities":       IPCv11Capabilities(),
		}, nil
	}); err != nil {
		return err
	}
	return nil
}
