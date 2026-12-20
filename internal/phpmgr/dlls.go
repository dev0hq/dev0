package phpmgr

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	abiProbeTimeout    = 5 * time.Second
	maxPHPInfoBytes    = 512 << 10 // 512 KiB
	maxExtensionDLLs   = 500
	maxDLLBytes        = 32 << 20 // 32 MiB
	maxExtZipBytes     = 64 << 20 // 64 MiB
	maxExtZipEntries   = 200
	maxExtZipTotalSize = 64 << 20 // 64 MiB uncompressed
)

var (
	strictDLLNameRe = regexp.MustCompile(`^php_[a-z0-9_]+\.dll$`)
	phpMajorMinorRe = regexp.MustCompile(`^(\d+\.\d+)`)
	abiVersionTokRe = regexp.MustCompile(`(?:^|[-_])(5\.\d|7\.\d|8\.\d|9\.\d)(?:[-_.]|$)`)
	abiCompilerRe   = regexp.MustCompile(`(?i)(?:^|[-_])(vs17|vs16|vc15|vc14|vc11)(?:[-_.]|$)`)
	abiTSRe         = regexp.MustCompile(`(?i)(?:^|[-_])(nts|ts)(?:[-_.]|$)`)
	abiArchRe       = regexp.MustCompile(`(?i)(?:^|[-_])(arm64|aarch64|x64|amd64|x86_64|x86|win32|i386)(?:[-_.]|$)`)
	extBuildLineRe  = regexp.MustCompile(`(?i)API\d+,(TS|NTS),([A-Z0-9]+)`)
)

// PHPABI describes the binary compatibility profile of a local PHP installation.
type PHPABI struct {
	Version      string `json:"version"`      // e.g. "8.3.16"
	MajorMinor   string `json:"majorMinor"`   // e.g. "8.3"
	ThreadSafety string `json:"threadSafety"` // "TS" or "NTS"
	Architecture string `json:"architecture"` // "x64", "x86", or "arm64"
	Compiler     string `json:"compiler"`     // "VS16", "VS17", "VC15", etc.
	ExtDir       string `json:"extDir"`
}

// PHPExtensionDLL describes an installed php_*.dll file in a PHP ext/ directory.
type PHPExtensionDLL struct {
	Name     string `json:"name"`
	FileName string `json:"fileName"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Enabled  bool   `json:"enabled"`
	LineKind string `json:"lineKind"` // "extension" or "zend_extension"
}

// InspectABI executes `phpExe -i` safely (hidden window, timeout, capped buffer)
// and parses its ABI metadata.
func InspectABI(phpExe string) (PHPABI, error) {
	clean, err := validateRegularFile(phpExe, "php executable")
	if err != nil {
		return PHPABI{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), abiProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, clean, "-i")
	winproc.ConfigureHiddenWindow(cmd)
	stdout := winproc.NewCappedBuffer(maxPHPInfoBytes)
	stderr := winproc.NewCappedBuffer(16 << 10)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return PHPABI{}, fmt.Errorf("run %s -i: %w", filepath.Base(clean), err)
	}
	return ParsePHPInfoABI(stdout.String())
}

// ParsePHPInfoABI parses `php -i` text output into a structured PHPABI.
func ParsePHPInfoABI(output string) (PHPABI, error) {
	if strings.TrimSpace(output) == "" {
		return PHPABI{}, errors.New("empty php -i output")
	}
	var abi PHPABI
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		key, val, ok := strings.Cut(line, "=>")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		// For "directive => local => master" lines, keep the local value.
		val = strings.TrimSpace(val)
		if local, _, hasMaster := strings.Cut(val, "=>"); hasMaster {
			val = strings.TrimSpace(local)
		}
		switch key {
		case "php version":
			if abi.Version == "" {
				abi.Version = val
				if m := phpMajorMinorRe.FindStringSubmatch(val); len(m) == 2 {
					abi.MajorMinor = m[1]
				}
			}
		case "thread safety":
			switch strings.ToLower(val) {
			case "enabled", "yes", "true", "ts":
				abi.ThreadSafety = "TS"
			case "disabled", "no", "false", "nts":
				abi.ThreadSafety = "NTS"
			}
		case "architecture":
			abi.Architecture = normalizeArch(val)
		case "compiler":
			abi.Compiler = normalizeCompiler(val)
		case "php extension build":
			if m := extBuildLineRe.FindStringSubmatch(val); len(m) == 3 {
				if abi.ThreadSafety == "" {
					abi.ThreadSafety = strings.ToUpper(m[1])
				}
				if abi.Compiler == "" {
					abi.Compiler = normalizeCompiler(m[2])
				}
			}
		case "extension_dir":
			if abi.ExtDir == "" {
				abi.ExtDir = strings.Trim(val, `"`)
			}
		}
	}
	if abi.Version == "" || abi.MajorMinor == "" {
		return PHPABI{}, errors.New("could not determine PHP version from php -i output")
	}
	return abi, nil
}

