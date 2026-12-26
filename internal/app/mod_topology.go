package app

import (
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/store"
)

// TopologyNode represents a live component in the local dev0 stack graph.
type TopologyNode struct {
	ID        string            `json:"id"`
	Kind      string            `json:"kind"` // site | proxy | php_pool | service | db | redis | tunnel
	Label     string            `json:"label"`
	Status    string            `json:"status"`
	Port      int               `json:"port,omitempty"`
	LatencyMs int64             `json:"latencyMs,omitempty"`
	Detail    string            `json:"detail,omitempty"`
	Meta      map[string]string `json:"meta,omitempty"`
}

// TopologyEdge connects two stack topology nodes.
type TopologyEdge struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	To        string `json:"to"`
	Label     string `json:"label,omitempty"`
	Kind      string `json:"kind,omitempty"` // routes | fastcgi | depends | tunnel | proxy
	LatencyMs int64  `json:"latencyMs,omitempty"`
	Active    bool   `json:"active"`
}

// TopologyConflict flags port collisions or broken routing links across the stack.
type TopologyConflict struct {
	Kind     string   `json:"kind"`     // port_collision | broken_upstream | stopped_dependency
	Severity string   `json:"severity"` // warn | error
	Resource string   `json:"resource"`
	Message  string   `json:"message"`
	Nodes    []string `json:"nodes"`
}

// StackTopology captures live nodes, edges, and conflicts connecting Sites -> Proxy -> PHP Pools / Services -> DB / Redis / Remote Tunnels.
type StackTopology struct {
	GeneratedAt string             `json:"generatedAt"`
	Nodes       []TopologyNode     `json:"nodes"`
	Edges       []TopologyEdge     `json:"edges"`
	Conflicts   []TopologyConflict `json:"conflicts"`
}

func probeLoopbackLatencyMs(bindAddr string, port int) int64 {
	if port <= 0 || port > 65535 {
		return 0
	}
	host := strings.TrimSpace(bindAddr)
	if host == "" {
		host = "127.0.0.1"
	}
	start := time.Now()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 45*time.Millisecond)
	if err != nil {
		return 0
	}
	_ = conn.Close()
	ms := time.Since(start).Milliseconds()
	if ms == 0 {
		return 1
	}
	return ms
}

