package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/gitlocal"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

const (
	maxMCPProxyRequests    = 200
	maxMCPProxyBodyPreview = 2048
	mcpSiteEnvResourcePref = "dev0://site/"
	mcpSiteEnvResourceSuff = "/env"
)

func mcpV6Tools() []mcpToolSpec {
	return []mcpToolSpec{
		{
			Name:        "topology_get",
			Description: "Return the live stack topology graph including worktree nodes and 60s latency/error sparklines (read-only).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "db_explain",
			Description: "Run EXPLAIN (or rollback-wrapped EXPLAIN ANALYZE) against a saved DB connection (read-only; confirmProd enforced).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"connId", "sql"},
				"properties": map[string]any{
					"connId":      map[string]any{"type": "string"},
					"database":    map[string]any{"type": "string"},
					"sql":         map[string]any{"type": "string"},
					"analyze":     map[string]any{"type": "boolean"},
					"confirmProd": map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        "db_diff_schema",
			Description: "Compare database schemas between two saved connections (read-only).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"sourceConnId", "targetConnId"},
				"properties": map[string]any{
					"sourceConnId": map[string]any{"type": "string"},
					"targetConnId": map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "git_worktree_list",
			Description: "List persisted ephemeral worktree stacks and matching Git worktrees (read-only).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"site": map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "remote_services_status",
			Description: "List saved remote devboxes with trust status, or query live services on a SHA-256 trusted remoteId (read-only).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"remoteId": map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "proxy_recent_requests",
			Description: "List recent secret-redacted captured proxy exchanges (read-only, capped at 200).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limit": map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name:        "worktree_provision",
			Description: "Provision an ephemeral branch worktree stack (opt-in interactive-write; requires human approval).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"site", "branch"},
				"properties": map[string]any{
					"site":        map[string]any{"type": "string"},
					"branch":      map[string]any{"type": "string"},
					"cloneDb":     map[string]any{"type": "boolean"},
					"dbConnId":    map[string]any{"type": "string"},
					"enableTls":   map[string]any{"type": "boolean"},
					"redisPrefix": map[string]any{"type": "string"},
				},
			},
			mutating: true,
		},
		{
			Name:        "worktree_teardown",
			Description: "Tear down an ephemeral branch worktree stack (opt-in interactive-write; prod DB guard and human approval enforced).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"stackId"},
				"properties": map[string]any{
					"stackId": map[string]any{"type": "string"},
					"force":   map[string]any{"type": "boolean"},
				},
			},
			mutating: true,
		},
		{
			Name:        "http_run_collection",
			Description: "Execute a saved HTTP collection against an environment (opt-in interactive-write; requires human approval).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"collectionId"},
				"properties": map[string]any{
					"collectionId": map[string]any{"type": "string"},
					"envId":        map[string]any{"type": "string"},
					"stopOnError":  map[string]any{"type": "boolean"},
				},
			},
			mutating: true,
		},
	}
}

func mcpV6Resources() []mcpResourceSpec {
	return []mcpResourceSpec{
		{
			URI:         "dev0://topology",
			Name:        "Stack Topology",
			Description: "Live stack topology graph with worktree nodes and 60s sparklines (JSON, secret-redacted).",
			MimeType:    "application/json",
		},
		{
			URI:         "dev0://workspace/active",
			Name:        "Active Workspace",
			Description: "Active workspace path, trust status, and declared overlays (JSON, secret-redacted).",
			MimeType:    "application/json",
		},
		{
			URI:         "dev0://site/{domain}/env",
			Name:        "Site Environment (Redacted)",
			Description: "Secret-redacted .env key/value snapshot for a discovered local site (dev0://site/<domain>/env).",
			MimeType:    "application/json",
		},
	}
}

func (a *App) listAllMCPResources() []mcpResourceSpec {
	return append(mcpResources(), mcpV6Resources()...)
}

