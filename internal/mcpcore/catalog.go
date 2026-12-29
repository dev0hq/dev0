package mcpcore

import (
	"fmt"
	"strings"
)

const (
	// SiteEnvResourcePrefix is the prefix for redacted site .env resources.
	SiteEnvResourcePrefix = "dev0://site/"
	// SiteEnvResourceSuffix is the suffix for redacted site .env resources.
	SiteEnvResourceSuffix = "/env"
)

// ToolSpec describes a canonical Wails-free MCP tool definition.
type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Mutating    bool           `json:"-"`
}

// ResourceSpec describes a canonical Wails-free MCP resource definition.
type ResourceSpec struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MimeType    string `json:"mimeType"`
}

// PromptArg describes a prompt template argument.
type PromptArg struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

// PromptSpec describes a canonical Wails-free MCP prompt definition.
type PromptSpec struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Arguments   []PromptArg `json:"arguments,omitempty"`
}

// BaseTools returns the core and DB v5 MCP tools shared by dev0 and dev0d.
func BaseTools() []ToolSpec {
	return []ToolSpec{
		{
			Name:        "doctor",
			Description: "Run read-only dev0 environment diagnostics.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "services_status",
			Description: "Return live status of managed local services and PHP pools.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "sites_list",
			Description: "List discovered local .test sites.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "logs_tail",
			Description: "Tail recent secret-redacted log entries (max 200).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"source": map[string]any{"type": "string"},
					"level":  map[string]any{"type": "string"},
					"limit":  map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name:        "db_query",
			Description: "Execute a strictly read-only SQL query against a saved connection (Safe Mode enforced).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"connId", "sql"},
				"properties": map[string]any{
					"connId": map[string]any{"type": "string"},
					"sql":    map[string]any{"type": "string"},
					"limit":  map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name:        "db_list_databases",
			Description: "List databases/catalogs visible on a saved database connection (read-only).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"connId"},
				"properties": map[string]any{
					"connId": map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "db_list_objects",
			Description: "List tables, views, triggers, routines, and events for a database connection (read-only, capped at 500 objects).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"connId"},
				"properties": map[string]any{
					"connId":   map[string]any{"type": "string"},
					"database": map[string]any{"type": "string"},
					"schema":   map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "db_table_schema",
			Description: "Inspect full table structure (columns, indexes, foreign keys, triggers, CREATE SQL) on a saved database connection (read-only).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"connId", "table"},
				"properties": map[string]any{
					"connId":   map[string]any{"type": "string"},
					"database": map[string]any{"type": "string"},
					"table":    map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "redis_cmd",
			Description: "Execute a strictly read-only Redis command against a saved connection.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"connId", "command"},
				"properties": map[string]any{
					"connId":  map[string]any{"type": "string"},
					"command": map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "mailpit_list",
			Description: "List recent messages captured in local Mailpit.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "service_restart",
			Description: "Restart a managed local service (opt-in interactive-write; requires human approval).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"serviceId"},
				"properties": map[string]any{
					"serviceId": map[string]any{"type": "string"},
				},
			},
			Mutating: true,
		},
		{
			Name:        "workspace_up",
			Description: "Bring up a SHA-256 trusted local workspace (opt-in interactive-write; requires human approval).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"path"},
				"properties": map[string]any{
					"path": map[string]any{"type": "string"},
				},
			},
			Mutating: true,
		},
		{
			Name:        "db_write_query",
			Description: "Execute a mutating SQL statement (opt-in interactive-write; Safe Mode, confirmProd, and human approval enforced).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"connId", "sql"},
				"properties": map[string]any{
					"connId":      map[string]any{"type": "string"},
					"sql":         map[string]any{"type": "string"},
					"limit":       map[string]any{"type": "integer"},
					"confirmProd": map[string]any{"type": "boolean"},
				},
			},
			Mutating: true,
		},
		{
			Name:        "redis_write_cmd",
			Description: "Execute a mutating Redis command (opt-in interactive-write; Safe Mode, confirmProd, and human approval enforced).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"connId", "command"},
				"properties": map[string]any{
					"connId":      map[string]any{"type": "string"},
					"command":     map[string]any{"type": "string"},
					"confirmProd": map[string]any{"type": "boolean"},
				},
			},
			Mutating: true,
		},
	}
}

// V6Tools returns the extended MCP v6 tools shared by dev0 and dev0d.
func V6Tools() []ToolSpec {
	return []ToolSpec{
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
			Mutating: true,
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
			Mutating: true,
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
			Mutating: true,
		},
	}
}