// ListExtensionDLLs lists php_*.dll files inside phpDir/ext and annotates enabled state from php.ini.
func ListExtensionDLLs(phpDir string) ([]PHPExtensionDLL, error) {
	cleanDir, err := validateDir(phpDir, "php directory")
	if err != nil {
		return nil, err
	}
	extDir := filepath.Join(cleanDir, "ext")
	if info, lerr := os.Lstat(extDir); lerr != nil {
		if os.IsNotExist(lerr) {
			return []PHPExtensionDLL{}, nil
		}
		return nil, lerr
	} else if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("ext directory %s must not be a symlink", extDir)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("ext path %s is not a directory", extDir)
	}

	entries, err := fsutil.ReadDirCapped(extDir, maxExtensionDLLs)
	if err != nil {
		return nil, err
	}

	enabledMap, kindMap := readEnabledIniExtensions(cleanDir)
	out := make([]PHPExtensionDLL, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := entry.Name()
		if !strictDLLNameRe.MatchString(name) {
			continue
		}
		info, ierr := entry.Info()
		if ierr != nil || !info.Mode().IsRegular() {
			continue
		}
		norm := NormalizeExtensionName(name)
		kind := kindMap[norm]
		if kind == "" {
			kind = defaultLineKind(norm)
		}
		out = append(out, PHPExtensionDLL{
			Name:     norm,
			FileName: name,
			Path:     filepath.Join(extDir, name),
			Size:     info.Size(),
			Enabled:  enabledMap[norm],
			LineKind: kind,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// InstallExtensionDLL installs a validated local .dll or .zip PHP extension into phpDir/ext/,
// checks filename, path traversal, size cap, and ABI compatibility hints, writes atomically,
// and optionally enables the extension in php.ini.
func InstallExtensionDLL(phpDir, sourcePath string, abi PHPABI, enableInIni bool) (PHPExtensionDLL, error) {
	cleanPHPDir, err := validateDir(phpDir, "php directory")
	if err != nil {
		return PHPExtensionDLL{}, err
	}
	cleanSrc, err := validateRegularFile(sourcePath, "extension source")
	if err != nil {
		return PHPExtensionDLL{}, err
	}

	ext := strings.ToLower(filepath.Ext(cleanSrc))
	var dllName string
	var dllBytes []byte
	var hints []abiHint

	switch ext {
	case ".dll":
		base := filepath.Base(cleanSrc)
		if !strictDLLNameRe.MatchString(base) {
			return PHPExtensionDLL{}, fmt.Errorf("invalid extension DLL filename %q (must match ^php_[a-z0-9_]+\\.dll$)", base)
		}
		data, rerr := fsutil.ReadFileCapped(cleanSrc, maxDLLBytes)
		if rerr != nil {
			return PHPExtensionDLL{}, fmt.Errorf("read DLL %s: %w", base, rerr)
		}
		if len(data) == 0 {
			return PHPExtensionDLL{}, fmt.Errorf("extension DLL %q is empty", base)
		}
		dllName = base
		dllBytes = data
		hints = append(hints, extractABIHints(base), extractABIHints(filepath.Base(filepath.Dir(cleanSrc))))
	case ".zip":
		hints = append(hints, extractABIHints(filepath.Base(cleanSrc)))
		name, data, entryPath, zerr := extractSingleExtensionDLLFromZip(cleanSrc)
		if zerr != nil {
			return PHPExtensionDLL{}, zerr
		}
		dllName = name
		dllBytes = data
		hints = append(hints, extractABIHints(entryPath))
	default:
		return PHPExtensionDLL{}, fmt.Errorf("unsupported extension source type %q (use .dll or .zip)", ext)
	}

	if peArch := detectPEArch(dllBytes); peArch != "" {
		hints = append(hints, abiHint{arch: peArch, source: "PE header"})
	}
	for _, h := range hints {
		if err := checkABICompat(abi, h); err != nil {
			return PHPExtensionDLL{}, err
		}
	}

	extDir := filepath.Join(cleanPHPDir, "ext")
	if info, lerr := os.Lstat(extDir); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return PHPExtensionDLL{}, fmt.Errorf("ext directory %s must not be a symlink", extDir)
		}
		if !info.IsDir() {
			return PHPExtensionDLL{}, fmt.Errorf("ext path %s is not a directory", extDir)
		}
	} else if os.IsNotExist(lerr) {
		if err := os.MkdirAll(extDir, 0o755); err != nil {
			return PHPExtensionDLL{}, fmt.Errorf("create ext directory: %w", err)
		}
	} else {
		return PHPExtensionDLL{}, fmt.Errorf("stat ext directory: %w", lerr)
	}

	destPath := filepath.Join(extDir, dllName)
	if info, lerr := os.Lstat(destPath); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		return PHPExtensionDLL{}, fmt.Errorf("destination DLL %s must not be a symlink", destPath)
	}
	if err := fsutil.WriteAtomicTemp(extDir, "php_ext-*.tmp", destPath, dllBytes, 0o755); err != nil {
		return PHPExtensionDLL{}, fmt.Errorf("commit extension DLL %s: %w", dllName, err)
	}

	norm := NormalizeExtensionName(dllName)
	kind := defaultLineKind(norm)
	enabled := false
	if enableInIni {
		iniPath := findPHPIni(cleanPHPDir)
		if iniPath == "" {
			return PHPExtensionDLL{}, fmt.Errorf("installed %s, but no php.ini or php.ini-development found in %s", dllName, cleanPHPDir)
		}
		if isAllowedExtension(norm) {
			if _, err := WritePHPIni(iniPath, PHPIniPatch{Extensions: map[string]bool{norm: true}}); err != nil {
				return PHPExtensionDLL{}, fmt.Errorf("enable %s in php.ini: %w", norm, err)
			}
		} else {
			if err := enableCustomExtensionInIni(iniPath, norm, kind); err != nil {
				return PHPExtensionDLL{}, fmt.Errorf("enable %s in php.ini: %w", norm, err)
			}
		}
		enabled = true
	} else {
		enabledMap, kindMap := readEnabledIniExtensions(cleanPHPDir)
		enabled = enabledMap[norm]
		if k := kindMap[norm]; k != "" {
			kind = k
		}
	}

	return PHPExtensionDLL{
		Name:     norm,
		FileName: dllName,
		Path:     destPath,
		Size:     int64(len(dllBytes)),
		Enabled:  enabled,
		LineKind: kind,
	}, nil
}

