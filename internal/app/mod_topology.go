package app

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/store"
)

const (
	topologyProbeMaxWorkers = 16
	topologyProbeTimeout    = 45 * time.Millisecond
)

type topologyProbeTarget struct {
	host string
	port int
}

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

func normalizeProbeHost(bindAddr string) string {
	host := strings.TrimSpace(bindAddr)
	if host == "" {
		return "127.0.0.1"
	}
	return host
}

func probeLoopbackLatencyMs(bindAddr string, port int) int64 {
	if port <= 0 || port > 65535 {
		return 0
	}
	host := normalizeProbeHost(bindAddr)
	start := time.Now()
	d := net.Dialer{Timeout: topologyProbeTimeout}
	conn, err := d.DialContext(context.Background(), "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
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

// probeLoopbackPortsParallel executes deduplicated loopback TCP latency probes with a strict
// worker cap so GetStackTopology avoids serial 45ms stalls across many services/sites/DBs.
func probeLoopbackPortsParallel(targets []topologyProbeTarget, maxWorkers int) map[topologyProbeTarget]int64 {
	unique := make(map[topologyProbeTarget]struct{}, len(targets))
	dedup := make([]topologyProbeTarget, 0, len(targets))
	for _, t := range targets {
		if t.port <= 0 || t.port > 65535 {
			continue
		}
		norm := topologyProbeTarget{host: normalizeProbeHost(t.host), port: t.port}
		if _, seen := unique[norm]; seen {
			continue
		}
		unique[norm] = struct{}{}
		dedup = append(dedup, norm)
	}
	results := make(map[topologyProbeTarget]int64, len(dedup))
	if len(dedup) == 0 {
		return results
	}
	if maxWorkers <= 0 {
		maxWorkers = topologyProbeMaxWorkers
	}
	workers := min(maxWorkers, len(dedup))
	jobs := make(chan topologyProbeTarget, len(dedup))
	for _, t := range dedup {
		jobs <- t
	}
	close(jobs)

	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for t := range jobs {
				ms := probeLoopbackLatencyMs(t.host, t.port)
				mu.Lock()
				results[t] = ms
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return results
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
	bindAddr := normalizeProbeHost(cfg.BindAddress)
	proxyEngine := strings.ToLower(strings.TrimSpace(cfg.Proxy.Engine))
	if proxyEngine == "" {
		proxyEngine = "native"
	}
	proxyPort := cfg.Proxy.HTTPPort
	if proxyPort <= 0 {
		proxyPort = 80
	}

	// Gather all inputs and deduplicated probe targets before launching bounded parallel probes.
	statuses := api.m.ListStatuses()
	pools := api.ListPHPPools()
	type remoteTunnelEntry struct {
		devboxName string
		tunID      string
		port       int
		remoteAddr string
	}
	var tunnelEntries []remoteTunnelEntry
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
							tunnelEntries = append(tunnelEntries, remoteTunnelEntry{
								devboxName: item.Devbox.Name,
								tunID:      tun.ID,
								port:       tunPort,
								remoteAddr: tun.RemoteAddr,
							})
						}
					}
				}
			}
		}
	}
	dbConns, _ := func() ([]store.DBConnection, error) {
		if deps.DB == nil {
			return nil, nil
		}
		return deps.DB.ListDBConnections()
	}()
	var sites []struct {
		domain     string
		runtime    string
		proxyPort  int
		tlsEnabled bool
		path       string
	}
	if deps.ListSites != nil {
		for _, s := range deps.ListSites() {
			sites = append(sites, struct {
				domain     string
				runtime    string
				proxyPort  int
				tlsEnabled bool
				path       string
			}{s.Domain, s.Runtime, s.ProxyPort, s.TLSEnabled, s.Path})
		}
	}

	probeTargets := make([]topologyProbeTarget, 0, 1+len(statuses)+len(pools)+len(tunnelEntries)+len(dbConns)+len(sites))
	probeTargets = append(probeTargets, topologyProbeTarget{host: bindAddr, port: proxyPort})
	for _, st := range statuses {
		if strings.EqualFold(st.Status, "running") && st.ActivePort > 0 {
			probeTargets = append(probeTargets, topologyProbeTarget{host: bindAddr, port: st.ActivePort})
		}
	}
	for _, pool := range pools {
		if strings.EqualFold(pool.Status, "running") && pool.Port > 0 {
			probeTargets = append(probeTargets, topologyProbeTarget{host: bindAddr, port: pool.Port})
		}
	}
	for _, te := range tunnelEntries {
		if te.port > 0 {
			probeTargets = append(probeTargets, topologyProbeTarget{host: "127.0.0.1", port: te.port})
		}
	}
	for _, c := range dbConns {
		if isLocalHost(c.Host) && c.Port > 0 {
			probeTargets = append(probeTargets, topologyProbeTarget{host: c.Host, port: c.Port})
		}
	}
	for _, site := range sites {
		if site.proxyPort > 0 && isLocalHost(bindAddr) {
			probeTargets = append(probeTargets, topologyProbeTarget{host: bindAddr, port: site.proxyPort})
		}
	}
	latMap := probeLoopbackPortsParallel(probeTargets, topologyProbeMaxWorkers)
	latFor := func(host string, port int) int64 {
		if port <= 0 || port > 65535 {
			return 0
		}
		return latMap[topologyProbeTarget{host: normalizeProbeHost(host), port: port}]
	}

	proxyLatency := latFor(bindAddr, proxyPort)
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
	for _, st := range statuses {
		nodeID := "svc:" + st.ID
		port := st.ActivePort
		var lat int64
		if strings.EqualFold(st.Status, "running") {
			svcRunning[strings.ToLower(st.ID)] = true
			if port > 0 {
				lat = latFor(bindAddr, port)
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
	for _, pool := range pools {
		nodeID := "php:" + pool.Version
		isRunning := strings.EqualFold(pool.Status, "running")
		poolRunningByVer[pool.Version] = isRunning
		var lat int64
		if isRunning && pool.Port > 0 {
			lat = latFor(bindAddr, pool.Port)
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
	for _, te := range tunnelEntries {
		nodeID := "tunnel:" + te.tunID
		lat := latFor("127.0.0.1", te.port)
		recordPort(te.port, nodeID)
		if te.port > 0 {
			tunnelPorts[te.port] = nodeID
		}
		out.Nodes = append(out.Nodes, TopologyNode{
			ID:        nodeID,
			Kind:      "tunnel",
			Label:     te.devboxName + " :" + strconv.Itoa(te.port),
			Status:    "running",
			Port:      te.port,
			LatencyMs: lat,
			Detail:    store.Redact(te.remoteAddr),
		})
	}

	// DB & Redis connections
	for _, c := range dbConns {
		kind := "db"
		if strings.EqualFold(c.Engine, "redis") {
			kind = "redis"
		}
		nodeID := kind + ":" + c.ID
		status := "configured"
		var lat int64
		if isLocalHost(c.Host) && c.Port > 0 {
			lat = latFor(c.Host, c.Port)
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

	// Sites -> Proxy -> PHP Pool
	for _, site := range sites {
		nodeID := "site:" + site.domain
		status := "configured"
		if site.tlsEnabled {
			status = "tls"
		}
		out.Nodes = append(out.Nodes, TopologyNode{
			ID:     nodeID,
			Kind:   "site",
			Label:  site.domain,
			Status: status,
			Port:   site.proxyPort,
			Detail: store.Redact(site.runtime),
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
		if site.proxyPort > 0 && isLocalHost(bindAddr) && latFor(bindAddr, site.proxyPort) == 0 {
			out.Conflicts = append(out.Conflicts, TopologyConflict{
				Kind:     "broken_upstream",
				Severity: "warn",
				Resource: site.domain,
				Message:  fmt.Sprintf("Site %s upstream port %d is not currently listening", site.domain, site.proxyPort),
				Nodes:    []string{nodeID, proxyNodeID},
			})
		}
		if strings.EqualFold(site.runtime, "php") {
			wantPHP := ""
			if site.path != "" {
				if mf, _, merr := config.LoadWorkspaceManifest(site.path); merr == nil && mf != nil {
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
