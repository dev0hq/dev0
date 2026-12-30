package doctor

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/plugins"
	"github.com/dev0hq/dev0/internal/ports"
)

const doctorDaemonProbeTimeout = 300 * time.Millisecond

// DaemonProbeResult describes live connectivity to the optional dev0d per-user daemon.
type DaemonProbeResult struct {
	Reachable       bool
	PID             int
	Version         string
	ProtocolVersion int
	Endpoint        string
	Error           string
}

// NativeProxyProbe describes the current runtime state of the pure-Go reverse proxy.
type NativeProxyProbe struct {
	Running   bool
	HTTPAddr  string
	HTTPSAddr string
	Routes    int
	LastError string
}

// PluginApprovalRecord captures a pinned Tier B plugin approval from SQLite plugin_approvals.
type PluginApprovalRecord struct {
	ID           string
	SHA256       string
	Capabilities []string
}

// RemoteTrustRecord captures SHA-256 trust verification state for a configured remote devbox.
type RemoteTrustRecord struct {
	ID             string
	Name           string
	Trusted        bool
	Drifted        bool
	ApprovedSHA256 string
	CurrentSHA256  string
	Reason         string
}

func runExtendedChecks(cfg config.Config, paths config.Paths, opts Options) []Check {
	return []Check{
		checkDaemonConnectivity(cfg, opts),
		checkSchemaFloor(paths),
		checkPluginSigPolicy(paths),
		checkNativeProxyHealth(cfg, opts),
		checkPluginsDrift(paths, opts),
		checkTrustedRemotesDrift(opts),
		checkV9Deprecations(paths, opts),
	}
}

func checkSchemaFloor(paths config.Paths) Check {
	base := Check{
		ID:            "schema-floor",
		Title:         "Config schema floor",
		ActionView:    "settings",
		ActionSection: "general",
		ActionLabel:   "Open General & Daemon",
	}
	if strings.TrimSpace(paths.ConfigFile) == "" {
		base.Status = "ok"
		base.Summary = fmt.Sprintf("Default schema v%d", config.CurrentSchemaVersion)
		return base
	}
	if _, err := os.Stat(paths.ConfigFile); errors.Is(err, os.ErrNotExist) {
		base.Status = "ok"
		base.Summary = fmt.Sprintf("Default schema v%d (config.json not written yet)", config.CurrentSchemaVersion)
		return base
	}
	rep, err := config.ValidateFile(paths)
	if err != nil {
		base.Status = "err"
		base.Summary = "Config schema validation failed"
		base.Detail = err.Error()
		return base
	}
	if rep.NeedsMigrate {
		base.Status = "warn"
		base.Summary = fmt.Sprintf("config.json v%d (current v%d, migration available)", rep.SchemaVersion, config.CurrentSchemaVersion)
		return base
	}
	base.Status = "ok"
	base.Summary = fmt.Sprintf("config.json v%d (current v%d)", rep.SchemaVersion, config.CurrentSchemaVersion)
	return base
}

func checkPluginSigPolicy(paths config.Paths) Check {
	base := Check{
		ID:          "plugin-sig-policy",
		Title:       "Plugin signature policy",
		ActionView:  "plugins",
		ActionLabel: "Open Plugins",
	}
	floorNote := fmt.Sprintf("Ed25519 / Cosign / TOFU SHA-256 enforced · plugin protocol v%d..v%d", plugins.MinPluginProtocolVersion, plugins.PluginProtocolVersion)
	if strings.TrimSpace(paths.BaseDir) != "" {
		discovered, err := plugins.DiscoverPlugins(paths.BaseDir)
		if err != nil {
			base.Status = "err"
			base.Summary = "Plugin manifest violates protocol or integrity floor"
			base.Detail = err.Error()
			return base
		}
		base.Status = "ok"
		base.Summary = fmt.Sprintf("%s (%d installed)", floorNote, len(discovered))
		return base
	}
	base.Status = "ok"
	base.Summary = floorNote
	return base
}

