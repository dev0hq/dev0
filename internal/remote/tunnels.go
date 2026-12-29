package remote

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
)

const (
	DefaultLoopbackBind = "127.0.0.1"
	maxTunnelNameLen    = 64
)

// TunnelSpec declares one loopback-scoped SSH port forward (local, remote, or socks).
type TunnelSpec struct {
	Name       string `json:"name,omitempty"`
	Kind       string `json:"kind,omitempty"` // local | remote | socks
	BindAddr   string `json:"bindAddr,omitempty"`
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost,omitempty"`
	RemotePort int    `json:"remotePort"`
}

// NormalizeTunnelKind validates and normalizes a tunnel kind (local, remote, or socks).
// Empty defaults to "local".
func NormalizeTunnelKind(kind string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "local":
		return "local", nil
	case "remote":
		return "remote", nil
	case "socks":
		return "socks", nil
	default:
		return "", fmt.Errorf("invalid tunnel kind %q (use local, remote, or socks)", kind)
	}
}

// TunnelValidationResult summarizes validation errors, port conflicts, and prod guards.
type TunnelValidationResult struct {
	Valid               bool         `json:"valid"`
	Errors              []string     `json:"errors"`
	Warnings            []string     `json:"warnings"`
	Conflicts           []string     `json:"conflicts"`
	RequiresProdConfirm bool         `json:"requiresProdConfirm"`
	Normalized          []TunnelSpec `json:"normalized"`
}

// IsProdEnv reports whether env designates a production environment (matches db.IsProdEnv).
func IsProdEnv(env string) bool {
	low := strings.ToLower(strings.TrimSpace(env))
	if low == "" {
		return false
	}
	return low == "prod" ||
		low == "production" ||
		low == "live" ||
		strings.HasPrefix(low, "prod-") ||
		strings.HasPrefix(low, "prod_") ||
		strings.HasPrefix(low, "production-") ||
		strings.HasPrefix(low, "production_") ||
		strings.HasPrefix(low, "live-") ||
		strings.HasPrefix(low, "live_")
}

// IsLoopbackBind reports whether addr resolves syntactically to a loopback-only bind address.
// Wildcard binds (0.0.0.0, ::), LAN IPs, and non-localhost hostnames are rejected.
func IsLoopbackBind(addr string) bool {
	a := strings.TrimSpace(addr)
	if a == "" || HasControlChars(a) {
		return false
	}
	if strings.EqualFold(a, "localhost") {
		return true
	}
	bare := strings.TrimPrefix(strings.TrimSuffix(a, "]"), "[")
	ip := net.ParseIP(bare)
	if ip == nil {
		return false
	}
	return ip.IsLoopback()
}

func canonicalLoopbackKey(addr string, port int) string {
	norm := strings.ToLower(strings.TrimSpace(addr))
	if norm == "localhost" {
		norm = DefaultLoopbackBind
	}
	norm = strings.TrimPrefix(strings.TrimSuffix(norm, "]"), "[")
	if ip := net.ParseIP(norm); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			norm = v4.String()
		} else {
			norm = ip.String()
		}
	}
	return net.JoinHostPort(norm, fmt.Sprintf("%d", port))
}

