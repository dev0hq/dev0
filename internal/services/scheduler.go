package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/editors"
	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	defaultJobTimeoutSec = 120
	maxJobTimeoutSec     = 600
	maxJobOutputBytes    = 64 << 10 // 64 KiB
)

// ScheduledJob defines a recurring local command supervised inside a Windows Job Object.
type ScheduledJob struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Site       string `json:"site,omitempty"`
	Command    string `json:"command"`
	WorkDir    string `json:"workDir,omitempty"`
	Schedule   string `json:"schedule"` // @hourly | @daily | @every Nm | 5-field cron
	TimeoutSec int    `json:"timeoutSec"`
	Enabled    bool   `json:"enabled"`
	LastRunAt  string `json:"lastRunAt,omitempty"`
	LastStatus string `json:"lastStatus,omitempty"` // ok | err | timeout
	LastError  string `json:"lastError,omitempty"`
}

// ScheduledJobRun records a single execution result of a ScheduledJob.
type ScheduledJobRun struct {
	ID         string `json:"id"`
	JobID      string `json:"jobId"`
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt"`
	ExitCode   int    `json:"exitCode"`
	Status     string `json:"status"` // ok | err | timeout
	Output     string `json:"output"`
}

func randomRunID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// ValidateSchedule checks whether expr is a supported @hourly/@daily/@every Nm or 5-field cron expression.
func ValidateSchedule(expr string) error {
	_, err := ScheduleMatches(expr, time.Now())
	return err
}

func matchCronField(field string, val, minVal, maxVal int) (bool, error) {
	f := strings.TrimSpace(field)
	if f == "*" {
		return true, nil
	}
	for _, part := range strings.Split(f, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		step := 1
		rangePart := part
		if strings.Contains(part, "/") {
			lhs, rhs, ok := strings.Cut(part, "/")
			if !ok {
				return false, fmt.Errorf("invalid step %q", part)
			}
			s, err := strconv.Atoi(rhs)
			if err != nil || s <= 0 {
				return false, fmt.Errorf("invalid step %q", part)
			}
			step = s
			rangePart = lhs
		}
		lo, hi := minVal, maxVal
		if rangePart != "*" {
			if strings.Contains(rangePart, "-") {
				a, b, _ := strings.Cut(rangePart, "-")
				n1, e1 := strconv.Atoi(a)
				n2, e2 := strconv.Atoi(b)
				if e1 != nil || e2 != nil || n1 < minVal || n2 > maxVal || n1 > n2 {
					return false, fmt.Errorf("invalid range %q", part)
				}
				lo, hi = n1, n2
			} else {
				n, err := strconv.Atoi(rangePart)
				if err != nil || n < minVal || n > maxVal {
					return false, fmt.Errorf("invalid value %q", part)
				}
				lo, hi = n, n
				if step > 1 {
					hi = maxVal
				}
			}
		}
		if val >= lo && val <= hi && (val-lo)%step == 0 {
			return true, nil
		}
	}
	return false, nil
}

