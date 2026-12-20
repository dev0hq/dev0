package services

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	maxMemHistoryPoints  = 24
	defaultLogRotateMB   = 10
	defaultLogRotateKeep = 3
)

type telemetryState struct {
	mu           sync.Mutex
	lastCPUNs    int64
	lastSampleAt time.Time
	memHistory   []float64
}

func (ts *telemetryState) sample(job *winproc.JobObject, now time.Time) (memMB, cpuPct float64, procs int, history []float64) {
	if job == nil {
		return 0, 0, 0, nil
	}
	metrics, err := job.Metrics()
	if err != nil {
		return 0, 0, 0, nil
	}
	memMB = math.Round((float64(metrics.MemoryBytes)/(1024*1024))*10) / 10
	procs = int(metrics.ProcessCount)

	ts.mu.Lock()
	if !ts.lastSampleAt.IsZero() && metrics.CPUTimeNs >= ts.lastCPUNs {
		elapsed := now.Sub(ts.lastSampleAt)
		if elapsed >= 200*time.Millisecond {
			deltaCPU := float64(metrics.CPUTimeNs - ts.lastCPUNs)
			numCPU := float64(max(1, runtime.NumCPU()))
			raw := (deltaCPU / float64(elapsed.Nanoseconds())) * 100.0 / numCPU
			if raw < 0 {
				raw = 0
			} else if raw > 100 {
				raw = 100
			}
			cpuPct = math.Round(raw*10) / 10
			ts.lastCPUNs = metrics.CPUTimeNs
			ts.lastSampleAt = now
		}
	} else {
		ts.lastCPUNs = metrics.CPUTimeNs
		ts.lastSampleAt = now
	}
	if memMB > 0 {
		ts.memHistory = append(ts.memHistory, memMB)
		if len(ts.memHistory) > maxMemHistoryPoints {
			ts.memHistory = append([]float64(nil), ts.memHistory[len(ts.memHistory)-maxMemHistoryPoints:]...)
		}
	}
	if len(ts.memHistory) > 0 {
		history = append([]float64(nil), ts.memHistory...)
	}
	ts.mu.Unlock()
	return memMB, cpuPct, procs, history
}

func (m *Manager) logRotateSettingsLocked() (maxBytes int64, keep int) {
	mb := m.logRotateMaxMB
	if mb <= 0 {
		mb = defaultLogRotateMB
	}
	keep = m.logRotateKeep
	if keep <= 0 {
		keep = defaultLogRotateKeep
	}
	return int64(mb) * 1024 * 1024, keep
}

// SetLogRotation updates the maximum log file size (MiB) and retained rotated backups.
func (m *Manager) SetLogRotation(maxMB, keep int) {
	if maxMB <= 0 || maxMB > 512 {
		maxMB = defaultLogRotateMB
	}
	if keep <= 0 || keep > 20 {
		keep = defaultLogRotateKeep
	}
	m.mu.Lock()
	m.logRotateMaxMB = maxMB
	m.logRotateKeep = keep
	m.mu.Unlock()
}

func openServiceLogWithRotation(logPath string, maxBytes int64, keep int) (*os.File, error) {
	dir := filepath.Dir(logPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = maxServiceLogBytes
	}
	if keep <= 0 {
		keep = defaultLogRotateKeep
	}
	if info, err := os.Stat(logPath); err == nil && info.Size() > maxBytes {
		backup := fsutil.UniqueBackupPath(logPath)
		if err := os.Rename(logPath, backup); err != nil {
			if tf, terr := os.OpenFile(logPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644); terr == nil {
				return tf, nil
			}
		} else {
			fsutil.PruneBackups(dir, filepath.Base(logPath)+".bak-", keep)
		}
	}
	return os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
}
