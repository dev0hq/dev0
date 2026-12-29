package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/gitlocal"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/mcpcore"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

const (
	maxMCPProxyRequests    = 200
	maxMCPProxyBodyPreview = 2048
)

func (a *App) listAllMCPResources() []mcpResourceSpec {
	src := mcpcore.AllResources()
	out := make([]mcpResourceSpec, len(src))
	for i, r := range src {
		out[i] = mcpResourceSpec{
			URI:         r.URI,
			Name:        r.Name,
			Description: r.Description,
			MimeType:    r.MimeType,
		}
	}
	return out
}

func (a *App) requireHTTPModule() (*HTTPModule, error) {
	if a.host == nil {
		return nil, moduleDisabledError("http")
	}
	modAny, ok := a.host.Get("http")
	if !ok {
		return nil, moduleDisabledError("http")
	}
	hm, ok := modAny.(*HTTPModule)
	if !ok {
		return nil, fmt.Errorf("http module unavailable")
	}
	return hm, nil
}

func (a *App) requireRemotesModule() (*RemotesModule, error) {
	if a.host == nil {
		return nil, moduleDisabledError("remotes")
	}
	modAny, ok := a.host.Get("remotes")
	if !ok {
		return nil, moduleDisabledError("remotes")
	}
	rm, ok := modAny.(*RemotesModule)
	if !ok {
		return nil, fmt.Errorf("remotes module unavailable")
	}
	return rm, nil
}

func (a *App) requirePluginsModule() (*PluginsModule, error) {
	if a.host == nil {
		return nil, moduleDisabledError("plugins")
	}
	modAny, ok := a.host.Get("plugins")
	if !ok {
		return nil, moduleDisabledError("plugins")
	}
	pm, ok := modAny.(*PluginsModule)
	if !ok {
		return nil, fmt.Errorf("plugins module unavailable")
	}
	return pm, nil
}

func (a *App) requireWorkspacesModule() (*WorkspacesModule, error) {
	if a.host == nil {
		return nil, moduleDisabledError("workspaces")
	}
	modAny, ok := a.host.Get("workspaces")
	if !ok {
		return nil, moduleDisabledError("workspaces")
	}
	wm, ok := modAny.(*WorkspacesModule)
	if !ok {
		return nil, fmt.Errorf("workspaces module unavailable")
	}
	return wm, nil
}

