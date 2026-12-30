package app

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/vhosts"
)

const (
	// MCPPolicyAllowOnce permits a single non-production interactive-write call for a specific tool.
	MCPPolicyAllowOnce = "once"
	// MCPPolicyAllowSession permits non-production interactive-write calls for a specific tool
	// until TTL expiry, cleared, or until the MCP hub stops. Never bypasses prod confirmation or ErrMCPNoGUIApprover.
	MCPPolicyAllowSession = "session"
	// defaultMCPSessionRuleTTL bounds in-memory non-prod session rules when no explicit TTL is configured.
	defaultMCPSessionRuleTTL = 30 * time.Minute
	// maxMCPSessionRuleTTL hard-caps in-memory non-prod session rule lifetimes.
	maxMCPSessionRuleTTL = 4 * time.Hour
)

// MCPToolSessionRule describes an in-memory, session-scoped non-prod approval rule for one MCP tool.
// Rules are never persisted to disk, expire after TTL, and never bypass production confirmation or headless fail-closed guards.
type MCPToolSessionRule struct {
	Tool          string `json:"tool"`
	Scope         string `json:"scope"` // "once" | "session"
	NonProdOnly   bool   `json:"nonProdOnly"`
	CreatedAt     string `json:"createdAt"`
	ExpiresAt     string `json:"expiresAt,omitempty"`
	TTLMinutes    int    `json:"ttlMinutes,omitempty"`
	UsesRemaining int    `json:"usesRemaining"` // 1 for "once", -1 for "session"
}

func (a *App) resolveMCPSessionRuleTTL(ttlMinutes int) time.Duration {
	maxTTL := maxMCPSessionRuleTTL
	defTTL := defaultMCPSessionRuleTTL
	if a != nil {
		if cfgMax := a.getConfig().MCP.Policy.MaxSessionRuleTTLMin; cfgMax > 0 {
			candidate := time.Duration(cfgMax) * time.Minute
			if candidate < maxTTL {
				maxTTL = candidate
			}
			if candidate < defTTL {
				defTTL = candidate
			}
		}
	}
	if ttlMinutes <= 0 {
		return defTTL
	}
	req := time.Duration(ttlMinutes) * time.Minute
	if req > maxTTL {
		return maxTTL
	}
	return req
}

func isMCPSessionRuleExpired(rule *MCPToolSessionRule, now time.Time) bool {
	if rule == nil {
		return true
	}
	if strings.TrimSpace(rule.ExpiresAt) == "" {
		return false
	}
	exp, err := time.Parse(time.RFC3339, rule.ExpiresAt)
	if err != nil {
		// Malformed expiry fails closed.
		return true
	}
	return !now.Before(exp)
}

func normalizeMCPPolicyScope(scope string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case MCPPolicyAllowOnce:
		return MCPPolicyAllowOnce, nil
	case MCPPolicyAllowSession:
		return MCPPolicyAllowSession, nil
	default:
		return "", fmt.Errorf("invalid session rule scope %q (expected %q or %q)", scope, MCPPolicyAllowOnce, MCPPolicyAllowSession)
	}
}

func validateMCPPolicyToolName(tool string) (string, error) {
	t := strings.TrimSpace(tool)
	if t == "" {
		return "", errors.New("tool name is required")
	}
	if strings.Contains(t, "*") {
		return "", errors.New("wildcard tool rules are not permitted; specify an exact tool name")
	}
	return t, nil
}

const maxMCPProdCheckDepth = 8

func isProdServiceID(id string) bool {
	low := strings.ToLower(strings.TrimSpace(id))
	if low == "" {
		return false
	}
	if isMCPProdEnv(low) {
		return true
	}
	for _, seg := range strings.FieldsFunc(low, func(r rune) bool {
		return r == '-' || r == '_' || r == ':' || r == '.' || r == '/' || r == ' '
	}) {
		if seg == "prod" || seg == "production" {
			return true
		}
	}
	return false
}

func isMCPEnvArgKey(key string) bool {
	low := strings.ToLower(strings.TrimSpace(key))
	switch low {
	case "env", "environment", "overlay", "stage", "target", "envname", "profile":
		return true
	}
	return strings.HasSuffix(low, "_env") || (len(low) > 3 && strings.HasSuffix(low, "env"))
}