// ScheduleMatches reports whether expr fires at minute granularity for t.
func ScheduleMatches(expr string, t time.Time) (bool, error) {
	s := strings.ToLower(strings.TrimSpace(expr))
	if s == "" {
		return false, fmt.Errorf("schedule expression is required")
	}
	switch s {
	case "@hourly", "hourly":
		return t.Minute() == 0, nil
	case "@daily", "daily", "@midnight":
		return t.Hour() == 0 && t.Minute() == 0, nil
	case "@weekly", "weekly":
		return t.Weekday() == time.Sunday && t.Hour() == 0 && t.Minute() == 0, nil
	}
	if strings.HasPrefix(s, "@every ") {
		raw := strings.TrimSpace(strings.TrimPrefix(s, "@every "))
		raw = strings.TrimSuffix(raw, "m")
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 1440 {
			return false, fmt.Errorf("invalid @every interval %q (use 1m..1440m)", expr)
		}
		return (t.Hour()*60+t.Minute())%n == 0, nil
	}
	fields := strings.Fields(s)
	if len(fields) != 5 {
		return false, fmt.Errorf("invalid schedule %q (use @hourly, @daily, @every Nm, or 5-field cron)", expr)
	}
	m, err := matchCronField(fields[0], t.Minute(), 0, 59)
	if err != nil {
		return false, err
	}
	h, err := matchCronField(fields[1], t.Hour(), 0, 23)
	if err != nil {
		return false, err
	}
	dom, err := matchCronField(fields[2], t.Day(), 1, 31)
	if err != nil {
		return false, err
	}
	mon, err := matchCronField(fields[3], int(t.Month()), 1, 12)
	if err != nil {
		return false, err
	}
	dowVal := int(t.Weekday())
	dow, err := matchCronField(fields[4], dowVal, 0, 7)
	if err != nil {
		return false, err
	}
	if !dow && dowVal == 0 {
		dow, err = matchCronField(fields[4], 7, 0, 7)
		if err != nil {
			return false, err
		}
	}
	return m && h && dom && mon && dow, nil
}

// Scheduler runs enabled ScheduledJobs at minute ticks inside supervised Job Objects with overlap protection.
type Scheduler struct {
	mu             sync.Mutex
	running        map[string]bool
	load           func() []ScheduledJob
	onRun          func(ScheduledJobRun, string)
	onLog          LogSink
	runtimeBinDirs func() []string
	tickHook       func(time.Time)
	stopCh         chan struct{}
	wg             sync.WaitGroup
	started        bool
	closed         bool
}

// SetTickHook registers an optional pure-Go callback invoked on every minute tick
// (e.g., dev0d's SchedulerOwner polling encrypted db_backup_schedules).
func (s *Scheduler) SetTickHook(fn func(time.Time)) {
	s.mu.Lock()
	s.tickHook = fn
	s.mu.Unlock()
}

// SetRuntimeBinDirs registers a callback supplying managed runtime binary directories for job PATH.
func (s *Scheduler) SetRuntimeBinDirs(fn func() []string) {
	s.mu.Lock()
	s.runtimeBinDirs = fn
	s.mu.Unlock()
}

func nextMinuteBoundaryDelay(now time.Time) time.Duration {
	next := now.Truncate(time.Minute).Add(time.Minute)
	if d := next.Sub(now); d > 0 {
		return d
	}
	return time.Minute
}

// NewScheduler constructs a local cron job scheduler.
func NewScheduler(load func() []ScheduledJob, onRun func(ScheduledJobRun, string), onLog LogSink) *Scheduler {
	return &Scheduler{
		running: make(map[string]bool),
		load:    load,
		onRun:   onRun,
		onLog:   onLog,
		stopCh:  make(chan struct{}),
	}
}

// Start begins ticking every minute aligned to the wall clock.
func (s *Scheduler) Start(ctx context.Context) {
	s.mu.Lock()
	if s.started || s.closed {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		timer := time.NewTimer(nextMinuteBoundaryDelay(time.Now()))
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.stopCh:
				return
			case now := <-timer.C:
				s.Tick(now)
				timer.Reset(nextMinuteBoundaryDelay(time.Now()))
			}
		}
	}()
}

// Close stops the scheduler loop and waits briefly for active ticks.
func (s *Scheduler) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.stopCh)
	s.mu.Unlock()

	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
}

// Tick evaluates all enabled jobs against now and launches matching jobs without overlap.
func (s *Scheduler) Tick(now time.Time) {
	s.mu.Lock()
	hook := s.tickHook
	s.mu.Unlock()
	if hook != nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			hook(now)
		}()
	}
	if s.load == nil {
		return
	}
	for _, job := range s.load() {
		if !job.Enabled {
			continue
		}
		ok, err := ScheduleMatches(job.Schedule, now)
		if err != nil || !ok {
			continue
		}
		j := job
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			_, _ = s.RunNow(j)
		}()
	}
}