func checkV9Deprecations(paths config.Paths, opts Options) Check {
	base := Check{
		ID:            "v9-deprecations",
		Title:         "v9.0 deprecation notices",
		ActionView:    "settings",
		ActionSection: "general",
		ActionLabel:   "Open General & Daemon",
	}
	var notices []config.DeprecationNotice
	if strings.TrimSpace(paths.ConfigFile) != "" {
		if raw, err := fsutil.ReadFileCapped(paths.ConfigFile, maxDoctorFileBytes); err == nil {
			if found, cerr := config.CheckConfigDeprecations(raw); cerr == nil {
				notices = append(notices, found...)
			}
		}
	}
	if opts.DaemonStatus != nil && opts.DaemonStatus.Reachable && (opts.DaemonStatus.ProtocolVersion == 6 || opts.DaemonStatus.ProtocolVersion == 9) {
		if opts.DaemonStatus.ProtocolVersion == 6 {
			notices = append(notices, config.DaemonIPCv6DeprecationNotice())
		} else {
			notices = append(notices, config.DaemonIPCv9DeprecationNotice())
		}
	}
	if strings.TrimSpace(paths.BaseDir) != "" {
		discovered, err := plugins.DiscoverPlugins(paths.BaseDir)
		if err != nil {
			switch {
			case errors.Is(err, plugins.ErrPluginProtocolV7Retired):
				notices = append(notices, config.PluginProtocolV7DeprecationNotice())
			case errors.Is(err, plugins.ErrPluginProtocolV5Retired):
				notices = append(notices, config.PluginProtocolV5DeprecationNotice())
			case errors.Is(err, plugins.ErrPluginProtocolV4Retired):
				notices = append(notices, config.PluginProtocolV4DeprecationNotice())
			}
		} else {
			for _, p := range discovered {
				if p.Manifest.ProtocolVersion == plugins.ProtocolVersionV4 || p.Manifest.ProtocolVersion == plugins.ProtocolVersionV5 {
					n := config.PluginProtocolV5DeprecationNotice()
					n.Subject = fmt.Sprintf("plugin %q (protocolVersion: %d)", p.Manifest.ID, p.Manifest.ProtocolVersion)
					notices = append(notices, n)
				}
			}
		}
	}
	if len(notices) == 0 {
		base.Status = "ok"
		base.Summary = "No deprecated v9.0 schemas or protocols detected"
		return base
	}
	details := make([]string, 0, len(notices))
	for _, n := range notices {
		details = append(details, fmt.Sprintf("[%s] %s (removed in %s): %s", n.Code, n.Subject, n.RemoveIn, n.MigrationHint))
	}
	base.Status = "warn"
	base.Summary = fmt.Sprintf("%d item(s) deprecated for v9.0.0", len(notices))
	base.Detail = strings.Join(details, "; ")
	return base
}

func checkDaemonConnectivity(cfg config.Config, opts Options) Check {
	probe := opts.DaemonStatus
	if probe == nil && cfg.Daemon.Enabled {
		p := probeLocalDaemon()
		probe = &p
	}
	base := Check{
		ID:            "daemon",
		Title:         "dev0d background daemon",
		ActionView:    "settings",
		ActionSection: "general",
		ActionLabel:   "Open General & Daemon",
	}
	if cfg.Daemon.Enabled {
		if probe != nil && probe.Reachable {
			ipcSuffix := ""
			if probe.ProtocolVersion > 0 {
				ipcSuffix = fmt.Sprintf(", IPC v%d", probe.ProtocolVersion)
			}
			if probe.Version != "" {
				base.Summary = fmt.Sprintf("Connected (PID %d, v%s%s)", probe.PID, probe.Version, ipcSuffix)
			} else {
				base.Summary = fmt.Sprintf("Connected (PID %d%s)", probe.PID, ipcSuffix)
			}
			base.Detail = probe.Endpoint
			switch {
			case probe.ProtocolVersion > 0 && probe.ProtocolVersion < daemon.MinProtocolVersion:
				base.Status = "err"
				base.Summary = fmt.Sprintf("IPC v%d below floor (min v%d)", probe.ProtocolVersion, daemon.MinProtocolVersion)
				base.Detail = fmt.Sprintf("dev0d v%s at %s speaks IPC v%d (< min v%d); restart or upgrade dev0d.", probe.Version, probe.Endpoint, probe.ProtocolVersion, daemon.MinProtocolVersion)
			case probe.ProtocolVersion > 0 && probe.ProtocolVersion < daemon.ProtocolVersion:
				base.Status = "warn"
				base.Summary = fmt.Sprintf("Connected (PID %d, IPC v%d; v%d available)", probe.PID, probe.ProtocolVersion, daemon.ProtocolVersion)
			default:
				base.Status = "ok"
			}
			return base
		}
		base.Status = "warn"
		base.Summary = "Enabled in settings, but dev0d is unreachable"
		if probe != nil && strings.TrimSpace(probe.Error) != "" {
			base.Detail = probe.Error
		} else {
			base.Detail = "Start dev0d or disable daemon mode in Settings -> General & Daemon."
		}
		return base
	}
	if probe != nil && probe.Reachable {
		base.Status = "ok"
		base.Summary = fmt.Sprintf("Running in background (PID %d)", probe.PID)
		base.Detail = "Daemon mode is currently disabled in settings; running in-process."
		return base
	}
	base.Status = "ok"
	base.Summary = "Disabled (running in-process)"
	base.Detail = "Optional headless daemon can be enabled in Settings -> General & Daemon."
	return base
}