func (a *App) isDBConnIDTargetingProd(connID string) bool {
	id := strings.TrimSpace(connID)
	if id == "" {
		return false
	}
	if a.db == nil {
		return true
	}
	conn, found, err := a.db.GetDBConnection(id)
	if err != nil {
		return true
	}
	if found && isMCPProdEnv(conn.Env) {
		return true
	}
	rconn, rfound, rerr := a.db.GetRedisConnection(id)
	if rerr != nil {
		return true
	}
	return rfound && isMCPProdEnv(rconn.Env)
}

func (a *App) isRemoteIDTargetingProd(remoteID string) bool {
	id := strings.TrimSpace(remoteID)
	if id == "" || a.host == nil {
		return false
	}
	rmAny, found := a.host.Get("remotes")
	if !found {
		return false
	}
	rm, ok := rmAny.(*RemotesModule)
	if !ok {
		return false
	}
	boxes, err := rm.api.ListRemotes()
	if err != nil {
		return true
	}
	for _, b := range boxes {
		if b.ID == id && isMCPProdEnv(b.Env) {
			return true
		}
	}
	return false
}

func (a *App) isStackIDTargetingProd(stackID string) bool {
	id := strings.TrimSpace(stackID)
	if id == "" || a.db == nil {
		return false
	}
	wt, found, err := a.db.GetWorktreeStack(id)
	if err != nil {
		return true
	}
	if found && wt.DBConnID != "" {
		return a.isDBConnIDTargetingProd(wt.DBConnID)
	}
	return false
}

func (a *App) isEnvContentTargetingProd(content, baseDir string) bool {
	if strings.TrimSpace(content) == "" {
		return false
	}
	for _, key := range []string{"APP_ENV", "ENV", "NODE_ENV", "RAILS_ENV", "GO_ENV", "MIX_ENV", "FLASK_ENV", "DJANGO_ENV", "DEV0_ENV"} {
		if val := extractEnvValue(content, key); val != "" && isMCPProdEnv(val) {
			return true
		}
	}
	if a.db == nil {
		return false
	}
	dbVal := strings.TrimSpace(extractEnvValue(content, "DB_DATABASE"))
	if dbVal == "" {
		return false
	}
	dbHost := strings.TrimSpace(extractEnvValue(content, "DB_HOST"))
	dbConn := strings.ToLower(strings.TrimSpace(extractEnvValue(content, "DB_CONNECTION")))
	isSQLite := dbConn == "sqlite" ||
		strings.HasSuffix(strings.ToLower(dbVal), ".sqlite") ||
		strings.HasSuffix(strings.ToLower(dbVal), ".sqlite3") ||
		strings.HasSuffix(strings.ToLower(dbVal), ".db")
	var sqliteAbs string
	if isSQLite {
		sqliteAbs = dbVal
		if baseDir != "" && !filepath.IsAbs(sqliteAbs) {
			sqliteAbs = filepath.Join(baseDir, filepath.FromSlash(sqliteAbs))
		}
		if c, err := canonicalPath(sqliteAbs); err == nil {
			sqliteAbs = c
		}
	}
	conns, err := a.db.ListDBConnections()
	if err != nil {
		return true
	}
	for _, conn := range conns {
		if !isMCPProdEnv(conn.Env) {
			continue
		}
		if isSQLite && strings.EqualFold(conn.Engine, "sqlite") && conn.FilePath != "" {
			cp, err := canonicalPath(conn.FilePath)
			if err == nil && strings.EqualFold(cp, sqliteAbs) {
				return true
			}
			continue
		}
		if !isSQLite && dbHost != "" && conn.Host != "" && conn.DatabaseName != "" &&
			strings.EqualFold(conn.Host, dbHost) && strings.EqualFold(conn.DatabaseName, dbVal) {
			return true
		}
	}
	return false
}