// RunNow executes job immediately inside a dedicated Job Object with timeout & overlap guard.
func (s *Scheduler) RunNow(job ScheduledJob) (ScheduledJobRun, error) {
	return s.RunNowContext(context.Background(), job)
}

// RunNowContext executes job immediately deriving its timeout context from parentCtx and s.stopCh.
func (s *Scheduler) RunNowContext(parentCtx context.Context, job ScheduledJob) (ScheduledJobRun, error) {
	if strings.TrimSpace(job.Command) == "" {
		return ScheduledJobRun{}, fmt.Errorf("job command is required")
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	s.mu.Lock()
	if s.running[job.ID] {
		s.mu.Unlock()
		return ScheduledJobRun{}, fmt.Errorf("job %q is already running", job.Name)
	}
	s.running[job.ID] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.running, job.ID)
		s.mu.Unlock()
	}()

	timeoutSec := job.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = defaultJobTimeoutSec
	} else if timeoutSec > maxJobTimeoutSec {
		timeoutSec = maxJobTimeoutSec
	}
	started := time.Now().UTC()
	ctx, cancel := context.WithTimeout(parentCtx, time.Duration(timeoutSec)*time.Second)
	defer cancel()
	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-s.stopCh:
			cancel()
		case <-stopWatch:
		}
	}()
	defer close(stopWatch)

	cmd := exec.CommandContext(ctx, systemCmdExe(), systemCmdFlag(), job.Command)
	cmd.WaitDelay = 2 * time.Second
	winproc.ConfigureHiddenProcessGroup(cmd)
	s.mu.Lock()
	binFn := s.runtimeBinDirs
	s.mu.Unlock()
	if binFn != nil {
		if dirs := binFn(); len(dirs) > 0 {
			cmd.Env = editors.MergePathEnv(os.Environ(), dirs)
		}
	}
	if dir := strings.TrimSpace(job.WorkDir); dir != "" {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			cmd.Dir = dir
		}
	}
	buf := winproc.NewCappedBuffer(maxJobOutputBytes)
	cmd.Stdout = buf
	cmd.Stderr = buf

	jobObj, _ := winproc.NewJobObject()
	runErr := cmd.Start()
	if runErr == nil && jobObj != nil {
		_ = jobObj.Assign(cmd)
	}
	jobClosed := make(chan struct{})
	if runErr == nil && jobObj != nil {
		go func() {
			select {
			case <-ctx.Done():
				_ = jobObj.Close()
			case <-jobClosed:
			}
		}()
	}
	if runErr == nil {
		runErr = cmd.Wait()
	}
	close(jobClosed)
	if jobObj != nil {
		_ = jobObj.Close()
	}

	finished := time.Now().UTC()
	status := "ok"
	errText := ""
	exitCode := 0
	if ctx.Err() == context.DeadlineExceeded {
		status = "timeout"
		exitCode = -1
		errText = fmt.Sprintf("timed out after %ds", timeoutSec)
	} else if runErr != nil {
		status = "err"
		errText = runErr.Error()
		if cmd.ProcessState != nil {
			exitCode = cmd.ProcessState.ExitCode()
		} else {
			exitCode = 1
		}
	}

	run := ScheduledJobRun{
		ID:         randomRunID(),
		JobID:      job.ID,
		StartedAt:  started.Format(time.RFC3339),
		FinishedAt: finished.Format(time.RFC3339),
		ExitCode:   exitCode,
		Status:     status,
		Output:     buf.String(),
	}
	if s.onRun != nil {
		s.onRun(run, errText)
	}
	if s.onLog != nil {
		lvl := "ok"
		if status != "ok" {
			lvl = "warn"
		}
		s.onLog("scheduler", lvl, fmt.Sprintf("job %q finished (%s, exit %d)", job.Name, status, exitCode))
	}
	return run, nil
}
