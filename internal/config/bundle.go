package config

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	// TeamBundleSchemaVersion is the current .dev0.bundle schema version.
	TeamBundleSchemaVersion = 1
	// TeamBundleExtension is the canonical filename extension for sanitized team bundles.
	TeamBundleExtension = ".dev0.bundle"
	maxTeamBundleBytes  = 2 << 20 // 2 MiB
	maxBundleJSONDepth  = 24
	maxBundleItems      = 500
)

var (
	hexSHA256Pattern = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

	// forbiddenBundleKeys strictly rejects any JSON property name that could carry secrets.
	forbiddenBundleKeys = map[string]struct{}{
		"password":         {},
		"passwd":           {},
		"pwd":              {},
		"secret":           {},
		"secrets":          {},
		"secretref":        {},
		"token":            {},
		"accesstoken":      {},
		"refreshtoken":     {},
		"idtoken":          {},
		"apikey":           {},
		"accesskey":        {},
		"privatekey":       {},
		"passphrase":       {},
		"credential":       {},
		"credentials":      {},
		"authorization":    {},
		"cookie":           {},
		"setcookie":        {},
		"clientsecret":     {},
		"connectionstring": {},
		"dsn":              {},
		"vault":            {},
		"keypath":          {},
		"sshkey":           {},
	}

	inlineURICredPattern = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^/\s:@]+:[^/\s@]+@`)
	bearerPattern        = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{8,}`)
	pemKeyPattern        = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	kvSecretPattern      = regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|client[_-]?secret|passphrase)\s*[:=]\s*("[^"]*"|'[^']*'|[^\s;,]+)`)
	bundleSQLNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,120}\.sql$`)
	bundleFrontKeyRe     = regexp.MustCompile(`(?i)(?:^|\s)(name|connection|database|folder|description):\s*`)
)

// TeamBundleWorkspace holds sanitized non-secret workspace metadata exported in a team bundle.
type TeamBundleWorkspace struct {
	Name     string                      `json:"name,omitempty"`
	Domain   string                      `json:"domain,omitempty"`
	Runtime  string                      `json:"runtime,omitempty"`
	Runtimes WorkspaceRuntimes           `json:"runtimes,omitempty"`
	Services []string                    `json:"services,omitempty"`
	Tasks    []WorkspaceTask             `json:"tasks,omitempty"`
	Routes   []WorkspaceRoute            `json:"routes,omitempty"`
	Overlays map[string]WorkspaceOverlay `json:"overlays,omitempty"`
}

// TeamBundleDBTemplate is a secret-free database connection template.
type TeamBundleDBTemplate struct {
	Label        string `json:"label"`
	Engine       string `json:"engine"`
	Host         string `json:"host"`
	Port         int    `json:"port,omitempty"`
	DatabaseName string `json:"databaseName,omitempty"`
	Username     string `json:"username,omitempty"`
	Folder       string `json:"folder,omitempty"`
	Env          string `json:"env,omitempty"`
	SSLMode      string `json:"sslMode,omitempty"`
	ReadOnly     bool   `json:"readOnly,omitempty"`
	SafeMode     bool   `json:"safeMode,omitempty"`
}

// TeamBundleRedisTemplate is a secret-free Redis connection template.
type TeamBundleRedisTemplate struct {
	Label    string `json:"label"`
	Host     string `json:"host"`
	Port     int    `json:"port,omitempty"`
	DB       int    `json:"db,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Folder   string `json:"folder,omitempty"`
	Env      string `json:"env,omitempty"`
	TLS      bool   `json:"tls,omitempty"`
	ReadOnly bool   `json:"readOnly,omitempty"`
	SafeMode bool   `json:"safeMode,omitempty"`
}

// TeamBundleSSHTemplate is a secret-free SSH host template (no keys, passwords, or passphrases).
type TeamBundleSSHTemplate struct {
	Label  string   `json:"label"`
	Host   string   `json:"host"`
	Port   int      `json:"port,omitempty"`
	User   string   `json:"user,omitempty"`
	Folder string   `json:"folder,omitempty"`
	Tags   []string `json:"tags,omitempty"`
}

// TeamBundleSavedQuery is a shareable SQL query snippet.
type TeamBundleSavedQuery struct {
	Name        string `json:"name"`
	Dialect     string `json:"dialect,omitempty"`
	Query       string `json:"query"`
	Description string `json:"description,omitempty"`
}