// NormalizeTunnelSpec applies safe loopback defaults and rejects unsafe tunnel fields.
func NormalizeTunnelSpec(t TunnelSpec) (TunnelSpec, error) {
	if HasControlChars(t.Name) || HasControlChars(t.Kind) || HasControlChars(t.BindAddr) || HasControlChars(t.RemoteHost) {
		return TunnelSpec{}, errors.New("tunnel spec contains control characters")
	}
	kind, err := NormalizeTunnelKind(t.Kind)
	if err != nil {
		return TunnelSpec{}, err
	}
	t.Kind = kind
	t.Name = strings.TrimSpace(t.Name)
	if len(t.Name) > maxTunnelNameLen {
		return TunnelSpec{}, fmt.Errorf("tunnel name exceeds %d characters", maxTunnelNameLen)
	}
	bind := strings.TrimSpace(t.BindAddr)
	if bind == "" {
		bind = DefaultLoopbackBind
	}
	if !IsLoopbackBind(bind) {
		return TunnelSpec{}, fmt.Errorf("tunnel bind address %q must be loopback-only (127.0.0.1, ::1, or localhost)", bind)
	}
	bareBind := strings.TrimPrefix(strings.TrimSuffix(bind, "]"), "[")
	if ip := net.ParseIP(bareBind); ip != nil {
		t.BindAddr = ip.String()
	} else {
		t.BindAddr = strings.ToLower(bind)
	}

	if err := ValidatePort(t.LocalPort); err != nil {
		return TunnelSpec{}, fmt.Errorf("local %w", err)
	}
	if t.Kind != "socks" {
		if err := ValidatePort(t.RemotePort); err != nil {
			return TunnelSpec{}, fmt.Errorf("remote %w", err)
		}
		remoteHost := strings.TrimSpace(t.RemoteHost)
		if remoteHost == "" {
			remoteHost = DefaultLoopbackBind
		}
		validHost, err := ValidateHost(remoteHost)
		if err != nil {
			return TunnelSpec{}, fmt.Errorf("tunnel remote host: %w", err)
		}
		t.RemoteHost = validHost
	} else {
		if t.RemotePort != 0 {
			if err := ValidatePort(t.RemotePort); err != nil {
				return TunnelSpec{}, fmt.Errorf("remote %w", err)
			}
		}
		if rh := strings.TrimSpace(t.RemoteHost); rh != "" {
			validHost, err := ValidateHost(rh)
			if err != nil {
				return TunnelSpec{}, fmt.Errorf("tunnel remote host: %w", err)
			}
			t.RemoteHost = validHost
		}
	}
	return t, nil
}

// ValidateTunnelSpec verifies a single tunnel spec satisfies loopback and port invariants.
func ValidateTunnelSpec(t TunnelSpec) error {
	_, err := NormalizeTunnelSpec(t)
	return err
}

// TunnelEndpointKey returns the canonical conflict-detection key for a normalized tunnel spec.
// Local (-L) and SOCKS5 (-D) tunnels bind a local loopback listener; remote (-R) tunnels bind
// on the remote host/port and therefore key on their remote endpoint instead of LocalPort.
func TunnelEndpointKey(spec TunnelSpec) string {
	norm, err := NormalizeTunnelSpec(spec)
	if err != nil {
		norm = spec
	}
	if norm.Kind == "remote" {
		return "remote:" + canonicalLoopbackKey(norm.RemoteHost, norm.RemotePort)
	}
	return canonicalLoopbackKey(norm.BindAddr, norm.LocalPort)
}

// ValidateTunnels checks a declarative tunnel matrix for loopback-only binds, valid ports,
// local/remote listener conflicts, and fail-closed production confirmation.
func ValidateTunnels(tunnels []TunnelSpec, env string, confirmProd bool) TunnelValidationResult {
	res := TunnelValidationResult{
		Valid:      true,
		Errors:     make([]string, 0),
		Warnings:   make([]string, 0),
		Conflicts:  make([]string, 0),
		Normalized: make([]TunnelSpec, 0, len(tunnels)),
	}

	usedLocal := make(map[string]int, len(tunnels))
	usedRemote := make(map[string]int, len(tunnels))
	for i, raw := range tunnels {
		norm, err := NormalizeTunnelSpec(raw)
		if err != nil {
			res.Valid = false
			res.Errors = append(res.Errors, fmt.Sprintf("tunnel[%d]: %v", i, err))
			continue
		}
		if norm.Kind == "remote" {
			key := canonicalLoopbackKey(norm.RemoteHost, norm.RemotePort)
			if prev, exists := usedRemote[key]; exists {
				conflict := fmt.Sprintf("remote endpoint %s conflicts between tunnel[%d] and tunnel[%d]", key, prev, i)
				res.Conflicts = append(res.Conflicts, conflict)
				res.Errors = append(res.Errors, conflict)
				res.Valid = false
			} else {
				usedRemote[key] = i
			}
		} else {
			key := canonicalLoopbackKey(norm.BindAddr, norm.LocalPort)
			if prev, exists := usedLocal[key]; exists {
				conflict := fmt.Sprintf("local endpoint %s conflicts between tunnel[%d] and tunnel[%d]", key, prev, i)
				res.Conflicts = append(res.Conflicts, conflict)
				res.Errors = append(res.Errors, conflict)
				res.Valid = false
			} else {
				usedLocal[key] = i
			}
		}
		res.Normalized = append(res.Normalized, norm)
	}

	if IsProdEnv(env) && !confirmProd {
		res.RequiresProdConfirm = true
		res.Valid = false
		res.Errors = append(res.Errors, fmt.Sprintf("production environment %q requires explicit confirmProd=true for tunnel validation/activation", env))
	}
	return res
}

