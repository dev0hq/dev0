package config

import (
	"encoding/json"
	"strings"
)

// DeprecationNotice describes a legacy schema or compatibility shim scheduled for future removal.
type DeprecationNotice struct {
	Code            string `json:"code"`
	Subject         string `json:"subject"`
	DeprecatedSince string `json:"deprecatedSince"`
	RemoveIn        string `json:"removeIn"`
	Message         string `json:"message"`
	MigrationHint   string `json:"migrationHint"`
}

// ConfigV3DeprecationNotice returns the structured removal notice for config.json schemaVersion 3 (removed in v8.0.0).
func ConfigV3DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "CONFIG_SCHEMA_V3_DEPRECATED",
		Subject:         "config.json (schemaVersion: 3)",
		DeprecatedSince: "v4.0.0",
		RemoveIn:        "v8.0.0",
		Message:         "config.json schemaVersion 3 direct auto-migration shim was removed in v8.0.0.",
		MigrationHint:   "Upgrade via dev0 v7.x once (or save settings) to auto-migrate config.json to schemaVersion 6+ before upgrading to v8.0.0.",
	}
}

// WorkspaceV3DeprecationNotice returns the structured removal notice for .dev0.json schemaVersion 3 (removed in v8.0.0).
func WorkspaceV3DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "WORKSPACE_SCHEMA_V3_DEPRECATED",
		Subject:         ".dev0.json (schemaVersion: 3)",
		DeprecatedSince: "v4.0.0",
		RemoveIn:        "v8.0.0",
		Message:         "Workspace manifest .dev0.json schemaVersion 3 auto-adapt shim was removed in v8.0.0.",
		MigrationHint:   `Run "dev0 --cli workspace migrate <dir>" in v7.x to upgrade to schemaVersion 6+ before upgrading to v8.0.0.`,
	}
}

// LockfileV1DeprecationNotice returns the structured removal notice for legacy .dev0.lock version 1 (removed in v8.0.0).
func LockfileV1DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "LOCKFILE_V1_DEPRECATED",
		Subject:         ".dev0.lock (version: 1)",
		DeprecatedSince: "v5.0.0",
		RemoveIn:        "v8.0.0",
		Message:         "Legacy .dev0.lock format version 1 read compatibility shim was removed in v8.0.0.",
		MigrationHint:   `Run "dev0 --cli workspace lock <dir>" to regenerate a path-free cross-OS .dev0.lock version 2.`,
	}
}

// LegacyWebServerFieldDeprecationNotice returns the consolidation notice for network.webServer (removed in v8.0.0).
func LegacyWebServerFieldDeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "CONFIG_NETWORK_WEBSERVER_DEPRECATED",
		Subject:         "config.json network.webServer",
		DeprecatedSince: "v3.4.0",
		RemoveIn:        "v8.0.0",
		Message:         "network.webServer was consolidated into proxy.engine and its legacy read-promotion shim was removed in v8.0.0.",
		MigrationHint:   "Set proxy.engine in config.json (or save Settings -> Stack & Network) and remove network.webServer.",
	}
}

// ConfigV4DeprecationNotice returns the forward v9.0.0 removal notice for config.json schemaVersion 4.
func ConfigV4DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "CONFIG_SCHEMA_V4_DEPRECATED",
		Subject:         "config.json (schemaVersion: 4)",
		DeprecatedSince: "v8.0.0",
		RemoveIn:        "v9.0.0",
		Message:         "config.json schemaVersion 4 direct auto-migration shim is scheduled for removal in v9.0.0.",
		MigrationHint:   "Open Settings and save (or upgrade via dev0 v8.x once) to auto-migrate config.json to schemaVersion 7+ before upgrading to v9.0.0.",
	}
}

