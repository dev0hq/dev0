package vhosts

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	HostsBeginMarker = "# BEGIN DEV0"
	HostsEndMarker   = "# END DEV0"
	maxHostsBytes    = 16 << 20 // 16 MiB
)

// MergeHostsBlock updates only the fenced # BEGIN DEV0 ... # END DEV0 section,
// keeping all other user lines untouched and ensuring idempotency.
func MergeHostsBlock(existing string, domains []string, bindAddr string) (string, error) {
	if strings.TrimSpace(bindAddr) == "" {
		bindAddr = "127.0.0.1"
	}
	validatedBind, err := config.ValidateLoopbackBindAddress(bindAddr)
	if err != nil {
		return "", err
	}
	bindAddr = validatedBind

	valid := make([]string, 0, len(domains))
	seen := make(map[string]struct{})
	for _, d := range domains {
		clean := strings.ToLower(strings.TrimSpace(d))
		if err := ValidateDomain(clean); err != nil {
			return "", err
		}
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		valid = append(valid, clean)
	}
	sort.Strings(valid)

	var block strings.Builder
	block.WriteString(HostsBeginMarker + "\n")
	for _, d := range valid {
		fmt.Fprintf(&block, "%s  %s\n", bindAddr, d)
	}
	block.WriteString(HostsEndMarker)

	normalized := strings.ReplaceAll(existing, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	startLine, endLine := -1, -1
	for i, line := range lines {
		if line == HostsBeginMarker && startLine == -1 {
			startLine = i
		} else if line == HostsEndMarker && startLine >= 0 && endLine == -1 {
			endLine = i
			break
		}
	}
	if startLine >= 0 && endLine > startLine {
		var out strings.Builder
		if startLine > 0 {
			out.WriteString(strings.Join(lines[:startLine], "\n"))
			out.WriteByte('\n')
		}
		out.WriteString(block.String())
		out.WriteByte('\n')
		after := strings.Join(lines[endLine+1:], "\n")
		if after != "" {
			out.WriteString(after)
			if !strings.HasSuffix(after, "\n") {
				out.WriteByte('\n')
			}
		}
		return out.String(), nil
	}

	trimmed := strings.TrimRight(normalized, "\n")
	if trimmed == "" {
		return block.String() + "\n", nil
	}
	return trimmed + "\n\n" + block.String() + "\n", nil
}

// CollectSiteDomains returns a sorted, deduplicated list of primary domains and valid aliases across sites.
func CollectSiteDomains(sites []Site) []string {
	seen := make(map[string]struct{}, len(sites))
	out := make([]string, 0, len(sites))
	add := func(raw string) {
		clean := strings.ToLower(strings.TrimSpace(raw))
		if clean == "" {
			return
		}
		if err := ValidateDomain(clean); err != nil {
			return
		}
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	for _, s := range sites {
		add(s.Domain)
		for _, a := range s.Aliases {
			if ValidateAlias(a) == nil {
				add(a)
			}
		}
	}
	sort.Strings(out)
	return out
}

// MergeSitesHostsBlock updates the managed hosts block using each site's domain and aliases.
func MergeSitesHostsBlock(existing string, sites []Site, bindAddr string) (string, error) {
	return MergeHostsBlock(existing, CollectSiteDomains(sites), bindAddr)
}

// DefaultWindowsHostsPath returns the Windows system hosts file location.
func DefaultWindowsHostsPath() string {
	return defaultWindowsHostsPath()
}

// SyncHostsFile reads, backs up, merges the managed block, and writes hostsPath atomically.
func SyncHostsFile(hostsPath string, domains []string, bindAddr string) error {
	existing, err := fsutil.ReadFileCapped(hostsPath, maxHostsBytes)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read hosts file: %w", err)
	}
	merged, err := MergeHostsBlock(string(existing), domains, bindAddr)
	if err != nil {
		return err
	}
	hostsDir := filepath.Dir(hostsPath)
	if len(existing) > 0 {
		_ = fsutil.WriteAtomicTemp(hostsDir, "hosts-bak-*.tmp", hostsPath+".dev0.bak", existing, 0o644)
	}
	return fsutil.WriteAtomicTemp(hostsDir, "hosts-*.tmp", hostsPath, []byte(merged), 0o644)
}
