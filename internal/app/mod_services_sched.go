package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/store"
)

var (
	servicesSchedMu sync.Mutex
	servicesScheds  = make(map[*ServicesModule]*services.Scheduler)
)

// Migrations adds persistent scheduled_jobs and scheduled_job_runs tables for ServicesModule.
func (m *ServicesModule) Migrations() []store.Migration {
	return []store.Migration{
		{
			Version: 1,
			DDL: `
			CREATE TABLE IF NOT EXISTS scheduled_jobs (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				site TEXT NOT NULL DEFAULT '',
				command TEXT NOT NULL,
				work_dir TEXT NOT NULL DEFAULT '',
				schedule TEXT NOT NULL,
				timeout_sec INTEGER NOT NULL DEFAULT 120,
				enabled INTEGER NOT NULL DEFAULT 1,
				last_run_at TEXT NOT NULL DEFAULT '',
				last_status TEXT NOT NULL DEFAULT '',
				last_error TEXT NOT NULL DEFAULT ''
			);
			CREATE TABLE IF NOT EXISTS scheduled_job_runs (
				id TEXT PRIMARY KEY,
				job_id TEXT NOT NULL,
				started_at TEXT NOT NULL,
				finished_at TEXT NOT NULL,
				exit_code INTEGER NOT NULL DEFAULT 0,
				status TEXT NOT NULL,
				output TEXT NOT NULL DEFAULT ''
			);`,
		},
	}
}

