package daemon

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxScheduledJobs = 128
	maxJobHistory    = 200
)

var validJobIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// ScheduledJob describes a periodic job coordinated by dev0d's SchedulerOwner.
type ScheduledJob struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Schedule   string `json:"schedule,omitempty"`
	Kind       string `json:"kind,omitempty"` // backup | task | health | custom
	TargetID   string `json:"targetId,omitempty"`
	Enabled    bool   `json:"enabled"`
	LastRunAt  string `json:"lastRunAt,omitempty"`
	LastStatus string `json:"lastStatus,omitempty"`
	NextRunAt  string `json:"nextRunAt,omitempty"`
}

// JobHistoryEntry records one bounded execution outcome for a daemon-scheduled job.
type JobHistoryEntry struct {
	RunID       string `json:"runId"`
	JobID       string `json:"jobId"`
	TriggeredBy string `json:"triggeredBy,omitempty"`
	StartedAt   string `json:"startedAt"`
	FinishedAt  string `json:"finishedAt"`
	DurationMs  int64  `json:"durationMs"`
	Status      string `json:"status"` // ok | failed | skipped
	Summary     string `json:"summary,omitempty"`
}

// JobTriggerFunc executes a job when triggered manually or by a schedule tick.
type JobTriggerFunc func(ctx context.Context, job ScheduledJob) (summary string, err error)

// ErrJobAlreadyRunning is returned when a scheduled job trigger overlaps an active execution of the same job.
var ErrJobAlreadyRunning = errors.New("scheduled job is already running")

// SchedulerOwner manages daemon ownership state, job definitions, manual triggers, and bounded run history.
type SchedulerOwner struct {
	mu      sync.RWMutex
	owned   bool
	trigger JobTriggerFunc
	jobs    map[string]ScheduledJob
	running map[string]bool
	history []JobHistoryEntry
	runSeq  atomic.Uint64
}

// NewSchedulerOwner constructs a SchedulerOwner with ownership flag and optional trigger callback.
func NewSchedulerOwner(owned bool, trigger JobTriggerFunc) *SchedulerOwner {
	return &SchedulerOwner{
		owned:   owned,
		trigger: trigger,
		jobs:    make(map[string]ScheduledJob),
		running: make(map[string]bool),
		history: make([]JobHistoryEntry, 0, 32),
	}
}

// SetOwned updates whether dev0d owns the background job scheduler.
func (s *SchedulerOwner) SetOwned(owned bool) {
	s.mu.Lock()
	s.owned = owned
	s.mu.Unlock()
}

// IsOwned reports whether dev0d currently owns the background job scheduler.
func (s *SchedulerOwner) IsOwned() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.owned
}

// SetTrigger installs or clears the callback invoked on job triggers.
func (s *SchedulerOwner) SetTrigger(fn JobTriggerFunc) {
	s.mu.Lock()
	s.trigger = fn
	s.mu.Unlock()
}

// UpsertJob validates and registers or updates a scheduled job descriptor.
func (s *SchedulerOwner) UpsertJob(job ScheduledJob) error {
	id := strings.TrimSpace(job.ID)
	if !validJobIDRe.MatchString(id) {
		return fmt.Errorf("invalid job id %q", job.ID)
	}
	if strings.TrimSpace(job.Name) == "" || hasControlChars(job.Name) || hasControlChars(job.Schedule) || hasControlChars(job.TargetID) {
		return fmt.Errorf("invalid job metadata for %q", id)
	}
	job.ID = id
	job.Name = strings.TrimSpace(job.Name)
	job.Schedule = strings.TrimSpace(job.Schedule)
	job.Kind = strings.TrimSpace(job.Kind)
	job.TargetID = strings.TrimSpace(job.TargetID)

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.jobs[id]; !exists && len(s.jobs) >= maxScheduledJobs {
		return fmt.Errorf("scheduler job registry full (max %d)", maxScheduledJobs)
	}
	s.jobs[id] = job
	return nil
}