func (a *App) isWorkspacePathTargetingProd(dir string) bool {
	clean := strings.TrimSpace(dir)
	if clean == "" {
		return false
	}
	if activeOv := strings.TrimSpace(a.getConfig().ActiveOverlay); activeOv != "" && isMCPProdEnv(activeOv) {
		return true
	}
	if envContent, err := vhosts.ReadEnv(clean); err == nil && a.isEnvContentTargetingProd(envContent, clean) {
		return true
	}
	manifest, _, err := config.LoadWorkspaceManifestV9(clean)
	if err != nil {
		return true
	}
	if manifest != nil {
		activeOv := strings.TrimSpace(manifest.ActiveOverlay)
		if activeOv == "" {
			activeOv = strings.TrimSpace(a.getConfig().ActiveOverlay)
		}
		if activeOv != "" {
			if isMCPProdEnv(activeOv) {
				return true
			}
			if ov, ok := manifest.Overlays[activeOv]; ok {
				if isMCPProdEnv(ov.Env) || config.IsProdOverlay(activeOv, ov) {
					return true
				}
				if ov.DBConnID != "" && a.isDBConnIDTargetingProd(ov.DBConnID) {
					return true
				}
			}
		}
	}
	return false
}

func (a *App) isMCPArgsMapTargetingProd(args map[string]any, deep bool, depth int) bool {
	if depth > maxMCPProdCheckDepth {
		return true
	}
	if v, ok := args["confirmProd"].(bool); ok && v {
		return true
	}
	for k, raw := range args {
		low := strings.ToLower(strings.TrimSpace(k))
		switch val := raw.(type) {
		case string:
			trimmed := strings.TrimSpace(val)
			if trimmed == "" {
				continue
			}
			if (low == "env" || low == "environment" || low == "overlay" || (deep && isMCPEnvArgKey(low))) && isMCPProdEnv(trimmed) {
				return true
			}
			switch low {
			case "connid", "sourceconnid", "targetconnid", "dbconnid", "connectionid":
				if a.isDBConnIDTargetingProd(trimmed) {
					return true
				}
			case "stackid":
				if a.isStackIDTargetingProd(trimmed) {
					return true
				}
			case "remoteid":
				if a.isRemoteIDTargetingProd(trimmed) {
					return true
				}
			case "path", "projectdir", "workspace":
				if deep && a.isWorkspacePathTargetingProd(trimmed) {
					return true
				}
			case "serviceid":
				if deep && isProdServiceID(trimmed) {
					return true
				}
			}
		case map[string]any:
			if deep && a.isMCPArgsMapTargetingProd(val, true, depth+1) {
				return true
			}
		case []any:
			if deep && a.isMCPArgsSliceTargetingProd(val, depth+1) {
				return true
			}
		}
	}
	return false
}

func (a *App) isMCPArgsSliceTargetingProd(items []any, depth int) bool {
	if depth > maxMCPProdCheckDepth {
		return true
	}
	for _, item := range items {
		switch val := item.(type) {
		case map[string]any:
			if a.isMCPArgsMapTargetingProd(val, true, depth+1) {
				return true
			}
		case []any:
			if a.isMCPArgsSliceTargetingProd(val, depth+1) {
				return true
			}
		}
	}
	return false
}