// WorkspaceV4DeprecationNotice returns the forward v9.0.0 removal notice for .dev0.json schemaVersion 4.
func WorkspaceV4DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "WORKSPACE_SCHEMA_V4_DEPRECATED",
		Subject:         ".dev0.json (schemaVersion: 4)",
		DeprecatedSince: "v8.0.0",
		RemoveIn:        "v9.0.0",
		Message:         "Workspace manifest .dev0.json schemaVersion 4 auto-adapt shim is scheduled for removal in v9.0.0.",
		MigrationHint:   `Run "dev0 --cli workspace migrate <dir>" in v8.x to upgrade to schemaVersion 7+ before upgrading to v9.0.0.`,
	}
}

// LegacyMCPEnabledMirrorDeprecationNotice returns the forward v9.0.0 removal notice for flat top-level mcpEnabled.
func LegacyMCPEnabledMirrorDeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "CONFIG_FLAT_MCP_ENABLED_DEPRECATED",
		Subject:         "config.json mcpEnabled",
		DeprecatedSince: "v8.0.0",
		RemoveIn:        "v9.0.0",
		Message:         "Flat top-level mcpEnabled mirror is scheduled for removal in v9.0.0 in favor of mcp.enabled.",
		MigrationHint:   "Use mcp.enabled in config.json (or re-save Settings -> AI & MCP) and remove the top-level mcpEnabled key.",
	}
}

// LegacyWebServerMirrorDeprecationNotice returns the forward v9.0.0 removal notice for flat top-level webServer.
func LegacyWebServerMirrorDeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "CONFIG_FLAT_WEBSERVER_DEPRECATED",
		Subject:         "config.json webServer",
		DeprecatedSince: "v8.0.0",
		RemoveIn:        "v9.0.0",
		Message:         "Flat top-level webServer mirror is scheduled for removal in v9.0.0 in favor of proxy.engine.",
		MigrationHint:   "Set proxy.engine in config.json (or re-save Settings -> Stack & Network) and remove the top-level webServer key.",
	}
}

// DaemonIPCv6DeprecationNotice returns the forward v9.0.0 removal notice for dev0d IPC Protocol v6.
func DaemonIPCv6DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "DAEMON_IPC_V6_DEPRECATED",
		Subject:         "dev0d IPC Protocol v6",
		DeprecatedSince: "v8.0.0",
		RemoveIn:        "v9.0.0",
		Message:         "dev0d IPC Protocol v6 compatibility is scheduled for removal in v9.0.0 (MinProtocolVersion becomes 7).",
		MigrationHint:   "Restart dev0d from the matching v8.x/v9.0 binary so client and daemon negotiate IPC Protocol v7+.",
	}
}

// PluginProtocolV4DeprecationNotice returns the forward v9.0.0 removal notice for Plugin Protocol v4.
func PluginProtocolV4DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "PLUGIN_PROTOCOL_V4_DEPRECATED",
		Subject:         "Plugin Protocol v4",
		DeprecatedSince: "v8.0.0",
		RemoveIn:        "v9.0.0",
		Message:         "Tier B Plugin Protocol v4 negotiation fallback is scheduled for removal in v9.0.0.",
		MigrationHint:   "Upgrade or update plugins in plugins.d to declare protocolVersion 5 or 6 (v7 in v9.0.0).",
	}
}

// CLILegacyJSONDeprecationNotice returns the forward v9.0.0 removal notice for the --legacy-json CLI flag stub.
func CLILegacyJSONDeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "CLI_LEGACY_JSON_DEPRECATED",
		Subject:         "--legacy-json CLI flag",
		DeprecatedSince: "v3.0.0",
		RemoveIn:        "v9.0.0",
		Message:         "The --legacy-json compatibility flag and rejection stub are scheduled for removal in v9.0.0.",
		MigrationHint:   "Remove --legacy-json from scripts and consume the standard JSON envelope output.",
	}
}

// TrustSSHHostKeyDeprecationNotice returns the forward v9.0.0 removal notice for legacy SSHAPI.TrustSSHHostKey.
func TrustSSHHostKeyDeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "SSH_TRUST_HOST_KEY_DEPRECATED",
		Subject:         "SSHAPI.TrustSSHHostKey",
		DeprecatedSince: "v8.4.0",
		RemoveIn:        "v9.0.0",
		Message:         "Legacy TrustSSHHostKey/TrustKnownHostsLine APIs are scheduled for removal in v9.0.0.",
		MigrationHint:   "Use challenge-based TOFU host-key verification flows instead of raw authorized known_hosts line trust.",
	}
}

