package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/mailpit"
)

const (
	maxCLIPlanQueriesBytes = 1 << 20 // 1 MiB
	maxCLIAnalyticsReqSize = 1 << 20 // 1 MiB
	maxCLISchemaFileBytes  = 2 << 20 // 2 MiB
)

func (a *App) dbMod() *DBModule {
	if a.host == nil {
		return nil
	}
	if modAny, ok := a.host.Get("database"); ok {
		if dm, ok := modAny.(*DBModule); ok {
			return dm
		}
	}
	return nil
}

func readCLIRegularFileCapped(path string, maxBytes int64) ([]byte, error) {
	clean := strings.TrimSpace(path)
	info, err := os.Lstat(clean)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("refusing symlink or non-regular file %q", clean)
	}
	return fsutil.ReadFileCapped(clean, maxBytes)
}

// runCLIDBPlanCheck executes a persisted/file-backed EXPLAIN plan drift check as a CI gate.
// It returns a non-nil error (exit code 1 via FormatCLIResponse) on regression while keeping
// the full PlanDriftReport in envelope.Data; clean/non-regression drift exits 0.
func (a *App) runCLIDBPlanCheck(args []string) (any, error) {
	dm := a.dbMod()
	if dm == nil {
		return nil, moduleDisabledError("database")
	}
	var (
		connID       string
		queriesPath  string
		baselinePath string
	)
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		switch {
		case arg == "--conn" && i+1 < len(args):
			i++
			connID = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--conn="):
			connID = strings.TrimSpace(strings.TrimPrefix(arg, "--conn="))
		case arg == "--queries" && i+1 < len(args):
			i++
			queriesPath = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--queries="):
			queriesPath = strings.TrimSpace(strings.TrimPrefix(arg, "--queries="))
		case arg == "--baseline" && i+1 < len(args):
			i++
			baselinePath = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--baseline="):
			baselinePath = strings.TrimSpace(strings.TrimPrefix(arg, "--baseline="))
		case !strings.HasPrefix(arg, "-") && connID == "":
			connID = arg
		default:
			return nil, fmt.Errorf("unknown db plan-check flag %q", arg)
		}
	}
	if connID == "" {
		return nil, fmt.Errorf("usage: dev0 --cli db plan-check --conn <id> [--queries <file.json>] [--baseline <file.json>]")
	}
	if baselinePath != "" {
		if _, err := dm.api.LoadDBPlanDriftSnapshotFile(connID, baselinePath); err != nil {
			return nil, fmt.Errorf("load plan baseline: %w", err)
		}
	}
	var tracked []db.PlanDriftQueryEntry
	if queriesPath != "" {
		raw, err := readCLIRegularFileCapped(queriesPath, maxCLIPlanQueriesBytes)
		if err != nil {
			return nil, fmt.Errorf("read tracked queries: %w", err)
		}
		if err := json.Unmarshal(raw, &tracked); err != nil {
			return nil, fmt.Errorf("parse tracked queries JSON: %w", err)
		}
	}
	report, err := dm.api.RunDBPlanDriftCheck(connID, tracked)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(report.Verdict, "regression") {
		return report, fmt.Errorf("plan drift regression detected: %s", report.Summary)
	}
	return report, nil
}