// isMCPArgsTargetingProd inspects tool arguments and referenced DB/remote/worktree/workspace/plugin
// records to detect production environments so session rules NEVER bypass prod confirmation.
func (a *App) isMCPArgsTargetingProd(tool string, rawArgs json.RawMessage) bool {
	trimmed := bytes.TrimSpace(rawArgs)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	var args map[string]any
	if err := json.Unmarshal(trimmed, &args); err != nil {
		// Unparseable arguments fail closed: require explicit human approval.
		return true
	}
	cleanTool := strings.ToLower(strings.TrimSpace(tool))
	isPluginTool := strings.HasPrefix(cleanTool, mcpPluginToolPrefix)
	if a.isMCPArgsMapTargetingProd(args, isPluginTool, 0) {
		return true
	}
	switch cleanTool {
	case "service_restart":
		if serviceID, ok := args["serviceId"].(string); ok && strings.TrimSpace(serviceID) != "" {
			sid := strings.TrimSpace(serviceID)
			if isProdServiceID(sid) {
				return true
			}
			if sm := a.servicesMod(); sm != nil {
				for _, st := range sm.ListStatuses() {
					if strings.EqualFold(st.ID, sid) && (isProdServiceID(st.ID) || isProdServiceID(st.Name)) {
						return true
					}
				}
			}
		}
	case "workspace_up":
		if projectDir, ok := args["path"].(string); ok && strings.TrimSpace(projectDir) != "" {
			if a.isWorkspacePathTargetingProd(projectDir) {
				return true
			}
		}
	case "worktree_provision":
		if siteRef, ok := args["site"].(string); ok && strings.TrimSpace(siteRef) != "" {
			sRef := strings.TrimSpace(siteRef)
			if isProdServiceID(sRef) {
				return true
			}
			if stm := a.sitesMod(); stm != nil {
				if parent, err := stm.resolveWorktreeParentSite(sRef); err == nil && parent.Path != "" {
					if a.isWorkspacePathTargetingProd(parent.Path) {
						return true
					}
				}
			}
		}
	case "http_run_collection":
		if envID, ok := args["envId"].(string); ok && strings.TrimSpace(envID) != "" && a.host != nil {
			if hmAny, found := a.host.Get("http"); found {
				if hm, ok := hmAny.(*HTTPModule); ok {
					if envs, err := hm.api.ListHTTPEnvironments(); err == nil {
						for _, e := range envs {
							if (e.ID == strings.TrimSpace(envID) || strings.EqualFold(e.Name, strings.TrimSpace(envID))) && isMCPProdEnv(e.Name) {
								return true
							}
						}
					}
				}
			}
		}
	}
	return false
}

// tryConsumeMCPSessionRule checks whether an active in-memory non-prod session rule covers
// this mutating call. Callers MUST enforce HasMCPApprover() (ErrMCPNoGUIApprover) first!
func (a *App) tryConsumeMCPSessionRule(tool string, rawArgs json.RawMessage) bool {
	if a == nil || !a.HasMCPApprover() || !a.getConfig().MCP.Policy.AllowNonProdSessionRules {
		return false
	}
	cleanTool := strings.TrimSpace(tool)
	if cleanTool == "" || a.isMCPArgsTargetingProd(cleanTool, rawArgs) {
		return false
	}
	h := a.existingMCPHub()
	if h == nil {
		return false
	}
	h.mu.Lock()
	rule, ok := h.sessionRules[cleanTool]
	if !ok || rule == nil || !rule.NonProdOnly {
		h.mu.Unlock()
		return false
	}
	if isMCPSessionRuleExpired(rule, time.Now().UTC()) {
		delete(h.sessionRules, cleanTool)
		expiredEntry := h.recordAuditLocked("mcp_policy", h.mode, "timeout", fmt.Sprintf("expired non-prod %s rule for %s", rule.Scope, cleanTool))
		h.mu.Unlock()
		a.persistMCPAudit(expiredEntry)
		return false
	}
	scope := rule.Scope
	switch scope {
	case MCPPolicyAllowOnce:
		delete(h.sessionRules, cleanTool)
	case MCPPolicyAllowSession:
		// keep active until TTL expiry, clear, or hub stop
	default:
		delete(h.sessionRules, cleanTool)
		h.mu.Unlock()
		return false
	}
	entry := h.recordAuditLocked(cleanTool, MCPModeInteractiveWrite, "approved", fmt.Sprintf("allowed by non-prod %s session rule", scope))
	h.mu.Unlock()
	a.persistMCPAudit(entry)
	return true
}

// SetMCPToolSessionRule registers an in-memory non-prod allow-once or allow-for-session rule
// for an exact MCP tool name using the default TTL. Never bypasses prod confirmation or ErrMCPNoGUIApprover.
func (a *App) SetMCPToolSessionRule(tool, scope string) (MCPToolSessionRule, error) {
	return a.SetMCPToolSessionRuleWithTTL(tool, scope, 0)
}

