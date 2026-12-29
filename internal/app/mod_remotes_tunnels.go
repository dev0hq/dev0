package app

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/ssh"
)

// RemoteWithTrust bundles a saved Devbox with its current locally verified SHA-256
// TrustStatus and active SSH tunnels so UI views render accurate state immediately on load.
type RemoteWithTrust struct {
	Devbox        remote.Devbox      `json:"devbox"`
	Trust         remote.TrustStatus `json:"trust"`
	ActiveTunnels []ssh.TunnelStatus `json:"activeTunnels"`
}

// RemoteTunnelController abstracts SSH tunnel lifecycle for RemotesModule (backed by SSHModule).
type RemoteTunnelController interface {
	StartTunnel(id, hostID string, localPort int, remoteAddr string) (ssh.TunnelStatus, error)
	StopTunnel(id string) error
	ListTunnels() []ssh.TunnelStatus
}

// RemoteTunnelMeta carries tunnel metadata forwarded to daemon-owned tunnel controllers.
type RemoteTunnelMeta struct {
	Kind        string
	Env         string
	ConfirmProd bool
}

type remoteTunnelMetaController interface {
	StartTunnelWithMeta(id, hostID string, localPort int, remoteAddr string, meta RemoteTunnelMeta) (ssh.TunnelStatus, error)
}

func remoteTunnelPrefix(devboxID string) string {
	return "remote." + strings.TrimSpace(devboxID) + "."
}

func remoteTunnelID(devboxID string, localPort int) string {
	return fmt.Sprintf("remote.%s.%d", strings.TrimSpace(devboxID), localPort)
}

func remoteTunnelIDForSpec(devboxID string, spec remote.TunnelSpec) string {
	kind, err := remote.NormalizeTunnelKind(spec.Kind)
	if err == nil && kind == "remote" {
		return fmt.Sprintf("remote.%s.r.%d", strings.TrimSpace(devboxID), spec.RemotePort)
	}
	return remoteTunnelID(devboxID, spec.LocalPort)
}

func (m *RemotesModule) tunnelController(deps Deps) (RemoteTunnelController, error) {
	m.mu.RLock()
	ctrl := m.tunnelCtrl
	m.mu.RUnlock()
	if ctrl != nil {
		return ctrl, nil
	}
	if deps.Host != nil {
		if modAny, ok := deps.Host.Get("ssh"); ok {
			if sm, ok := modAny.(*SSHModule); ok {
				return sm, nil
			}
		}
	}
	return nil, errors.New("SSH module unavailable for remote tunnels")
}

// ListRemotesWithTrust returns all saved remote devboxes along with their current local
// SHA-256 trust verification status and any active tunnels (zero SSH round-trips).
func (api *RemotesAPI) ListRemotesWithTrust() ([]RemoteWithTrust, error) {
	deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	boxes, err := api.ListRemotes()
	if err != nil {
		return nil, err
	}
	ts := api.m.trustStore(deps)
	var allActive []ssh.TunnelStatus
	if ctrl, cerr := api.m.tunnelController(deps); cerr == nil && ctrl != nil {
		allActive = ctrl.ListTunnels()
	}

	out := make([]RemoteWithTrust, 0, len(boxes))
	for _, box := range boxes {
		status, verr := ts.Verify(box)
		if verr != nil && status.Reason == "" {
			status.Reason = verr.Error()
		}
		prefix := remoteTunnelPrefix(box.ID)
		active := make([]ssh.TunnelStatus, 0)
		for _, t := range allActive {
			if strings.HasPrefix(t.ID, prefix) && t.Active {
				active = append(active, t)
			}
		}
		out = append(out, RemoteWithTrust{
			Devbox:        box,
			Trust:         status,
			ActiveTunnels: active,
		})
	}
	return out, nil
}