// GetStackTopology returns a live dependency graph linking sites, proxy, PHP pools,
// local services, database/Redis connections, and active SSH/remote tunnels, plus port conflicts.
func (api *ServicesAPI) GetStackTopology() StackTopology {
	out := StackTopology{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Nodes:       []TopologyNode{},
		Edges:       []TopologyEdge{},
		Conflicts:   []TopologyConflict{},
	}
	_, deps, err := api.m.state()
	if err != nil {
		return out
	}

	cfg := deps.Config()
	bindAddr := cfg.BindAddress
	if bindAddr == "" {
		bindAddr = "127.0.0.1"
	}
	proxyEngine := strings.ToLower(strings.TrimSpace(cfg.Proxy.Engine))
	if proxyEngine == "" {
		proxyEngine = "native"
	}
	proxyPort := cfg.Proxy.HTTPPort
	if proxyPort <= 0 {
		proxyPort = 80
	}
	proxyLatency := probeLoopbackLatencyMs(bindAddr, proxyPort)
	proxyStatus := "stopped"
	if proxyLatency > 0 {
		proxyStatus = "running"
	}
	proxyNodeID := "proxy:" + proxyEngine
	out.Nodes = append(out.Nodes, TopologyNode{
		ID:        proxyNodeID,
		Kind:      "proxy",
		Label:     "Proxy (" + proxyEngine + ")",
		Status:    proxyStatus,
		Port:      proxyPort,
		LatencyMs: proxyLatency,
		Detail:    store.Redact(fmt.Sprintf("%s:%d/%d", bindAddr, proxyPort, cfg.Proxy.HTTPSPort)),
		Meta: map[string]string{
			"engine":    proxyEngine,
			"httpsPort": strconv.Itoa(cfg.Proxy.HTTPSPort),
		},
	})

	portOwners := make(map[int][]string)
	recordPort := func(port int, nodeID string) {
		if port > 0 && port <= 65535 {
			portOwners[port] = append(portOwners[port], nodeID)
		}
	}

	// Services
	svcNodeByID := make(map[string]string)
	svcRunning := make(map[string]bool)
	statuses := api.m.ListStatuses()
	for _, st := range statuses {
		nodeID := "svc:" + st.ID
		port := st.ActivePort
		var lat int64
		if strings.EqualFold(st.Status, "running") {
			svcRunning[strings.ToLower(st.ID)] = true
			if port > 0 {
				lat = probeLoopbackLatencyMs(bindAddr, port)
			}
			recordPort(port, nodeID)
		}
		svcNodeByID[strings.ToLower(st.ID)] = nodeID
		out.Nodes = append(out.Nodes, TopologyNode{
			ID:        nodeID,
			Kind:      "service",
			Label:     st.Name,
			Status:    st.Status,
			Port:      port,
			LatencyMs: lat,
			Detail:    store.Redact(st.Version),
		})
		if strings.EqualFold(st.ID, proxyEngine) {
			out.Edges = append(out.Edges, TopologyEdge{
				ID:        fmt.Sprintf("e:%s->%s", proxyNodeID, nodeID),
				From:      proxyNodeID,
				To:        nodeID,
				Label:     "engine",
				Kind:      "proxy",
				LatencyMs: lat,
				Active:    strings.EqualFold(st.Status, "running"),
			})
		}
	}

	// PHP Pools
	poolNodeByVer := make(map[string]string)
	poolRunningByVer := make(map[string]bool)
	for _, pool := range api.ListPHPPools() {
		nodeID := "php:" + pool.Version
		isRunning := strings.EqualFold(pool.Status, "running")
		poolRunningByVer[pool.Version] = isRunning
		var lat int64
		if isRunning && pool.Port > 0 {
			lat = probeLoopbackLatencyMs(bindAddr, pool.Port)
			recordPort(pool.Port, nodeID)
		}
		poolNodeByVer[pool.Version] = nodeID
		out.Nodes = append(out.Nodes, TopologyNode{
			ID:        nodeID,
			Kind:      "php_pool",
			Label:     "PHP " + pool.Version,
			Status:    pool.Status,
			Port:      pool.Port,
			LatencyMs: lat,
			Detail:    fmt.Sprintf("%d workers", pool.Workers),
		})
		out.Edges = append(out.Edges, TopologyEdge{
			ID:        fmt.Sprintf("e:%s->%s", proxyNodeID, nodeID),
			From:      proxyNodeID,
			To:        nodeID,
			Label:     "fastcgi",
			Kind:      "fastcgi",
			LatencyMs: lat,
			Active:    isRunning,
		})
	}

	// Active remote / SSH tunnels
	tunnelPorts := make(map[int]string)
	if deps.Host != nil {
		if rmAny, ok := deps.Host.Get("remotes"); ok {
			if rm, ok := rmAny.(*RemotesModule); ok {
				if list, err := rm.api.ListRemotesWithTrust(); err == nil {
					for _, item := range list {
						for _, tun := range item.ActiveTunnels {
							if !tun.Active {
								continue
							}
							_, portStr, perr := net.SplitHostPort(tun.LocalAddr)
							tunPort := 0
							if perr == nil {
								tunPort, _ = strconv.Atoi(portStr)
							}
							nodeID := "tunnel:" + tun.ID
							lat := probeLoopbackLatencyMs("127.0.0.1", tunPort)
							recordPort(tunPort, nodeID)
							if tunPort > 0 {
								tunnelPorts[tunPort] = nodeID
							}
							out.Nodes = append(out.Nodes, TopologyNode{
								ID:        nodeID,
								Kind:      "tunnel",
								Label:     item.Devbox.Name + " :" + strconv.Itoa(tunPort),
								Status:    "running",
								Port:      tunPort,
								LatencyMs: lat,
								Detail:    store.Redact(tun.RemoteAddr),
							})
						}
					}
				}
			}
		}
	}

	// DB & Redis connections
	if deps.DB != nil {
		if conns, err := deps.DB.ListDBConnections(); err == nil {
			for _, c := range conns {
				kind := "db"
				if strings.EqualFold(c.Engine, "redis") {
					kind = "redis"
				}
				nodeID := kind + ":" + c.ID
				status := "configured"
				var lat int64
				if isLocalHost(c.Host) && c.Port > 0 {
					lat = probeLoopbackLatencyMs(c.Host, c.Port)
					if lat > 0 {
						status = "running"
					}
				}
				out.Nodes = append(out.Nodes, TopologyNode{
					ID:        nodeID,
					Kind:      kind,
					Label:     store.Redact(c.Label),
					Status:    status,
					Port:      c.Port,
					LatencyMs: lat,
					Detail:    store.Redact(fmt.Sprintf("%s · %s", c.Engine, c.Env)),
				})
				if tunID, ok := tunnelPorts[c.Port]; ok && isLocalHost(c.Host) {
					out.Edges = append(out.Edges, TopologyEdge{
						ID:        fmt.Sprintf("e:%s->%s", nodeID, tunID),
						From:      nodeID,
						To:        tunID,
						Label:     "ssh tunnel",
						Kind:      "tunnel",
						LatencyMs: lat,
						Active:    true,
					})
				} else if svcID, ok := matchConnToService(c.Engine, svcNodeByID); ok {
					out.Edges = append(out.Edges, TopologyEdge{
						ID:        fmt.Sprintf("e:%s->%s", nodeID, svcID),
						From:      nodeID,
						To:        svcID,
						Label:     c.Engine,
						Kind:      "depends",
						LatencyMs: lat,
						Active:    svcRunning[strings.TrimPrefix(svcID, "svc:")],
					})
				}
			}
		}
	}

	// Sites -> Proxy -> PHP Pool
	if deps.ListSites != nil {
		for _, site := range deps.ListSites() {
			nodeID := "site:" + site.Domain
			status := "configured"
			if site.TLSEnabled {
				status = "tls"
			}
			out.Nodes = append(out.Nodes, TopologyNode{
				ID:     nodeID,
				Kind:   "site",
				Label:  site.Domain,
				Status: status,
				Port:   site.ProxyPort,
				Detail: store.Redact(site.Runtime),
			})
			out.Edges = append(out.Edges, TopologyEdge{
				ID:        fmt.Sprintf("e:%s->%s", nodeID, proxyNodeID),
				From:      nodeID,
				To:        proxyNodeID,
				Label:     "http",
				Kind:      "routes",
				LatencyMs: proxyLatency,
				Active:    proxyStatus == "running",
			})
			if site.ProxyPort > 0 && isLocalHost(bindAddr) && probeLoopbackLatencyMs(bindAddr, site.ProxyPort) == 0 {
				out.Conflicts = append(out.Conflicts, TopologyConflict{
					Kind:     "broken_upstream",
					Severity: "warn",
					Resource: site.Domain,
					Message:  fmt.Sprintf("Site %s upstream port %d is not currently listening", site.Domain, site.ProxyPort),
					Nodes:    []string{nodeID, proxyNodeID},
				})
			}
			if strings.EqualFold(site.Runtime, "php") {
				wantPHP := ""
				if site.Path != "" {
					if mf, _, merr := config.LoadWorkspaceManifest(site.Path); merr == nil && mf != nil {
						wantPHP = strings.TrimSpace(mf.Runtimes.PHP)
					}
				}
				if wantPHP == "" {
					wantPHP = strings.TrimSpace(cfg.ActivePHP)
				}
				for ver, poolID := range poolNodeByVer {
					if wantPHP == "" || phpVersionMatches(ver, wantPHP) {
						out.Edges = append(out.Edges, TopologyEdge{
							ID:     fmt.Sprintf("e:%s->%s", nodeID, poolID),
							From:   nodeID,
							To:     poolID,
							Label:  "php " + ver,
							Kind:   "fastcgi",
							Active: poolRunningByVer[ver],
						})
						break
					}
				}
			}
		}
	}

	// Detect port collisions across running services, PHP pools, and tunnels.
	var ports []int
	for p, owners := range portOwners {
		if len(owners) > 1 {
			ports = append(ports, p)
		}
	}
	sort.Ints(ports)
	for _, p := range ports {
		owners := portOwners[p]
		sort.Strings(owners)
		out.Conflicts = append(out.Conflicts, TopologyConflict{
			Kind:     "port_collision",
			Severity: "error",
			Resource: fmt.Sprintf("port:%d", p),
			Message:  fmt.Sprintf("Multiple active components bound to port %d: %s", p, strings.Join(owners, ", ")),
			Nodes:    owners,
		})
	}

	sort.Slice(out.Nodes, func(i, j int) bool { return out.Nodes[i].ID < out.Nodes[j].ID })
	sort.Slice(out.Edges, func(i, j int) bool { return out.Edges[i].ID < out.Edges[j].ID })
	return out
}

func isLocalHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "" || h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func matchConnToService(engine string, svcNodeByID map[string]string) (string, bool) {
	e := strings.ToLower(strings.TrimSpace(engine))
	candidates := []string{e}
	switch e {
	case "postgresql":
		candidates = append(candidates, "postgres")
	case "mariadb":
		candidates = append(candidates, "mysql")
	}
	for _, c := range candidates {
		if id, ok := svcNodeByID[c]; ok {
			return id, true
		}
	}
	return "", false
}