// CanonicalTunnelsString returns a deterministic sorted string for SHA-256 trust pinning.
// Legacy/default local tunnels omit the kind prefix to preserve existing trust hashes.
func CanonicalTunnelsString(tunnels []TunnelSpec) string {
	if len(tunnels) == 0 {
		return ""
	}
	entries := make([]string, 0, len(tunnels))
	for _, raw := range tunnels {
		norm, err := NormalizeTunnelSpec(raw)
		if err != nil {
			entries = append(entries, fmt.Sprintf("%s:%d->%s:%d", raw.BindAddr, raw.LocalPort, raw.RemoteHost, raw.RemotePort))
			continue
		}
		entry := fmt.Sprintf("%s:%d->%s:%d", norm.BindAddr, norm.LocalPort, norm.RemoteHost, norm.RemotePort)
		if norm.Kind != "" && norm.Kind != "local" {
			entry = norm.Kind + ":" + entry
		}
		entries = append(entries, entry)
	}
	sort.Strings(entries)
	return strings.Join(entries, ",")
}

// TunneledEndpoint describes an active local loopback endpoint forwarded to a remote devbox service
// (such as PostgreSQL, MySQL, or Redis) so peer modules can connect without duplicating tunnel config.
type TunneledEndpoint struct {
	DevboxID   string `json:"devboxId"`
	DevboxName string `json:"devboxName"`
	Env        string `json:"env"`
	TunnelName string `json:"tunnelName,omitempty"`
	Kind       string `json:"kind"` // postgres | mysql | redis | http | tcp
	LocalAddr  string `json:"localAddr"`
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	Active     bool   `json:"active"`
}

// InferTunnelKind classifies a remote tunnel as postgres, mysql, redis, http, or tcp based on port/name.
func InferTunnelKind(spec TunnelSpec) string {
	low := strings.ToLower(strings.TrimSpace(spec.Name))
	switch {
	case strings.Contains(low, "redis") || spec.RemotePort == 6379:
		return "redis"
	case strings.Contains(low, "postgres") || strings.Contains(low, "pg") || spec.RemotePort == 5432:
		return "postgres"
	case strings.Contains(low, "mysql") || strings.Contains(low, "maria") || spec.RemotePort == 3306:
		return "mysql"
	case strings.Contains(low, "http") || strings.Contains(low, "web") || spec.RemotePort == 80 || spec.RemotePort == 443 || spec.RemotePort == 8080:
		return "http"
	default:
		return "tcp"
	}
}

// ClassifyTunneledEndpoint builds a TunneledEndpoint summary for a declared devbox tunnel.
func ClassifyTunneledEndpoint(box Devbox, spec TunnelSpec, active bool) TunneledEndpoint {
	norm, err := NormalizeTunnelSpec(spec)
	if err != nil {
		norm = spec
	}
	bind := norm.BindAddr
	if bind == "" {
		bind = DefaultLoopbackBind
	}
	return TunneledEndpoint{
		DevboxID:   box.ID,
		DevboxName: box.Name,
		Env:        box.Env,
		TunnelName: norm.Name,
		Kind:       InferTunnelKind(norm),
		LocalAddr:  net.JoinHostPort(bind, fmt.Sprintf("%d", norm.LocalPort)),
		LocalPort:  norm.LocalPort,
		RemoteHost: norm.RemoteHost,
		RemotePort: norm.RemotePort,
		Active:     active,
	}
}
