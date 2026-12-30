package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/redisguard"
	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/store"
)

const (
	maxDaemonMCPAuditRows       = 1000
	maxDaemonMCPAuditSummaryLen = 512
	defaultDaemonMCPAuditLimit  = 100

	daemonMCPPolicyAllowOnce    = "once"
	daemonMCPPolicyAllowSession = "session"
	defaultDaemonMCPRuleTTL     = 30 * time.Minute
	maxDaemonMCPRuleTTL         = 4 * time.Hour

	eventDaemonMCPAudit = "mcp.audit"
)

// daemonMCPAuditEntry matches internal/app.MCPAuditEntry JSON wire format and SQLite mcp_audit_log rows.
type daemonMCPAuditEntry struct {
	ID      string `json:"id"`
	Time    string `json:"time"`
	Tool    string `json:"tool"`
	Mode    string `json:"mode"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
}

// daemonMCPToolSessionRule matches internal/app.MCPToolSessionRule JSON wire format.
type daemonMCPToolSessionRule struct {
	Tool          string `json:"tool"`
	Scope         string `json:"scope"`
	NonProdOnly   bool   `json:"nonProdOnly"`
	CreatedAt     string `json:"createdAt"`
	ExpiresAt     string `json:"expiresAt,omitempty"`
	TTLMinutes    int    `json:"ttlMinutes,omitempty"`
	UsesRemaining int    `json:"usesRemaining"`
}

type daemonMCPAuditStore struct {
	mu      sync.Mutex
	db      *store.DB
	srv     *daemon.Server
	tokenFn func() string
	seq     uint64
	ring    []daemonMCPAuditEntry
}

func (s *daemonMCPAuditStore) nextIDLocked() string {
	s.seq++
	var rnd [4]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return fmt.Sprintf("aud-%d", s.seq)
	}
	return "aud-" + hex.EncodeToString(rnd[:])
}

func scrubDaemonMCPSecret(input, token string) string {
	out := store.Redact(input)
	if token != "" && strings.Contains(out, token) {
		out = strings.ReplaceAll(out, token, "[REDACTED]")
	}
	return out
}

func truncateDaemonMCPSummary(s string) string {
	if len(s) <= maxDaemonMCPAuditSummaryLen {
		return s
	}
	return s[:maxDaemonMCPAuditSummaryLen] + "…"
}

func ensureDaemonMCPAuditTable(sqlStore *store.DB) error {
	if sqlStore == nil || sqlStore.SQL() == nil {
		return nil
	}
	return sqlStore.ApplyModuleMigrations("mcp", []store.Migration{
		{
			Version: 1,
			DDL: `CREATE TABLE IF NOT EXISTS mcp_audit_log (
				seq INTEGER PRIMARY KEY AUTOINCREMENT,
				id TEXT NOT NULL UNIQUE,
				time TEXT NOT NULL,
				tool TEXT NOT NULL,
				mode TEXT NOT NULL,
				status TEXT NOT NULL,
				summary TEXT NOT NULL
			);
			CREATE INDEX IF NOT EXISTS idx_mcp_audit_log_seq ON mcp_audit_log(seq DESC);`,
		},
	})
}

func (s *daemonMCPAuditStore) record(tool, mode, status, summary string) daemonMCPAuditEntry {
	tok := ""
	if s.tokenFn != nil {
		tok = s.tokenFn()
	}
	cleanMode := strings.TrimSpace(mode)
	if cleanMode == "" {
		cleanMode = daemon.MCPModeReadOnly
	}
	s.mu.Lock()
	entry := daemonMCPAuditEntry{
		ID:      s.nextIDLocked(),
		Time:    time.Now().UTC().Format(time.RFC3339),
		Tool:    scrubDaemonMCPSecret(strings.TrimSpace(tool), tok),
		Mode:    cleanMode,
		Status:  strings.TrimSpace(status),
		Summary: truncateDaemonMCPSummary(scrubDaemonMCPSecret(strings.TrimSpace(summary), tok)),
	}
	s.ring = append(s.ring, entry)
	if len(s.ring) > maxDaemonMCPAuditRows {
		overflow := len(s.ring) - maxDaemonMCPAuditRows
		copy(s.ring, s.ring[overflow:])
		s.ring = s.ring[:maxDaemonMCPAuditRows]
	}
	sqlStore := s.db
	srv := s.srv
	s.mu.Unlock()

	if sqlStore != nil && sqlStore.SQL() != nil {
		if err := ensureDaemonMCPAuditTable(sqlStore); err == nil {
			_, _ = sqlStore.SQL().ExecContext(context.Background(),
				`INSERT OR REPLACE INTO mcp_audit_log (id, time, tool, mode, status, summary) VALUES (?, ?, ?, ?, ?, ?)`,
				entry.ID, entry.Time, entry.Tool, entry.Mode, entry.Status, entry.Summary,
			)
			_, _ = sqlStore.SQL().ExecContext(context.Background(),
				`DELETE FROM mcp_audit_log WHERE seq NOT IN (SELECT seq FROM mcp_audit_log ORDER BY seq DESC LIMIT ?)`,
				maxDaemonMCPAuditRows,
			)
		}
	}
	if srv != nil {
		_ = srv.Publish(eventDaemonMCPAudit, entry)
	}
	return entry
}

func (s *daemonMCPAuditStore) list(limit, offset int) ([]daemonMCPAuditEntry, int) {
	if limit <= 0 {
		limit = defaultDaemonMCPAuditLimit
	}
	if limit > maxDaemonMCPAuditRows {
		limit = maxDaemonMCPAuditRows
	}
	if offset < 0 {
		offset = 0
	}
	tok := ""
	if s.tokenFn != nil {
		tok = s.tokenFn()
	}
	s.mu.Lock()
	sqlStore := s.db
	s.mu.Unlock()

	if sqlStore != nil && sqlStore.SQL() != nil && ensureDaemonMCPAuditTable(sqlStore) == nil {
		var total int
		if err := sqlStore.SQL().QueryRowContext(context.Background(),
			`SELECT COUNT(*) FROM (SELECT seq FROM mcp_audit_log ORDER BY seq DESC LIMIT ?)`,
			maxDaemonMCPAuditRows,
		).Scan(&total); err == nil {
			rows, qErr := sqlStore.SQL().QueryContext(context.Background(),
				`SELECT id, time, tool, mode, status, summary FROM (
					SELECT seq, id, time, tool, mode, status, summary
					FROM mcp_audit_log ORDER BY seq DESC LIMIT ?
				) ORDER BY seq DESC LIMIT ? OFFSET ?`,
				maxDaemonMCPAuditRows, limit, offset,
			)
			if qErr == nil {
				defer func() { _ = rows.Close() }()
				out := make([]daemonMCPAuditEntry, 0)
				for rows.Next() {
					var e daemonMCPAuditEntry
					if rows.Scan(&e.ID, &e.Time, &e.Tool, &e.Mode, &e.Status, &e.Summary) != nil {
						continue
					}
					e.Tool = scrubDaemonMCPSecret(e.Tool, tok)
					e.Summary = scrubDaemonMCPSecret(e.Summary, tok)
					out = append(out, e)
				}
				if rows.Err() == nil {
					return out, total
				}
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	total := len(s.ring)
	if offset >= total {
		return []daemonMCPAuditEntry{}, total
	}
	end := min(offset+limit, total)
	out := make([]daemonMCPAuditEntry, 0, end-offset)
	for i := offset; i < end; i++ {
		e := s.ring[total-1-i]
		e.Tool = scrubDaemonMCPSecret(e.Tool, tok)
		e.Summary = scrubDaemonMCPSecret(e.Summary, tok)
		out = append(out, e)
	}
	return out, total
}

type daemonMCPSessionRuleStore struct {
	mu    sync.Mutex
	rules map[string]*daemonMCPToolSessionRule
}

func isDaemonRuleExpired(rule *daemonMCPToolSessionRule, now time.Time) bool {
	if rule == nil {
		return true
	}
	if strings.TrimSpace(rule.ExpiresAt) == "" {
		return false
	}
	exp, err := time.Parse(time.RFC3339, rule.ExpiresAt)
	if err != nil {
		return true
	}
	return !now.Before(exp)
}

func resolveDaemonRuleTTL(cfg config.Config, ttlMinutes int) time.Duration {
	maxTTL := maxDaemonMCPRuleTTL
	defTTL := defaultDaemonMCPRuleTTL
	if cfgMax := cfg.MCP.Policy.MaxSessionRuleTTLMin; cfgMax > 0 {
		candidate := time.Duration(cfgMax) * time.Minute
		if candidate < maxTTL {
			maxTTL = candidate
		}
		if candidate < defTTL {
			defTTL = candidate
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

func (rs *daemonMCPSessionRuleStore) set(cfg config.Config, tool, scope string, ttlMinutes int) (daemonMCPToolSessionRule, error) {
	if !cfg.MCP.Policy.AllowNonProdSessionRules {
		return daemonMCPToolSessionRule{}, errors.New("non-prod MCP session rules are disabled by mcp.policy.allowNonProdSessionRules")
	}
	cleanTool := strings.TrimSpace(tool)
	if cleanTool == "" {
		return daemonMCPToolSessionRule{}, errors.New("tool name is required")
	}
	if strings.Contains(cleanTool, "*") {
		return daemonMCPToolSessionRule{}, errors.New("wildcard tool rules are not permitted; specify an exact tool name")
	}
	normScope := strings.ToLower(strings.TrimSpace(scope))
	if normScope != daemonMCPPolicyAllowOnce && normScope != daemonMCPPolicyAllowSession {
		return daemonMCPToolSessionRule{}, fmt.Errorf("invalid session rule scope %q (expected %q or %q)", scope, daemonMCPPolicyAllowOnce, daemonMCPPolicyAllowSession)
	}
	ttl := resolveDaemonRuleTTL(cfg, ttlMinutes)
	now := time.Now().UTC()
	uses := -1
	if normScope == daemonMCPPolicyAllowOnce {
		uses = 1
	}
	rule := daemonMCPToolSessionRule{
		Tool:          cleanTool,
		Scope:         normScope,
		NonProdOnly:   true,
		CreatedAt:     now.Format(time.RFC3339),
		ExpiresAt:     now.Add(ttl).Format(time.RFC3339),
		TTLMinutes:    int(ttl / time.Minute),
		UsesRemaining: uses,
	}
	rs.mu.Lock()
	if rs.rules == nil {
		rs.rules = make(map[string]*daemonMCPToolSessionRule)
	}
	cp := rule
	rs.rules[cleanTool] = &cp
	rs.mu.Unlock()
	return rule, nil
}

func (rs *daemonMCPSessionRuleStore) list() []daemonMCPToolSessionRule {
	now := time.Now().UTC()
	rs.mu.Lock()
	defer rs.mu.Unlock()
	out := make([]daemonMCPToolSessionRule, 0, len(rs.rules))
	for k, r := range rs.rules {
		if r == nil || isDaemonRuleExpired(r, now) {
			delete(rs.rules, k)
			continue
		}
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Tool < out[j].Tool })
	return out
}

func (rs *daemonMCPSessionRuleStore) clear(tool string) {
	trimmed := strings.TrimSpace(tool)
	rs.mu.Lock()
	if trimmed == "" {
		rs.rules = nil
	} else {
		delete(rs.rules, trimmed)
	}
	rs.mu.Unlock()
}

func (rs *daemonMCPSessionRuleStore) tryConsume(tool string) (string, bool) {
	cleanTool := strings.TrimSpace(tool)
	if cleanTool == "" {
		return "", false
	}
	now := time.Now().UTC()
	rs.mu.Lock()
	defer rs.mu.Unlock()
	r, ok := rs.rules[cleanTool]
	if !ok || r == nil || !r.NonProdOnly {
		return "", false
	}
	if isDaemonRuleExpired(r, now) {
		delete(rs.rules, cleanTool)
		return "", false
	}
	scope := r.Scope
	switch scope {
	case daemonMCPPolicyAllowOnce:
		delete(rs.rules, cleanTool)
	case daemonMCPPolicyAllowSession:
	default:
		delete(rs.rules, cleanTool)
		return "", false
	}
	return scope, true
}

func isProdServiceID(id string) bool {
	low := strings.ToLower(strings.TrimSpace(id))
	if low == "" {
		return false
	}
	if db.IsProdEnv(low) {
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

func isNoSuchTableErr(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such table")
}

func (b *dev0dMCPBackend) isConnIDProd(connID string) bool {
	id := strings.TrimSpace(connID)
	if id == "" {
		return false
	}
	if b.host == nil || b.host.db == nil {
		return true
	}
	conn, found, err := b.host.db.GetDBConnection(id)
	if err != nil {
		return true
	}
	if found && db.IsProdEnv(conn.Env) {
		return true
	}
	rconn, rfound, rerr := b.host.db.GetRedisConnection(id)
	if rerr != nil {
		return true
	}
	return rfound && db.IsProdEnv(rconn.Env)
}

func (b *dev0dMCPBackend) isStackIDProd(stackID string) bool {
	id := strings.TrimSpace(stackID)
	if id == "" || b.host == nil || b.host.db == nil {
		return false
	}
	wt, found, err := b.host.db.GetWorktreeStack(id)
	if err != nil {
		return true
	}
	if found && wt.DBConnID != "" {
		return b.isConnIDProd(wt.DBConnID)
	}
	return false
}

func (b *dev0dMCPBackend) isRemoteIDProd(remoteID string) bool {
	id := strings.TrimSpace(remoteID)
	if id == "" || b.host == nil || b.host.db == nil || b.host.db.SQL() == nil {
		return false
	}
	var env string
	err := b.host.db.SQL().QueryRowContext(context.Background(), `SELECT env FROM remote_devboxes WHERE id = ?`, id).Scan(&env)
	if errors.Is(err, sql.ErrNoRows) || isNoSuchTableErr(err) {
		return false
	}
	if err != nil {
		return true
	}
	return db.IsProdEnv(env)
}

func (b *dev0dMCPBackend) execRedisTool(connID, cmdText string, readOnly, confirmProd bool) (string, error) {
	if b.host == nil || b.host.db == nil {
		return "", errors.New("daemon redis runtime unavailable")
	}
	args, err := redisguard.TokenizeCommand(strings.TrimSpace(cmdText))
	if err != nil {
		if readOnly {
			return "", fmt.Errorf("MCP read-only policy rejected command: %w", err)
		}
		return "", fmt.Errorf("MCP Safe Mode rejected command: %w", err)
	}
	if err := redisguard.ValidateArgs(args, readOnly, true); err != nil {
		if readOnly {
			return "", fmt.Errorf("MCP read-only policy rejected command: %w", err)
		}
		return "", fmt.Errorf("MCP Safe Mode rejected command: %w", err)
	}
	rconn, ok, err := b.host.db.GetRedisConnection(connID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("connection %q not found", connID)
	}
	if !readOnly {
		if rconn.ReadOnly {
			return "", fmt.Errorf("connection %q is marked read-only", rconn.Label)
		}
		if db.IsProdEnv(rconn.Env) && !confirmProd {
			return "", fmt.Errorf("mutating MCP operation on production connection %q requires confirmProd=true", rconn.Label)
		}
	}
	pw := ""
	if rconn.SecretRef != "" && b.host.secret != nil {
		pw, _ = b.host.secret.Get(rconn.SecretRef)
	}
	var dial respDialFunc
	if b.host.sshMgr != nil {
		dial = b.host.sshMgr.Dial
	}
	exec := &dev0DataPlaneExecutor{dial: dial}
	ctx, cancel := context.WithTimeout(context.Background(), defaultRESPExecTimeout)
	defer cancel()
	c, r, err := exec.openRESPConn(ctx, rconn.ToDBConnection(), pw)
	if err != nil {
		return "", err
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(defaultRESPExecTimeout))
	if err := writeRESPCommand(c, args); err != nil {
		return "", scrubDPErr(err, pw)
	}
	val, err := readRESPValue(r, 0)
	if err != nil {
		return "", scrubDPErr(err, pw)
	}
	return dpFormatRedisJSON(val), nil
}

type daemonRemoteTrustBackend struct{ db *sql.DB }

func (t *daemonRemoteTrustBackend) Get(id string) (remote.TrustRecord, bool, error) {
	var rec remote.TrustRecord
	err := t.db.QueryRowContext(context.Background(),
		`SELECT id, spec_sha256, approved_at FROM trusted_remotes WHERE id = ?`, id,
	).Scan(&rec.ID, &rec.SpecSHA256, &rec.ApprovedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return remote.TrustRecord{}, false, nil
	}
	if err != nil {
		return remote.TrustRecord{}, false, err
	}
	return rec, true, nil
}

func (t *daemonRemoteTrustBackend) Put(rec remote.TrustRecord) error {
	_, err := t.db.ExecContext(context.Background(),
		`INSERT INTO trusted_remotes (id, spec_sha256, approved_at) VALUES (?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET spec_sha256=excluded.spec_sha256, approved_at=excluded.approved_at`,
		rec.ID, rec.SpecSHA256, rec.ApprovedAt,
	)
	return err
}

func (t *daemonRemoteTrustBackend) Delete(id string) error {
	_, err := t.db.ExecContext(context.Background(), `DELETE FROM trusted_remotes WHERE id = ?`, id)
	return err
}

func (b *dev0dMCPBackend) loadRemoteDevboxes() ([]remote.Devbox, error) {
	if b.host == nil || b.host.db == nil || b.host.db.SQL() == nil {
		return nil, errors.New("metadata database unavailable")
	}
	rows, err := b.host.db.SQL().QueryContext(context.Background(),
		`SELECT id, name, host, port, username, env, supervisor, ssh_host_id, services_json, tunnels_json, updated_at, schema_version, ssh_host_fingerprint
		 FROM remote_devboxes ORDER BY name ASC`,
	)
	if err != nil {
		if isNoSuchTableErr(err) {
			return []remote.Devbox{}, nil
		}
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]remote.Devbox, 0)
	for rows.Next() {
		var d remote.Devbox
		var servicesJSON, tunnelsJSON string
		if err := rows.Scan(&d.ID, &d.Name, &d.Host, &d.Port, &d.User, &d.Env, &d.Supervisor, &d.SSHHostID, &servicesJSON, &tunnelsJSON, &d.UpdatedAt, &d.SchemaVersion, &d.SSHHostFingerprint); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(servicesJSON), &d.Services)
		_ = json.Unmarshal([]byte(tunnelsJSON), &d.Tunnels)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (b *dev0dMCPBackend) readRemoteServicesStatus(remoteID string) (any, error) {
	boxes, err := b.loadRemoteDevboxes()
	if err != nil {
		return nil, err
	}
	var trustStore *remote.TrustStore
	if b.host != nil && b.host.db != nil && b.host.db.SQL() != nil {
		trustStore = remote.NewTrustStore(&daemonRemoteTrustBackend{db: b.host.db.SQL()})
	} else {
		trustStore = remote.NewTrustStore(nil)
	}
	resolveBox := func(d remote.Devbox) remote.Devbox {
		if b.host != nil && b.host.sshMgr != nil && d.Host != "" && d.Port > 0 {
			if fp, fpErr := b.host.sshMgr.HostFingerprint(d.Host, d.Port); fpErr == nil && fp != "" {
				d.SSHHostFingerprint = fp
			}
		}
		return d
	}
	if remoteID == "" {
		out := make([]map[string]any, 0, len(boxes))
		for _, raw := range boxes {
			box := resolveBox(raw)
			trust, _ := trustStore.Verify(box)
			out = append(out, map[string]any{"devbox": box, "trust": trust})
		}
		return out, nil
	}
	var matched *remote.Devbox
	for _, raw := range boxes {
		if raw.ID == remoteID {
			cp := resolveBox(raw)
			matched = &cp
			break
		}
	}
	if matched == nil {
		return nil, fmt.Errorf("remote devbox %q not found", remoteID)
	}
	trust, vErr := trustStore.Verify(*matched)
	if vErr != nil || !trust.Trusted {
		reason := trust.Reason
		if vErr != nil {
			reason = vErr.Error()
		}
		if reason == "" {
			reason = "remote devbox is not trusted"
		}
		return nil, fmt.Errorf("remote devbox %q trust check failed: %s", remoteID, reason)
	}
	if matched.SSHHostID == "" {
		return nil, fmt.Errorf("remote devbox %q has no sshHostId configured", matched.ID)
	}
	if b.host == nil || b.host.sshMgr == nil {
		return nil, errors.New("ssh manager unavailable")
	}
	cmd, err := remote.BuildListServicesCommand(matched.Supervisor)
	if err != nil {
		return nil, err
	}
	res, err := b.host.sshMgr.RunCommand(matched.SSHHostID, cmd)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"id":         matched.ID,
		"name":       matched.Name,
		"host":       matched.Host,
		"port":       matched.Port,
		"user":       matched.User,
		"env":        matched.Env,
		"supervisor": matched.Supervisor,
		"trust":      trust,
		"exitCode":   res.ExitCode,
		"durationMs": res.DurationMs,
		"output":     store.Redact(res.Output),
		"services":   remote.ParseServicesForSupervisor(matched.Supervisor, res.Output),
	}, nil
}

func redactEnvSnapshot(content, domain string) map[string]any {
	env := make(map[string]string)
	redactedCount := 0
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimPrefix(strings.TrimSpace(line), "export ")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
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
		upper := strings.ToUpper(key)
		sensitive := strings.HasSuffix(upper, "_KEY") || upper == "KEY"
		for _, needle := range []string{"SECRET", "PASSWORD", "PASSWD", "PASS", "PWD", "TOKEN", "API_KEY", "APIKEY", "APP_KEY", "PRIVATE", "AUTH", "CREDENTIAL", "DSN", "SIGNING", "SALT", "SESSION", "COOKIE", "CSRF", "CERT", "WEBHOOK", "BEARER", "OAUTH", "ENCRYPTION"} {
			if strings.Contains(upper, needle) {
				sensitive = true
				break
			}
		}
		if sensitive {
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
	return map[string]any{
		"domain":        domain,
		"exists":        content != "",
		"env":           env,
		"redactedCount": redactedCount,
	}
}
