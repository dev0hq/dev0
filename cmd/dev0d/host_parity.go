package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

func newVaultEnvResolver(secrets store.SecretStore) func(serviceID string, keys []string) map[string]string {
	if secrets == nil {
		return nil
	}
	return func(serviceID string, keys []string) map[string]string {
		out := make(map[string]string, len(keys))
		for _, k := range keys {
			if val, err := secrets.Get("dev0/service/" + serviceID + "/" + k); err == nil && val != "" {
				out[k] = val
			} else if val, err := secrets.Get("dev0/vault/" + k); err == nil && val != "" {
				out[k] = val
			}
		}
		return out
	}
}

func collectDaemonRuntimeBinDirs(paths config.Paths, mgr *services.Manager) []string {
	cfg, err := config.Load(paths)
	if err != nil {
		cfg = config.Defaults(paths)
	}
	var dirs []string
	versions := phpmgr.ScanVersions(paths.RuntimesDir, nil)
	for _, v := range versions {
		if cfg.ActivePHP != "" && v.Version == cfg.ActivePHP {
			dirs = append(dirs, v.Dir)
			break
		}
	}
	if len(dirs) == 0 && len(versions) > 0 {
		dirs = append(dirs, versions[0].Dir)
	}
	if mgr != nil {
		for _, bin := range mgr.BinaryPaths() {
			if strings.TrimSpace(bin) != "" {
				dirs = append(dirs, filepath.Dir(bin))
			}
		}
	}
	return dirs
}

func newSSHProxyCommandLookup(storeDB *store.DB) ssh.ProxyCommandLookup {
	return func(hostID string) (ssh.ProxyCommandConfig, error) {
		cleanID := strings.TrimSpace(hostID)
		if cleanID == "" || storeDB == nil || storeDB.SQL() == nil {
			return ssh.ProxyCommandConfig{}, nil
		}
		var cmd, sha string
		err := storeDB.SQL().QueryRowContext(context.Background(),
			`SELECT proxy_command, proxy_command_sha256 FROM ssh_host_options WHERE host_id = ?`,
			cleanID,
		).Scan(&cmd, &sha)
		if errors.Is(err, sql.ErrNoRows) {
			return ssh.ProxyCommandConfig{}, nil
		}
		if err != nil {
			// Table may not exist yet on fresh installs before GUI module migrations run.
			if strings.Contains(strings.ToLower(err.Error()), "no such table") {
				return ssh.ProxyCommandConfig{}, nil
			}
			return ssh.ProxyCommandConfig{}, err
		}
		return ssh.ProxyCommandConfig{
			Command: cmd,
			SHA256:  sha,
		}, nil
	}
}

func loadDaemonSiteAliasesMap(storeDB *store.DB) map[string][]string {
	out := make(map[string][]string)
	if storeDB == nil || storeDB.SQL() == nil {
		return out
	}
	rows, err := storeDB.SQL().QueryContext(context.Background(), `SELECT id, aliases_json FROM sites`)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			continue
		}
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var aliases []string
		if err := json.Unmarshal([]byte(raw), &aliases); err == nil && len(aliases) > 0 {
			out[id] = aliases
		}
	}
	if err := rows.Err(); err != nil {
		return out
	}
	return out
}

func daemonSitesWithAliases(sites []vhosts.Site, storeDB *store.DB) []vhosts.Site {
	aliasesByID := loadDaemonSiteAliasesMap(storeDB)
	if len(aliasesByID) == 0 {
		return sites
	}
	for i := range sites {
		if len(sites[i].Aliases) == 0 {
			if aliases, ok := aliasesByID[sites[i].ID]; ok {
				sites[i].Aliases = aliases
			}
		}
	}
	return sites
}

