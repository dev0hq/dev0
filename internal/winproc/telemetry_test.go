package winproc

import (
	"os/exec"
	"runtime"
	"testing"
)

func TestJobObjectMetricsNilAndEmpty(t *testing.T) {
	var nilJob *JobObject
	m, err := nilJob.Metrics()
	if err != nil {
		t.Fatalf("nil Metrics returned error: %v", err)
	}
	if m.ProcessCount != 0 || m.MemoryBytes != 0 || m.CPUTimeNs != 0 {
		t.Fatalf("unexpected nil metrics: %+v", m)
	}

	j, err := NewJobObject()
	if err != nil {
		t.Fatalf("NewJobObject: %v", err)
	}
	defer func() { _ = j.Close() }()

	m, err = j.Metrics()
	if err != nil {
		t.Fatalf("empty Metrics: %v", err)
	}
	if m.ProcessCount != 0 {
		t.Fatalf("expected 0 active processes, got %d", m.ProcessCount)
	}
}

func TestJobObjectMetricsLiveProcess(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only Job Object telemetry test")
	}
	j, err := NewJobObject()
	if err != nil {
		t.Fatalf("NewJobObject: %v", err)
	}
	defer func() { _ = j.Close() }()

	cmd := exec.Command("cmd.exe", "/C", "ping -n 3 127.0.0.1 >nul")
	ConfigureHiddenProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start cmd: %v", err)
	}
	defer func() {
		_ = j.Close()
		_ = cmd.Wait()
	}()

	if err := j.Assign(cmd); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	m, err := j.Metrics()
	if err != nil {
		t.Fatalf("Metrics: %v", err)
	}
	if m.ProcessCount < 1 {
		t.Fatalf("expected >= 1 active process, got %d", m.ProcessCount)
	}
	if m.MemoryBytes == 0 {
		t.Fatalf("expected > 0 memory bytes for live process")
	}
}