func (a *App) runCLIMail(args []string) (any, error) {
	sm := a.servicesMod()
	if sm == nil {
		return nil, moduleDisabledError("services")
	}
	_, deps, err := sm.state()
	if err != nil {
		return nil, err
	}
	sub := "status"
	rest := []string{}
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
		rest = args[1:]
	}
	daemonEP := ""
	mailpitRunning, mailpitPort := sm.mailpitStatus()
	useDaemonFB := func() bool {
		if mailpitRunning {
			return false
		}
		_, ok := daemonMailFallbackRunning(deps, daemonEP)
		return ok
	}
	switch sub {
	case "status":
		unread := sm.api.MailpitUnread()
		fb := sm.api.GetSMTPFallbackStatus()
		if st, used, derr := statusSMTPFallbackPreferDaemon(deps, daemonEP); used && derr == nil {
			fb = st
			if !mailpitRunning && st.Running {
				unread = st.UnreadCount
			}
		}
		return map[string]any{
			"mailpitRunning": mailpitRunning,
			"mailpitPort":    mailpitPort,
			"unread":         unread,
			"fallback":       fb,
		}, nil
	case "list":
		if useDaemonFB() {
			page, _, derr := searchSMTPFallbackPreferDaemon(deps, daemonEP, "", 0, 50)
			if derr != nil {
				return nil, derr
			}
			return page.Messages, nil
		}
		return sm.api.MailpitListMessages()
	case "search":
		if len(rest) == 0 {
			return nil, fmt.Errorf("usage: dev0 --cli mail search <query> [start] [limit]")
		}
		start, limit := 0, 50
		if len(rest) > 1 {
			if v, err := strconv.Atoi(rest[1]); err == nil && v >= 0 {
				start = v
			}
		}
		if len(rest) > 2 {
			if v, err := strconv.Atoi(rest[2]); err == nil && v > 0 {
				limit = v
			}
		}
		if useDaemonFB() {
			page, _, derr := searchSMTPFallbackPreferDaemon(deps, daemonEP, rest[0], start, limit)
			return page, derr
		}
		return sm.api.MailpitSearchMessages(rest[0], start, limit)
	case "get":
		if len(rest) == 0 {
			return nil, fmt.Errorf("usage: dev0 --cli mail get <id>")
		}
		if useDaemonFB() {
			msg, _, derr := getSMTPFallbackMessagePreferDaemon(deps, daemonEP, rest[0])
			return msg, derr
		}
		return sm.api.MailpitGetMessage(rest[0])
	case "diagnose":
		if len(rest) == 0 {
			return nil, fmt.Errorf("usage: dev0 --cli mail diagnose <id>")
		}
		if useDaemonFB() {
			hdrs, _, derr := getSMTPFallbackHeadersPreferDaemon(deps, daemonEP, rest[0])
			if derr != nil {
				return nil, derr
			}
			return mailpit.DiagnoseHeaders(rest[0], hdrs), nil
		}
		return sm.api.MailpitDiagnoseMessage(rest[0])
	case "audit":
		if len(rest) == 0 {
			return nil, fmt.Errorf("usage: dev0 --cli mail audit <id>")
		}
		if useDaemonFB() {
			msg, _, derr := getSMTPFallbackMessagePreferDaemon(deps, daemonEP, rest[0])
			if derr != nil {
				return nil, derr
			}
			return mailpit.AuditHTML(msg.HTML), nil
		}
		return sm.api.MailpitAuditMessageHTML(rest[0])
	case "links":
		if len(rest) == 0 {
			return nil, fmt.Errorf("usage: dev0 --cli mail links <id>")
		}
		if useDaemonFB() {
			msg, _, derr := getSMTPFallbackMessagePreferDaemon(deps, daemonEP, rest[0])
			if derr != nil {
				return nil, derr
			}
			return mailpit.CheckLoopbackLinks(deps.StopCtx, msg.Text, msg.HTML), nil
		}
		return sm.api.MailpitCheckLoopbackLinks(rest[0])
	case "tags":
		if useDaemonFB() {
			tags, _, derr := listSMTPFallbackTagsPreferDaemon(deps, daemonEP)
			return tags, derr
		}
		return sm.api.MailpitListTags()
	case "mark-read":
		if len(rest) == 0 {
			return nil, fmt.Errorf("usage: dev0 --cli mail mark-read <id> [true|false]")
		}
		read := true
		if len(rest) > 1 {
			read = !strings.EqualFold(rest[1], "false") && rest[1] != "0"
		}
		if useDaemonFB() {
			if _, derr := markReadSMTPFallbackPreferDaemon(deps, daemonEP, rest[0], read); derr != nil {
				return nil, derr
			}
			return map[string]any{"id": rest[0], "read": read}, nil
		}
		if err := sm.api.MailpitMarkRead(rest[0], read); err != nil {
			return nil, err
		}
		return map[string]any{"id": rest[0], "read": read}, nil
	case "delete":
		if len(rest) == 0 {
			return nil, fmt.Errorf("usage: dev0 --cli mail delete <id>")
		}
		if useDaemonFB() {
			if _, derr := deleteSMTPFallbackPreferDaemon(deps, daemonEP, rest[0]); derr != nil {
				return nil, derr
			}
			return map[string]any{"deleted": rest[0]}, nil
		}
		if err := sm.api.MailpitDeleteMessage(rest[0]); err != nil {
			return nil, err
		}
		return map[string]any{"deleted": rest[0]}, nil
	case "clear":
		if useDaemonFB() {
			if deps.Config != nil && db.IsProdEnv(deps.Config().ActiveOverlay) {
				return nil, fmt.Errorf("blocked: refusing to clear Mailpit inbox while production overlay is active")
			}
			if _, derr := clearSMTPFallbackPreferDaemon(deps, daemonEP); derr != nil {
				return nil, derr
			}
			return map[string]any{"cleared": true}, nil
		}
		if err := sm.api.MailpitDeleteAll(); err != nil {
			return nil, err
		}
		return map[string]any{"cleared": true}, nil
	case "fallback":
		action := "status"
		if len(rest) > 0 && strings.TrimSpace(rest[0]) != "" {
			action = strings.ToLower(strings.TrimSpace(rest[0]))
		}
		switch action {
		case "status":
			if st, used, derr := statusSMTPFallbackPreferDaemon(deps, daemonEP); used {
				return st, derr
			}
			return sm.api.GetSMTPFallbackStatus(), nil
		case "start":
			port := 1025
			if len(rest) > 1 {
				p, err := strconv.Atoi(rest[1])
				if err != nil || p < 0 || p > 65535 {
					return nil, fmt.Errorf("invalid fallback SMTP port %q", rest[1])
				}
				port = p
			}
			host := ""
			if deps.Config != nil {
				host = deps.Config().BindAddress
			}
			if st, used, derr := startSMTPFallbackPreferDaemon(deps, daemonEP, host, port); used {
				return st, derr
			}
			return sm.api.StartSMTPFallback(port)
		case "stop":
			if used, derr := stopSMTPFallbackPreferDaemon(deps, daemonEP); used {
				if derr != nil {
					return nil, derr
				}
				return map[string]any{"stopped": true}, nil
			}
			if err := sm.api.StopSMTPFallback(); err != nil {
				return nil, err
			}
			return map[string]any{"stopped": true}, nil
		default:
			return nil, fmt.Errorf("unknown mail fallback subcommand %q (use status, start [port], or stop)", action)
		}
	default:
		return nil, fmt.Errorf("unknown mail subcommand %q (use status, list, search, get, diagnose, audit, links, tags, mark-read, delete, clear, or fallback)", sub)
	}
}