func mcpV6Prompts() []mcpPromptSpec {
	return []mcpPromptSpec{
		{
			Name:        "diagnose_502",
			Description: "Diagnose HTTP 502 Bad Gateway errors using topology, recent proxy requests, and logs.",
			Arguments: []mcpPromptArg{
				{
					Name:        "domain",
					Description: "Optional local site domain experiencing 502 errors.",
					Required:    false,
				},
			},
		},
		{
			Name:        "review_pr_locally",
			Description: "Review a pull request locally using git worktree stacks, topology, and diagnostics.",
			Arguments: []mcpPromptArg{
				{
					Name:        "site",
					Description: "Local site domain or name.",
					Required:    false,
				},
				{
					Name:        "branch",
					Description: "Branch name to inspect or spin up as a worktree stack.",
					Required:    false,
				},
			},
		},
		{
			Name:        "analyze_slow_sql",
			Description: "Analyze a slow SQL query using db_explain and schema inspection under Safe Mode.",
			Arguments: []mcpPromptArg{
				{
					Name:        "connId",
					Description: "Saved database connection ID.",
					Required:    true,
				},
				{
					Name:        "sql",
					Description: "Read-only SQL query to explain and analyze.",
					Required:    true,
				},
			},
		},
	}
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
	if !strings.HasPrefix(uri, mcpSiteEnvResourcePref) || !strings.HasSuffix(uri, mcpSiteEnvResourceSuff) {
		return "", false
	}
	domain := strings.TrimSuffix(strings.TrimPrefix(uri, mcpSiteEnvResourcePref), mcpSiteEnvResourceSuff)
	domain = strings.TrimSpace(domain)
	if domain == "" || strings.ContainsAny(domain, `/\`) || strings.Contains(domain, "..") {
		return "", false
	}
	return domain, true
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

func getMCPV6Prompt(name string, args map[string]string) (map[string]any, bool, error) {
	argVal := func(k string) string {
		if args == nil {
			return ""
		}
		return strings.TrimSpace(args[k])
	}
	switch name {
	case "diagnose_502":
		domain := argVal("domain")
		target := "the local proxy stack"
		if domain != "" {
			target = fmt.Sprintf("local site %q", store.Redact(domain))
		}
		text := fmt.Sprintf(
			"Diagnose 502 Bad Gateway errors on %s using read-only dev0 MCP tools/resources: call topology_get (or read dev0://topology), call proxy_recent_requests for recent 5xx exchanges, read dev0://logs/recent, check PHP pool/service statuses, and propose the smallest safe fix.",
			target,
		)
		return map[string]any{
			"description": "Diagnose HTTP 502 Bad Gateway errors using topology, recent proxy requests, and logs.",
			"messages": []map[string]any{
				{"role": "user", "content": map[string]any{"type": "text", "text": text}},
			},
		}, true, nil

	case "review_pr_locally":
		site := argVal("site")
		branch := argVal("branch")
		scope := "the active workspace"
		if site != "" && branch != "" {
			scope = fmt.Sprintf("site %q branch %q", store.Redact(site), store.Redact(branch))
		} else if site != "" {
			scope = fmt.Sprintf("site %q", store.Redact(site))
		}
		text := fmt.Sprintf(
			"Review %s locally using dev0 MCP tools: inspect git_worktree_list, read dev0://workspace/active and dev0://topology, inspect schema drift via db_diff_schema if relevant, and report findings. Do not run mutating tools without explicit approval.",
			scope,
		)
		return map[string]any{
			"description": "Review a pull request locally using git worktree stacks, topology, and diagnostics.",
			"messages": []map[string]any{
				{"role": "user", "content": map[string]any{"type": "text", "text": text}},
			},
		}, true, nil

	case "analyze_slow_sql":
		connID := argVal("connId")
		sqlText := argVal("sql")
		if connID == "" || sqlText == "" {
			return nil, true, fmt.Errorf("connId and sql arguments are required")
		}
		text := fmt.Sprintf(
			"Analyze this slow SQL query on connection %q using read-only db_explain (do not pass analyze=true on prod without explicit confirmProd=true) and db_table_schema. Identify full scans, missing indexes, join amplification, and safe optimizations:\n\n%s",
			store.Redact(connID),
			store.Redact(sqlText),
		)
		return map[string]any{
			"description": "Analyze a slow SQL query using db_explain and schema inspection under Safe Mode.",
			"messages": []map[string]any{
				{"role": "user", "content": map[string]any{"type": "text", "text": text}},
			},
		}, true, nil

	default:
		return nil, false, nil
	}
}