func probeLocalDaemon() DaemonProbeResult {
	ep, err := daemon.DefaultEndpoint()
	if err != nil {
		return DaemonProbeResult{Error: err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), doctorDaemonProbeTimeout)
	defer cancel()
	st, err := daemon.NewClient(ep, doctorDaemonProbeTimeout).Status(ctx)
	if err != nil {
		return DaemonProbeResult{Endpoint: ep, Error: err.Error()}
	}
	return DaemonProbeResult{
		Reachable:       true,
		PID:             st.PID,
		Version:         st.Version,
		ProtocolVersion: st.ProtocolVersion,
		Endpoint:        ep,
	}
}

func checkNativeProxyHealth(cfg config.Config, opts Options) Check {
	base := Check{
		ID:            "native-proxy",
		Title:         "Native Go proxy",
		ActionView:    "settings",
		ActionSection: "stack",
		ActionLabel:   "Open Stack & Network",
	}
	engine := strings.ToLower(strings.TrimSpace(cfg.Proxy.Engine))
	if engine == "" {
		engine = strings.ToLower(strings.TrimSpace(cfg.Proxy.Engine))
	}
	if engine == "" {
		engine = "nginx"
	}

	httpPort := cfg.Proxy.HTTPPort
	if httpPort <= 0 {
		httpPort = 80
	}
	httpsPort := cfg.Proxy.HTTPSPort
	if httpsPort <= 0 {
		httpsPort = 443
	}
	bindAddr, bindErr := config.ValidateLoopbackBindAddress(cfg.BindAddress)
	if engine != "native" {
		base.Status = "ok"
		base.Summary = fmt.Sprintf("Standby (active engine: %s)", engine)
		if bindErr == nil {
			base.Detail = fmt.Sprintf("Configured native ports: %s:%d (HTTP), :%d (HTTPS)", bindAddr, httpPort, httpsPort)
		}
		return base
	}

	if bindErr != nil {
		base.Status = "err"
		base.Summary = "Invalid native proxy bind address"
		base.Detail = bindErr.Error()
		return base
	}
	if httpPort < 1 || httpPort > 65535 || httpsPort < 1 || httpsPort > 65535 || httpPort == httpsPort {
		base.Status = "err"
		base.Summary = "Invalid native proxy port configuration"
		base.Detail = fmt.Sprintf("HTTP port (%d) and HTTPS port (%d) must be distinct ports in 1..65535.", httpPort, httpsPort)
		return base
	}

	if opts.NativeProxy != nil {
		if strings.TrimSpace(opts.NativeProxy.LastError) != "" {
			base.Status = "err"
			base.Summary = "Native proxy failed to bind"
			base.Detail = opts.NativeProxy.LastError
			return base
		}
		if opts.NativeProxy.Running {
			base.Status = "ok"
			base.Summary = fmt.Sprintf("Listening on %s (HTTP :%d, HTTPS :%d)", bindAddr, httpPort, httpsPort)
			base.Detail = fmt.Sprintf("%d active route(s)", opts.NativeProxy.Routes)
			return base
		}
	}

	if conflicts := nativeProxyPortConflicts(httpPort, httpsPort, opts.PortOwners); len(conflicts) > 0 {
		base.Status = "err"
		base.Summary = fmt.Sprintf("Native proxy port conflict (%d port(s))", len(conflicts))
		base.Detail = strings.Join(conflicts, ", ")
		return base
	}

	base.Status = "warn"
	base.Summary = fmt.Sprintf("Configured on %s (:%d / :%d) but not listening", bindAddr, httpPort, httpsPort)
	base.Detail = "Sync sites or re-save Stack & Network settings to start the native proxy."
	return base
}