func (a *App) callMCPV6Tool(name string, args map[string]any) (any, bool, error) {
	strArg := func(key string) string {
		if v, ok := args[key].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	boolArg := func(key string) bool {
		if v, ok := args[key].(bool); ok {
			return v
		}
		return false
	}
	intArg := func(key string, def, maxV int) int {
		if v, ok := args[key].(float64); ok && int(v) > 0 {
			if int(v) > maxV {
				return maxV
			}
			return int(v)
		}
		return def
	}

	switch name {
	case "topology_get":
		if sm := a.servicesMod(); sm != nil {
			return sm.api.GetStackTopologySparklines(), true, nil
		}
		return StackTopologyV7{
			StackTopology: StackTopology{
				GeneratedAt: time.Now().UTC().Format(time.RFC3339),
				Nodes:       []TopologyNode{},
				Edges:       []TopologyEdge{},
				Conflicts:   []TopologyConflict{},
			},
			Sparklines: map[string]TopologyNodeSparkline{},
			WindowSec:  topologySparklineWindowSec,
		}, true, nil

	case "db_explain":
		connID := strArg("connId")
		sqlText := strArg("sql")
		if connID == "" || sqlText == "" {
			return nil, true, fmt.Errorf("connId and sql are required")
		}
		dm, err := a.requireDBModule()
		if err != nil {
			return nil, true, err
		}
		res, err := dm.api.ExplainDBQueryPlan(connID, strArg("database"), sqlText, boolArg("analyze"), boolArg("confirmProd"))
		return res, true, err

	case "db_diff_schema":
		src := strArg("sourceConnId")
		tgt := strArg("targetConnId")
		if src == "" || tgt == "" {
			return nil, true, fmt.Errorf("sourceConnId and targetConnId are required")
		}
		dm, err := a.requireDBModule()
		if err != nil {
			return nil, true, err
		}
		res, err := dm.api.DiffDBSchemas(src, tgt)
		return res, true, err

	case "git_worktree_list":
		siteFilter := strArg("site")
		stm := a.sitesMod()
		if stm == nil {
			return nil, true, moduleDisabledError("sites")
		}
		stacks, err := stm.api.ListWorktreeStacks(siteFilter)
		if err != nil {
			return nil, true, err
		}
		gitWTs := make([]gitlocal.WorktreeInfo, 0)
		if siteFilter != "" {
			if parent, perr := stm.resolveWorktreeParentSite(siteFilter); perr == nil && parent.Path != "" {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				if list, lerr := gitlocal.ListWorktrees(ctx, parent.Path); lerr == nil {
					gitWTs = list
				}
				cancel()
			}
		}
		return map[string]any{
			"stacks":       stacks,
			"gitWorktrees": gitWTs,
		}, true, nil

	case "remote_services_status":
		rm, err := a.requireRemotesModule()
		if err != nil {
			return nil, true, err
		}
		remoteID := strArg("remoteId")
		if remoteID == "" {
			res, err := rm.api.ListRemotesWithTrust()
			return res, true, err
		}
		res, err := rm.api.CheckRemoteStatus(remoteID)
		return res, true, err

	case "proxy_recent_requests":
		limit := intArg("limit", 50, maxMCPProxyRequests)
		hm, err := a.requireHTTPModule()
		if err != nil {
			return nil, true, err
		}
		raw := hm.api.ListCapturedTraffic(limit)
		if len(raw) > limit {
			raw = raw[:limit]
		}
		redacted := make([]httpclient.CapturedExchange, len(raw))
		for i, ex := range raw {
			redacted[i] = sanitizeMCPCapturedExchange(ex)
		}
		return map[string]any{
			"requests": redacted,
			"count":    len(redacted),
		}, true, nil

	case "worktree_provision":
		site := strArg("site")
		branch := strArg("branch")
		if site == "" || branch == "" {
			return nil, true, fmt.Errorf("site and branch are required")
		}
		stm := a.sitesMod()
		if stm == nil {
			return nil, true, moduleDisabledError("sites")
		}
		res, err := stm.api.ProvisionWorktreeStack(WorktreeStackRequest{
			Site:        site,
			Branch:      branch,
			CloneDB:     boolArg("cloneDb"),
			DBConnID:    strArg("dbConnId"),
			EnableTLS:   boolArg("enableTls"),
			RedisPrefix: strArg("redisPrefix"),
		})
		return res, true, err

	case "worktree_teardown":
		stackID := strArg("stackId")
		if stackID == "" {
			return nil, true, fmt.Errorf("stackId is required")
		}
		stm := a.sitesMod()
		if stm == nil {
			return nil, true, moduleDisabledError("sites")
		}
		if err := stm.api.TeardownWorktreeStack(stackID, boolArg("force")); err != nil {
			return nil, true, err
		}
		return map[string]any{"removed": true, "stackId": stackID}, true, nil

	case "http_run_collection":
		colID := strArg("collectionId")
		if colID == "" {
			return nil, true, fmt.Errorf("collectionId is required")
		}
		hm, err := a.requireHTTPModule()
		if err != nil {
			return nil, true, err
		}
		res, err := hm.api.RunHTTPCollection(colID, strArg("envId"), boolArg("stopOnError"))
		return res, true, err

	default:
		return nil, false, nil
	}
}

func isSensitiveHeaderName(k string) bool {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "authorization", "proxy-authorization", "cookie", "set-cookie", "x-api-key", "x-auth-token", "private-token", "x-csrf-token":
		return true
	default:
		return false
	}
}

func sanitizeMCPHeaders(in map[string]string) map[string]string {
	if len(in) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if isSensitiveHeaderName(k) {
			out[k] = "[REDACTED]"
		} else {
			out[k] = store.Redact(v)
		}
	}
	return out
}

func truncateMCPBody(body string) (string, bool) {
	red := store.Redact(body)
	if len(red) <= maxMCPProxyBodyPreview {
		return red, false
	}
	return red[:maxMCPProxyBodyPreview] + "…", true
}