// DEV0ENC1WriteDeprecationNotice returns the forward v9.0.0 removal notice for DEV0ENC1 encrypted backup writes.
func DEV0ENC1WriteDeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "DB_BACKUP_DEV0ENC1_WRITE_DEPRECATED",
		Subject:         "DEV0ENC1 backup write paths",
		DeprecatedSince: "v8.2.0",
		RemoveIn:        "v9.0.0",
		Message:         "DEV0ENC1 encrypted backup write paths are scheduled for removal in v9.0.0 (DEV0ENC1 restore remains supported).",
		MigrationHint:   "Use streaming DEV0ENC2 encrypted backups for all new archives and schedules.",
	}
}

// V9DeprecationNotices returns the complete catalog of forward v9.0.0 retirements.
func V9DeprecationNotices() []DeprecationNotice {
	return []DeprecationNotice{
		ConfigV4DeprecationNotice(),
		WorkspaceV4DeprecationNotice(),
		LegacyMCPEnabledMirrorDeprecationNotice(),
		LegacyWebServerMirrorDeprecationNotice(),
		DaemonIPCv6DeprecationNotice(),
		PluginProtocolV4DeprecationNotice(),
		CLILegacyJSONDeprecationNotice(),
		TrustSSHHostKeyDeprecationNotice(),
		DEV0ENC1WriteDeprecationNotice(),
	}
}

// ConfigV5DeprecationNotice returns the v10.0.0 removal notice for config.json schemaVersion 5.
func ConfigV5DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "CONFIG_SCHEMA_V5_DEPRECATED",
		Subject:         "config.json (schemaVersion: 5)",
		DeprecatedSince: "v9.4.0",
		RemoveIn:        "v10.0.0",
		Message:         "config.json schemaVersion 5 direct auto-migration shim was removed in v10.0.0.",
		MigrationHint:   "Open Settings and save (or upgrade via dev0 v9.x once) to auto-migrate config.json to schemaVersion 8+ before upgrading to v10.0.0.",
	}
}

// WorkspaceV5DeprecationNotice returns the v10.0.0 removal notice for .dev0.json schemaVersion 5.
func WorkspaceV5DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "WORKSPACE_SCHEMA_V5_DEPRECATED",
		Subject:         ".dev0.json (schemaVersion: 5)",
		DeprecatedSince: "v9.4.0",
		RemoveIn:        "v10.0.0",
		Message:         "Workspace manifest .dev0.json schemaVersion 5 auto-adapt shim was removed in v10.0.0.",
		MigrationHint:   `Run "dev0 --cli workspace migrate <dir>" in v9.x to upgrade to schemaVersion 8+ before upgrading to v10.0.0.`,
	}
}

// DaemonIPCv7DeprecationNotice returns the v10.0.0 removal notice for dev0d IPC Protocol v7.
func DaemonIPCv7DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "DAEMON_IPC_V7_DEPRECATED",
		Subject:         "dev0d IPC Protocol v7",
		DeprecatedSince: "v9.4.0",
		RemoveIn:        "v10.0.0",
		Message:         "dev0d IPC Protocol v7 compatibility was removed in v10.0.0 (MinProtocolVersion is 8).",
		MigrationHint:   "Restart dev0d from the matching v9.x/v10.0 binary so client and daemon negotiate IPC Protocol v8+ (v9 default).",
	}
}

// PluginProtocolV5DeprecationNotice returns the forward v10.0.0 removal notice for Plugin Protocol v5.
func PluginProtocolV5DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "PLUGIN_PROTOCOL_V5_DEPRECATED",
		Subject:         "Plugin Protocol v5",
		DeprecatedSince: "v9.4.0",
		RemoveIn:        "v10.0.0",
		Message:         "Tier B Plugin Protocol v5 negotiation fallback is scheduled for removal in v10.0.0 (MinPluginProtocolVersion becomes 6).",
		MigrationHint:   "Upgrade or update plugins in plugins.d to declare protocolVersion 6 or 7 (v8 in v10.0.0).",
	}
}

