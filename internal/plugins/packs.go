package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	// PacksDirName is the subdirectory under BaseDir containing Tier A declarative JSON packs.
	PacksDirName = "packs.d"
	// MaxPackFileBytes caps each declarative pack file at 512 KiB.
	MaxPackFileBytes = 512 << 10
	// MaxPackFiles caps the number of pack JSON files loaded from packs.d/.
	MaxPackFiles = 200
	// MaxPackItems caps per-section entries inside a single pack.
	MaxPackItems = 128
	// MaxLogParserPatternBytes caps regex pattern length in a pack log parser.
	MaxLogParserPatternBytes = 512
	// MaxScaffoldFileBytes caps inline template content per scaffold file.
	MaxScaffoldFileBytes = 128 << 10
)

var allowedHTTPMethods = map[string]struct{}{
	"GET":     {},
	"POST":    {},
	"PUT":     {},
	"PATCH":   {},
	"DELETE":  {},
	"HEAD":    {},
	"OPTIONS": {},
}

// Pack is a Tier A declarative JSON extension pack (zero executable code).
type Pack struct {
	ID               string                   `json:"id"`
	Name             string                   `json:"name"`
	Version          string                   `json:"version,omitempty"`
	Description      string                   `json:"description,omitempty"`
	FilePath         string                   `json:"filePath,omitempty"`
	ServiceManifests []config.ServiceManifest `json:"serviceManifests,omitempty"`
	LogParsers       []LogParser              `json:"logParsers,omitempty"`
	HTTPTemplates    []HTTPTemplate           `json:"httpTemplates,omitempty"`
	Scaffolds        []ScaffoldTemplate       `json:"scaffolds,omitempty"`
}

// LogParser declares a structured regex parser for log streams.
type LogParser struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Source       string `json:"source,omitempty"`
	Pattern      string `json:"pattern"`
	LevelGroup   string `json:"levelGroup,omitempty"`
	MessageGroup string `json:"messageGroup,omitempty"`
}

// HTTPTemplate declares a reusable HTTP client request template.
type HTTPTemplate struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Method      string            `json:"method"`
	URL         string            `json:"url"`
	Headers     map[string]string `json:"headers,omitempty"`
	Body        string            `json:"body,omitempty"`
}

// ScaffoldTemplate declares a static project file template with zero command execution.
type ScaffoldTemplate struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Runtime     string            `json:"runtime,omitempty"`
	Files       map[string]string `json:"files"`
}

// PackLoadError records a per-file parse or validation failure inside packs.d/.
type PackLoadError struct {
	File  string `json:"file"`
	Error string `json:"error"`
}

// PacksLoadResult returns all valid Tier A packs alongside any per-file parse errors.
type PacksLoadResult struct {
	Packs  []Pack          `json:"packs"`
	Errors []PackLoadError `json:"errors,omitempty"`
}