type abiHint struct {
	majorMinor   string
	threadSafety string
	arch         string
	compiler     string
	source       string
}

func extractABIHints(raw string) abiHint {
	h := abiHint{source: raw}
	stem := strings.TrimSuffix(raw, filepath.Ext(raw))
	norm := strings.ToLower(strings.ReplaceAll(stem, `\`, "_"))
	norm = strings.ReplaceAll(norm, "/", "_")
	if m := abiVersionTokRe.FindStringSubmatch(norm); len(m) == 2 {
		h.majorMinor = m[1]
	}
	if m := abiTSRe.FindStringSubmatch(norm); len(m) == 2 {
		h.threadSafety = strings.ToUpper(m[1])
	}
	if m := abiArchRe.FindStringSubmatch(norm); len(m) == 2 {
		h.arch = normalizeArch(m[1])
	}
	if m := abiCompilerRe.FindStringSubmatch(norm); len(m) == 2 {
		h.compiler = normalizeCompiler(m[1])
	}
	return h
}

func checkABICompat(abi PHPABI, hint abiHint) error {
	if abi.MajorMinor != "" && hint.majorMinor != "" && abi.MajorMinor != hint.majorMinor {
		return fmt.Errorf("ABI mismatch (%s): extension targets PHP %s, selected PHP is %s", hint.source, hint.majorMinor, abi.MajorMinor)
	}
	if abi.ThreadSafety != "" && hint.threadSafety != "" && !strings.EqualFold(abi.ThreadSafety, hint.threadSafety) {
		return fmt.Errorf("ABI mismatch (%s): extension is %s, selected PHP is %s", hint.source, hint.threadSafety, abi.ThreadSafety)
	}
	if abi.Architecture != "" && hint.arch != "" && !strings.EqualFold(abi.Architecture, hint.arch) {
		return fmt.Errorf("ABI mismatch (%s): extension is %s, selected PHP is %s", hint.source, hint.arch, abi.Architecture)
	}
	if abi.Compiler != "" && hint.compiler != "" && !strings.EqualFold(abi.Compiler, hint.compiler) {
		return fmt.Errorf("ABI mismatch (%s): extension compiler is %s, selected PHP is %s", hint.source, hint.compiler, abi.Compiler)
	}
	return nil
}

func normalizeArch(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "x64", "amd64", "x86_64":
		return "x64"
	case "x86", "win32", "i386", "i686":
		return "x86"
	case "arm64", "aarch64":
		return "arm64"
	default:
		return ""
	}
}

func normalizeCompiler(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(s, "vs17"), strings.Contains(s, "msvc17"), strings.Contains(s, "2022"):
		return "VS17"
	case strings.Contains(s, "vs16"), strings.Contains(s, "msvc16"), strings.Contains(s, "2019"):
		return "VS16"
	case strings.Contains(s, "vc15"), strings.Contains(s, "msvc15"), strings.Contains(s, "2017"):
		return "VC15"
	case strings.Contains(s, "vc14"), strings.Contains(s, "msvc14"), strings.Contains(s, "2015"):
		return "VC14"
	case strings.Contains(s, "vc11"), strings.Contains(s, "msvc11"), strings.Contains(s, "2012"):
		return "VC11"
	default:
		return strings.ToUpper(strings.TrimSpace(raw))
	}
}

// detectPEArch reads the COFF machine type from a Windows PE image if data is a valid PE DLL.
func detectPEArch(data []byte) string {
	if len(data) < 0x40 || data[0] != 'M' || data[1] != 'Z' {
		return ""
	}
	peOffset := int(binary.LittleEndian.Uint32(data[0x3c:0x40]))
	if peOffset < 0 || peOffset+6 > len(data) {
		return ""
	}
	if !bytes.Equal(data[peOffset:peOffset+4], []byte{'P', 'E', 0, 0}) {
		return ""
	}
	machine := binary.LittleEndian.Uint16(data[peOffset+4 : peOffset+6])
	switch machine {
	case 0x8664:
		return "x64"
	case 0x014c:
		return "x86"
	case 0xaa64:
		return "arm64"
	default:
		return ""
	}
}

func extractSingleExtensionDLLFromZip(zipPath string) (dllName string, data []byte, entryPath string, err error) {
	info, err := os.Stat(zipPath)
	if err != nil {
		return "", nil, "", err
	}
	if info.Size() > maxExtZipBytes {
		return "", nil, "", fmt.Errorf("extension zip exceeds %d byte limit", maxExtZipBytes)
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", nil, "", fmt.Errorf("open extension zip: %w", err)
	}
	defer func() { _ = zr.Close() }()

	if len(zr.File) > maxExtZipEntries {
		return "", nil, "", fmt.Errorf("extension zip has too many entries (%d > %d)", len(zr.File), maxExtZipEntries)
	}

	var matched *zip.File
	var totalUncompressed uint64
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return "", nil, "", fmt.Errorf("unsafe zip entry symlink: %q", f.Name)
		}
		if f.Mode()&(os.ModeDevice|os.ModeNamedPipe|os.ModeSocket|os.ModeCharDevice) != 0 {
			return "", nil, "", fmt.Errorf("unsafe zip entry special file: %q", f.Name)
		}
		rel, verr := validateExtZipEntryName(f.Name)
		if verr != nil {
			return "", nil, "", verr
		}
		if rel == "" || f.FileInfo().IsDir() {
			continue
		}
		if f.UncompressedSize64 > maxExtZipTotalSize || maxExtZipTotalSize-totalUncompressed < f.UncompressedSize64 {
			return "", nil, "", fmt.Errorf("extension zip exceeds max uncompressed size (%d bytes)", maxExtZipTotalSize)
		}
		totalUncompressed += f.UncompressedSize64
		base := filepath.Base(filepath.FromSlash(rel))
		if strings.EqualFold(filepath.Ext(base), ".dll") && strings.HasPrefix(strings.ToLower(base), "php_") {
			if !strictDLLNameRe.MatchString(base) {
				return "", nil, "", fmt.Errorf("invalid extension DLL entry %q (must match ^php_[a-z0-9_]+\\.dll$)", base)
			}
			if matched != nil {
				return "", nil, "", fmt.Errorf("extension zip contains multiple php_*.dll files (%s, %s)", matched.Name, f.Name)
			}
			matched = f
			dllName = base
			entryPath = rel
		}
	}
	if matched == nil {
		return "", nil, "", errors.New("extension zip does not contain a php_*.dll file")
	}
	if matched.UncompressedSize64 > maxDLLBytes {
		return "", nil, "", fmt.Errorf("extension DLL %q exceeds %d byte limit", dllName, maxDLLBytes)
	}
	rc, err := matched.Open()
	if err != nil {
		return "", nil, "", fmt.Errorf("open zip entry %s: %w", matched.Name, err)
	}
	defer func() { _ = rc.Close() }()
	buf, err := io.ReadAll(io.LimitReader(rc, maxDLLBytes+1))
	if err != nil {
		return "", nil, "", fmt.Errorf("read zip entry %s: %w", matched.Name, err)
	}
	if int64(len(buf)) > maxDLLBytes {
		return "", nil, "", fmt.Errorf("extension DLL %q exceeds %d byte limit", dllName, maxDLLBytes)
	}
	if len(buf) == 0 {
		return "", nil, "", fmt.Errorf("extension DLL %q is empty", dllName)
	}
	return dllName, buf, entryPath, nil
}

func validateExtZipEntryName(raw string) (string, error) {
	if raw == "" || strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("unsafe zip entry path: %q", raw)
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, `\`) || filepath.IsAbs(raw) || filepath.VolumeName(raw) != "" || strings.Contains(raw, ":") {
		return "", fmt.Errorf("unsafe zip entry path: %q", raw)
	}
	norm := strings.ReplaceAll(raw, `\`, "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", fmt.Errorf("unsafe zip entry path: %q", raw)
		}
	}
	cleaned := strings.Trim(norm, "/")
	if cleaned == "." {
		return "", nil
	}
	return cleaned, nil
}

func findPHPIni(phpDir string) string {
	ini := filepath.Join(phpDir, "php.ini")
	if info, err := os.Lstat(ini); err == nil && info.Mode().IsRegular() {
		return ini
	}
	devIni := filepath.Join(phpDir, "php.ini-development")
	if info, err := os.Lstat(devIni); err == nil && info.Mode().IsRegular() {
		return devIni
	}
	return ""
}

func readEnabledIniExtensions(phpDir string) (enabled map[string]bool, kinds map[string]string) {
	enabled = make(map[string]bool)
	kinds = make(map[string]string)
	iniPath := findPHPIni(phpDir)
	if iniPath == "" {
		return enabled, kinds
	}
	data, err := fsutil.ReadFileCapped(iniPath, maxPHPIniBytes)
	if err != nil {
		return enabled, kinds
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for _, line := range lines {
		if m := extLineRe.FindStringSubmatch(line); m != nil {
			commented := m[2] == ";"
			kind := strings.ToLower(m[3])
			norm := NormalizeExtensionName(m[4])
			if norm == "" {
				continue
			}
			kinds[norm] = kind
			if !commented {
				enabled[norm] = true
			}
		}
	}
	return enabled, kinds
}

func enableCustomExtensionInIni(iniPath, extName, kind string) error {
	if !extNameRe.MatchString(extName) {
		return fmt.Errorf("invalid extension name %q", extName)
	}
	data, err := fsutil.ReadFileCapped(iniPath, maxPHPIniBytes)
	if err != nil {
		return err
	}
	content := string(data)
	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	handled := false
	for i, line := range lines {
		if m := extLineRe.FindStringSubmatch(line); m != nil {
			if NormalizeExtensionName(m[4]) == extName {
				lines[i] = fmt.Sprintf("%s%s=%s", m[1], m[3], m[4])
				handled = true
			}
		}
	}
	if !handled {
		lines = append(lines, "", "; Added by dev0", fmt.Sprintf("%s=%s", kind, extName))
	}
	updated := strings.Join(lines, eol)

	target := iniPath
	if strings.EqualFold(filepath.Base(iniPath), "php.ini-development") {
		target = filepath.Join(filepath.Dir(iniPath), "php.ini")
	}
	targetDir := filepath.Dir(target)
	backup := ""
	backupCreated := false
	if target == iniPath {
		backup = fsutil.UniqueBackupPath(target)
		if err := fsutil.WriteAtomicTemp(targetDir, "php.ini.bak.tmp-*", backup, data, 0o644); err != nil {
			return fmt.Errorf("backup php.ini: %w", err)
		}
		backupCreated = true
	}
	if err := fsutil.WriteAtomicTemp(targetDir, "php.ini.tmp-*", target, []byte(updated), 0o644); err != nil {
		if backupCreated {
			_ = os.Remove(backup)
		}
		return fmt.Errorf("commit php.ini: %w", err)
	}
	if backupCreated {
		fsutil.PruneBackups(targetDir, filepath.Base(target)+".bak-", maxPHPIniBackups)
	}
	return nil
}

func defaultLineKind(extName string) string {
	switch extName {
	case "xdebug", "opcache":
		return "zend_extension"
	default:
		return "extension"
	}
}

func validateDir(dir, label string) (string, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" || strings.ContainsAny(trimmed, "\x00\r\n") || strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, `//`) {
		return "", fmt.Errorf("invalid %s path", label)
	}
	clean := filepath.Clean(trimmed)
	info, err := os.Lstat(clean)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%s must not be a symlink", label)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", label)
	}
	return clean, nil
}

func validateRegularFile(path, label string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || strings.ContainsAny(trimmed, "\x00\r\n") || strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, `//`) {
		return "", fmt.Errorf("invalid %s path", label)
	}
	clean := filepath.Clean(trimmed)
	info, err := os.Lstat(clean)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%s must not be a symlink", label)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s must be a regular file", label)
	}
	return clean, nil
}