// UnpinnedPluginRegistryDeprecationNotice returns the forward v10.0.0 removal notice for unpinned/self-signed plugin registries.
func UnpinnedPluginRegistryDeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "PLUGIN_UNPINNED_REGISTRY_DEPRECATED",
		Subject:         "Unpinned plugin registries",
		DeprecatedSince: "v9.4.0",
		RemoveIn:        "v10.0.0",
		Message:         "Unpinned or self-signed plugin registry indexes are scheduled for removal in v10.0.0.",
		MigrationHint:   "Pin an Ed25519 registry public key (or accept a TOFU pin) before upgrading to v10.0.0.",
	}
}

// LegacyMCPEventsSSEDeprecationNotice returns the v10.0.0 removal notice for legacy /mcp/events SSE transport.
func LegacyMCPEventsSSEDeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "MCP_LEGACY_EVENTS_SSE_DEPRECATED",
		Subject:         "Legacy /mcp/events SSE endpoint",
		DeprecatedSince: "v9.4.0",
		RemoveIn:        "v10.0.0",
		Message:         "Legacy /mcp/events SSE transport was removed in v10.0.0 in favor of unified Streamable HTTP.",
		MigrationHint:   "Configure MCP clients to use the unified Streamable HTTP endpoint (/mcp) with Last-Event-ID support.",
	}
}

// V10DeprecationNotices returns the complete catalog of forward v10.0.0 retirements.
func V10DeprecationNotices() []DeprecationNotice {
	return []DeprecationNotice{
		ConfigV5DeprecationNotice(),
		WorkspaceV5DeprecationNotice(),
		DaemonIPCv7DeprecationNotice(),
		PluginProtocolV5DeprecationNotice(),
		UnpinnedPluginRegistryDeprecationNotice(),
		LegacyMCPEventsSSEDeprecationNotice(),
	}
}

// ConfigV7DeprecationNotice returns the v12.0.0 removal notice for config.json schemaVersion 7.
func ConfigV7DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "CONFIG_SCHEMA_V7_DEPRECATED",
		Subject:         "config.json (schemaVersion: 7)",
		DeprecatedSince: "v11.0.0",
		RemoveIn:        "v12.0.0",
		Message:         "config.json schemaVersion 7 direct auto-migration shim was removed in v12.0.0.",
		MigrationHint:   "Open Settings and save (or upgrade via dev0 v11.x once) to auto-migrate config.json to schemaVersion 10+ before upgrading to v12.0.0.",
	}
}

// WorkspaceV7DeprecationNotice returns the v12.0.0 removal notice for .dev0.json schemaVersion 7.
func WorkspaceV7DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "WORKSPACE_SCHEMA_V7_DEPRECATED",
		Subject:         ".dev0.json (schemaVersion: 7)",
		DeprecatedSince: "v11.0.0",
		RemoveIn:        "v12.0.0",
		Message:         "Workspace manifest .dev0.json schemaVersion 7 auto-adapt shim was removed in v12.0.0.",
		MigrationHint:   `Run "dev0 --cli workspace migrate <dir>" in v11.x to upgrade to schemaVersion 10+ before upgrading to v12.0.0.`,
	}
}

// DaemonIPCv9DeprecationNotice returns the v12.0.0 removal notice for dev0d IPC Protocol v9.
func DaemonIPCv9DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "DAEMON_IPC_V9_DEPRECATED",
		Subject:         "dev0d IPC Protocol v9",
		DeprecatedSince: "v11.0.0",
		RemoveIn:        "v12.0.0",
		Message:         "dev0d IPC Protocol v9 compatibility was removed in v12.0.0 (MinProtocolVersion is 10).",
		MigrationHint:   "Restart dev0d from the matching v11.x/v12.0 binary so client and daemon negotiate IPC Protocol v10+ (v11 default).",
	}
}

