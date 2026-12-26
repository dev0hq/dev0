package app

import (
	"encoding/json"
	"fmt"
)

// CLIVersion is the structured JSON envelope version emitted by --cli.
const CLIVersion = 3

const legacyJSONRemovedError = "--legacy-json was removed in v3.0.0; use the JSON envelope output"

// CLIEnvelope wraps every --cli JSON response in a uniform status contract.
type CLIEnvelope struct {
	OK      bool   `json:"ok"`
	Version int    `json:"version"`
	Command string `json:"command"`
	Data    any    `json:"data"`
	Error   string `json:"error,omitempty"`
}

// ParseCLIArgs extracts the CLI subcommand and remaining arguments while detecting
// removed --legacy-json flags from anywhere in args.
func ParseCLIArgs(args []string) (sub string, subArgs []string, legacyJSON bool) {
	filtered := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--legacy-json" {
			legacyJSON = true
			continue
		}
		filtered = append(filtered, arg)
	}
	if len(filtered) == 0 {
		return "", nil, legacyJSON
	}
	return filtered[0], filtered[1:], legacyJSON
}

// CLIVaultCommandName is the top-level `--cli vault` subcommand name.
const CLIVaultCommandName = "vault"

// CLIDaemonCommandName is the top-level `--cli daemon` subcommand name.
const CLIDaemonCommandName = "daemon"

// CLIPluginCommandName is the top-level `--cli plugin` subcommand name.
const CLIPluginCommandName = "plugin"

// DispatchVaultCLI runs `dev0 --cli vault <seal|unseal|status>` against App's secret store.
func (a *App) DispatchVaultCLI(args []string) (any, error) {
	return a.runCLIVault(args)
}

// FormatCLIResponse formats a CLI command result using the v3 JSON envelope.
// Passing legacyJSON=true returns a structured error envelope and stderr message.
func FormatCLIResponse(command string, res any, err error, legacyJSON bool) (stdout []byte, stderr string, exitCode int) {
	if legacyJSON {
		env := CLIEnvelope{
			OK:      false,
			Version: CLIVersion,
			Command: command,
			Error:   legacyJSONRemovedError,
		}
		data, _ := json.MarshalIndent(env, "", "  ")
		return append(data, '\n'), legacyJSONRemovedError + "\n", 1
	}

	env := CLIEnvelope{
		OK:      err == nil,
		Version: CLIVersion,
		Command: command,
		Data:    res,
	}
	if err != nil {
		env.Error = err.Error()
		exitCode = 1
	}
	data, mErr := json.MarshalIndent(env, "", "  ")
	if mErr != nil {
		fallback := CLIEnvelope{
			OK:      false,
			Version: CLIVersion,
			Command: command,
			Error:   fmt.Sprintf("marshal cli response: %v", mErr),
		}
		data, _ = json.MarshalIndent(fallback, "", "  ")
		return append(data, '\n'), "", 1
	}
	return append(data, '\n'), "", exitCode
}
