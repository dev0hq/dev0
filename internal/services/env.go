package services

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
)

// SetBindAddress updates the loopback address used when rendering service args and probing ports.
func (m *Manager) SetBindAddress(bindAddr string) error {
	validated, err := config.ValidateLoopbackBindAddress(bindAddr)
	if err != nil {
		return err
	}
	m.mu.Lock()
	changed := m.bindAddr != validated
	m.bindAddr = validated
	m.mu.Unlock()
	if changed {
		m.invalidateStatusCache()
		m.log("services", "info", fmt.Sprintf("bind address updated to %s (restart running services to apply)", validated))
	}
	return nil
}

// LoadOverrides applies persisted port and binary overrides during initialization,
// logging warnings for binaries that are no longer accessible instead of failing startup.
func (m *Manager) LoadOverrides(ports map[string]int, binaries map[string]string) {
	for id, port := range ports {
		if port >= 1 && port <= 65535 {
			m.mu.Lock()
			m.portOvrs[id] = port
			m.mu.Unlock()
		}
	}
	for id, bin := range binaries {
		if err := m.SetBinaryOverride(id, bin); err != nil {
			m.log(id, "warn", fmt.Sprintf("ignored persisted binary override %q: %v", bin, err))
		}
	}
	m.invalidateStatusCache()
}

// SyncOverrides reconciles manager overrides with an updated config snapshot without noisy duplicate logs.
func (m *Manager) SyncOverrides(ports map[string]int, binaries map[string]string) {
	m.mu.Lock()
	changed := false
	for id := range m.portOvrs {
		if _, keep := ports[id]; !keep {
			delete(m.portOvrs, id)
			changed = true
		}
	}
	for id, port := range ports {
		if port >= 1 && port <= 65535 && m.portOvrs[id] != port {
			m.portOvrs[id] = port
			changed = true
		}
	}
	for id := range m.binOvrs {
		if _, keep := binaries[id]; !keep {
			delete(m.binOvrs, id)
			changed = true
		}
	}
	m.mu.Unlock()
	for id, bin := range binaries {
		m.mu.RLock()
		cur := m.binOvrs[id]
		m.mu.RUnlock()
		if filepath.Clean(cur) == filepath.Clean(bin) {
			continue
		}
		if err := m.SetBinaryOverride(id, bin); err != nil {
			m.log(id, "warn", fmt.Sprintf("ignored binary override %q: %v", bin, err))
		} else {
			changed = true
		}
	}
	if changed {
		m.invalidateStatusCache()
	}
}

// SetPortOverride changes the bound port for a service (e.g., resolving Redis 6379 -> 6380 conflict).
func (m *Manager) SetPortOverride(id string, port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("invalid port %d", port)
	}
	m.mu.Lock()
	m.portOvrs[id] = port
	m.lastErr[id] = ""
	m.mu.Unlock()
	m.invalidateStatusCache()
	m.log(id, "info", fmt.Sprintf("port reassigned to %d", port))
	return nil
}

func isUNCOrDevicePath(p string) bool {
	return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//")
}

// SetBinaryOverride selects a specific detected binary version for a service.
func (m *Manager) SetBinaryOverride(id, binaryPath string) error {
	raw := strings.TrimSpace(binaryPath)
	if raw == "" {
		return fmt.Errorf("binary path cannot be empty")
	}
	if isUNCOrDevicePath(raw) {
		return fmt.Errorf("UNC or device binary paths are not allowed: %q", binaryPath)
	}
	clean := filepath.Clean(raw)
	if isUNCOrDevicePath(clean) {
		return fmt.Errorf("UNC or device binary paths are not allowed: %q", binaryPath)
	}
	if runtime.GOOS == "windows" {
		ext := strings.ToLower(filepath.Ext(clean))
		if ext != ".exe" && ext != ".com" {
			return fmt.Errorf("binary must be an executable (.exe or .com): %q", binaryPath)
		}
	}
	info, err := os.Stat(clean)
	if err != nil {
		return fmt.Errorf("binary not accessible: %w", err)
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return fmt.Errorf("binary path must be a regular file: %q", binaryPath)
	}
	m.mu.Lock()
	m.binOvrs[id] = clean
	m.mu.Unlock()
	m.invalidateStatusCache()
	m.log(id, "info", fmt.Sprintf("binary switched to %s", clean))
	return nil
}

// BinaryPaths returns unique non-empty resolved binary paths without probing TCP ports.
func (m *Manager) BinaryPaths() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	seen := make(map[string]struct{}, len(m.manifests))
	out := make([]string, 0, len(m.manifests))
	for _, mf := range m.manifests {
		binPath := ""
		if proc := m.procs[mf.ID]; proc != nil && proc.binary != "" {
			binPath = proc.binary
		} else if ovr := m.binOvrs[mf.ID]; ovr != "" {
			binPath = ovr
		} else if cands := m.candidates[mf.ID]; len(cands) > 0 {
			binPath = cands[0].Path
		}
		if binPath == "" {
			continue
		}
		if _, dup := seen[binPath]; dup {
			continue
		}
		seen[binPath] = struct{}{}
		out = append(out, binPath)
	}
	return out
}

func formatListenHost(bindAddr string) string {
	if strings.Contains(bindAddr, ":") {
		return "[" + bindAddr + "]"
	}
	return bindAddr
}

func (m *Manager) templateVars(mf config.ServiceManifest, port int, bindAddr string) map[string]string {
	if strings.TrimSpace(bindAddr) == "" {
		bindAddr = "127.0.0.1"
	}
	port2 := 0
	if len(mf.DefaultPorts) > 1 {
		port2 = mf.DefaultPorts[1]
	}
	dataDir := filepath.Join(m.paths.RuntimesDir, mf.ID, "data")
	cfgDir := filepath.Join(m.paths.BaseDir, "conf", mf.ID)
	return map[string]string{
		"Port":       strconv.Itoa(port),
		"Port2":      strconv.Itoa(port2),
		"BindAddr":   bindAddr,
		"ListenHost": formatListenHost(bindAddr),
		"DataDir":    dataDir,
		"ConfigDir":  cfgDir,
		"ConfigFile": filepath.Join(cfgDir, mf.ID+".conf"),
		"LogsDir":    m.paths.LogsDir,
	}
}

func renderProbe(probe string, vars map[string]string) string {
	if probe == "" || !strings.Contains(probe, "{{") {
		return probe
	}
	return strings.NewReplacer(
		"{{.ListenHost}}", vars["ListenHost"],
		"{{.BindAddr}}", vars["BindAddr"],
		"{{.Port}}", vars["Port"],
		"{{.Port2}}", vars["Port2"],
	).Replace(probe)
}

func shouldAutoStart(mf config.ServiceManifest) bool {
	if mf.AutoStart != nil {
		return *mf.AutoStart
	}
	return mf.Enabled
}
