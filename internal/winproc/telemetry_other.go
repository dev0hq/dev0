//go:build !windows

package winproc

// JobMetrics summarizes live resource consumption across processes inside a JobObject.
type JobMetrics struct {
	MemoryBytes  uint64
	CPUTimeNs    int64
	ProcessCount uint32
}

// Metrics is a no-op returning zero metrics on non-Windows platforms.
func (j *JobObject) Metrics() (JobMetrics, error) {
	return JobMetrics{}, nil
}