// PluginProtocolV7DeprecationNotice returns the v12.0.0 removal notice for Plugin Protocol v7.
func PluginProtocolV7DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "PLUGIN_PROTOCOL_V7_DEPRECATED",
		Subject:         "Plugin Protocol v7",
		DeprecatedSince: "v11.0.0",
		RemoveIn:        "v12.0.0",
		Message:         "Tier B Plugin Protocol v7 negotiation fallback was removed in v12.0.0 (MinPluginProtocolVersion is 8).",
		MigrationHint:   "Upgrade or update plugins in plugins.d to declare protocolVersion 8, 9, or 10.",
	}
}

// V12DeprecationNotices returns the complete catalog of v12.0.0 retirements.
func V12DeprecationNotices() []DeprecationNotice {
	return []DeprecationNotice{
		ConfigV7DeprecationNotice(),
		WorkspaceV7DeprecationNotice(),
		DaemonIPCv9DeprecationNotice(),
		PluginProtocolV7DeprecationNotice(),
	}
}

// CheckConfigDeprecations inspects raw config.json bytes without mutating disk and returns
// structured deprecation notices for legacy schemas or obsolete flat mirror fields.
func CheckConfigDeprecations(data []byte) ([]DeprecationNotice, error) {
	version, err := peekSchemaVersion(data)
	if err != nil {
		return nil, err
	}
	var notices []DeprecationNotice
	switch version {
	case 2, 3:
		notices = append(notices, ConfigV3DeprecationNotice())
	case 4:
		notices = append(notices, ConfigV4DeprecationNotice())
	case 5:
		notices = append(notices, ConfigV5DeprecationNotice())
	case 6, 7:
		notices = append(notices, ConfigV7DeprecationNotice())
	}
	if version >= 2 {
		var raw map[string]json.RawMessage
		if json.Unmarshal(data, &raw) == nil {
			if _, hasFlatMCP := raw["mcpEnabled"]; hasFlatMCP {
				notices = append(notices, LegacyMCPEnabledMirrorDeprecationNotice())
			}
			if rawWS, hasFlatWS := raw["webServer"]; hasFlatWS {
				var ws string
				if json.Unmarshal(rawWS, &ws) == nil && strings.TrimSpace(ws) != "" {
					notices = append(notices, LegacyWebServerMirrorDeprecationNotice())
				}
			}
			if rawNet, hasNet := raw["network"]; hasNet {
				var netObj struct {
					WebServer string `json:"webServer"`
				}
				if json.Unmarshal(rawNet, &netObj) == nil && strings.TrimSpace(netObj.WebServer) != "" {
					notices = append(notices, LegacyWebServerFieldDeprecationNotice())
				}
			}
		}
	}
	return notices, nil
}

// CheckWorkspaceDeprecations inspects raw .dev0.json bytes without mutating disk and returns
// structured deprecation notices for legacy v3-v7 workspace manifests.
func CheckWorkspaceDeprecations(data []byte) ([]DeprecationNotice, error) {
	version, err := peekWorkspaceSchemaVersion(data)
	if err != nil {
		return nil, err
	}
	switch version {
	case WorkspaceSchemaVersionV2, WorkspaceSchemaVersionV3:
		return []DeprecationNotice{WorkspaceV3DeprecationNotice()}, nil
	case 4:
		return []DeprecationNotice{WorkspaceV4DeprecationNotice()}, nil
	case WorkspaceSchemaVersionV5:
		return []DeprecationNotice{WorkspaceV5DeprecationNotice()}, nil
	case WorkspaceSchemaVersionV6, WorkspaceSchemaVersionV7:
		return []DeprecationNotice{WorkspaceV7DeprecationNotice()}, nil
	default:
		return nil, nil
	}
}

// CheckLockfileDeprecations inspects raw .dev0.lock bytes without mutating disk and returns
// structured deprecation notices for legacy version 1 lockfiles scheduled for v8.0.0 removal.
func CheckLockfileDeprecations(data []byte) ([]DeprecationNotice, error) {
	var raw struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	if raw.Version == 1 {
		return []DeprecationNotice{LockfileV1DeprecationNotice()}, nil
	}
	return nil, nil
}
