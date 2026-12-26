package services

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestScheduleMatches(t *testing.T) {
	ts := time.Date(2026, 12, 20, 14, 30, 0, 0, time.UTC)
	cases := []struct {
		expr string
		want bool
	}{
		{"@hourly", false},
		{"@daily", false},
		{"@every 15m", true},
		{"@every 20m", false},
		{"30 14 * * *", true},
		{"*/15 14 * * 0", true},
		{"*/15 14 * * 7", true},
		{"30 14 * * 5-7", true},
		{"30 14 * * 0,7", true},
		{"30 14 * * 1-6", false},
		{"0 14 * * *", false},
	}
	for _, tc := range cases {
		got, err := ScheduleMatches(tc.expr, ts)
		if err != nil {
			t.Fatalf("ScheduleMatches(%q) err: %v", tc.expr, err)
		}
		if got != tc.want {
			t.Fatalf("ScheduleMatches(%q) = %v, want %v", tc.expr, got, tc.want)
		}
	}
	if err := ValidateSchedule("not a cron"); err == nil {
		t.Fatalf("expected invalid schedule error")
	}
	if err := ValidateSchedule("0 14 * * 8"); err == nil {
		t.Fatalf("expected invalid cron DOW 8 error")
	}
}

func TestSchedulerRunNowAndOverlap(t *testing.T) {
	var saved ScheduledJobRun
	sched := NewScheduler(nil, func(r ScheduledJobRun, _ string) {
		saved = r
	}, nil)
	defer sched.Close()

	run, err := sched.RunNow(ScheduledJob{
		ID:         "j1",
		Name:       "echo",
		Command:    "echo hello-dev0",
		TimeoutSec: 15,
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("RunNow: %v", err)
	}
	if run.Status != "ok" || saved.ID != run.ID {
		t.Fatalf("unexpected run: %+v saved=%+v", run, saved)
	}
}

func TestNextMinuteBoundaryDelay(t *testing.T) {
	cases := []struct {
		now  time.Time
		want time.Duration
	}{
		{time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC), time.Minute},
		{time.Date(2026, 12, 21, 10, 0, 15, 500_000_000, time.UTC), 44*time.Second + 500*time.Millisecond},
		{time.Date(2026, 12, 21, 10, 0, 59, 900_000_000, time.UTC), 100 * time.Millisecond},
	}
	for _, tc := range cases {
		if got := nextMinuteBoundaryDelay(tc.now); got != tc.want {
			t.Fatalf("nextMinuteBoundaryDelay(%v) = %v, want %v", tc.now, got, tc.want)
		}
	}
}

func TestSchedulerRunNowInjectsRuntimeBinDirs(t *testing.T) {
	customDir := t.TempDir()
	sched := NewScheduler(nil, nil, nil)
	defer sched.Close()
	sched.SetRuntimeBinDirs(func() []string {
		return []string{customDir}
	})

	cmd := "echo $PATH"
	if runtime.GOOS == "windows" {
		cmd = "echo %PATH%"
	}
	run, err := sched.RunNow(ScheduledJob{
		ID:         "j-path",
		Name:       "check-path",
		Command:    cmd,
		TimeoutSec: 15,
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("RunNow: %v", err)
	}
	if run.Status != "ok" {
		t.Fatalf("unexpected status: %+v", run)
	}
	if !strings.Contains(strings.ToLower(run.Output), strings.ToLower(customDir)) {
		t.Fatalf("expected custom runtime bin dir %q in PATH output, got %q", customDir, run.Output)
	}
}