// AllTools returns the full built-in MCP tool catalog (base + v5 + v6).
func AllTools() []ToolSpec {
	return append(BaseTools(), V6Tools()...)
}

// LookupTool finds a built-in tool definition by exact name.
func LookupTool(name string) (ToolSpec, bool) {
	for _, spec := range AllTools() {
		if spec.Name == name {
			return spec, true
		}
	}
	return ToolSpec{}, false
}

// BaseResources returns the core MCP resources.
func BaseResources() []ResourceSpec {
	return []ResourceSpec{
		{
			URI:         "dev0://sites",
			Name:        "Local Sites",
			Description: "Discovered local .test sites (JSON, secret-redacted).",
			MimeType:    "application/json",
		},
		{
			URI:         "dev0://services",
			Name:        "Services Status",
			Description: "Live managed service and PHP pool statuses (JSON, secret-redacted).",
			MimeType:    "application/json",
		},
		{
			URI:         "dev0://logs/recent",
			Name:        "Recent Logs",
			Description: "Last 100 secret-redacted dev0 log entries (JSON).",
			MimeType:    "application/json",
		},
	}
}

// V6Resources returns the extended MCP v6 resources.
func V6Resources() []ResourceSpec {
	return []ResourceSpec{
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

// AllResources returns the full built-in MCP resource catalog.
func AllResources() []ResourceSpec {
	return append(BaseResources(), V6Resources()...)
}

// ParseSiteEnvResourceURI extracts a validated domain from dev0://site/<domain>/env.
func ParseSiteEnvResourceURI(uri string) (string, bool) {
	if !strings.HasPrefix(uri, SiteEnvResourcePrefix) || !strings.HasSuffix(uri, SiteEnvResourceSuffix) {
		return "", false
	}
	domain := strings.TrimSuffix(strings.TrimPrefix(uri, SiteEnvResourcePrefix), SiteEnvResourceSuffix)
	domain = strings.TrimSpace(domain)
	if domain == "" || strings.ContainsAny(domain, `/\`) || strings.Contains(domain, "..") {
		return "", false
	}
	return domain, true
}

// IsKnownResourceURI reports whether uri matches a built-in MCP resource or site env template.
func IsKnownResourceURI(uri string) bool {
	clean := strings.TrimSpace(uri)
	if clean == "" {
		return false
	}
	for _, r := range AllResources() {
		if r.URI == clean {
			return true
		}
	}
	_, ok := ParseSiteEnvResourceURI(clean)
	return ok
}

// BasePrompts returns the core MCP prompts.
func BasePrompts() []PromptSpec {
	return []PromptSpec{
		{
			Name:        "diagnose_site",
			Description: "Diagnose a local dev0 site using status, services, and recent logs.",
			Arguments: []PromptArg{
				{
					Name:        "domain",
					Description: "Optional local site domain (for example, app.test).",
					Required:    false,
				},
			},
		},
		{
			Name:        "inspect_slow_query",
			Description: "Inspect a slow SQL query under read-only Safe Mode guidelines.",
			Arguments: []PromptArg{
				{
					Name:        "connId",
					Description: "Saved database connection ID.",
					Required:    true,
				},
				{
					Name:        "sql",
					Description: "SQL query to analyze (read-only).",
					Required:    true,
				},
			},
		},
	}
}

// V6Prompts returns the extended MCP v6 prompts.
func V6Prompts() []PromptSpec {
	return []PromptSpec{
		{
			Name:        "diagnose_502",
			Description: "Diagnose HTTP 502 Bad Gateway errors using topology, recent proxy requests, and logs.",
			Arguments: []PromptArg{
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
			Arguments: []PromptArg{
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
			Arguments: []PromptArg{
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

// AllPrompts returns the full built-in MCP prompt catalog.
func AllPrompts() []PromptSpec {
	return append(BasePrompts(), V6Prompts()...)
}

// RenderPrompt renders any built-in MCP prompt template using redact to scrub arguments.
func RenderPrompt(name string, args map[string]string, redact func(string) string) (map[string]any, error) {
	if redact == nil {
		redact = func(s string) string { return s }
	}
	argVal := func(k string) string {
		if args == nil {
			return ""
		}
		return strings.TrimSpace(args[k])
	}
	switch name {
	case "diagnose_site":
		domain := argVal("domain")
		target := "the local dev0 sites"
		if domain != "" {
			target = fmt.Sprintf("local site %q", redact(domain))
		}
		text := fmt.Sprintf(
			"Diagnose %s using read-only dev0 MCP resources and tools: read dev0://sites, dev0://services, and dev0://logs/recent, run doctor if needed, and summarize root causes plus next steps.",
			target,
		)
		return map[string]any{
			"description": "Diagnose a local dev0 site using status, services, and recent logs.",
			"messages":    []map[string]any{{"role": "user", "content": map[string]any{"type": "text", "text": text}}},
		}, nil
	case "inspect_slow_query":
		connID := argVal("connId")
		sqlText := argVal("sql")
		if connID == "" || sqlText == "" {
			return nil, fmt.Errorf("connId and sql arguments are required")
		}
		text := fmt.Sprintf(
			"Inspect this SQL query on connection %q using read-only Safe Mode analysis (for example, EXPLAIN via db_query without mutating data). Identify missing indexes, full scans, and optimization options:\n\n%s",
			redact(connID),
			redact(sqlText),
		)
		return map[string]any{
			"description": "Inspect a slow SQL query under read-only Safe Mode guidelines.",
			"messages":    []map[string]any{{"role": "user", "content": map[string]any{"type": "text", "text": text}}},
		}, nil
	case "diagnose_502":
		domain := argVal("domain")
		target := "the local proxy stack"
		if domain != "" {
			target = fmt.Sprintf("local site %q", redact(domain))
		}
		text := fmt.Sprintf(
			"Diagnose 502 Bad Gateway errors on %s using read-only dev0 MCP tools/resources: call topology_get (or read dev0://topology), call proxy_recent_requests for recent 5xx exchanges, read dev0://logs/recent, check PHP pool/service statuses, and propose the smallest safe fix.",
			target,
		)
		return map[string]any{
			"description": "Diagnose HTTP 502 Bad Gateway errors using topology, recent proxy requests, and logs.",
			"messages":    []map[string]any{{"role": "user", "content": map[string]any{"type": "text", "text": text}}},
		}, nil
	case "review_pr_locally":
		site := argVal("site")
		branch := argVal("branch")
		scope := "the active workspace"
		if site != "" && branch != "" {
			scope = fmt.Sprintf("site %q branch %q", redact(site), redact(branch))
		} else if site != "" {
			scope = fmt.Sprintf("site %q", redact(site))
		}
		text := fmt.Sprintf(
			"Review %s locally using dev0 MCP tools: inspect git_worktree_list, read dev0://workspace/active and dev0://topology, inspect schema drift via db_diff_schema if relevant, and report findings. Do not run mutating tools without explicit approval.",
			scope,
		)
		return map[string]any{
			"description": "Review a pull request locally using git worktree stacks, topology, and diagnostics.",
			"messages":    []map[string]any{{"role": "user", "content": map[string]any{"type": "text", "text": text}}},
		}, nil
	case "analyze_slow_sql":
		connID := argVal("connId")
		sqlText := argVal("sql")
		if connID == "" || sqlText == "" {
			return nil, fmt.Errorf("connId and sql arguments are required")
		}
		text := fmt.Sprintf(
			"Analyze this slow SQL query on connection %q using read-only db_explain (do not pass analyze=true on prod without explicit confirmProd=true) and db_table_schema. Identify full scans, missing indexes, join amplification, and safe optimizations:\n\n%s",
			redact(connID),
			redact(sqlText),
		)
		return map[string]any{
			"description": "Analyze a slow SQL query using db_explain and schema inspection under Safe Mode.",
			"messages":    []map[string]any{{"role": "user", "content": map[string]any{"type": "text", "text": text}}},
		}, nil
	default:
		return nil, fmt.Errorf("unknown prompt %q", name)
	}
}