func nativeProxyPortConflicts(httpPort, httpsPort int, owners map[int]ports.PortOwner) []string {
	if len(owners) == 0 {
		return nil
	}
	var conflicts []string
	for _, port := range []int{httpPort, httpsPort} {
		owner, ok := owners[port]
		if !ok || owner.IsSelf || owner.PID <= 0 {
			continue
		}
		name := strings.TrimSpace(owner.ProcessName)
		if name == "" {
			name = "unknown"
		}
		conflicts = append(conflicts, fmt.Sprintf(":%d held by %s (PID %d)", port, name, owner.PID))
	}
	return conflicts
}

func checkPluginsDrift(paths config.Paths, opts Options) Check {
	base := Check{
		ID:          "plugins-drift",
		Title:       "Plugins SHA-256 integrity",
		ActionView:  "plugins",
		ActionLabel: "Open Plugins",
	}
	discovered, err := plugins.DiscoverPlugins(paths.BaseDir)
	if err != nil {
		base.Status = "err"
		base.Summary = "Plugin manifest error in plugins.d"
		base.Detail = err.Error()
		return base
	}
	if len(discovered) == 0 {
		base.Status = "ok"
		base.Summary = "No plugins installed in plugins.d"
		return base
	}

	var drifted, unapproved []string
	for _, p := range discovered {
		id := p.Manifest.ID
		if vErr := plugins.VerifyPluginBinarySHA256(p.Dir, p.Manifest); vErr != nil {
			drifted = append(drifted, fmt.Sprintf("%s (binary hash mismatch)", id))
			continue
		}
		if opts.PluginApprovals == nil {
			continue
		}
		rec, ok := opts.PluginApprovals[id]
		if !ok {
			unapproved = append(unapproved, id)
			continue
		}
		approvedSHA := strings.ToLower(strings.TrimSpace(rec.SHA256))
		manifestSHA := strings.ToLower(strings.TrimSpace(p.Manifest.SHA256))
		if approvedSHA == "" || subtle.ConstantTimeCompare([]byte(approvedSHA), []byte(manifestSHA)) != 1 {
			drifted = append(drifted, fmt.Sprintf("%s (approved sha256 drifted)", id))
			continue
		}
		if !sameStringSet(rec.Capabilities, p.Manifest.Capabilities) {
			drifted = append(drifted, fmt.Sprintf("%s (capabilities changed since approval)", id))
		}
	}

	if len(drifted) > 0 {
		base.Status = "err"
		base.Summary = fmt.Sprintf("%d plugin(s) drifted since approval", len(drifted))
		base.Detail = strings.Join(drifted, "; ")
		return base
	}
	if len(unapproved) > 0 {
		base.Status = "warn"
		base.Summary = fmt.Sprintf("%d plugin(s) pending approval", len(unapproved))
		base.Detail = strings.Join(unapproved, ", ")
		return base
	}
	base.Status = "ok"
	base.Summary = fmt.Sprintf("All %d plugin(s) match pinned SHA-256", len(discovered))
	return base
}

func checkTrustedRemotesDrift(opts Options) Check {
	base := Check{
		ID:          "remotes-drift",
		Title:       "Trusted remotes SHA-256 integrity",
		ActionView:  "remotes",
		ActionLabel: "Open Remotes",
	}
	if len(opts.RemotesTrust) == 0 {
		base.Status = "ok"
		base.Summary = "No remote devboxes configured"
		return base
	}
	var drifted, untrusted []string
	for _, r := range opts.RemotesTrust {
		label := strings.TrimSpace(r.Name)
		if label == "" {
			label = r.ID
		}
		switch {
		case r.Drifted:
			drifted = append(drifted, label)
		case !r.Trusted:
			untrusted = append(untrusted, label)
		}
	}
	if len(drifted) > 0 {
		base.Status = "err"
		base.Summary = fmt.Sprintf("%d remote devbox(es) drifted from trusted_remotes SHA-256", len(drifted))
		base.Detail = strings.Join(drifted, ", ")
		return base
	}
	if len(untrusted) > 0 {
		base.Status = "warn"
		base.Summary = fmt.Sprintf("%d remote devbox(es) pending trust approval", len(untrusted))
		base.Detail = strings.Join(untrusted, ", ")
		return base
	}
	base.Status = "ok"
	base.Summary = fmt.Sprintf("All %d remote devbox(es) match pinned SHA-256", len(opts.RemotesTrust))
	return base
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	ca := append([]string(nil), a...)
	cb := append([]string(nil), b...)
	sort.Strings(ca)
	sort.Strings(cb)
	for i := range ca {
		if ca[i] != cb[i] {
			return false
		}
	}
	return true
}