// LoadPacksDetailed reads and validates all Tier A declarative *.json packs from <baseDir>/packs.d/,
// recording per-file parse/validation errors instead of aborting on the first broken file.
func LoadPacksDetailed(baseDir string) (PacksLoadResult, error) {
	if strings.TrimSpace(baseDir) == "" {
		return PacksLoadResult{Packs: []Pack{}}, nil
	}
	packsDir := filepath.Join(baseDir, PacksDirName)
	entries, err := fsutil.ReadDirCapped(packsDir, MaxPackFiles+1)
	if err != nil {
		if os.IsNotExist(err) {
			return PacksLoadResult{Packs: []Pack{}}, nil
		}
		return PacksLoadResult{}, fmt.Errorf("read %s dir %s: %w", PacksDirName, packsDir, err)
	}

	var files []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		files = append(files, entry.Name())
	}
	sort.Strings(files)
	if len(files) > MaxPackFiles {
		return PacksLoadResult{}, fmt.Errorf("too many pack files in %s (max %d)", packsDir, MaxPackFiles)
	}

	res := PacksLoadResult{
		Packs:  make([]Pack, 0, len(files)),
		Errors: []PackLoadError{},
	}
	seen := make(map[string]string, len(files))
	for _, name := range files {
		fullPath := filepath.Join(packsDir, name)
		info, err := os.Lstat(fullPath)
		if err != nil {
			res.Errors = append(res.Errors, PackLoadError{File: name, Error: fmt.Sprintf("stat pack %s: %v", name, err)})
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		data, err := fsutil.ReadFileCapped(fullPath, MaxPackFileBytes)
		if err != nil {
			res.Errors = append(res.Errors, PackLoadError{File: name, Error: fmt.Sprintf("read pack %s: %v", name, err)})
			continue
		}
		pack, err := ParsePackJSON(data)
		if err != nil {
			res.Errors = append(res.Errors, PackLoadError{File: name, Error: fmt.Sprintf("parse pack %s: %v", name, err)})
			continue
		}
		if prev, dup := seen[pack.ID]; dup {
			res.Errors = append(res.Errors, PackLoadError{File: name, Error: fmt.Sprintf("duplicate pack id %q in %s and %s", pack.ID, prev, name)})
			continue
		}
		seen[pack.ID] = name
		pack.FilePath = fullPath
		res.Packs = append(res.Packs, pack)
	}
	return res, nil
}

// LoadPacks reads and validates all Tier A declarative *.json packs from <baseDir>/packs.d/.
// Symlinks, directories, and non-regular files are skipped; unknown JSON fields are rejected
// so packs cannot inject executable directives.
func LoadPacks(baseDir string) ([]Pack, error) {
	res, err := LoadPacksDetailed(baseDir)
	if err != nil {
		return nil, err
	}
	if len(res.Errors) > 0 {
		return nil, fmt.Errorf("%s", res.Errors[0].Error)
	}
	return res.Packs, nil
}

// ParsePackJSON strictly decodes and validates a declarative pack JSON payload.
func ParsePackJSON(data []byte) (Pack, error) {
	var p Pack
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return Pack{}, fmt.Errorf("decode pack json: %w", err)
	}
	if err := ensureEOF(dec); err != nil {
		return Pack{}, fmt.Errorf("decode pack json: %w", err)
	}
	for i := range p.ServiceManifests {
		p.ServiceManifests[i].BuiltIn = false
	}
	if err := ValidatePack(p); err != nil {
		return Pack{}, err
	}
	return p, nil
}

// ValidatePack verifies that a declarative pack and all of its contributions are safe.
func ValidatePack(p Pack) error {
	if err := ValidateID(p.ID); err != nil {
		return fmt.Errorf("invalid pack id: %w", err)
	}
	if strings.TrimSpace(p.Name) == "" || hasControlChars(p.Name) {
		return fmt.Errorf("pack %q has invalid or missing name", p.ID)
	}
	if p.Version != "" && !isSafeVersion(p.Version) {
		return fmt.Errorf("pack %q has invalid version %q", p.ID, p.Version)
	}
	if strings.ContainsRune(p.Description, '\x00') {
		return fmt.Errorf("pack %q description contains null byte", p.ID)
	}
	if len(p.ServiceManifests) > MaxPackItems {
		return fmt.Errorf("pack %q exceeds max serviceManifests (%d)", p.ID, MaxPackItems)
	}
	if len(p.LogParsers) > MaxPackItems {
		return fmt.Errorf("pack %q exceeds max logParsers (%d)", p.ID, MaxPackItems)
	}
	if len(p.HTTPTemplates) > MaxPackItems {
		return fmt.Errorf("pack %q exceeds max httpTemplates (%d)", p.ID, MaxPackItems)
	}
	if len(p.Scaffolds) > MaxPackItems {
		return fmt.Errorf("pack %q exceeds max scaffolds (%d)", p.ID, MaxPackItems)
	}

	for _, sm := range p.ServiceManifests {
		if err := sm.Validate(); err != nil {
			return fmt.Errorf("pack %q serviceManifest %q: %w", p.ID, sm.ID, err)
		}
	}
	for _, lp := range p.LogParsers {
		if err := validateLogParser(lp); err != nil {
			return fmt.Errorf("pack %q logParser %q: %w", p.ID, lp.ID, err)
		}
	}
	for _, ht := range p.HTTPTemplates {
		if err := validateHTTPTemplate(ht); err != nil {
			return fmt.Errorf("pack %q httpTemplate %q: %w", p.ID, ht.ID, err)
		}
	}
	for _, sc := range p.Scaffolds {
		if err := validateScaffoldTemplate(sc); err != nil {
			return fmt.Errorf("pack %q scaffold %q: %w", p.ID, sc.ID, err)
		}
	}
	return nil
}

