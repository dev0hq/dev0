package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/doctor"
	"github.com/dev0hq/dev0/internal/gitlocal"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/mailpit"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
	"github.com/dev0hq/dev0/internal/workspace"
)

const (
	daemonActiveWorkspaceKVKey  = "active_workspace"
	daemonMaxMCPProxyRequests   = 200
	daemonMaxMCPProxyBodyLen    = 2048
	daemonTopologyWindowSec     = 60
	daemonMaxWorktreeSlugLen    = 50
	daemonDefaultMailpitAPIPort = 8025
)

var worktreeSlugRe = regexp.MustCompile(`[^a-z0-9-]+`)

func redactDaemonText(s string) string { return store.Redact(s) }

type daemonWorkspaceTrustBackend struct{ db *sql.DB }

func (t *daemonWorkspaceTrustBackend) Get(canon string) (workspace.TrustRecord, bool, error) {
	var rec workspace.TrustRecord
	err := t.db.QueryRowContext(context.Background(),
		`SELECT path, manifest_sha256, approved_at FROM trusted_workspaces WHERE path = ?`, canon,
	).Scan(&rec.Path, &rec.ManifestSHA256, &rec.ApprovedAt)
	if errors.Is(err, sql.ErrNoRows) || isNoSuchTableErr(err) {
		return workspace.TrustRecord{}, false, nil
	}
	if err != nil {
		return workspace.TrustRecord{}, false, err
	}
	return rec, true, nil
}

func (t *daemonWorkspaceTrustBackend) Put(rec workspace.TrustRecord) error {
	_, err := t.db.ExecContext(context.Background(),
		`INSERT INTO trusted_workspaces (path, manifest_sha256, approved_at) VALUES (?, ?, ?)
		 ON CONFLICT(path) DO UPDATE SET manifest_sha256=excluded.manifest_sha256, approved_at=excluded.approved_at`,
		rec.Path, rec.ManifestSHA256, rec.ApprovedAt,
	)
	return err
}

func (t *daemonWorkspaceTrustBackend) Delete(canon string) error {
	_, err := t.db.ExecContext(context.Background(), `DELETE FROM trusted_workspaces WHERE path = ?`, canon)
	return err
}

func (b *dev0dMCPBackend) workspaceTrustStore() *workspace.TrustStore {
	if b.host != nil && b.host.db != nil && b.host.db.SQL() != nil {
		return workspace.NewTrustStore(&daemonWorkspaceTrustBackend{db: b.host.db.SQL()})
	}
	return workspace.NewTrustStore(nil)
}

func (b *dev0dMCPBackend) runDoctorTool() (any, error) {
	cfg := b.loadConfig()
	versions := phpmgr.ScanVersions(b.host.paths.RuntimesDir, nil)
	iniPath := ""
	for _, v := range versions {
		if cfg.ActivePHP != "" && v.Version == cfg.ActivePHP && v.IniPath != "" {
			iniPath = v.IniPath
			break
		}
		if iniPath == "" && v.IniPath != "" {
			iniPath = v.IniPath
		}
	}
	opts := doctor.Options{
		PHPVersions: versions,
	}
	if b.host.mgr != nil {
		opts.Services = b.host.mgr.ListStatuses()
		for _, bin := range b.host.mgr.BinaryPaths() {
			base := strings.ToLower(filepath.Base(bin))
			if base == "nginx.exe" || base == "nginx" {
				opts.NginxExe = bin
				break
			}
		}
	}
	if b.host.secret != nil {
		opts.SecretsHealth = "ok"
	} else {
		opts.SecretsHealth = "unavailable"
	}
	sites := b.host.discoverSitesWithAliases(cfg)
	return doctor.RunWithOptions(cfg, b.host.paths, sites, iniPath, opts), nil
}

func (b *dev0dMCPBackend) runMailpitListTool() (any, error) {
	cfg := b.loadConfig()
	if b.host.mgr != nil {
		for _, st := range b.host.mgr.ListStatuses() {
			if strings.EqualFold(st.ID, "mailpit") && st.Status == "running" {
				port := st.ActivePort
				if port <= 0 && len(st.Ports) > 0 {
					port = st.Ports[0]
				}
				if port <= 0 {
					port = daemonDefaultMailpitAPIPort
				}
				host := strings.TrimSpace(cfg.BindAddress)
				if host == "" || host == "0.0.0.0" {
					host = "127.0.0.1"
				}
				base := fmt.Sprintf("http://%s:%d", host, port)
				if msgs, err := mailpit.ListMessages(base, 50); err == nil {
					return msgs, nil
				}
			}
		}
	}
	if b.host.mailWiring != nil && b.host.mailWiring.Server != nil && b.host.mailWiring.Server.Status().Running {
		return b.host.mailWiring.Server.SearchMessages("", 0, 50).Messages, nil
	}
	return []mailpit.MessageSummary{}, nil
}