// SetMCPToolSessionRuleWithTTL registers an in-memory non-prod allow-once or allow-for-session rule
// for an exact MCP tool name bounded by ttlMinutes (capped by policy/maxMCPSessionRuleTTL).
func (a *App) SetMCPToolSessionRuleWithTTL(tool, scope string, ttlMinutes int) (MCPToolSessionRule, error) {
	if a == nil {
		return MCPToolSessionRule{}, errors.New("app unavailable")
	}
	if !a.getConfig().MCP.Policy.AllowNonProdSessionRules {
		return MCPToolSessionRule{}, errors.New("non-prod MCP session rules are disabled by mcp.policy.allowNonProdSessionRules")
	}
	cleanTool, err := validateMCPPolicyToolName(tool)
	if err != nil {
		return MCPToolSessionRule{}, err
	}
	normScope, err := normalizeMCPPolicyScope(scope)
	if err != nil {
		return MCPToolSessionRule{}, err
	}
	if a.useDaemonMCP() {
		ep, epErr := a.daemonMCPEndpoint()
		if epErr != nil {
			return MCPToolSessionRule{}, epErr
		}
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		defer cancel()
		var rule MCPToolSessionRule
		if callErr := daemon.NewClient(ep, daemon.DefaultDialTimeout).Call(ctx, "mcp.policy.rule.set", map[string]any{
			"tool":       cleanTool,
			"scope":      normScope,
			"ttlMinutes": ttlMinutes,
		}, &rule); callErr != nil {
			return MCPToolSessionRule{}, callErr
		}
		return rule, nil
	}
	ttl := a.resolveMCPSessionRuleTTL(ttlMinutes)
	now := time.Now().UTC()
	uses := -1
	if normScope == MCPPolicyAllowOnce {
		uses = 1
	}
	rule := MCPToolSessionRule{
		Tool:          cleanTool,
		Scope:         normScope,
		NonProdOnly:   true,
		CreatedAt:     now.Format(time.RFC3339),
		ExpiresAt:     now.Add(ttl).Format(time.RFC3339),
		TTLMinutes:    int(ttl / time.Minute),
		UsesRemaining: uses,
	}
	h := a.mcpHub()
	h.mu.Lock()
	if h.sessionRules == nil {
		h.sessionRules = make(map[string]*MCPToolSessionRule)
	}
	cp := rule
	h.sessionRules[cleanTool] = &cp
	entry := h.recordAuditLocked("mcp_policy", h.mode, "updated", fmt.Sprintf("set non-prod %s rule for %s (ttl %dm)", normScope, cleanTool, rule.TTLMinutes))
	h.mu.Unlock()
	a.persistMCPAudit(entry)
	return rule, nil
}

// ListMCPToolSessionRules returns all active (non-expired) in-memory session-scoped MCP approval rules.
func (a *App) ListMCPToolSessionRules() []MCPToolSessionRule {
	if a.useDaemonMCP() {
		ep, err := a.daemonMCPEndpoint()
		if err != nil {
			return []MCPToolSessionRule{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
		defer cancel()
		var rules []MCPToolSessionRule
		if err := daemon.NewClient(ep, daemon.DefaultDialTimeout).Call(ctx, "mcp.policy.rule.list", nil, &rules); err != nil {
			return []MCPToolSessionRule{}
		}
		if rules == nil {
			return []MCPToolSessionRule{}
		}
		return rules
	}
	h := a.existingMCPHub()
	if h == nil {
		return []MCPToolSessionRule{}
	}
	now := time.Now().UTC()
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]MCPToolSessionRule, 0, len(h.sessionRules))
	for k, r := range h.sessionRules {
		if r == nil || isMCPSessionRuleExpired(r, now) {
			delete(h.sessionRules, k)
			continue
		}
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Tool < out[j].Tool })
	return out
}

// ClearMCPToolSessionRules clears one tool's session rule, or all rules when tool is empty.
func (a *App) ClearMCPToolSessionRules(tool string) {
	trimmed := strings.TrimSpace(tool)
	if a.useDaemonMCP() {
		if ep, err := a.daemonMCPEndpoint(); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
			_ = daemon.NewClient(ep, daemon.DefaultDialTimeout).Call(ctx, "mcp.policy.rule.clear", map[string]any{"tool": trimmed}, nil)
			cancel()
		}
	}
	h := a.existingMCPHub()
	if h == nil {
		return
	}
	h.mu.Lock()
	if trimmed == "" {
		h.sessionRules = nil
	} else {
		delete(h.sessionRules, trimmed)
	}
	h.mu.Unlock()
}