// TeamBundleWorkspaceQuery stores credential-stripped metadata for a .dev0/queries/*.sql file.
type TeamBundleWorkspaceQuery struct {
	FileName    string `json:"fileName"`
	Name        string `json:"name"`
	Connection  string `json:"connection,omitempty"`
	Database    string `json:"database,omitempty"`
	Folder      string `json:"folder,omitempty"`
	Description string `json:"description,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	Bytes       int    `json:"bytes,omitempty"`
}

// TeamBundleHTTPRequest is a sanitized HTTP request entry inside a team bundle collection.
type TeamBundleHTTPRequest struct {
	Name    string            `json:"name"`
	Folder  string            `json:"folder,omitempty"`
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
}

// TeamBundleHTTPCollection groups sanitized HTTP requests.
type TeamBundleHTTPCollection struct {
	Name     string                  `json:"name"`
	Requests []TeamBundleHTTPRequest `json:"requests,omitempty"`
}

// TeamBundle is the sanitized, SHA-256-verified .dev0.bundle artifact for team sharing.
type TeamBundle struct {
	SchemaVersion    int                        `json:"schemaVersion"`
	Name             string                     `json:"name,omitempty"`
	CreatedAt        string                     `json:"createdAt,omitempty"`
	Workspace        *TeamBundleWorkspace       `json:"workspace,omitempty"`
	DBTemplates      []TeamBundleDBTemplate     `json:"dbTemplates,omitempty"`
	RedisTemplates   []TeamBundleRedisTemplate  `json:"redisTemplates,omitempty"`
	SSHTemplates     []TeamBundleSSHTemplate    `json:"sshTemplates,omitempty"`
	SavedQueries     []TeamBundleSavedQuery     `json:"savedQueries,omitempty"`
	WorkspaceQueries []TeamBundleWorkspaceQuery `json:"workspaceQueries,omitempty"`
	HTTPCollections  []TeamBundleHTTPCollection `json:"httpCollections,omitempty"`
	DigestSHA256     string                     `json:"digestSha256"`
}

func normalizeBundleKey(k string) string {
	k = strings.ToLower(strings.TrimSpace(k))
	k = strings.ReplaceAll(k, "_", "")
	k = strings.ReplaceAll(k, "-", "")
	return k
}

func scanRawBundleForSecrets(v any, path string, depth int) error {
	if depth > maxBundleJSONDepth {
		return fmt.Errorf("team bundle exceeds maximum nesting depth (%d)", maxBundleJSONDepth)
	}
	switch val := v.(type) {
	case map[string]any:
		for k, child := range val {
			norm := normalizeBundleKey(k)
			if _, banned := forbiddenBundleKeys[norm]; banned {
				return fmt.Errorf("team bundle rejects forbidden secret field %q at %s", k, path)
			}
			childPath := k
			if path != "" {
				childPath = path + "." + k
			}
			if err := scanRawBundleForSecrets(child, childPath, depth+1); err != nil {
				return err
			}
		}
	case []any:
		if len(val) > maxBundleItems {
			return fmt.Errorf("team bundle array at %s exceeds %d item limit", path, maxBundleItems)
		}
		for i, child := range val {
			if err := scanRawBundleForSecrets(child, fmt.Sprintf("%s[%d]", path, i), depth+1); err != nil {
				return err
			}
		}
	case string:
		if pemKeyPattern.MatchString(val) {
			return fmt.Errorf("team bundle rejects private key material at %s", path)
		}
		if inlineURICredPattern.MatchString(val) {
			return fmt.Errorf("team bundle rejects inline URI credentials at %s", path)
		}
		if bearerPattern.MatchString(val) {
			return fmt.Errorf("team bundle rejects bearer token at %s", path)
		}
	}
	return nil
}

// Validate checks bundle schema version, bounds, header hygiene, and absence of secret-like values.
func (b TeamBundle) Validate() error {
	if b.SchemaVersion != TeamBundleSchemaVersion {
		return fmt.Errorf("unsupported team bundle schemaVersion %d (expected %d)", b.SchemaVersion, TeamBundleSchemaVersion)
	}
	if hasControlChars(b.Name) || hasControlChars(b.CreatedAt) {
		return errors.New("team bundle metadata contains control characters")
	}
	if b.Workspace != nil {
		if err := validateWorkspaceDomain(b.Workspace.Domain); err != nil {
			return err
		}
		for name, ov := range b.Workspace.Overlays {
			if !overlayNamePattern.MatchString(strings.TrimSpace(name)) {
				return fmt.Errorf("invalid bundle overlay name %q", name)
			}
			if err := ov.Validate(); err != nil {
				return fmt.Errorf("bundle overlay %q: %w", name, err)
			}
		}
	}
	if len(b.DBTemplates) > maxBundleItems || len(b.RedisTemplates) > maxBundleItems ||
		len(b.SSHTemplates) > maxBundleItems || len(b.SavedQueries) > maxBundleItems ||
		len(b.WorkspaceQueries) > maxBundleItems || len(b.HTTPCollections) > maxBundleItems {
		return fmt.Errorf("team bundle exceeds %d entries per section", maxBundleItems)
	}
	for i, wq := range b.WorkspaceQueries {
		fn := strings.TrimSpace(wq.FileName)
		if !bundleSQLNamePattern.MatchString(fn) || strings.Contains(fn, "..") || strings.ContainsAny(fn, `/\`) {
			return fmt.Errorf("invalid workspaceQueries[%d] fileName %q", i, wq.FileName)
		}
		if strings.TrimSpace(wq.Name) == "" || hasControlChars(wq.Name) ||
			hasControlChars(wq.Connection) || hasControlChars(wq.Database) ||
			hasControlChars(wq.Folder) || hasControlChars(wq.Description) {
			return fmt.Errorf("invalid workspaceQueries[%d]", i)
		}
		if wq.SHA256 != "" && !hexSHA256Pattern.MatchString(strings.TrimSpace(wq.SHA256)) {
			return fmt.Errorf("invalid workspaceQueries[%d] sha256", i)
		}
		if wq.Bytes < 0 {
			return fmt.Errorf("invalid workspaceQueries[%d] bytes", i)
		}
	}
	for i, tpl := range b.DBTemplates {
		if strings.TrimSpace(tpl.Label) == "" || hasControlChars(tpl.Label) || hasControlChars(tpl.Host) {
			return fmt.Errorf("invalid dbTemplates[%d]", i)
		}
		if tpl.Port < 0 || tpl.Port > 65535 {
			return fmt.Errorf("invalid dbTemplates[%d] port %d", i, tpl.Port)
		}
	}
	for i, tpl := range b.RedisTemplates {
		if strings.TrimSpace(tpl.Label) == "" || hasControlChars(tpl.Label) || hasControlChars(tpl.Host) {
			return fmt.Errorf("invalid redisTemplates[%d]", i)
		}
		if tpl.Port < 0 || tpl.Port > 65535 {
			return fmt.Errorf("invalid redisTemplates[%d] port %d", i, tpl.Port)
		}
	}
	for i, tpl := range b.SSHTemplates {
		if strings.TrimSpace(tpl.Label) == "" || strings.TrimSpace(tpl.Host) == "" || hasControlChars(tpl.Label) || hasControlChars(tpl.Host) {
			return fmt.Errorf("invalid sshTemplates[%d]", i)
		}
		if tpl.Port < 0 || tpl.Port > 65535 {
			return fmt.Errorf("invalid sshTemplates[%d] port %d", i, tpl.Port)
		}
	}
	for i, col := range b.HTTPCollections {
		if strings.TrimSpace(col.Name) == "" || hasControlChars(col.Name) {
			return fmt.Errorf("invalid httpCollections[%d]", i)
		}
		for j, req := range col.Requests {
			if strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.URL) == "" {
				return fmt.Errorf("invalid httpCollections[%d].requests[%d]", i, j)
			}
			for hk, hv := range req.Headers {
				norm := normalizeBundleKey(hk)
				if _, banned := forbiddenBundleKeys[norm]; banned || strings.HasPrefix(norm, "xapi") || strings.Contains(norm, "token") || strings.Contains(norm, "secret") {
					return fmt.Errorf("team bundle rejects sensitive HTTP header %q in %s/%s", hk, col.Name, req.Name)
				}
				if bearerPattern.MatchString(hv) || pemKeyPattern.MatchString(hv) {
					return fmt.Errorf("team bundle rejects sensitive header value for %q in %s/%s", hk, col.Name, req.Name)
				}
			}
		}
	}
	if b.DigestSHA256 != "" && !hexSHA256Pattern.MatchString(strings.TrimSpace(b.DigestSHA256)) {
		return errors.New("team bundle digestSha256 must be 64 hex characters")
	}
	return nil
}

// ComputeTeamBundleDigest computes the canonical lowercase SHA-256 hex digest of b
// with DigestSHA256 zeroed out.
func ComputeTeamBundleDigest(b TeamBundle) (string, error) {
	b.DigestSHA256 = ""
	canonical, err := json.Marshal(b)
	if err != nil {
		return "", fmt.Errorf("canonicalize team bundle: %w", err)
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

// VerifyTeamBundleDigest enforces fail-closed SHA-256 verification against both the
// caller-supplied expectedSHA256 and the bundle's embedded DigestSHA256 field.
func VerifyTeamBundleDigest(b TeamBundle, expectedSHA256 string) error {
	exp := strings.ToLower(strings.TrimSpace(expectedSHA256))
	if !hexSHA256Pattern.MatchString(exp) {
		return errors.New("team bundle import requires a valid 64-hex expectedSha256 digest")
	}
	embedded := strings.ToLower(strings.TrimSpace(b.DigestSHA256))
	if !hexSHA256Pattern.MatchString(embedded) {
		return errors.New("team bundle missing valid embedded digestSha256")
	}
	computed, err := ComputeTeamBundleDigest(b)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(embedded), []byte(computed)) != 1 {
		return fmt.Errorf("team bundle digest mismatch: embedded %s != computed %s", embedded, computed)
	}
	if subtle.ConstantTimeCompare([]byte(exp), []byte(computed)) != 1 {
		return fmt.Errorf("team bundle digest mismatch: expected %s != actual %s", exp, computed)
	}
	return nil
}

// ParseTeamBundle strictly decodes raw .dev0.bundle JSON, rejects unknown or secret-bearing
// fields, validates structure, and verifies internal digest consistency if present.
func ParseTeamBundle(data []byte) (TeamBundle, error) {
	if len(data) == 0 {
		return TeamBundle{}, errors.New("empty team bundle payload")
	}
	if len(data) > maxTeamBundleBytes {
		return TeamBundle{}, fmt.Errorf("team bundle exceeds %d byte limit", maxTeamBundleBytes)
	}
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return TeamBundle{}, fmt.Errorf("invalid team bundle json: %w", err)
	}
	if _, ok := raw.(map[string]any); !ok {
		return TeamBundle{}, errors.New("team bundle must be a json object")
	}
	if err := scanRawBundleForSecrets(raw, "", 0); err != nil {
		return TeamBundle{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var b TeamBundle
	if err := dec.Decode(&b); err != nil {
		return TeamBundle{}, fmt.Errorf("decode team bundle: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return TeamBundle{}, errors.New("trailing data after team bundle json")
	}
	if err := b.Validate(); err != nil {
		return TeamBundle{}, err
	}
	if b.DigestSHA256 != "" {
		computed, err := ComputeTeamBundleDigest(b)
		if err != nil {
			return TeamBundle{}, err
		}
		if subtle.ConstantTimeCompare([]byte(strings.ToLower(b.DigestSHA256)), []byte(computed)) != 1 {
			return TeamBundle{}, errors.New("team bundle embedded digestSha256 does not match content")
		}
	}
	b.DigestSHA256 = strings.ToLower(strings.TrimSpace(b.DigestSHA256))
	return b, nil
}

// VerifyAndParseTeamBundle parses a .dev0.bundle and enforces fail-closed SHA-256 verification.
func VerifyAndParseTeamBundle(data []byte, expectedSHA256 string) (TeamBundle, error) {
	b, err := ParseTeamBundle(data)
	if err != nil {
		return TeamBundle{}, err
	}
	if err := VerifyTeamBundleDigest(b, expectedSHA256); err != nil {
		return TeamBundle{}, err
	}
	return b, nil
}

// MarshalTeamBundle validates b, computes its DigestSHA256, verifies no secret material slipped
// into serialized output, and returns formatted JSON bytes.
func MarshalTeamBundle(b TeamBundle) ([]byte, string, error) {
	b.SchemaVersion = TeamBundleSchemaVersion
	b.DigestSHA256 = ""
	if err := b.Validate(); err != nil {
		return nil, "", err
	}
	digest, err := ComputeTeamBundleDigest(b)
	if err != nil {
		return nil, "", err
	}
	b.DigestSHA256 = digest
	out, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return nil, "", fmt.Errorf("marshal team bundle: %w", err)
	}
	out = append(out, '\n')
	if _, err := ParseTeamBundle(out); err != nil {
		return nil, "", err
	}
	return out, digest, nil
}

// StripBundleCredentials removes inline URI credentials, bearer tokens, private key headers,
// and key=value secret assignments from metadata strings exported into a .dev0.bundle.
func StripBundleCredentials(s string) string {
	out := pemKeyPattern.ReplaceAllString(s, "[REDACTED_KEY]")
	out = inlineURICredPattern.ReplaceAllString(out, "[REDACTED_URI_CREDS]@")
	out = bearerPattern.ReplaceAllString(out, "Bearer [REDACTED]")
	out = kvSecretPattern.ReplaceAllString(out, "$1=[REDACTED]")
	return strings.TrimSpace(out)
}

func parseWorkspaceQueryHeader(raw string, fallbackName string) TeamBundleWorkspaceQuery {
	meta := TeamBundleWorkspaceQuery{Name: fallbackName}
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(trimmed, "--") {
			break
		}
		body := strings.TrimSpace(strings.TrimPrefix(trimmed, "--"))
		if !strings.HasPrefix(strings.ToLower(body), "@dev0") {
			continue
		}
		rest := strings.TrimSpace(body[len("@dev0"):])
		locs := bundleFrontKeyRe.FindAllStringSubmatchIndex(rest, -1)
		for i, loc := range locs {
			key := strings.ToLower(rest[loc[2]:loc[3]])
			valEnd := len(rest)
			if i+1 < len(locs) {
				valEnd = locs[i+1][0]
			}
			val := strings.TrimSpace(rest[loc[1]:valEnd])
			val = strings.Trim(val, `"'`)
			val = StripBundleCredentials(strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(val))
			switch key {
			case "name":
				if val != "" {
					meta.Name = val
				}
			case "connection":
				meta.Connection = val
			case "database":
				meta.Database = val
			case "folder":
				meta.Folder = val
			case "description":
				meta.Description = val
			}
		}
	}
	return meta
}