// RemoveJob removes a scheduled job descriptor from the registry if present.
func (s *SchedulerOwner) RemoveJob(jobID string) bool {
	id := strings.TrimSpace(jobID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.jobs[id]; !exists {
		return false
	}
	delete(s.jobs, id)
	return true
}

// List returns a sorted snapshot of registered scheduled jobs.
func (s *SchedulerOwner) List() []ScheduledJob {
	s.mu.RLock()
	out := make([]ScheduledJob, 0, len(s.jobs))
	for _, j := range s.jobs {
		out = append(out, j)
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Trigger runs the named job if dev0d owns the scheduler and appends the result to bounded history.
// Overlapping triggers for the same job ID fail fast with ErrJobAlreadyRunning and record a skipped entry.
func (s *SchedulerOwner) Trigger(ctx context.Context, jobID, triggeredBy string) (JobHistoryEntry, error) {
	id := strings.TrimSpace(jobID)
	s.mu.Lock()
	owned := s.owned
	fn := s.trigger
	job, ok := s.jobs[id]
	alreadyRunning := s.running[id]
	if owned && ok && !alreadyRunning {
		if s.running == nil {
			s.running = make(map[string]bool)
		}
		s.running[id] = true
	}
	s.mu.Unlock()

	if !owned {
		return JobHistoryEntry{}, errors.New("scheduler is not owned by dev0d (enable daemon.ownScheduler)")
	}
	if !ok {
		return JobHistoryEntry{}, fmt.Errorf("scheduled job %q not found", jobID)
	}
	if alreadyRunning {
		now := time.Now().UTC()
		entry := JobHistoryEntry{
			RunID:       fmt.Sprintf("run-%d", s.runSeq.Add(1)),
			JobID:       job.ID,
			TriggeredBy: strings.TrimSpace(triggeredBy),
			StartedAt:   now.Format(time.RFC3339Nano),
			FinishedAt:  now.Format(time.RFC3339Nano),
			DurationMs:  0,
			Status:      "skipped",
			Summary:     ErrJobAlreadyRunning.Error(),
		}
		s.mu.Lock()
		s.history = append(s.history, entry)
		if len(s.history) > maxJobHistory {
			s.history = append([]JobHistoryEntry(nil), s.history[len(s.history)-maxJobHistory:]...)
		}
		s.mu.Unlock()
		return entry, fmt.Errorf("%w: %s", ErrJobAlreadyRunning, id)
	}
	defer func() {
		s.mu.Lock()
		delete(s.running, id)
		s.mu.Unlock()
	}()

	if ctx == nil {
		ctx = context.Background()
	}
	start := time.Now().UTC()
	status := "ok"
	summary := "completed"
	var runErr error
	if fn != nil {
		summary, runErr = fn(ctx, job)
		if runErr != nil {
			status = "failed"
			summary = strings.TrimSpace(runErr.Error())
		}
	}
	finish := time.Now().UTC()
	if len(summary) > 512 {
		summary = summary[:512]
	}
	entry := JobHistoryEntry{
		RunID:       fmt.Sprintf("run-%d", s.runSeq.Add(1)),
		JobID:       job.ID,
		TriggeredBy: strings.TrimSpace(triggeredBy),
		StartedAt:   start.Format(time.RFC3339Nano),
		FinishedAt:  finish.Format(time.RFC3339Nano),
		DurationMs:  finish.Sub(start).Milliseconds(),
		Status:      status,
		Summary:     summary,
	}

	s.mu.Lock()
	if cur, exists := s.jobs[id]; exists {
		cur.LastRunAt = finish.Format(time.RFC3339)
		cur.LastStatus = status
		s.jobs[id] = cur
	}
	s.history = append(s.history, entry)
	if len(s.history) > maxJobHistory {
		s.history = append([]JobHistoryEntry(nil), s.history[len(s.history)-maxJobHistory:]...)
	}
	s.mu.Unlock()
	return entry, runErr
}

// History returns the most recent job execution entries (optionally filtered by jobID), newest first.
func (s *SchedulerOwner) History(jobID string, limit int) []JobHistoryEntry {
	filter := strings.TrimSpace(jobID)
	if limit <= 0 || limit > maxJobHistory {
		limit = 50
	}
	s.mu.RLock()
	out := make([]JobHistoryEntry, 0, min(limit, len(s.history)))
	for i := len(s.history) - 1; i >= 0 && len(out) < limit; i-- {
		e := s.history[i]
		if filter != "" && e.JobID != filter {
			continue
		}
		out = append(out, e)
	}
	s.mu.RUnlock()
	return out
}