func (a *App) runCLIAnalytics(args []string) (any, error) {
	dm := a.dbMod()
	if dm == nil {
		return nil, moduleDisabledError("database")
	}
	if len(args) == 0 {
		return nil, fmt.Errorf("usage: dev0 --cli analytics <inspect|query|export-ndjson|export-parquet> [flags]")
	}
	sub := strings.ToLower(strings.TrimSpace(args[0]))
	rest := args[1:]
	switch sub {
	case "inspect":
		var filePath, format string
		for i := 0; i < len(rest); i++ {
			arg := strings.TrimSpace(rest[i])
			switch {
			case arg == "--path" && i+1 < len(rest):
				i++
				filePath = strings.TrimSpace(rest[i])
			case strings.HasPrefix(arg, "--path="):
				filePath = strings.TrimSpace(strings.TrimPrefix(arg, "--path="))
			case arg == "--format" && i+1 < len(rest):
				i++
				format = strings.TrimSpace(rest[i])
			case strings.HasPrefix(arg, "--format="):
				format = strings.TrimSpace(strings.TrimPrefix(arg, "--format="))
			case !strings.HasPrefix(arg, "-") && filePath == "":
				filePath = arg
			default:
				return nil, fmt.Errorf("unknown analytics inspect flag %q", arg)
			}
		}
		if filePath == "" {
			return nil, fmt.Errorf("usage: dev0 --cli analytics inspect --path <file> [--format <auto|csv|jsonl|redis_jsonl|parquet>]")
		}
		return dm.api.InspectAnalyticsFile(filePath, format)
	case "query", "export-ndjson", "export-parquet":
		req, outPath, err := parseCLIAnalyticsRequest(rest)
		if err != nil {
			return nil, err
		}
		if sub == "query" {
			return dm.api.RunFileAnalyticsQuery(req)
		}
		if outPath == "" {
			return nil, fmt.Errorf("--out <path> is required for analytics %s", sub)
		}
		if sub == "export-ndjson" {
			return dm.api.ExportFileAnalyticsNDJSON(req, outPath)
		}
		return dm.api.ExportFileAnalyticsParquet(req, outPath)
	default:
		return nil, fmt.Errorf("unknown analytics subcommand %q (use inspect, query, export-ndjson, or export-parquet)", sub)
	}
}