func loadDaemonTaskJobs(storeDB *store.DB) []services.ScheduledJob {
	if storeDB == nil || storeDB.SQL() == nil {
		return nil
	}
	rows, err := storeDB.SQL().QueryContext(context.Background(), `SELECT id, name, site, command, work_dir, schedule, timeout_sec, enabled, last_run_at, last_status, last_error FROM scheduled_jobs ORDER BY name ASC`)
	if err != nil {
		// Table may not exist yet on fresh installs before GUI module migrations run.
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []services.ScheduledJob
	for rows.Next() {
		var j services.ScheduledJob
		var enabled int
		if err := rows.Scan(&j.ID, &j.Name, &j.Site, &j.Command, &j.WorkDir, &j.Schedule, &j.TimeoutSec, &enabled, &j.LastRunAt, &j.LastStatus, &j.LastError); err != nil {
			continue
		}
		j.Enabled = enabled != 0
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		return nil
	}
	return out
}

func syncAllSchedulerJobs(owner *daemon.SchedulerOwner, storeDB *store.DB) ([]store.DBBackupSchedule, []services.ScheduledJob) {
	if owner == nil || storeDB == nil {
		return nil, nil
	}
	backups := syncBackupScheduleJobs(owner, storeDB)
	tasks := loadDaemonTaskJobs(storeDB)
	activeTasks := make(map[string]bool, len(tasks))
	for _, t := range tasks {
		activeTasks[t.ID] = true
		_ = owner.UpsertJob(daemon.ScheduledJob{
			ID:         t.ID,
			Name:       t.Name,
			Schedule:   t.Schedule,
			Kind:       "task",
			TargetID:   t.Site,
			Enabled:    t.Enabled,
			LastRunAt:  t.LastRunAt,
			LastStatus: t.LastStatus,
		})
	}
	for _, j := range owner.List() {
		if j.Kind == "task" && !activeTasks[j.ID] {
			owner.RemoveJob(j.ID)
		}
	}
	return backups, tasks
}

func newUnifiedJobTrigger(
	storeDB *store.DB,
	sqlMgr *db.Manager,
	secrets store.SecretStore,
	logFn func(source, level, msg string),
	runtimeBinDirs func() []string,
) daemon.JobTriggerFunc {
	backupFn := newBackupJobTrigger(storeDB, sqlMgr, secrets, logFn)
	return func(ctx context.Context, job daemon.ScheduledJob) (string, error) {
		if job.Kind == "task" {
			return runDaemonTaskJob(ctx, storeDB, job.ID, logFn, runtimeBinDirs)
		}
		return backupFn(ctx, job)
	}
}

func runDaemonTaskJob(ctx context.Context, storeDB *store.DB, jobID string, logFn func(source, level, msg string), runtimeBinDirs func() []string) (string, error) {
	if storeDB == nil || storeDB.SQL() == nil {
		return "", errors.New("metadata database unavailable")
	}
	var target *services.ScheduledJob
	for _, j := range loadDaemonTaskJobs(storeDB) {
		if j.ID == jobID {
			cp := j
			target = &cp
			break
		}
	}
	if target == nil {
		return "", fmt.Errorf("scheduled job %q not found", jobID)
	}
	sched := services.NewScheduler(nil, func(run services.ScheduledJobRun, errText string) {
		_, _ = storeDB.SQL().ExecContext(context.WithoutCancel(ctx),
			`INSERT INTO scheduled_job_runs (id, job_id, started_at, finished_at, exit_code, status, output) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			run.ID, run.JobID, run.StartedAt, run.FinishedAt, run.ExitCode, run.Status, store.Redact(run.Output),
		)
		_, _ = storeDB.SQL().ExecContext(context.WithoutCancel(ctx),
			`UPDATE scheduled_jobs SET last_run_at=?, last_status=?, last_error=? WHERE id=?`,
			run.FinishedAt, run.Status, store.Redact(errText), run.JobID,
		)
		_, _ = storeDB.SQL().ExecContext(context.WithoutCancel(ctx),
			`DELETE FROM scheduled_job_runs WHERE job_id=? AND id NOT IN (SELECT id FROM scheduled_job_runs WHERE job_id=? ORDER BY finished_at DESC LIMIT 30)`,
			run.JobID, run.JobID,
		)
	}, logFn)
	if runtimeBinDirs != nil {
		sched.SetRuntimeBinDirs(runtimeBinDirs)
	}
	run, err := sched.RunNowContext(ctx, *target)
	if err != nil {
		return "", fmt.Errorf("%s", store.Redact(err.Error()))
	}
	return fmt.Sprintf("task %s (%s, exit %d)", target.Name, run.Status, run.ExitCode), nil
}

func tickUnifiedScheduler(ctx context.Context, owner *daemon.SchedulerOwner, storeDB *store.DB, now time.Time) {
	backups, tasks := syncAllSchedulerJobs(owner, storeDB)
	for _, s := range backups {
		if db.IsBackupScheduleDue(s, now) {
			_, _ = owner.Trigger(ctx, s.ID, "scheduler")
		}
	}
	for _, t := range tasks {
		if !t.Enabled || strings.TrimSpace(t.Schedule) == "" {
			continue
		}
		if matched, err := services.ScheduleMatches(t.Schedule, now); err == nil && matched {
			_, _ = owner.Trigger(ctx, t.ID, "scheduler")
		}
	}
}
