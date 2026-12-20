package services

import (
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