func (m *ServicesModule) startScheduler(ctx context.Context, deps Deps) {
	sched := services.NewScheduler(
		func() []services.ScheduledJob {
			return m.api.ListScheduledJobs()
		},
		func(run services.ScheduledJobRun, errText string) {
			if deps.DB == nil || deps.DB.SQL() == nil {
				return
			}
			_, _ = deps.DB.SQL().ExecContext(context.WithoutCancel(ctx),
				`INSERT INTO scheduled_job_runs (id, job_id, started_at, finished_at, exit_code, status, output) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				run.ID, run.JobID, run.StartedAt, run.FinishedAt, run.ExitCode, run.Status, store.Redact(run.Output),
			)
			_, _ = deps.DB.SQL().ExecContext(context.WithoutCancel(ctx),
				`UPDATE scheduled_jobs SET last_run_at=?, last_status=?, last_error=? WHERE id=?`,
				run.FinishedAt, run.Status, store.Redact(errText), run.JobID,
			)
			_, _ = deps.DB.SQL().ExecContext(context.WithoutCancel(ctx),
				`DELETE FROM scheduled_job_runs WHERE job_id=? AND id NOT IN (SELECT id FROM scheduled_job_runs WHERE job_id=? ORDER BY finished_at DESC LIMIT 30)`,
				run.JobID, run.JobID,
			)
		},
		deps.Log,
	)
	if deps.RuntimeBinDirs != nil {
		sched.SetRuntimeBinDirs(deps.RuntimeBinDirs)
	}
	attachInProcessBackupScheduleFallback(ctx, sched, deps)
	servicesSchedMu.Lock()
	if prev := servicesScheds[m]; prev != nil {
		prev.Close()
	}
	servicesScheds[m] = sched
	servicesSchedMu.Unlock()
	sched.Start(ctx)
}

func (m *ServicesModule) stopScheduler() {
	servicesSchedMu.Lock()
	sched := servicesScheds[m]
	delete(servicesScheds, m)
	servicesSchedMu.Unlock()
	if sched != nil {
		sched.Close()
	}
}

func attachInProcessBackupScheduleFallback(ctx context.Context, sched *services.Scheduler, deps Deps) {
	if sched == nil || deps.DB == nil {
		return
	}
	var (
		mu      sync.Mutex
		running = make(map[string]bool)
	)
	sched.SetTickHook(func(now time.Time) {
		if deps.Config != nil {
			cfg := deps.Config()
			own := DaemonOwnershipConfigFromConfig(cfg.Daemon)
			if !deps.InProcess && cfg.Daemon.Enabled && own.OwnScheduler {
				return
			}
		}
		scheds, err := deps.DB.ListDBBackupSchedules("")
		if err != nil || len(scheds) == 0 {
			return
		}
		for _, s := range scheds {
			if !db.IsBackupScheduleDue(s, now) {
				continue
			}
			mu.Lock()
			if running[s.ID] {
				mu.Unlock()
				continue
			}
			running[s.ID] = true
			mu.Unlock()
			go func(bSched store.DBBackupSchedule) {
				defer func() {
					mu.Lock()
					delete(running, bSched.ID)
					mu.Unlock()
				}()
				runInProcessBackupSchedule(ctx, deps, bSched)
			}(s)
		}
	})
}

func runInProcessBackupSchedule(ctx context.Context, deps Deps, sched store.DBBackupSchedule) {
	if deps.DB == nil {
		return
	}
	conn, ok, err := deps.DB.GetDBConnection(sched.ConnectionID)
	if err != nil || !ok {
		return
	}
	dbPassword := ""
	if conn.SecretRef != "" {
		if deps.Secrets == nil {
			redacted := store.Redact(fmt.Sprintf("OS keyring unavailable for connection %q", conn.Label))
			_ = deps.DB.RecordDBBackupScheduleRun(sched.ID, "error", redacted, "", time.Now().UTC().Format(time.RFC3339))
			return
		}
		pw, sErr := deps.Secrets.Get(conn.SecretRef)
		if sErr != nil {
			redacted := store.Redact(sErr.Error())
			_ = deps.DB.RecordDBBackupScheduleRun(sched.ID, "error", redacted, "", time.Now().UTC().Format(time.RFC3339))
			return
		}
		dbPassword = pw
	}
	sqlMgr := db.NewManager(deps.DialSSH)
	defer sqlMgr.ClosePools()
	if ctx == nil {
		ctx = context.Background()
	}
	res, runErr := db.RunScheduledEncryptedBackup(ctx, sqlMgr, conn, dbPassword, sched, deps.Secrets)
	if runErr != nil {
		redacted := store.Redact(runErr.Error())
		_ = deps.DB.RecordDBBackupScheduleRun(sched.ID, "error", redacted, "", time.Now().UTC().Format(time.RFC3339))
		if deps.Log != nil {
			deps.Log("scheduler", "err", fmt.Sprintf("in-process encrypted backup %s failed: %s", sched.Label, redacted))
		}
		return
	}
	_ = deps.DB.RecordDBBackupScheduleRun(sched.ID, "ok", "", res.FileName, res.ExecutedAt)
	if deps.Log != nil {
		deps.Log("scheduler", "ok", fmt.Sprintf("in-process encrypted backup %s -> %s (%d rows, %d ms)", sched.Label, res.FileName, res.Rows, res.DurationMs))
	}
}

// ListScheduledJobs returns all configured scheduled local jobs ordered by name.
func (api *ServicesAPI) ListScheduledJobs() []services.ScheduledJob {
	_, deps, err := api.m.state()
	if err != nil || deps.DB == nil || deps.DB.SQL() == nil {
		return []services.ScheduledJob{}
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(), `SELECT id, name, site, command, work_dir, schedule, timeout_sec, enabled, last_run_at, last_status, last_error FROM scheduled_jobs ORDER BY name ASC`)
	if err != nil {
		return []services.ScheduledJob{}
	}
	defer func() { _ = rows.Close() }()
	out := make([]services.ScheduledJob, 0)
	for rows.Next() {
		var j services.ScheduledJob
		var en int
		if err := rows.Scan(&j.ID, &j.Name, &j.Site, &j.Command, &j.WorkDir, &j.Schedule, &j.TimeoutSec, &en, &j.LastRunAt, &j.LastStatus, &j.LastError); err != nil {
			continue
		}
		j.Enabled = en != 0
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		return []services.ScheduledJob{}
	}
	return out
}

// SaveScheduledJob validates and persists a scheduled local job.
func (api *ServicesAPI) SaveScheduledJob(job services.ScheduledJob) (services.ScheduledJob, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return services.ScheduledJob{}, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return services.ScheduledJob{}, fmt.Errorf("database unavailable")
	}
	job.Name = strings.TrimSpace(job.Name)
	job.Command = strings.TrimSpace(job.Command)
	job.Schedule = strings.TrimSpace(job.Schedule)
	if job.Name == "" || job.Command == "" {
		return services.ScheduledJob{}, fmt.Errorf("job name and command are required")
	}
	if err := services.ValidateSchedule(job.Schedule); err != nil {
		return services.ScheduledJob{}, err
	}
	if wd := strings.TrimSpace(job.WorkDir); wd != "" {
		validatedDir, verr := validateScheduledJobWorkDir(wd)
		if verr != nil {
			return services.ScheduledJob{}, verr
		}
		job.WorkDir = validatedDir
	} else {
		job.WorkDir = ""
	}
	if job.TimeoutSec <= 0 {
		job.TimeoutSec = 120
	} else if job.TimeoutSec > 600 {
		job.TimeoutSec = 600
	}
	if strings.TrimSpace(job.ID) == "" {
		var b [8]byte
		_, _ = rand.Read(b[:])
		job.ID = hex.EncodeToString(b[:])
	}
	en := 0
	if job.Enabled {
		en = 1
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(),
		`INSERT INTO scheduled_jobs (id, name, site, command, work_dir, schedule, timeout_sec, enabled, last_run_at, last_status, last_error)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, site=excluded.site, command=excluded.command, work_dir=excluded.work_dir, schedule=excluded.schedule, timeout_sec=excluded.timeout_sec, enabled=excluded.enabled`,
		job.ID, job.Name, strings.TrimSpace(job.Site), job.Command, strings.TrimSpace(job.WorkDir), job.Schedule, job.TimeoutSec, en, job.LastRunAt, job.LastStatus, job.LastError,
	)
	return job, err
}

// DeleteScheduledJob removes a scheduled job and its run history.
func (api *ServicesAPI) DeleteScheduledJob(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return nil
	}
	cleanID := strings.TrimSpace(id)
	if _, err = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM scheduled_job_runs WHERE job_id = ?`, cleanID); err != nil {
		return err
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM scheduled_jobs WHERE id = ?`, cleanID)
	return err
}

// RunScheduledJobNow triggers a saved scheduled job immediately.
func (api *ServicesAPI) RunScheduledJobNow(id string) (services.ScheduledJobRun, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return services.ScheduledJobRun{}, err
	}
	var target *services.ScheduledJob
	for _, j := range api.ListScheduledJobs() {
		if j.ID == strings.TrimSpace(id) {
			cp := j
			target = &cp
			break
		}
	}
	if target == nil {
		return services.ScheduledJobRun{}, fmt.Errorf("scheduled job %q not found", id)
	}
	servicesSchedMu.Lock()
	sched := servicesScheds[api.m]
	servicesSchedMu.Unlock()
	if sched == nil {
		sched = services.NewScheduler(nil, func(run services.ScheduledJobRun, errText string) {
			if deps.DB != nil && deps.DB.SQL() != nil {
				_, _ = deps.DB.SQL().ExecContext(context.Background(),
					`INSERT INTO scheduled_job_runs (id, job_id, started_at, finished_at, exit_code, status, output) VALUES (?, ?, ?, ?, ?, ?, ?)`,
					run.ID, run.JobID, run.StartedAt, run.FinishedAt, run.ExitCode, run.Status, store.Redact(run.Output),
				)
				_, _ = deps.DB.SQL().ExecContext(context.Background(),
					`UPDATE scheduled_jobs SET last_run_at=?, last_status=?, last_error=? WHERE id=?`,
					run.FinishedAt, run.Status, store.Redact(errText), run.JobID,
				)
				_, _ = deps.DB.SQL().ExecContext(context.Background(),
					`DELETE FROM scheduled_job_runs WHERE job_id=? AND id NOT IN (SELECT id FROM scheduled_job_runs WHERE job_id=? ORDER BY finished_at DESC LIMIT 30)`,
					run.JobID, run.JobID,
				)
			}
		}, deps.Log)
		if deps.RuntimeBinDirs != nil {
			sched.SetRuntimeBinDirs(deps.RuntimeBinDirs)
		}
	}
	return sched.RunNow(*target)
}

func validateScheduledJobWorkDir(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.ContainsAny(trimmed, "\x00\r\n") || isUNCOrDevicePath(trimmed) {
		return "", fmt.Errorf("invalid or network job workDir %q", raw)
	}
	slash := strings.ReplaceAll(trimmed, `\`, "/")
	for _, seg := range strings.Split(slash, "/") {
		if seg == ".." {
			return "", fmt.Errorf("job workDir cannot contain parent path traversal: %q", raw)
		}
	}
	return validateExistingLocalDir(trimmed)
}

// ListScheduledJobRuns returns recent run records for jobID (or all jobs if empty).
func (api *ServicesAPI) ListScheduledJobRuns(jobID string, limit int) []services.ScheduledJobRun {
	_, deps, err := api.m.state()
	if err != nil || deps.DB == nil || deps.DB.SQL() == nil {
		return []services.ScheduledJobRun{}
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	q := `SELECT id, job_id, started_at, finished_at, exit_code, status, output FROM scheduled_job_runs ORDER BY finished_at DESC LIMIT ?`
	args := []any{limit}
	if strings.TrimSpace(jobID) != "" {
		q = `SELECT id, job_id, started_at, finished_at, exit_code, status, output FROM scheduled_job_runs WHERE job_id = ? ORDER BY finished_at DESC LIMIT ?`
		args = []any{strings.TrimSpace(jobID), limit}
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(), q, args...)
	if err != nil {
		return []services.ScheduledJobRun{}
	}
	defer func() { _ = rows.Close() }()
	out := make([]services.ScheduledJobRun, 0)
	for rows.Next() {
		var r services.ScheduledJobRun
		if err := rows.Scan(&r.ID, &r.JobID, &r.StartedAt, &r.FinishedAt, &r.ExitCode, &r.Status, &r.Output); err != nil {
			continue
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return []services.ScheduledJobRun{}
	}
	return out
}
