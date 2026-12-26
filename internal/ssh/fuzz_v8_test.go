package ssh

import (
	"strings"
	"testing"
)

func FuzzParseSSHConfig(f *testing.F) {
	seeds := []string{
		"",
		"Host prod\n  HostName 10.0.0.1\n  User deploy\n  Port 2222\n  IdentityFile ~/.ssh/id_ed25519\n",
		"Host *\n  ServerAliveInterval 60\n",
		"Host web-1 web-2 !web-3\n  HostName example.com\n  ProxyJump bastion\n",
		"Match host *.internal\n  User ops\nHost app\n  HostName app.local\n",
		"Host badport\n  Port 999999\n  IdentityFile \"/path with spaces/key\"\n",
		"# comment only\nHost=eqhost\n  HostName=127.0.0.1\n  Port=22\n",
		"Host dup\r\n\tForwardAgent yes\r\n\tInclude /etc/ssh/ssh_config.d/*\r\n",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 32<<10 {
			return
		}
		hosts := ParseSSHConfigText(raw)
		for _, h := range hosts {
			if h.Port <= 0 {
				t.Fatalf("ParseSSHConfigText returned non-positive port %d for %q", h.Port, h.Alias)
			}
			if h.HostName == "" {
				t.Fatalf("ParseSSHConfigText returned empty HostName for %q", h.Alias)
			}
		}
	})
}

func FuzzKnownHostsLine(f *testing.F) {
	seeds := []string{
		"",
		"example.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
		"@cert-authority *.example.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
		"a.com,b.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
		"*.example.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
		"example.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl\nsecond",
		"|1|salt|hash ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
		"host only",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, line string) {
		if len(line) > 8<<10 {
			return
		}
		cleaned, err := validateKnownHostsLine(line)
		if err != nil {
			return
		}
		if strings.ContainsAny(cleaned, "\r\n") {
			t.Fatalf("validateKnownHostsLine accepted newline in %q", cleaned)
		}
		fields := strings.Fields(cleaned)
		if len(fields) < 3 {
			t.Fatalf("validateKnownHostsLine accepted short entry %q", cleaned)
		}
		if strings.HasPrefix(fields[0], "@") || strings.ContainsAny(fields[0], "*?!,") {
			t.Fatalf("validateKnownHostsLine accepted forbidden host pattern %q", fields[0])
		}
	})
}