func validateLogParser(lp LogParser) error {
	if err := ValidateID(lp.ID); err != nil {
		return err
	}
	if strings.TrimSpace(lp.Name) == "" || hasControlChars(lp.Name) {
		return fmt.Errorf("invalid or missing name")
	}
	if hasControlChars(lp.Source) || hasControlChars(lp.LevelGroup) || hasControlChars(lp.MessageGroup) {
		return fmt.Errorf("control characters are not allowed")
	}
	if lp.Pattern == "" || len(lp.Pattern) > MaxLogParserPatternBytes {
		return fmt.Errorf("pattern must be 1..%d bytes", MaxLogParserPatternBytes)
	}
	if _, err := regexp.Compile(lp.Pattern); err != nil {
		return fmt.Errorf("invalid regex pattern: %w", err)
	}
	return nil
}

func validateHTTPTemplate(ht HTTPTemplate) error {
	if err := ValidateID(ht.ID); err != nil {
		return err
	}
	if strings.TrimSpace(ht.Name) == "" || hasControlChars(ht.Name) {
		return fmt.Errorf("invalid or missing name")
	}
	if strings.ContainsRune(ht.Description, '\x00') {
		return fmt.Errorf("description contains null byte")
	}
	method := strings.ToUpper(strings.TrimSpace(ht.Method))
	if _, ok := allowedHTTPMethods[method]; !ok {
		return fmt.Errorf("unsupported http method %q", ht.Method)
	}
	rawURL := strings.TrimSpace(ht.URL)
	if rawURL == "" || hasControlChars(rawURL) {
		return fmt.Errorf("invalid or missing url")
	}
	if strings.Contains(rawURL, "://") {
		u, err := url.Parse(rawURL)
		if err != nil {
			return fmt.Errorf("invalid url: %w", err)
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" {
			return fmt.Errorf("url scheme %q is not allowed", u.Scheme)
		}
	}
	for k, v := range ht.Headers {
		if strings.TrimSpace(k) == "" || hasControlChars(k) || hasControlChars(v) {
			return fmt.Errorf("invalid header %q", k)
		}
	}
	return nil
}

func validateScaffoldTemplate(sc ScaffoldTemplate) error {
	if err := ValidateID(sc.ID); err != nil {
		return err
	}
	if strings.TrimSpace(sc.Name) == "" || hasControlChars(sc.Name) {
		return fmt.Errorf("invalid or missing name")
	}
	if strings.ContainsRune(sc.Description, '\x00') || hasControlChars(sc.Runtime) {
		return fmt.Errorf("invalid description or runtime")
	}
	if len(sc.Files) == 0 {
		return fmt.Errorf("scaffold must declare at least one file")
	}
	if len(sc.Files) > MaxPackItems {
		return fmt.Errorf("scaffold exceeds max files (%d)", MaxPackItems)
	}
	for relPath, content := range sc.Files {
		if err := validateRelativeEntry(relPath); err != nil {
			return fmt.Errorf("invalid scaffold file path %q: %w", relPath, err)
		}
		if len(content) > MaxScaffoldFileBytes {
			return fmt.Errorf("scaffold file %q exceeds %d byte limit", relPath, MaxScaffoldFileBytes)
		}
	}
	return nil
}

func ensureEOF(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("unexpected trailing json data")
		}
		return err
	}
	return nil
}
