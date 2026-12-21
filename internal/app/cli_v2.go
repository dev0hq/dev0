package app

import (
	"encoding/json"
	"fmt"
	"strings"
)

// CLIVersion is the structured JSON envelope version emitted by --cli.
const CLIVersion = 2

const legacyJSONDeprecationWarning = "deprecated: --legacy-json will be removed in v3.0.0; migrate to the v2 JSON envelope\n"

// CLIEnvelope wraps every --cli v2 JSON response in a uniform status contract.
type CLIEnvelope struct {
	OK      bool   `json:"ok"`
	Version int    `json:"version"`
	Command string `json:"command"`
	Data    any    `json:"data"`
	Error   string `json:"error,omitempty"`
}

// ParseCLIArgs extracts the CLI subcommand and remaining arguments while stripping
// --legacy-json from anywhere in args.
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

// FormatCLIResponse formats a CLI command result according to v2 envelope rules or
// legacy v1 raw JSON output.
func FormatCLIResponse(command string, res any, err error, legacyJSON bool) (stdout []byte, stderr string, exitCode int) {
	if legacyJSON {
		if err != nil {
			if strings.TrimSpace(command) == "" {
				return nil, legacyJSONDeprecationWarning + fmt.Sprintf("error: %v\n", err), 1
			}
			return nil, legacyJSONDeprecationWarning + fmt.Sprintf("%s error: %v\n", command, err), 1
		}
		data, mErr := json.MarshalIndent(res, "", "  ")
		if mErr != nil {
			if strings.TrimSpace(command) == "" {
				return nil, legacyJSONDeprecationWarning + fmt.Sprintf("error: %v\n", mErr), 1
			}
			return nil, legacyJSONDeprecationWarning + fmt.Sprintf("%s error: %v\n", command, mErr), 1
		}
		return append(data, '\n'), legacyJSONDeprecationWarning, 0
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
