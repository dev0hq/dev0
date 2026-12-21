//go:build !windows

package winproc

import (
	"os/exec"
	"runtime"
	"testing"
)

func TestParseLinuxProcStat(t *testing.T) {
	line := "1234 (my (weird) proc) S 100 1234 1234 0 -1 4194304 100 0 0 0 150 50 0 0 20 0 1 0 12345 1024 512"
	pgid, cpuNs, ok := parseLinuxProcStat(line, 100)
	if !ok {
		t.Fatal("expected valid parse")
	}
	if pgid != 1234 {
		t.Fatalf("expected pgid 1234, got %d", pgid)
	}
	if want := int64(2_000_000_000); cpuNs != want {
		t.Fatalf("expected cpuNs %d, got %d", want, cpuNs)
	}

	if _, _, ok := parseLinuxProcStat("1234 (short) S 1", 100); ok {
		t.Fatal("expected short stat line to fail")
	}
}

func TestParseLinuxProcStatm(t *testing.T) {
	rss, ok := parseLinuxProcStatm("10240 256 128 0 0 0 0", 4096)
	if !ok {
		t.Fatal("expected valid statm parse")
	}
	if want := uint64(256 * 4096); rss != want {
		t.Fatalf("expected rss %d, got %d", want, rss)
	}
	if _, ok := parseLinuxProcStatm("1024", 4096); ok {
		t.Fatal("expected short statm line to fail")
	}
}

func TestParseDarwinPSOutput(t *testing.T) {
	sample := `
   1024   00:01.25
   2048   01:02:03.50
   4096   2-00:00:01
   badline
`
	m := parseDarwinPSOutput(sample)
	if m.ProcessCount != 3 {
		t.Fatalf("expected 3 processes, got %d", m.ProcessCount)
	}
	if want := uint64((1024 + 2048 + 4096) * 1024); m.MemoryBytes != want {
		t.Fatalf("expected memory %d, got %d", want, m.MemoryBytes)
	}
	wantCPU := int64(1_250_000_000) +
		int64(3723_500_000_000) +
		int64(172801_000_000_000)
	if m.CPUTimeNs != wantCPU {
		t.Fatalf("expected cpu %d, got %d", wantCPU, m.CPUTimeNs)
	}
}

func TestJobObjectPOSIXLifecycle(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("POSIX lifecycle test")
	}
	j, err := NewJobObject()
	if err != nil {
		t.Fatalf("NewJobObject: %v", err)
	}
	defer func() { _ = j.Close() }()

	cmd := exec.Command("/bin/sh", "-c", "sleep 5")
	ConfigureHiddenProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sh: %v", err)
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
		t.Fatalf("expected >= 1 process, got %d", m.ProcessCount)
	}
	if err := j.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