func parseCLIAnalyticsRequest(args []string) (db.FileAnalyticsRequest, string, error) {
	var (
		req     db.FileAnalyticsRequest
		outPath string
	)
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		switch {
		case arg == "--req" && i+1 < len(args):
			i++
			rawArg := strings.TrimSpace(args[i])
			var data []byte
			var err error
			if strings.HasPrefix(rawArg, "@") {
				data, err = readCLIRegularFileCapped(strings.TrimPrefix(rawArg, "@"), maxCLIAnalyticsReqSize)
				if err != nil {
					return req, "", fmt.Errorf("read analytics request file: %w", err)
				}
			} else {
				data = []byte(rawArg)
			}
			if err := json.Unmarshal(data, &req); err != nil {
				return req, "", fmt.Errorf("parse analytics request JSON: %w", err)
			}
		case arg == "--source" && i+1 < len(args):
			i++
			spec, err := parseCLIAnalyticsSource(args[i])
			if err != nil {
				return req, "", err
			}
			req.Sources = append(req.Sources, spec)
		case strings.HasPrefix(arg, "--source="):
			spec, err := parseCLIAnalyticsSource(strings.TrimPrefix(arg, "--source="))
			if err != nil {
				return req, "", err
			}
			req.Sources = append(req.Sources, spec)
		case arg == "--sql" && i+1 < len(args):
			i++
			req.SQL = args[i]
		case strings.HasPrefix(arg, "--sql="):
			req.SQL = strings.TrimPrefix(arg, "--sql=")
		case arg == "--max-rows" && i+1 < len(args):
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil || v < 0 {
				return req, "", fmt.Errorf("invalid --max-rows value %q", args[i])
			}
			req.MaxRows = v
		case arg == "--timeout" && i+1 < len(args):
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil || v < 0 {
				return req, "", fmt.Errorf("invalid --timeout value %q", args[i])
			}
			req.TimeoutSec = v
		case arg == "--out" && i+1 < len(args):
			i++
			outPath = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--out="):
			outPath = strings.TrimSpace(strings.TrimPrefix(arg, "--out="))
		case arg == "--mode" && i+1 < len(args):
			i++
			req.Mode = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--mode="):
			req.Mode = strings.TrimSpace(strings.TrimPrefix(arg, "--mode="))
		default:
			return req, "", fmt.Errorf("unknown analytics flag %q", arg)
		}
	}
	return req, outPath, nil
}

func parseCLIAnalyticsSource(raw string) (db.AnalyticsSourceSpec, error) {
	eq := strings.IndexByte(raw, '=')
	if eq <= 0 || eq == len(raw)-1 {
		return db.AnalyticsSourceSpec{}, fmt.Errorf("invalid --source %q (expected table=path or table=path:format)", raw)
	}
	table := strings.TrimSpace(raw[:eq])
	rest := strings.TrimSpace(raw[eq+1:])
	format := ""
	// Only split trailing :format when the suffix matches a known format (avoids Windows drive colon).
	if idx := strings.LastIndexByte(rest, ':'); idx > 1 {
		cand := strings.ToLower(strings.TrimSpace(rest[idx+1:]))
		switch cand {
		case "auto", "csv", "jsonl", "redis_jsonl", "parquet":
			format = cand
			rest = strings.TrimSpace(rest[:idx])
		}
	}
	return db.AnalyticsSourceSpec{Table: table, Path: rest, Format: format}, nil
}