// CollectWorkspaceQueriesForBundle scans <projectDir>/<queriesRelDir> (default ".dev0/queries")
// for *.sql files, extracts credential-stripped frontmatter metadata, and records SHA-256 digests.
// Symlinks and path traversal are rejected.
func CollectWorkspaceQueriesForBundle(projectDir, queriesRelDir string) ([]TeamBundleWorkspaceQuery, error) {
	rel := strings.TrimSpace(queriesRelDir)
	if rel == "" {
		rel = ".dev0/queries"
	}
	if err := validateRelativeWorkspacePath("queriesDir", rel); err != nil {
		return nil, err
	}
	// Reject symlinks on every intermediate segment between projectDir and targetDir.
	cur := projectDir
	for _, seg := range strings.Split(strings.ReplaceAll(rel, `\`, "/"), "/") {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		segInfo, serr := os.Lstat(cur)
		if serr != nil {
			if errors.Is(serr, os.ErrNotExist) {
				return nil, nil
			}
			return nil, fmt.Errorf("stat queries path segment %q: %w", seg, serr)
		}
		if segInfo.Mode()&os.ModeSymlink != 0 || !segInfo.IsDir() {
			return nil, errors.New("queries directory path must not traverse symlinks or non-directories")
		}
	}
	targetDir := cur
	entries, err := fsutil.ReadDirCapped(targetDir, maxBundleItems+1)
	if err != nil {
		return nil, fmt.Errorf("read queries dir: %w", err)
	}
	if len(entries) > maxBundleItems {
		return nil, fmt.Errorf("queries dir exceeds %d entry limit", maxBundleItems)
	}
	var out []TeamBundleWorkspaceQuery
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !bundleSQLNamePattern.MatchString(name) || strings.Contains(name, "..") {
			continue
		}
		full := filepath.Join(targetDir, name)
		fi, lerr := os.Lstat(full)
		if lerr != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			continue
		}
		data, rerr := fsutil.ReadFileCapped(full, maxTeamBundleBytes)
		if rerr != nil {
			continue
		}
		sum := sha256.Sum256(data)
		meta := parseWorkspaceQueryHeader(string(data), strings.TrimSuffix(name, ".sql"))
		meta.FileName = name
		meta.Name = StripBundleCredentials(meta.Name)
		meta.Connection = StripBundleCredentials(meta.Connection)
		meta.Database = StripBundleCredentials(meta.Database)
		meta.Folder = StripBundleCredentials(meta.Folder)
		meta.Description = StripBundleCredentials(meta.Description)
		if meta.Name == "" {
			meta.Name = strings.TrimSuffix(name, ".sql")
		}
		meta.SHA256 = hex.EncodeToString(sum[:])
		meta.Bytes = len(data)
		out = append(out, meta)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FileName < out[j].FileName })
	return out, nil
}