func (b *dev0dMCPBackend) buildTopology() map[string]any {
	now := time.Now().UTC().Format(time.RFC3339)
	cfg := b.loadConfig()
	nodes := make([]map[string]any, 0)
	edges := make([]map[string]any, 0)
	conflicts := make([]map[string]any, 0)
	portOwners := make(map[int][]string)

	proxyEngine := strings.ToLower(strings.TrimSpace(cfg.Proxy.Engine))
	if proxyEngine == "" {
		proxyEngine = "native"
	}
	proxyPort := cfg.Proxy.HTTPPort
	if proxyPort <= 0 {
		proxyPort = 80
	}
	proxyID := "proxy:" + proxyEngine
	nodes = append(nodes, map[string]any{
		"id":     proxyID,
		"kind":   "proxy",
		"label":  proxyEngine,
		"status": "configured",
		"port":   proxyPort,
	})
	portOwners[proxyPort] = append(portOwners[proxyPort], proxyID)

	if b.host.mgr != nil {
		for _, st := range b.host.mgr.ListStatuses() {
			nid := "service:" + st.ID
			port := st.ActivePort
			if port <= 0 && len(st.Ports) > 0 {
				port = st.Ports[0]
			}
			nodes = append(nodes, map[string]any{
				"id":     nid,
				"kind":   "service",
				"label":  st.Name,
				"status": st.Status,
				"port":   port,
			})
			if port > 0 && st.Status == "running" {
				portOwners[port] = append(portOwners[port], nid)
			}
		}
	}
	for _, pool := range b.host.ListPHPPools() {
		nid := "php:" + pool.Version
		nodes = append(nodes, map[string]any{
			"id":     nid,
			"kind":   "php-pool",
			"label":  "PHP " + pool.Version,
			"status": pool.Status,
			"port":   pool.Port,
		})
		if pool.Port > 0 && pool.Status == "running" {
			portOwners[pool.Port] = append(portOwners[pool.Port], nid)
		}
	}
	for _, s := range b.host.discoverSitesWithAliases(cfg) {
		nid := "site:" + s.Domain
		nodes = append(nodes, map[string]any{
			"id":     nid,
			"kind":   "site",
			"label":  s.Domain,
			"status": "discovered",
			"port":   s.ProxyPort,
		})
		edges = append(edges, map[string]any{
			"id":     "e:" + nid + "->" + proxyID,
			"from":   nid,
			"to":     proxyID,
			"label":  "http",
			"kind":   "routes",
			"active": true,
		})
	}
	wtCount := 0
	if b.host.db != nil {
		if conns, err := b.host.db.ListDBConnections(); err == nil {
			for _, c := range conns {
				nid := "db:" + c.ID
				nodes = append(nodes, map[string]any{
					"id":     nid,
					"kind":   "database",
					"label":  c.Label,
					"status": c.Engine,
					"port":   c.Port,
				})
			}
		}
		if stacks, err := b.host.db.ListWorktreeStacks(""); err == nil {
			for _, st := range stacks {
				nid := "worktree:" + st.ID
				nodes = append(nodes, map[string]any{
					"id":     nid,
					"kind":   "worktree",
					"label":  st.Domain,
					"status": "active",
				})
				edges = append(edges, map[string]any{
					"id":     "e:" + nid + "->" + proxyID,
					"from":   nid,
					"to":     proxyID,
					"label":  "http",
					"kind":   "routes",
					"active": true,
				})
				wtCount++
			}
		}
	}
	for port, owners := range portOwners {
		if len(owners) > 1 {
			conflicts = append(conflicts, map[string]any{"port": port, "owners": owners})
		}
	}
	sort.Slice(nodes, func(i, j int) bool { return fmt.Sprint(nodes[i]["id"]) < fmt.Sprint(nodes[j]["id"]) })
	sort.Slice(edges, func(i, j int) bool { return fmt.Sprint(edges[i]["id"]) < fmt.Sprint(edges[j]["id"]) })
	return map[string]any{
		"generatedAt":   now,
		"nodes":         nodes,
		"edges":         edges,
		"conflicts":     conflicts,
		"sparklines":    map[string]any{},
		"windowSec":     daemonTopologyWindowSec,
		"worktreeCount": wtCount,
	}
}

