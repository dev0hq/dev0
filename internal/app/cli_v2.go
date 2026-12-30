package app

import (
	"encoding/json"
	"fmt"
	"strings"
)

// CLIVersion is the structured JSON envelope version emitted by --cli.
const CLIVersion = 6

// CLIEnvelope wraps every --cli JSON response in a uniform status contract.
type CLIEnvelope struct {
	OK      bool   `json:"ok"`
	Version int    `json:"version"`
	Command string `json:"command"`
	Data    any    `json:"data"`
	Error   string `json:"error,omitempty"`
}

// CLIVaultCommandName is the top-level `--cli vault` subcommand name.
const CLIVaultCommandName = "vault"

// CLIDaemonCommandName is the top-level `--cli daemon` subcommand name.
const CLIDaemonCommandName = "daemon"

// CLIPluginCommandName is the unified top-level `--cli plugin` subcommand name (also accepts `plugins`).
const CLIPluginCommandName = "plugin"

// ParseCLIArgs extracts the CLI subcommand, remaining arguments, and whether `--json` was requested.
// The legacy `--legacy-json` flag was retired in v9.0.0.
func ParseCLIArgs(args []string) (sub string, subArgs []string, jsonOutput bool) {
	filtered := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--json" {
			jsonOutput = true
			continue
		}
		filtered = append(filtered, arg)
	}
	if len(filtered) == 0 {
		return "", nil, jsonOutput
	}
	return filtered[0], filtered[1:], jsonOutput
}

// ShouldSuppressCLIEnvelope reports whether stdout JSON envelope output should be suppressed
// for interactive TTY commands (`attach` session and `top --watch`) unless `--json` is specified.
func ShouldSuppressCLIEnvelope(sub string, subArgs []string, jsonOutput, isTTY bool) bool {
	if !isTTY || jsonOutput {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(sub)) {
	case "top":
		for _, a := range subArgs {
			t := strings.ToLower(strings.TrimSpace(a))
			if t == "--watch" || t == "-w" {
				return true
			}
		}
		return false
	case "attach":
		for _, a := range subArgs {
			t := strings.ToLower(strings.TrimSpace(a))
			if t == "--list" || t == "-l" || t == "--create" || t == "--kill" {
				return false
			}
		}
		return len(subArgs) > 0
	default:
		return false
	}
}

// DispatchVaultCLI runs `dev0 --cli vault <seal|unseal|status>` against App's secret store.
func (a *App) DispatchVaultCLI(args []string) (any, error) {
	return a.runCLIVault(args)
}

// CLIDBCommandName is the top-level `--cli db` subcommand name.
const CLIDBCommandName = "db"

// CLIMailCommandName is the top-level `--cli mail` subcommand name.
const CLIMailCommandName = "mail"

// CLIAnalyticsCommandName is the top-level `--cli analytics` subcommand name.
const CLIAnalyticsCommandName = "analytics"

// CLISchemaCommandName is the top-level `--cli schema` subcommand name.
const CLISchemaCommandName = "schema"

// FormatCLIResponse formats a CLI command result using the v6 JSON envelope.
func FormatCLIResponse(command string, res any, err error) (stdout []byte, stderr string, exitCode int) {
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