// StartRemoteTunnels verifies fail-closed SHA-256 trust, loopback-only tunnel rules,
// and production confirmation before launching every declared tunnel via SSHModule.
func (api *RemotesAPI) StartRemoteTunnels(id string, confirmProd bool) ([]ssh.TunnelStatus, error) {
	deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	box, _, err := api.m.RequireTrusted(id)
	if err != nil {
		return nil, err
	}
	if len(box.Tunnels) == 0 {
		return nil, fmt.Errorf("remote devbox %q has no declared tunnels", box.ID)
	}
	val := remote.ValidateTunnels(box.Tunnels, box.Env, confirmProd)
	if !val.Valid {
		return nil, errors.New(strings.Join(val.Errors, "; "))
	}
	if strings.TrimSpace(box.SSHHostID) == "" {
		return nil, fmt.Errorf("remote devbox %q has no sshHostId configured", box.ID)
	}
	ctrl, err := api.m.tunnelController(deps)
	if err != nil {
		return nil, err
	}

	started := make([]ssh.TunnelStatus, 0, len(val.Normalized))
	for _, spec := range val.Normalized {
		if !remote.IsLoopbackBind(spec.BindAddr) {
			api.rollbackTunnels(ctrl, started)
			return nil, fmt.Errorf("refusing non-loopback bind address %q", spec.BindAddr)
		}
		tid := remoteTunnelIDForSpec(box.ID, spec)
		remoteAddr := net.JoinHostPort(spec.RemoteHost, strconv.Itoa(spec.RemotePort))
		var (
			st   ssh.TunnelStatus
			serr error
		)
		if mc, ok := ctrl.(remoteTunnelMetaController); ok {
			st, serr = mc.StartTunnelWithMeta(tid, box.SSHHostID, spec.LocalPort, remoteAddr, RemoteTunnelMeta{
				Kind:        spec.Kind,
				Env:         box.Env,
				ConfirmProd: confirmProd,
			})
		} else {
			st, serr = ctrl.StartTunnel(tid, box.SSHHostID, spec.LocalPort, remoteAddr)
		}
		if serr != nil {
			api.rollbackTunnels(ctrl, started)
			return nil, fmt.Errorf("start tunnel %s (%d -> %s): %w", tid, spec.LocalPort, remoteAddr, serr)
		}
		started = append(started, st)
	}
	api.m.logEvent(deps, "ok", fmt.Sprintf("started %d remote tunnel(s) for %s", len(started), box.ID))
	return started, nil
}

func (api *RemotesAPI) rollbackTunnels(ctrl RemoteTunnelController, started []ssh.TunnelStatus) {
	for _, st := range started {
		_ = ctrl.StopTunnel(st.ID)
	}
}

// StopRemoteTunnels stops all active tunnels belonging to devbox id and returns how many were stopped.
func (api *RemotesAPI) StopRemoteTunnels(id string) (int, error) {
	deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" || remote.HasControlChars(cleanID) {
		return 0, fmt.Errorf("invalid devbox id %q", id)
	}
	ctrl, err := api.m.tunnelController(deps)
	if err != nil {
		return 0, err
	}
	prefix := remoteTunnelPrefix(cleanID)
	stopped := 0
	seen := make(map[string]bool)
	for _, t := range ctrl.ListTunnels() {
		if strings.HasPrefix(t.ID, prefix) {
			seen[t.ID] = true
			if serr := ctrl.StopTunnel(t.ID); serr == nil {
				stopped++
			}
		}
	}
	// Also ensure declared tunnel IDs are stopped even if ListTunnels omitted them.
	if box, lerr := loadRemoteDevbox(deps, cleanID); lerr == nil {
		for _, spec := range box.Tunnels {
			tid := remoteTunnelIDForSpec(box.ID, spec)
			if seen[tid] {
				continue
			}
			_ = ctrl.StopTunnel(tid)
		}
	}
	api.m.logEvent(deps, "info", fmt.Sprintf("stopped %d remote tunnel(s) for %s", stopped, cleanID))
	return stopped, nil
}
