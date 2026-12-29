package nodemgr

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	maxNodeVersionFileBytes = 4096
	maxNodeVersionLen       = 64
	nodeProbeTimeout        = 2 * time.Second
	maxProbeOutputBytes     = 4096
)

var (
	semverRe          = regexp.MustCompile(`v?(\d+\.\d+(?:\.\d+)?)`)
	siteNodeVersionRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.*_/\-]{0,63}$`)
)

// NodeVersion describes a detected local Node.js runtime installation.
type NodeVersion struct {
	Version string `json:"version"`
	Dir     string `json:"dir"`
	NodeExe string `json:"nodeExe"`
	NpmExe  string `json:"npmExe,omitempty"`
	Source  string `json:"source"` // managed, nvm-windows, nvm, fnm, volta, system, path
	Active  bool   `json:"active"`
}

// SiteNodeVersion holds the Node.js version constraint discovered in a site directory.
type SiteNodeVersion struct {
	Version string `json:"version"`
	Source  string `json:"source"` // .nvmrc, .node-version, or ""
}

type nodeCandidate struct {
	dir    string
	source string
}

// IsValidVersionSpec checks whether a Node version specifier is safe to persist and pass around.
func IsValidVersionSpec(v string) bool {
	s := strings.TrimSpace(v)
	if s == "" || len(s) > maxNodeVersionLen {
		return false
	}
	if strings.Contains(s, "..") || strings.ContainsAny(s, "\x00\r\n\\") {
		return false
	}
	return siteNodeVersionRe.MatchString(s)
}

// ScanVersions discovers installed Node.js runtimes from dev0 managed storage,
// nvm-windows/nvm, fnm, volta, system locations, and PATH.
func ScanVersions(runtimesDir string) []NodeVersion {
	var cands []nodeCandidate

	if strings.TrimSpace(runtimesDir) != "" {
		nodeRoot := filepath.Join(runtimesDir, "node")
		if entries, err := fsutil.ReadDirCapped(nodeRoot, 200); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					cands = append(cands,
						nodeCandidate{dir: filepath.Join(nodeRoot, e.Name()), source: "managed"},
						nodeCandidate{dir: filepath.Join(nodeRoot, e.Name(), "bin"), source: "managed"},
					)
				}
			}
		}
		cands = append(cands, nodeCandidate{dir: nodeRoot, source: "managed"})
	}

	cands = append(cands, platformNodeCandidates(runtimesDir)...)

	activeDir := ""
	for _, bin := range nodeBinaryNames() {
		if p, err := exec.LookPath(bin); err == nil {
			dir := filepath.Clean(filepath.Dir(p))
			if resolved, rerr := filepath.EvalSymlinks(p); rerr == nil {
				activeDir = filepath.Clean(filepath.Dir(resolved))
			} else {
				activeDir = dir
			}
			cands = append(cands, nodeCandidate{dir: dir, source: "path"})
			break
		}
	}

	indexByDir := make(map[string]int, len(cands))
	out := make([]NodeVersion, 0, len(cands))

	dirKey := func(d string) string {
		clean := filepath.Clean(d)
		if runtime.GOOS == "windows" {
			return strings.ToLower(clean)
		}
		return clean
	}

	activeKey := ""
	if activeDir != "" {
		activeKey = dirKey(activeDir)
	}

	for _, c := range cands {
		clean := filepath.Clean(c.dir)
		key := dirKey(clean)
		if idx, exists := indexByDir[key]; exists {
			// Keep the more specific source when a manager dir is also on PATH.
			if out[idx].Source == "path" && c.source != "path" {
				out[idx].Source = c.source
			}
			continue
		}
		nodeExe := firstExistingFile(clean, nodeBinaryNames())
		if nodeExe == "" {
			continue
		}
		npmExe := firstExistingFile(clean, npmBinaryNames())
		if npmExe == "" {
			npmExe = firstExistingFile(filepath.Join(clean, "bin"), npmBinaryNames())
		}
		ver := detectVersionFromPath(clean)
		if ver == "" {
			ver = probeNodeVersion(nodeExe)
		}
		if ver == "" {
			ver = "unknown"
		}
		isActive := activeKey != "" && key == activeKey
		if !isActive && activeKey != "" {
			if resolved, err := filepath.EvalSymlinks(nodeExe); err == nil {
				if dirKey(filepath.Dir(resolved)) == activeKey {
					isActive = true
				}
			}
		}
		indexByDir[key] = len(out)
		out = append(out, NodeVersion{
			Version: ver,
			Dir:     clean,
			NodeExe: nodeExe,
			NpmExe:  npmExe,
			Source:  c.source,
			Active:  isActive,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return compareVersionsDesc(out[i].Version, out[j].Version)
	})
	return out
}

// ReadSiteNodeVersion reads .nvmrc or .node-version from sitePath safely (capped, symlink-rejected).
func ReadSiteNodeVersion(sitePath string) (version, source string) {
	cleanDir := strings.TrimSpace(sitePath)
	if cleanDir == "" {
		return "", ""
	}
	for _, name := range []string{".nvmrc", ".node-version"} {
		candidate := filepath.Join(cleanDir, name)
		info, err := os.Lstat(candidate)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := fsutil.ReadFileCapped(candidate, maxNodeVersionFileBytes)
		if err != nil {
			continue
		}
		parsed := parseNodeVersionFile(string(data))
		if parsed != "" {
			return parsed, name
		}
	}
	return "", ""
}

func parseNodeVersionFile(content string) string {
	// Strip UTF-8 BOM if present.
	content = strings.TrimPrefix(content, "\xef\xbb\xbf")
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "v") || strings.HasPrefix(line, "V") {
			if len(line) > 1 && line[1] >= '0' && line[1] <= '9' {
				line = line[1:]
			}
		}
		if IsValidVersionSpec(line) {
			return line
		}
		return ""
	}
	return ""
}

func detectVersionFromPath(dir string) string {
	clean := filepath.Clean(dir)
	for i := 0; i < 3; i++ {
		base := filepath.Base(clean)
		if base != "" && !strings.EqualFold(base, "bin") && !strings.EqualFold(base, "installation") {
			if m := semverRe.FindStringSubmatch(base); len(m) == 2 {
				return m[1]
			}
		}
		parent := filepath.Dir(clean)
		if parent == clean {
			break
		}
		clean = parent
	}
	return ""
}

func probeNodeVersion(nodeExe string) string {
	ctx, cancel := context.WithTimeout(context.Background(), nodeProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, nodeExe, "--version")
	winproc.ConfigureHiddenWindow(cmd)
	out := winproc.NewCappedBuffer(maxProbeOutputBytes)
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return ""
	}
	return parseNodeVersionFile(out.String())
}

func firstExistingFile(dir string, names []string) string {
	for _, name := range names {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func compareVersionsDesc(a, b string) bool {
	pa, oka := parseSemverParts(a)
	pb, okb := parseSemverParts(b)
	if oka != okb {
		return oka
	}
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return a > b
}

func parseSemverParts(v string) ([3]int, bool) {
	var parts [3]int
	clean := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(v), "v"), "V")
	if clean == "" {
		return parts, false
	}
	segs := strings.Split(clean, ".")
	found := false
	for i, s := range segs {
		if i >= 3 {
			break
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			if i == 0 {
				return parts, false
			}
			break
		}
		// #nosec G602 -- Guarded by i >= 3 break above (parts is [3]int).
		parts[i] = n
		found = true
	}
	return parts, found
}

func writeFileAtomic(dir, pattern, target string, data []byte, mode os.FileMode) error {
	return fsutil.WriteAtomicTemp(dir, pattern, target, data, mode)
}