func (b *dev0dMCPBackend) readActiveWorkspaceResource() map[string]any {
	empty := map[string]any{"active": false, "path": "", "overlays": []any{}}
	if b.host == nil || b.host.db == nil || b.host.db.SQL() == nil {
		return empty
	}
	activePath, ok, err := b.host.db.GetKV(daemonActiveWorkspaceKVKey)
	if err != nil || !ok || strings.TrimSpace(activePath) == "" {
		return empty
	}
	activePath = strings.TrimSpace(activePath)
	trust, _ := b.workspaceTrustStore().Verify(activePath)
	overlays := make([]map[string]any, 0)
	if manifest, _, mErr := config.LoadWorkspaceManifestV9(activePath); mErr == nil && manifest != nil {
		names := make([]string, 0, len(manifest.Overlays))
		for k := range manifest.Overlays {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			overlays = append(overlays, map[string]any{"name": k, "active": k == manifest.ActiveOverlay})
		}
	}
	return map[string]any{
		"active":   true,
		"path":     activePath,
		"trust":    trust,
		"overlays": overlays,
	}
}

func (b *dev0dMCPBackend) runWorkspaceUpTool(projectDir string) (any, error) {
	if strings.TrimSpace(projectDir) == "" {
		return nil, errors.New("path is required")
	}
	canon, err := workspace.CanonicalProjectPath(projectDir)
	if err != nil {
		return nil, err
	}
	manifest, _, err := config.LoadWorkspaceManifest(canon)
	if err != nil {
		return nil, err
	}
	if manifest == nil {
		return nil, errors.New("no .dev0.json manifest found")
	}
	if _, err := b.workspaceTrustStore().Verify(canon); err != nil {
		return nil, err
	}
	trust, _ := b.workspaceTrustStore().Verify(canon)
	if !trust.Trusted {
		reason := trust.Reason
		if reason == "" {
			reason = "workspace is not trusted"
		}
		return nil, fmt.Errorf("workspace %q trust check failed: %s", canon, reason)
	}
	res := map[string]any{
		"action":          "up",
		"path":            canon,
		"active":          true,
		"trusted":         true,
		"servicesStarted": []string{},
		"errors":          []string{},
	}
	running := make(map[string]bool)
	if b.host.mgr != nil {
		for _, st := range b.host.mgr.ListStatuses() {
			if strings.EqualFold(st.Status, "running") {
				running[strings.ToLower(st.ID)] = true
			}
		}
	}
	started := make([]string, 0)
	errs := make([]string, 0)
	for _, rawID := range manifest.Services {
		id := strings.ToLower(strings.TrimSpace(rawID))
		if id == "" || running[id] {
			continue
		}
		if b.host.mgr == nil {
			errs = append(errs, fmt.Sprintf("start service %q: service manager unavailable", id))
			continue
		}
		if _, sErr := b.host.mgr.Start(id); sErr != nil {
			errs = append(errs, fmt.Sprintf("start service %q: %v", id, sErr))
			continue
		}
		started = append(started, id)
	}
	if wantPHP := strings.TrimSpace(manifest.Runtimes.PHP); wantPHP != "" {
		if _, pErr := b.host.StartPHPPool(wantPHP); pErr != nil {
			errs = append(errs, fmt.Sprintf("start php pool %q: %v", wantPHP, pErr))
		}
	}
	if b.host.db != nil && b.host.db.SQL() != nil {
		_ = b.host.db.SetKV(daemonActiveWorkspaceKVKey, canon)
	}
	res["servicesStarted"] = started
	res["errors"] = errs
	return res, nil
}

func (b *dev0dMCPBackend) runProxyRecentRequestsTool(limit int) any {
	if limit <= 0 {
		limit = 50
	}
	if limit > daemonMaxMCPProxyRequests {
		limit = daemonMaxMCPProxyRequests
	}
	tp := b.host.TrafficProxy()
	if tp == nil {
		return map[string]any{"requests": []httpclient.CapturedExchange{}, "count": 0}
	}
	raw := tp.List(limit)
	if len(raw) > limit {
		raw = raw[:limit]
	}
	redacted := make([]httpclient.CapturedExchange, len(raw))
	for i, ex := range raw {
		redacted[i] = sanitizeDaemonCapturedExchange(ex)
	}
	return map[string]any{"requests": redacted, "count": len(redacted)}
}

func isDaemonSensitiveHeader(k string) bool {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "authorization", "proxy-authorization", "cookie", "set-cookie", "x-api-key", "x-auth-token", "private-token", "x-csrf-token":
		return true
	default:
		return false
	}
}

func sanitizeDaemonHeaders(in map[string]string) map[string]string {
	if len(in) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if isDaemonSensitiveHeader(k) {
			out[k] = "[REDACTED]"
		} else {
			out[k] = store.Redact(v)
		}
	}
	return out
}

