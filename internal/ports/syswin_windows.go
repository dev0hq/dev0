//go:build windows

package ports

import (
	"encoding/binary"
	"errors"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modIPHlpAPI             = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = modIPHlpAPI.NewProc("GetExtendedTcpTable")
)

const (
	afInet                   = 2
	afInet6                  = 23
	tcpTableOwnerPIDListener = 3
	mibTCPStateListen        = 2
)

type mibTCPRowOwnerPID struct {
	State      uint32
	LocalAddr  uint32
	LocalPort  uint32
	RemoteAddr uint32
	RemotePort uint32
	OwningPID  uint32
}

type mibTCP6RowOwnerPID struct {
	LocalAddr     [16]byte
	LocalScopeID  uint32
	LocalPort     uint32
	RemoteAddr    [16]byte
	RemoteScopeID uint32
	RemotePort    uint32
	State         uint32
	OwningPID     uint32
}

func ntohsPort(networkOrder uint32) int {
	return int(uint16(networkOrder>>8) | uint16(networkOrder<<8))
}

func systemExe(name string) string {
	if sysDir, err := windows.GetSystemWindowsDirectory(); err == nil && sysDir != "" {
		return filepath.Join(sysDir, "System32", name)
	}
	return filepath.Join(`C:\Windows\System32`, name)
}

func fetchExtendedTCPTable(family uint32) ([]byte, error) {
	var size uint32 = 16384
	for attempt := 0; attempt < 5; attempt++ {
		buf := make([]byte, size)
		r1, _, _ := procGetExtendedTcpTable.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&size)),
			0,
			uintptr(family),
			tcpTableOwnerPIDListener,
			0,
		)
		if r1 == 0 {
			return buf[:size], nil
		}
		if windows.Errno(r1) != windows.ERROR_INSUFFICIENT_BUFFER {
			return nil, windows.Errno(r1)
		}
		size += 4096
	}
	return nil, errors.New("GetExtendedTcpTable buffer did not converge")
}

func listeningTCPPortOwners() (map[int]int, error) {
	owners := make(map[int]int)
	var v4Err, v6Err error

	if buf, err := fetchExtendedTCPTable(afInet); err == nil && len(buf) >= 4 {
		count := binary.LittleEndian.Uint32(buf[:4])
		rowSize := unsafe.Sizeof(mibTCPRowOwnerPID{})
		if count > 0 && uint64(4)+uint64(count)*uint64(rowSize) <= uint64(len(buf)) {
			rows := unsafe.Slice((*mibTCPRowOwnerPID)(unsafe.Pointer(&buf[4])), count)
			for _, row := range rows {
				if row.State != mibTCPStateListen {
					continue
				}
				port := ntohsPort(row.LocalPort)
				pid := int(row.OwningPID)
				if port > 0 && pid > 0 {
					if _, exists := owners[port]; !exists {
						owners[port] = pid
					}
				}
			}
		}
	} else {
		v4Err = err
	}

	if buf, err := fetchExtendedTCPTable(afInet6); err == nil && len(buf) >= 4 {
		count := binary.LittleEndian.Uint32(buf[:4])
		rowSize := unsafe.Sizeof(mibTCP6RowOwnerPID{})
		if count > 0 && uint64(4)+uint64(count)*uint64(rowSize) <= uint64(len(buf)) {
			rows := unsafe.Slice((*mibTCP6RowOwnerPID)(unsafe.Pointer(&buf[4])), count)
			for _, row := range rows {
				if row.State != mibTCPStateListen {
					continue
				}
				port := ntohsPort(row.LocalPort)
				pid := int(row.OwningPID)
				if port > 0 && pid > 0 {
					if _, exists := owners[port]; !exists {
						owners[port] = pid
					}
				}
			}
		}
	} else {
		v6Err = err
	}

	if v4Err != nil && v6Err != nil {
		return nil, v4Err
	}
	return owners, nil
}

func lookupProcessNamePlatform(pid int) string {
	if pid <= 0 {
		return ""
	}
	if pid == 4 {
		return "System"
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer func() { _ = windows.CloseHandle(h) }()

	buf := make([]uint16, windows.MAX_PATH)
	size := uint32(len(buf))
	err = windows.QueryFullProcessImageName(h, 0, &buf[0], &size)
	if err == nil && size > 0 {
		return filepath.Base(windows.UTF16ToString(buf[:size]))
	}
	if errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
		big := make([]uint16, 4096)
		bigSize := uint32(len(big))
		if err2 := windows.QueryFullProcessImageName(h, 0, &big[0], &bigSize); err2 == nil && bigSize > 0 {
			return filepath.Base(windows.UTF16ToString(big[:bigSize]))
		}
	}
	return ""
}
