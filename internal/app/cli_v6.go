package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/plugins"
)

// CLIVersionV6 is the structured JSON envelope version introduced for v11.0.0 CLI commands.
//
// INTEGRATOR SEAM (internal/app/cli_v2.go, internal/app/app.go): bump CLIVersion to CLIVersionV6
// and wire DispatchCLIV6 subcommands when cutting the coordinated v11.0.0 CLI switchover.
const CLIVersionV6 = 6

const maxCLIRegistryBytes = 4 << 20 // 4 MiB

// FormatCLIV6Response formats a CLI v6 command result using the v6 JSON envelope.
func FormatCLIV6Response(command string, res any, err error) (stdout []byte, stderr string, exitCode int) {
	env := CLIEnvelope{
		OK:      err == nil,
		Version: CLIVersionV6,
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
			Version: CLIVersionV6,
			Command: command,
			Error:   fmt.Sprintf("marshal cli v6 response: %v", mErr),
		}
		data, _ = json.MarshalIndent(fallback, "", "  ")
		return append(data, '\n'), "", 1
	}
	return append(data, '\n'), "", exitCode
}

// CLIV6ProtocolFloor summarizes the active v11.0.0 protocol and schema floor versions.
type CLIV6ProtocolFloor struct {
	CLIVersion            int `json:"cliVersion"`
	IPCProtocolVersion    int `json:"ipcProtocolVersion"`
	IPCMinProtocolVersion int `json:"ipcMinProtocolVersion"`
	PluginProtocolVersion int `json:"pluginProtocolVersion"`
	PluginMinProtocol     int `json:"pluginMinProtocolVersion"`
	ConfigSchemaVersion   int `json:"configSchemaVersion"`
	WorkspaceSchemaMin    int `json:"workspaceSchemaMin"`
}

// RunCLIV6Command handles v11.0.0 CLI v6 helpers without mutating existing CLI v5 dispatch.
func (a *App) RunCLIV6Command(sub string, args []string) (any, bool, error) {
	switch strings.ToLower(strings.TrimSpace(sub)) {
	case "protocol-floor":
		return CLIV6ProtocolFloor{
			CLIVersion:            CLIVersionV6,
			IPCProtocolVersion:    daemon.ProtocolVersion,
			IPCMinProtocolVersion: daemon.MinProtocolVersion,
			PluginProtocolVersion: plugins.PluginProtocolVersion,
			PluginMinProtocol:     plugins.MinPluginProtocolVersion,
			ConfigSchemaVersion:   config.CurrentSchemaVersion,
			WorkspaceSchemaMin:    config.WorkspaceSchemaVersionMin,
		}, true, nil
	case "schema-validate":
		res, err := a.runCLIV6SchemaValidate(args)
		return res, true, err
	case "plugin-verify-sig":
		res, err := a.runCLIV6PluginVerifySig(args)
		return res, true, err
	default:
		return nil, false, nil
	}
}

func (a *App) runCLIV6SchemaValidate(args []string) (any, error) {
	var filePath string
	kind := "auto"
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		switch {
		case arg == "--path" && i+1 < len(args):
			i++
			filePath = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--path="):
			filePath = strings.TrimSpace(strings.TrimPrefix(arg, "--path="))
		case arg == "--kind" && i+1 < len(args):
			i++
			kind = strings.ToLower(strings.TrimSpace(args[i]))
		case strings.HasPrefix(arg, "--kind="):
			kind = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(arg, "--kind=")))
		case !strings.HasPrefix(arg, "-") && filePath == "":
			filePath = arg
		default:
			return nil, fmt.Errorf("unknown schema-validate flag %q", arg)
		}
	}
	if filePath == "" {
		return nil, fmt.Errorf("usage: dev0 --cli schema-validate --path <config.json|.dev0.json> [--kind auto|config|workspace]")
	}
	clean := filepath.Clean(filePath)
	if kind == "auto" {
		if strings.EqualFold(filepath.Base(clean), config.WorkspaceManifestFilename) {
			kind = "workspace"
		} else {
			kind = "config"
		}
	}
	switch kind {
	case "config":
		baseDir := filepath.Dir(clean)
		p, err := config.ResolvePaths(baseDir)
		if err != nil {
			return nil, err
		}
		p.ConfigFile = clean
		return config.ValidateFile(p)
	case "workspace":
		raw, err := readCLIRegularFileCapped(clean, maxCLISchemaFileBytes)
		if err != nil {
			return nil, err
		}
		m, needsMig, err := config.ParseWorkspaceManifestV10(raw)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"path":          clean,
			"valid":         true,
			"schemaVersion": m.SchemaVersion,
			"needsMigrate":  needsMig,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported --kind %q (use auto, config, or workspace)", kind)
	}
}

func (a *App) runCLIV6PluginVerifySig(args []string) (any, error) {
	var (
		feedPath   string
		edKeyHex   string
		bundlePath string
		cosignPEM  string
		mode       string
	)
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		switch {
		case arg == "--feed" && i+1 < len(args):
			i++
			feedPath = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--feed="):
			feedPath = strings.TrimSpace(strings.TrimPrefix(arg, "--feed="))
		case arg == "--ed25519-key" && i+1 < len(args):
			i++
			edKeyHex = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--ed25519-key="):
			edKeyHex = strings.TrimSpace(strings.TrimPrefix(arg, "--ed25519-key="))
		case arg == "--cosign-bundle" && i+1 < len(args):
			i++
			bundlePath = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--cosign-bundle="):
			bundlePath = strings.TrimSpace(strings.TrimPrefix(arg, "--cosign-bundle="))
		case arg == "--cosign-key" && i+1 < len(args):
			i++
			cosignPEM = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--cosign-key="):
			cosignPEM = strings.TrimSpace(strings.TrimPrefix(arg, "--cosign-key="))
		case arg == "--mode" && i+1 < len(args):
			i++
			mode = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--mode="):
			mode = strings.TrimSpace(strings.TrimPrefix(arg, "--mode="))
		default:
			return nil, fmt.Errorf("unknown plugin-verify-sig flag %q", arg)
		}
	}
	if feedPath == "" {
		return nil, fmt.Errorf("usage: dev0 --cli plugin-verify-sig --feed <index.json> [--ed25519-key <key>] [--cosign-bundle <bundle.json> --cosign-key <pub.pem>]")
	}
	raw, err := readCLIRegularFileCapped(feedPath, maxCLIRegistryBytes)
	if err != nil {
		return nil, err
	}
	var edPub []byte
	if edKeyHex != "" {
		parsed, pErr := plugins.ParseEd25519PublicKey(edKeyHex)
		if pErr != nil {
			return nil, pErr
		}
		edPub = parsed
	}
	var bundleBytes, pemBytes []byte
	if bundlePath != "" {
		bundleBytes, err = readCLIRegularFileCapped(bundlePath, maxCLIRegistryBytes)
		if err != nil {
			return nil, err
		}
	}
	if cosignPEM != "" {
		if info, statErr := os.Lstat(cosignPEM); statErr == nil && !info.IsDir() {
			pemBytes, err = readCLIRegularFileCapped(cosignPEM, 64<<10)
			if err != nil {
				return nil, err
			}
		} else {
			pemBytes = []byte(cosignPEM)
		}
	}
	if err := plugins.VerifyRegistryFeedMandatory(raw, mode, edPub, bundleBytes, pemBytes); err != nil {
		return nil, err
	}
	return map[string]any{"verified": true, "feed": filepath.Clean(feedPath)}, nil
}