func truncateDaemonBody(body string) (string, bool) {
	red := store.Redact(body)
	if len(red) <= daemonMaxMCPProxyBodyLen {
		return red, false
	}
	return red[:daemonMaxMCPProxyBodyLen] + "…", true
}

func sanitizeDaemonCapturedExchange(ex httpclient.CapturedExchange) httpclient.CapturedExchange {
	reqBody, reqTrunc := truncateDaemonBody(ex.ReqBody)
	respBody, respTrunc := truncateDaemonBody(ex.RespBody)
	return httpclient.CapturedExchange{
		ID:          ex.ID,
		Method:      ex.Method,
		URL:         store.Redact(ex.URL),
		Host:        ex.Host,
		StatusCode:  ex.StatusCode,
		DurationMs:  ex.DurationMs,
		ReqHeaders:  sanitizeDaemonHeaders(ex.ReqHeaders),
		ReqBody:     reqBody,
		RespHeaders: sanitizeDaemonHeaders(ex.RespHeaders),
		RespBody:    respBody,
		CapturedAt:  ex.CapturedAt,
		Truncated:   ex.Truncated || reqTrunc || respTrunc,
	}
}

func daemonWorktreeSlug(branch string) string {
	s := strings.ToLower(strings.TrimSpace(branch))
	s = worktreeSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > daemonMaxWorktreeSlugLen {
		s = strings.TrimRight(s[:daemonMaxWorktreeSlugLen], "-")
	}
	if s == "" {
		return "wt"
	}
	return s
}

func (b *dev0dMCPBackend) runWorktreeProvisionTool(ctx context.Context, args map[string]any) (any, error) {
	if b.host.db == nil {
		return nil, errors.New("metadata database unavailable")
	}
	siteRef, _ := args["site"].(string)
	branch, _ := args["branch"].(string)
	siteRef = strings.TrimSpace(siteRef)
	branch = strings.TrimSpace(branch)
	if siteRef == "" || branch == "" {
		return nil, errors.New("site and branch are required")
	}
	cfg := b.loadConfig()
	var parent *vhosts.Site
	for _, s := range b.host.discoverSitesWithAliases(cfg) {
		if strings.EqualFold(s.ID, siteRef) || strings.EqualFold(s.Domain, siteRef) || strings.EqualFold(s.Name, siteRef) {
			cp := s
			parent = &cp
			break
		}
	}
	if parent == nil {
		return nil, fmt.Errorf("site %q not found", siteRef)
	}
	wwwRoot := filepath.Dir(parent.Path)
	wtCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	wtPath, err := gitlocal.CheckoutBranchWorktree(wtCtx, parent.Path, branch, wwwRoot)
	if err != nil {
		return nil, err
	}
	slug := daemonWorktreeSlug(branch)
	domain := slug + "." + parent.Domain
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	id := "wt-" + hex.EncodeToString(rnd[:])
	enableTLS, _ := args["enableTls"].(bool)
	var certFile, keyFile string
	if enableTLS || parent.TLSEnabled {
		if cf, kf, _, tErr := vhosts.EnsureSiteCert(b.host.paths.CertsDir, domain, nil, cfg.TLD); tErr == nil {
			certFile, keyFile = cf, kf
			enableTLS = true
		}
	}
	redisPrefix, _ := args["redisPrefix"].(string)
	dbConnID, _ := args["dbConnId"].(string)
	stack := store.WorktreeStack{
		ID:           id,
		SiteID:       parent.ID,
		SiteDomain:   parent.Domain,
		RepoPath:     parent.Path,
		Branch:       branch,
		Slug:         slug,
		WorktreePath: wtPath,
		Domain:       domain,
		TLSEnabled:   enableTLS,
		CertFile:     certFile,
		KeyFile:      keyFile,
		DBConnID:     strings.TrimSpace(dbConnID),
		RedisPrefix:  strings.TrimSpace(redisPrefix),
	}
	if err := b.host.db.SaveWorktreeStack(stack); err != nil {
		return nil, err
	}
	_ = b.host.db.SaveRegisteredSite(store.RegisteredSite{
		ID:         id,
		Domain:     domain,
		Path:       wtPath,
		Runtime:    parent.Runtime,
		ProxyPort:  parent.ProxyPort,
		TLSEnabled: enableTLS,
	})
	return stack, nil
}

