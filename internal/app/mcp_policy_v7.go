package app

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	// MCPPolicyAllowOnce permits a single non-production interactive-write call for a specific tool.
	MCPPolicyAllowOnce = "once"
	// MCPPolicyAllowSession permits non-production interactive-write calls for a specific tool
	// until cleared or until the MCP hub stops. Never bypasses prod confirmation or ErrMCPNoGUIApprover.
	MCPPolicyAllowSession = "session"
)

// MCPToolSessionRule describes an in-memory, session-scoped non-prod approval rule for one MCP tool.
// Rules are never persisted to disk and never bypass production confirmation or headless fail-closed guards.
type MCPToolSessionRule struct {
	Tool          string `json:"tool"`
	Scope         string `json:"scope"` // "once" | "session"
	NonProdOnly   bool   `json:"nonProdOnly"`
	CreatedAt     string `json:"createdAt"`
	UsesRemaining int    `json:"usesRemaining"` // 1 for "once", -1 for "session"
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

// isMCPArgsTargetingProd inspects tool arguments and referenced DB/remote/worktree records
// to detect production environments so session rules NEVER bypass prod confirmation.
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
	if v, ok := args["confirmProd"].(bool); ok && v {
		return true
	}
	for _, key := range []string{"env", "environment", "overlay"} {
		if v, ok := args[key].(string); ok && isMCPProdEnv(v) {
			return true
		}
	}
	for _, key := range []string{"connId", "sourceConnId", "targetConnId", "dbConnId"} {
		if connID, ok := args[key].(string); ok && strings.TrimSpace(connID) != "" {
			if a.db == nil {
				return true
			}
			conn, found, err := a.db.GetDBConnection(strings.TrimSpace(connID))
			if err != nil {
				return true
			}
			if found && isMCPProdEnv(conn.Env) {
				return true
			}
		}
	}
	if stackID, ok := args["stackId"].(string); ok && strings.TrimSpace(stackID) != "" && a.db != nil {
		if wt, found, err := a.db.GetWorktreeStack(strings.TrimSpace(stackID)); err == nil && found && wt.DBConnID != "" {
			if conn, cFound, cerr := a.db.GetDBConnection(wt.DBConnID); cerr != nil || (cFound && isMCPProdEnv(conn.Env)) {
				return true
			}
		}
	}
	if remoteID, ok := args["remoteId"].(string); ok && strings.TrimSpace(remoteID) != "" && a.host != nil {
		if rmAny, found := a.host.Get("remotes"); found {
			if rm, ok := rmAny.(*RemotesModule); ok {
				if boxes, err := rm.api.ListRemotes(); err == nil {
					for _, b := range boxes {
						if b.ID == strings.TrimSpace(remoteID) && isMCPProdEnv(b.Env) {
							return true
						}
					}
				}
			}
		}
	}
	if strings.EqualFold(strings.TrimSpace(tool), "http_run_collection") {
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
	if a == nil || !a.HasMCPApprover() {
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
	scope := rule.Scope
	switch scope {
	case MCPPolicyAllowOnce:
		delete(h.sessionRules, cleanTool)
	case MCPPolicyAllowSession:
		// keep active for the remainder of the session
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
// for an exact MCP tool name. Never bypasses prod confirmation or ErrMCPNoGUIApprover.
func (a *App) SetMCPToolSessionRule(tool, scope string) (MCPToolSessionRule, error) {
	if a == nil {
		return MCPToolSessionRule{}, errors.New("app unavailable")
	}
	cleanTool, err := validateMCPPolicyToolName(tool)
	if err != nil {
		return MCPToolSessionRule{}, err
	}
	normScope, err := normalizeMCPPolicyScope(scope)
	if err != nil {
		return MCPToolSessionRule{}, err
	}
	uses := -1
	if normScope == MCPPolicyAllowOnce {
		uses = 1
	}
	rule := MCPToolSessionRule{
		Tool:          cleanTool,
		Scope:         normScope,
		NonProdOnly:   true,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
		UsesRemaining: uses,
	}
	h := a.mcpHub()
	h.mu.Lock()
	if h.sessionRules == nil {
		h.sessionRules = make(map[string]*MCPToolSessionRule)
	}
	cp := rule
	h.sessionRules[cleanTool] = &cp
	entry := h.recordAuditLocked("mcp_policy", h.mode, "updated", fmt.Sprintf("set non-prod %s rule for %s", normScope, cleanTool))
	h.mu.Unlock()
	a.persistMCPAudit(entry)
	return rule, nil
}

// ListMCPToolSessionRules returns all active in-memory session-scoped MCP approval rules.
func (a *App) ListMCPToolSessionRules() []MCPToolSessionRule {
	h := a.existingMCPHub()
	if h == nil {
		return []MCPToolSessionRule{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]MCPToolSessionRule, 0, len(h.sessionRules))
	for _, r := range h.sessionRules {
		if r != nil {
			out = append(out, *r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Tool < out[j].Tool })
	return out
}

// ClearMCPToolSessionRules clears one tool's session rule, or all rules when tool is empty.
func (a *App) ClearMCPToolSessionRules(tool string) {
	h := a.existingMCPHub()
	if h == nil {
		return
	}
	trimmed := strings.TrimSpace(tool)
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
