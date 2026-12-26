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

// CheckConfigDeprecations inspects raw config.json bytes without mutating disk and returns
// structured deprecation notices for any legacy v3 schema or obsolete fields.
func CheckConfigDeprecations(data []byte) ([]DeprecationNotice, error) {
	version, err := peekSchemaVersion(data)
	if err != nil {
		return nil, err
	}
	var notices []DeprecationNotice
	if version == 2 || version == 3 {
		notices = append(notices, ConfigV3DeprecationNotice())
	}
	if version >= 2 {
		var raw struct {
			Network struct {
				WebServer string `json:"webServer"`
			} `json:"network"`
		}
		if json.Unmarshal(data, &raw) == nil {
			if strings.TrimSpace(raw.Network.WebServer) != "" {
				notices = append(notices, LegacyWebServerFieldDeprecationNotice())
			}
		}
	}
	return notices, nil
}

// CheckWorkspaceDeprecations inspects raw .dev0.json bytes without mutating disk and returns
// structured deprecation notices for legacy v3 workspace manifests.
func CheckWorkspaceDeprecations(data []byte) ([]DeprecationNotice, error) {
	version, err := peekWorkspaceSchemaVersion(data)
	if err != nil {
		return nil, err
	}
	if version == WorkspaceSchemaVersionV2 || version == WorkspaceSchemaVersionV3 {
		return []DeprecationNotice{WorkspaceV3DeprecationNotice()}, nil
	}
	return nil, nil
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