func resolveCLISchemasDir(override string) (string, error) {
	if clean := strings.TrimSpace(override); clean != "" {
		info, err := os.Lstat(clean)
		if err != nil {
			return "", fmt.Errorf("stat schemas dir %q: %w", clean, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", fmt.Errorf("schemas dir %q must be a non-symlink directory", clean)
		}
		return filepath.Clean(clean), nil
	}
	candidates := []string{
		filepath.Join("docs", "public", "schemas"),
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "schemas"),
			filepath.Join(exeDir, "..", "docs", "public", "schemas"),
		)
	}
	for _, dir := range candidates {
		if info, err := os.Lstat(dir); err == nil && info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
			return filepath.Clean(dir), nil
		}
	}
	return "", fmt.Errorf("JSON schemas directory not found; pass --dir <docs/public/schemas>")
}

func (a *App) runCLISchema(args []string) (any, error) {
	sub := "list"
	rest := []string{}
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
		rest = args[1:]
	}
	var dirOverride, name, outDir string
	for i := 0; i < len(rest); i++ {
		arg := strings.TrimSpace(rest[i])
		switch {
		case arg == "--dir" && i+1 < len(rest):
			i++
			dirOverride = strings.TrimSpace(rest[i])
		case strings.HasPrefix(arg, "--dir="):
			dirOverride = strings.TrimSpace(strings.TrimPrefix(arg, "--dir="))
		case arg == "--name" && i+1 < len(rest):
			i++
			name = strings.TrimSpace(rest[i])
		case strings.HasPrefix(arg, "--name="):
			name = strings.TrimSpace(strings.TrimPrefix(arg, "--name="))
		case arg == "--out" && i+1 < len(rest):
			i++
			outDir = strings.TrimSpace(rest[i])
		case strings.HasPrefix(arg, "--out="):
			outDir = strings.TrimSpace(strings.TrimPrefix(arg, "--out="))
		default:
			return nil, fmt.Errorf("unknown schema flag %q", arg)
		}
	}
	schemasDir, err := resolveCLISchemasDir(dirOverride)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(schemasDir)
	if err != nil {
		return nil, fmt.Errorf("read schemas dir: %w", err)
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		if strings.HasSuffix(strings.ToLower(entry.Name()), ".schema.json") {
			files = append(files, entry.Name())
		}
	}
	sort.Strings(files)

	switch sub {
	case "list":
		return map[string]any{"dir": schemasDir, "schemas": files}, nil
	case "export":
		selected := files
		if name != "" {
			if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
				return nil, fmt.Errorf("invalid schema name %q", name)
			}
			want := name
			if !strings.HasSuffix(strings.ToLower(want), ".json") {
				want += ".schema.json"
			}
			found := false
			for _, f := range files {
				if strings.EqualFold(f, want) {
					selected = []string{f}
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("schema %q not found in %s", name, schemasDir)
			}
		}
		if outDir == "" {
			if len(selected) == 1 {
				raw, err := fsutil.ReadFileCapped(filepath.Join(schemasDir, selected[0]), maxCLISchemaFileBytes)
				if err != nil {
					return nil, err
				}
				var parsed any
				if err := json.Unmarshal(raw, &parsed); err != nil {
					return nil, fmt.Errorf("parse schema %s: %w", selected[0], err)
				}
				return map[string]any{"name": selected[0], "schema": parsed}, nil
			}
			return map[string]any{"dir": schemasDir, "schemas": selected}, nil
		}
		if err := os.MkdirAll(outDir, 0o750); err != nil {
			return nil, fmt.Errorf("create output dir: %w", err)
		}
		exported := make([]string, 0, len(selected))
		for _, f := range selected {
			raw, err := fsutil.ReadFileCapped(filepath.Join(schemasDir, f), maxCLISchemaFileBytes)
			if err != nil {
				return nil, fmt.Errorf("read schema %s: %w", f, err)
			}
			dst := filepath.Join(outDir, f)
			if err := fsutil.WriteAtomicTemp(outDir, ".schema-export-*.tmp", dst, raw, 0o644); err != nil {
				return nil, fmt.Errorf("write schema %s: %w", dst, err)
			}
			exported = append(exported, dst)
		}
		return map[string]any{"outDir": outDir, "exported": exported}, nil
	default:
		return nil, fmt.Errorf("unknown schema subcommand %q (use list or export)", sub)
	}
}
