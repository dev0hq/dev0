package config

import (
	"encoding/json"
	"strings"
)

// DeprecationNotice describes a legacy schema or compatibility shim scheduled for removal in v4.0.0.
type DeprecationNotice struct {
	Code            string `json:"code"`
	Subject         string `json:"subject"`
	DeprecatedSince string `json:"deprecatedSince"`
	RemoveIn        string `json:"removeIn"`
	Message         string `json:"message"`
	MigrationHint   string `json:"migrationHint"`
}

// ConfigV2DeprecationNotice returns the structured v4.0.0 removal warning for config.json schemaVersion 2.
func ConfigV2DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "CONFIG_SCHEMA_V2_DEPRECATED",
		Subject:         "config.json (schemaVersion: 2)",
		DeprecatedSince: "v3.4.0",
		RemoveIn:        "v4.0.0",
		Message:         "config.json schemaVersion 2 auto-migration shim is deprecated and will be removed in v4.0.0.",
		MigrationHint:   "Launch dev0 v3.4.x once (or save settings) to auto-migrate config.json to schemaVersion 3 before upgrading to v4.0.0.",
	}
}

// WorkspaceV2DeprecationNotice returns the structured v4.0.0 removal warning for .dev0.json schemaVersion 2.
func WorkspaceV2DeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "WORKSPACE_SCHEMA_V2_DEPRECATED",
		Subject:         ".dev0.json (schemaVersion: 2)",
		DeprecatedSince: "v3.4.0",
		RemoveIn:        "v4.0.0",
		Message:         "Workspace manifest .dev0.json schemaVersion 2 auto-adapt shim is deprecated and will be removed in v4.0.0.",
		MigrationHint:   `Run "dev0 --cli workspace migrate <dir>" or click Migrate in Workspaces before upgrading to v4.0.0.`,
	}
}

// LegacyWebServerFieldDeprecationNotice returns the v4.0.0 consolidation notice for network.webServer.
func LegacyWebServerFieldDeprecationNotice() DeprecationNotice {
	return DeprecationNotice{
		Code:            "CONFIG_NETWORK_WEBSERVER_DEPRECATED",
		Subject:         "config.json network.webServer",
		DeprecatedSince: "v3.4.0",
		RemoveIn:        "v4.0.0",
		Message:         "network.webServer is superseded by proxy.engine and will be consolidated into proxy.engine in v4.0.0.",
		MigrationHint:   "Set proxy.engine in config.json (or save Settings -> Stack & Network) so proxy.engine is authoritative.",
	}
}

// CheckConfigDeprecations inspects raw config.json bytes without mutating disk and returns
// structured v4.0.0 deprecation notices for any legacy v2 schema or superseded fields.
func CheckConfigDeprecations(data []byte) ([]DeprecationNotice, error) {
	version, err := peekSchemaVersion(data)
	if err != nil {
		return nil, err
	}
	var notices []DeprecationNotice
	if version == 2 {
		notices = append(notices, ConfigV2DeprecationNotice())
	}
	if version == CurrentSchemaVersion {
		var raw struct {
			Network struct {
				WebServer string `json:"webServer"`
			} `json:"network"`
			Proxy struct {
				Engine string `json:"engine"`
			} `json:"proxy"`
		}
		if json.Unmarshal(data, &raw) == nil {
			ws := strings.ToLower(strings.TrimSpace(raw.Network.WebServer))
			pe := strings.ToLower(strings.TrimSpace(raw.Proxy.Engine))
			if ws != "" && pe != "" && ws != pe {
				notices = append(notices, LegacyWebServerFieldDeprecationNotice())
			}
		}
	}
	return notices, nil
}

// CheckWorkspaceDeprecations inspects raw .dev0.json bytes without mutating disk and returns
// structured v4.0.0 deprecation notices for legacy v2 workspace manifests.
func CheckWorkspaceDeprecations(data []byte) ([]DeprecationNotice, error) {
	version, err := peekWorkspaceSchemaVersion(data)
	if err != nil {
		return nil, err
	}
	if version == WorkspaceSchemaVersionV2 {
		return []DeprecationNotice{WorkspaceV2DeprecationNotice()}, nil
	}
	return nil, nil
}
