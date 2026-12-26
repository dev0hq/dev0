package daemon

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestSchedulerOwnerPerJobOverlapLock(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})

	owner := NewSchedulerOwner(true, func(_ context.Context, job ScheduledJob) (string, error) {
		if job.ID == "slow" {
			close(started)
			<-release
		}
		return "done:" + job.ID, nil
	})
	if err := owner.UpsertJob(ScheduledJob{ID: "slow", Name: "Slow", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := owner.UpsertJob(ScheduledJob{ID: "fast", Name: "Fast", Enabled: true}); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	var firstErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, firstErr = owner.Trigger(context.Background(), "slow", "t1")
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("slow job did not start")
	}

	// Overlapping trigger of the same job must fail fast with ErrJobAlreadyRunning.
	skipEntry, err := owner.Trigger(context.Background(), "slow", "t2")
	if !errors.Is(err, ErrJobAlreadyRunning) || skipEntry.Status != "skipped" {
		t.Fatalf("expected ErrJobAlreadyRunning/skipped, got entry=%+v err=%v", skipEntry, err)
	}

	// A different job must still execute concurrently without waiting for "slow".
	fastEntry, err := owner.Trigger(context.Background(), "fast", "t3")
	if err != nil || fastEntry.Status != "ok" {
		t.Fatalf("expected concurrent fast job ok, got entry=%+v err=%v", fastEntry, err)
	}

	close(release)
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("slow job failed: %v", firstErr)
	}
}
