//go:build windows

package winproc

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	jobObjectBasicAccountingInformation = 1
	jobObjectBasicProcessIDList         = 3
	maxJobMetricPIDs                    = 64
)

// JobMetrics summarizes live resource consumption across processes inside a JobObject.
type JobMetrics struct {
	MemoryBytes  uint64
	CPUTimeNs    int64
	ProcessCount uint32
}

type jobBasicAccountingInfo struct {
	TotalUserTime             int64
	TotalKernelTime           int64
	ThisPeriodTotalUserTime   int64
	ThisPeriodTotalKernelTime int64
	TotalPageFaultCount       uint32
	TotalProcesses            uint32
	ActiveProcesses           uint32
	TotalTerminatedProcesses  uint32
}

type jobBasicProcessIDList struct {
	NumberOfAssignedProcesses uint32
	NumberOfProcessIdsInList  uint32
	ProcessIdList             [maxJobMetricPIDs]uintptr
}

type processMemoryCountersEx struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

var (
	modPsapi                  = windows.NewLazySystemDLL("psapi.dll")
	procGetProcessMemoryInfo  = modPsapi.NewProc("GetProcessMemoryInfo")
	modKernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procQueryInformationJobOb = modKernel32.NewProc("QueryInformationJobObject")
)

// Metrics queries Windows Job Object CPU time, active process count, and summed private memory.
func (j *JobObject) Metrics() (JobMetrics, error) {
	if j == nil {
		return JobMetrics{}, nil
	}
	j.mu.Lock()
	h := j.handle
	j.mu.Unlock()
	if h == 0 {
		return JobMetrics{}, nil
	}

	var acct jobBasicAccountingInfo
	r1, _, callErr := procQueryInformationJobOb.Call(
		uintptr(h),
		uintptr(jobObjectBasicAccountingInformation),
		uintptr(unsafe.Pointer(&acct)),
		unsafe.Sizeof(acct),
		0,
	)
	if r1 == 0 {
		return JobMetrics{}, fmt.Errorf("QueryInformationJobObject(accounting): %w", callErr)
	}

	out := JobMetrics{
		// Windows reports times in 100-nanosecond ticks.
		CPUTimeNs:    (acct.TotalUserTime + acct.TotalKernelTime) * 100,
		ProcessCount: acct.ActiveProcesses,
	}

	var pidList jobBasicProcessIDList
	r2, _, _ := procQueryInformationJobOb.Call(
		uintptr(h),
		uintptr(jobObjectBasicProcessIDList),
		uintptr(unsafe.Pointer(&pidList)),
		unsafe.Sizeof(pidList),
		0,
	)
	// QueryInformationJobObject returns FALSE with ERROR_MORE_DATA when truncated; partial list is still valid.
	if r2 != 0 || pidList.NumberOfProcessIdsInList > 0 {
		n := pidList.NumberOfProcessIdsInList
		if n > maxJobMetricPIDs {
			n = maxJobMetricPIDs
		}
		for i := uint32(0); i < n; i++ {
			pid := uint32(pidList.ProcessIdList[i])
			if pid == 0 {
				continue
			}
			ph, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
			if err != nil {
				continue
			}
			var mc processMemoryCountersEx
			mc.CB = uint32(unsafe.Sizeof(mc))
			ok, _, _ := procGetProcessMemoryInfo.Call(
				uintptr(ph),
				uintptr(unsafe.Pointer(&mc)),
				uintptr(mc.CB),
			)
			_ = windows.CloseHandle(ph)
			if ok != 0 {
				if mc.PrivateUsage > 0 {
					out.MemoryBytes += uint64(mc.PrivateUsage)
				} else {
					out.MemoryBytes += uint64(mc.WorkingSetSize)
				}
			}
		}
	}
	return out, nil
}