func sanitizeMCPCapturedExchange(ex httpclient.CapturedExchange) httpclient.CapturedExchange {
	reqBody, reqTrunc := truncateMCPBody(ex.ReqBody)
	respBody, respTrunc := truncateMCPBody(ex.RespBody)
	return httpclient.CapturedExchange{
		ID:          ex.ID,
		Method:      ex.Method,
		URL:         store.Redact(ex.URL),
		Host:        ex.Host,
		StatusCode:  ex.StatusCode,
		DurationMs:  ex.DurationMs,
		ReqHeaders:  sanitizeMCPHeaders(ex.ReqHeaders),
		ReqBody:     reqBody,
		RespHeaders: sanitizeMCPHeaders(ex.RespHeaders),
		RespBody:    respBody,
		CapturedAt:  ex.CapturedAt,
		Truncated:   ex.Truncated || reqTrunc || respTrunc,
	}
}

func isSensitiveEnvKey(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	if upper == "" {
		return false
	}
	for _, needle := range []string{
		"SECRET", "PASSWORD", "PASSWD", "PASS", "PWD", "TOKEN", "API_KEY", "APIKEY",
		"APP_KEY", "PRIVATE_KEY", "ACCESS_KEY", "PRIVATE", "AUTH", "CREDENTIAL",
		"DSN", "SIGNING", "SALT", "SESSION", "COOKIE", "CSRF", "CERT", "WEBHOOK",
		"BEARER", "OAUTH", "CLIENT_KEY", "ENCRYPTION",
	} {
		if strings.Contains(upper, needle) {
			return true
		}
	}
	return strings.HasSuffix(upper, "_KEY") || upper == "KEY"
}

func redactEnvSnapshot(content string) (map[string]string, int) {
	env := make(map[string]string)
	redactedCount := 0
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	for _, line := range strings.Split(normalized, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		trimmed = strings.TrimPrefix(trimmed, "export ")
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		val := strings.TrimSpace(v)
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if isSensitiveEnvKey(key) {
			env[key] = "[REDACTED]"
			redactedCount++
			continue
		}
		sc := store.Redact(val)
		if sc != val {
			redactedCount++
		}
		env[key] = sc
	}
	return env, redactedCount
}

func parseSiteEnvResourceURI(uri string) (string, bool) {
	return mcpcore.ParseSiteEnvResourceURI(uri)
}

func (a *App) readMCPV6Resource(uri string) (any, bool, error) {
	switch uri {
	case "dev0://topology":
		if sm := a.servicesMod(); sm != nil {
			return sm.api.GetStackTopologySparklines(), true, nil
		}
		return StackTopologyV7{
			StackTopology: StackTopology{
				GeneratedAt: time.Now().UTC().Format(time.RFC3339),
				Nodes:       []TopologyNode{},
				Edges:       []TopologyEdge{},
				Conflicts:   []TopologyConflict{},
			},
			Sparklines: map[string]TopologyNodeSparkline{},
			WindowSec:  topologySparklineWindowSec,
		}, true, nil

	case "dev0://workspace/active":
		wm, err := a.requireWorkspacesModule()
		if err != nil {
			return map[string]any{"active": false, "path": "", "overlays": []WorkspaceOverlayInfo{}}, true, nil
		}
		activePath, err := wm.api.ActiveWorkspace()
		if err != nil || strings.TrimSpace(activePath) == "" {
			return map[string]any{"active": false, "path": "", "overlays": []WorkspaceOverlayInfo{}}, true, nil
		}
		status, _ := wm.api.WorkspaceStatus(activePath)
		overlays, _ := wm.api.ListWorkspaceOverlays(activePath)
		if overlays == nil {
			overlays = []WorkspaceOverlayInfo{}
		}
		return map[string]any{
			"active":   true,
			"path":     activePath,
			"trust":    status,
			"overlays": overlays,
		}, true, nil
	}

	if domain, ok := parseSiteEnvResourceURI(uri); ok {
		stm := a.sitesMod()
		if stm == nil {
			return nil, true, moduleDisabledError("sites")
		}
		var matched *vhosts.Site
		for _, s := range stm.ListSites() {
			if strings.EqualFold(s.Domain, domain) {
				cp := s
				matched = &cp
				break
			}
		}
		if matched == nil {
			return nil, true, fmt.Errorf("site %q not found", domain)
		}
		raw, err := vhosts.ReadEnv(matched.Path)
		if err != nil {
			return nil, true, fmt.Errorf("read site .env: %w", err)
		}
		envMap, redactedCount := redactEnvSnapshot(raw)
		return map[string]any{
			"domain":        matched.Domain,
			"exists":        raw != "",
			"env":           envMap,
			"redactedCount": redactedCount,
		}, true, nil
	}

	return nil, false, nil
}