func neutralizeCSVCell(val string) string {
	if val == "" {
		return val
	}
	switch val[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + val
	default:
		return val
	}
}

// ExportMCPAuditLog exports the bounded redacted MCP audit ring as JSON or CSV.
func (a *App) ExportMCPAuditLog(format string) (string, error) {
	if a == nil {
		return "", errors.New("app unavailable")
	}
	fmtNorm := strings.ToLower(strings.TrimSpace(format))
	if fmtNorm == "" {
		fmtNorm = "json"
	}
	token := ""
	if h := a.existingMCPHub(); h != nil {
		h.mu.Lock()
		token = h.token
		h.mu.Unlock()
	}
	rawEntries := a.ListMCPAuditLog()
	if maxRows := a.getConfig().MCP.Policy.AuditExportMaxRows; maxRows > 0 && len(rawEntries) > maxRows {
		rawEntries = rawEntries[:maxRows]
	}
	entries := make([]MCPAuditEntry, len(rawEntries))
	for i, e := range rawEntries {
		entries[i] = MCPAuditEntry{
			ID:      scrubMCPSecret(e.ID, token),
			Time:    scrubMCPSecret(e.Time, token),
			Tool:    scrubMCPSecret(e.Tool, token),
			Mode:    scrubMCPSecret(e.Mode, token),
			Status:  scrubMCPSecret(e.Status, token),
			Summary: scrubMCPSecret(e.Summary, token),
		}
	}
	switch fmtNorm {
	case "json":
		data, err := json.MarshalIndent(entries, "", "  ")
		if err != nil {
			return "", err
		}
		return string(data), nil
	case "csv":
		var buf bytes.Buffer
		w := csv.NewWriter(&buf)
		if err := w.Write([]string{"id", "time", "tool", "mode", "status", "summary"}); err != nil {
			return "", err
		}
		for _, e := range entries {
			if err := w.Write([]string{
				neutralizeCSVCell(e.ID),
				neutralizeCSVCell(e.Time),
				neutralizeCSVCell(e.Tool),
				neutralizeCSVCell(e.Mode),
				neutralizeCSVCell(e.Status),
				neutralizeCSVCell(e.Summary),
			}); err != nil {
				return "", err
			}
		}
		w.Flush()
		if err := w.Error(); err != nil {
			return "", err
		}
		return buf.String(), nil
	default:
		return "", fmt.Errorf("unsupported audit export format %q (expected \"json\" or \"csv\")", format)
	}
}

// SetMCPToolSessionRule registers a non-prod session approval rule (exposed on ShellAPI).
func (s *ShellAPI) SetMCPToolSessionRule(tool, scope string) (MCPToolSessionRule, error) {
	return s.a.SetMCPToolSessionRule(tool, scope)
}

// SetMCPToolSessionRuleWithTTL registers a TTL-bounded non-prod session approval rule (exposed on ShellAPI).
func (s *ShellAPI) SetMCPToolSessionRuleWithTTL(tool, scope string, ttlMinutes int) (MCPToolSessionRule, error) {
	return s.a.SetMCPToolSessionRuleWithTTL(tool, scope, ttlMinutes)
}

// ListMCPToolSessionRules returns active non-prod session approval rules (exposed on ShellAPI).
func (s *ShellAPI) ListMCPToolSessionRules() []MCPToolSessionRule {
	return s.a.ListMCPToolSessionRules()
}

// ClearMCPToolSessionRules removes one or all non-prod session approval rules (exposed on ShellAPI).
func (s *ShellAPI) ClearMCPToolSessionRules(tool string) {
	s.a.ClearMCPToolSessionRules(tool)
}

// ExportMCPAuditLog exports the redacted MCP audit log as JSON or CSV (exposed on ShellAPI).
func (s *ShellAPI) ExportMCPAuditLog(format string) (string, error) {
	return s.a.ExportMCPAuditLog(format)
}