func (b *dev0dMCPBackend) runWorktreeTeardownTool(ctx context.Context, args map[string]any) (any, error) {
	if b.host.db == nil {
		return nil, errors.New("metadata database unavailable")
	}
	stackID, _ := args["stackId"].(string)
	stackID = strings.TrimSpace(stackID)
	if stackID == "" {
		return nil, errors.New("stackId is required")
	}
	wt, found, err := b.host.db.GetWorktreeStack(stackID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("worktree stack %q not found", stackID)
	}
	if wt.DBConnID != "" && b.isConnIDProd(wt.DBConnID) {
		return nil, fmt.Errorf("blocked: worktree stack %q references a production database connection", stackID)
	}
	force, _ := args["force"].(bool)
	wtCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := gitlocal.RemoveWorktree(wtCtx, wt.RepoPath, wt.WorktreePath, force); err != nil && !force {
		return nil, err
	}
	_ = b.host.db.DeleteWorktreeStack(stackID)
	_ = b.host.db.DeleteRegisteredSite(stackID)
	return map[string]any{"removed": true, "stackId": stackID}, nil
}

func (b *dev0dMCPBackend) runHTTPCollectionTool(ctx context.Context, args map[string]any) (any, error) {
	if b.host.db == nil || b.host.db.SQL() == nil {
		return nil, errors.New("metadata database unavailable")
	}
	colID, _ := args["collectionId"].(string)
	colID = strings.TrimSpace(colID)
	if colID == "" {
		return nil, errors.New("collectionId is required")
	}
	var colName string
	err := b.host.db.SQL().QueryRowContext(ctx, `SELECT name FROM http_collections WHERE id = ?`, colID).Scan(&colName)
	if errors.Is(err, sql.ErrNoRows) || isNoSuchTableErr(err) {
		return nil, fmt.Errorf("collection %q not found", colID)
	}
	if err != nil {
		return nil, err
	}
	rows, err := b.host.db.SQL().QueryContext(ctx, `SELECT id, name, request_json FROM http_requests WHERE collection_id = ? ORDER BY name`, colID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	steps := make([]httpclient.CollectionStep, 0)
	for rows.Next() {
		var rid, name, raw string
		if err := rows.Scan(&rid, &name, &raw); err != nil {
			continue
		}
		var req httpclient.Request
		if json.Unmarshal([]byte(raw), &req) != nil {
			continue
		}
		steps = append(steps, httpclient.CollectionStep{RequestID: rid, Name: name, Request: req})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("collection %q has no saved requests", colName)
	}
	envID, _ := args["envId"].(string)
	envID = strings.TrimSpace(envID)
	envVars := map[string]string{}
	if envID != "" {
		var rawVars string
		if err := b.host.db.SQL().QueryRowContext(ctx, `SELECT variables_json FROM http_environments WHERE id = ?`, envID).Scan(&rawVars); err == nil {
			_ = json.Unmarshal([]byte(rawVars), &envVars)
		}
	}
	stopOnErr, _ := args["stopOnError"].(bool)
	res, _ := httpclient.RunCollection(ctx, steps, httpclient.CollectionRunOptions{
		CollectionID:   colID,
		CollectionName: colName,
		EnvironmentID:  envID,
		EnvVars:        envVars,
		StopOnError:    stopOnErr,
	}, nil)
	return res, nil
}

func (b *dev0dMCPBackend) IsProdCall(tool string, rawArgs json.RawMessage) bool {
	trimmed := bytes.TrimSpace(rawArgs)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	var args map[string]any
	if err := json.Unmarshal(trimmed, &args); err != nil {
		return true
	}
	if v, ok := args["confirmProd"].(bool); ok && v {
		return true
	}
	for k, raw := range args {
		val, ok := raw.(string)
		if !ok {
			continue
		}
		s := strings.TrimSpace(val)
		if s == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "env", "environment", "overlay":
			if db.IsProdEnv(s) {
				return true
			}
		case "serviceid":
			if isProdServiceID(s) {
				return true
			}
		case "connid", "sourceconnid", "targetconnid", "dbconnid", "connectionid":
			if b.isConnIDProd(s) {
				return true
			}
		case "stackid":
			if b.isStackIDProd(s) {
				return true
			}
		case "remoteid":
			if b.isRemoteIDProd(s) {
				return true
			}
		}
	}
	if strings.EqualFold(strings.TrimSpace(tool), "service_restart") && b.host != nil && b.host.mgr != nil {
		if sid, ok := args["serviceId"].(string); ok && strings.TrimSpace(sid) != "" {
			cleanSID := strings.TrimSpace(sid)
			for _, st := range b.host.mgr.ListStatuses() {
				if strings.EqualFold(st.ID, cleanSID) && (isProdServiceID(st.ID) || isProdServiceID(st.Name)) {
					return true
				}
			}
		}
	}
	return false
}
