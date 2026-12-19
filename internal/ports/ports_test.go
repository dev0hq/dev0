package ports

import (
	"net"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestParseNetstatOutput(t *testing.T) {
	sample := `
Active Connections

  Proto  Local Address          Foreign Address        State           PID
  TCP    0.0.0.0:80             0.0.0.0:0              LISTENING       4120
  TCP    127.0.0.1:3306         0.0.0.0:0              LISTENING       8840
  TCP    127.0.0.1:5432         127.0.0.1:50123        ESTABLISHED     9999
  TCP    [::]:6379              [::]:0                 LISTENING       5512
`
	got := ParseNetstatOutput(sample, map[int]bool{80: true, 3306: true, 5432: true, 6379: true})
	if got[80] != 4120 || got[3306] != 8840 || got[6379] != 5512 {
		t.Fatalf("unexpected owners: %+v", got)
	}
	if _, ok := got[5432]; ok {
		t.Fatalf("ESTABLISHED socket should not match LISTENING: %+v", got)
	}
}

func TestParseTasklistCSV(t *testing.T) {
	sample := `"nginx.exe","4120","Console","1","12,340 K"` + "\n" + `"mysqld.exe","8840","Services","0","120,000 K"` + "\n"
	names := ParseTasklistCSV(sample)
	if names[4120] != "nginx.exe" || names[8840] != "mysqld.exe" {
		t.Fatalf("unexpected names: %+v", names)
	}
	filtered := parseTasklistCSVFiltered(sample, map[int]struct{}{8840: {}})
	if len(filtered) != 1 || filtered[8840] != "mysqld.exe" {
		t.Fatalf("unexpected filtered names: %+v", filtered)
	}
}

func TestKillPIDProtectsSystemAndSelf(t *testing.T) {
	if err := KillPID(4, nil); err == nil {
		t.Fatal("expected PID 4 refusal")
	}
	if err := KillPID(os.Getpid(), nil); err == nil {
		t.Fatal("expected self PID refusal")
	}
	if err := KillPID(12345, map[int]bool{12345: true}); err == nil {
		t.Fatal("expected protected PID refusal")
	}
}

func TestKillPortOwnerAndCriticalProcessList(t *testing.T) {
	for _, crit := range []string{"system", "Registry", "smss.exe", "csrss.exe", "wininit.exe", "services.exe", "lsass.exe", "winlogon.exe", "svchost.exe", "dwm.exe", "EXPLORER.EXE"} {
		if !isCriticalProcessName(crit) {
			t.Errorf("expected %q to be treated as critical", crit)
		}
	}
	if isCriticalProcessName("nginx.exe") {
		t.Error("expected nginx.exe not to be treated as critical")
	}
	if err := KillPortOwner(0, 1000, "nginx.exe", nil); err == nil {
		t.Fatal("expected invalid port rejection")
	}
	if err := KillPortOwner(8080, 4, "System", nil); err == nil {
		t.Fatal("expected system PID rejection")
	}
	if err := KillPortOwner(8080, 1000, "lsass.exe", nil); err == nil {
		t.Fatal("expected critical process rejection")
	}
	if err := KillPortOwner(8080, os.Getpid(), "dev0.exe", nil); err == nil {
		t.Fatal("expected self PID rejection")
	}
}

func TestFindFreePort(t *testing.T) {
	p, err := FindFreePort("127.0.0.1", 49100)
	if err != nil || p <= 49100 {
		t.Fatalf("expected free port > 49100, got %d (%v)", p, err)
	}
}

func TestListeningTCPPortsAndInspectPortsWin32(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Win32 TCP table check runs on Windows")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp4: %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	listening, err := ListeningTCPPorts()
	if err != nil {
		t.Fatalf("ListeningTCPPorts: %v", err)
	}
	if !listening[port] {
		t.Fatalf("expected ListeningTCPPorts to contain tcp4 port %d", port)
	}

	owners := InspectPorts([]int{port}, nil)
	owner, ok := owners[port]
	if !ok {
		t.Fatalf("expected InspectPorts to find tcp4 port %d", port)
	}
	if owner.PID != os.Getpid() || !owner.IsSelf {
		t.Fatalf("expected self owner PID %d, got %+v", os.Getpid(), owner)
	}
	if owner.ProcessName == "" || strings.HasPrefix(owner.ProcessName, "PID ") {
		t.Fatalf("expected resolved executable name via QueryFullProcessImageName, got %q", owner.ProcessName)
	}

	if ln6, err6 := net.Listen("tcp6", "[::1]:0"); err6 == nil {
		defer ln6.Close()
		port6 := ln6.Addr().(*net.TCPAddr).Port
		listening6, err := ListeningTCPPorts()
		if err != nil {
			t.Fatalf("ListeningTCPPorts (tcp6): %v", err)
		}
		if !listening6[port6] {
			t.Fatalf("expected ListeningTCPPorts to contain tcp6 port %d", port6)
		}
	}
}
