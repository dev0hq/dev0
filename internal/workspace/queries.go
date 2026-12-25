package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	// QueriesRelDir is the workspace-relative folder storing team-shareable SQL query files.
	QueriesRelDir    = ".dev0/queries"
	maxSQLQueryFiles = 500
	maxSQLQueryBytes = 2 << 20 // 2 MiB per query file
)

var (
	sqlFileNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,120}\.sql$`)
	frontKeyRe    = regexp.MustCompile(`(?i)(?:^|\s)(name|connection|database|folder|description):\s*`)
)

// WorkspaceSQLQuery represents one SQL file stored under <projectDir>/.dev0/queries/*.sql.
type WorkspaceSQLQuery struct {
	FileName    string `json:"fileName"`
	Name        string `json:"name"`
	Connection  string `json:"connection,omitempty"`
	Database    string `json:"database,omitempty"`
	Folder      string `json:"folder,omitempty"`
	Description string `json:"description,omitempty"`
	SQL         string `json:"sql"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
}

func cleanHeaderValue(raw string) string {
	s := strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(raw)
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = s[1 : len(s)-1]
	}
	return strings.TrimSpace(s)
}

func slugifyQueryFileName(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case !lastDash && b.Len() > 0:
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 80 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-.")
	if slug == "" {
		slug = "query"
	}
	return slug + ".sql"
}

func validateQueryFileName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", errors.New("query fileName is required")
	}
	if strings.ContainsAny(trimmed, "/\\:\x00\r\n") || strings.Contains(trimmed, "..") || strings.HasPrefix(trimmed, ".") {
		return "", fmt.Errorf("invalid query fileName %q: path separators and traversal are not allowed", name)
	}
	if !sqlFileNameRe.MatchString(trimmed) {
		return "", fmt.Errorf("invalid query fileName %q: must be a safe basename ending in .sql", name)
	}
	return trimmed, nil
}

func resolveQueriesDir(projectDir string, create bool) (string, string, error) {
	canonRoot, err := CanonicalProjectPath(projectDir)
	if err != nil {
		return "", "", err
	}
	dev0Dir := filepath.Join(canonRoot, ".dev0")
	queriesDir := filepath.Join(dev0Dir, "queries")

	checkNoSymlink := func(p string) (bool, error) {
		info, lerr := os.Lstat(p)
		if lerr != nil {
			if errors.Is(lerr, os.ErrNotExist) {
				return false, nil
			}
			return false, lerr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return false, fmt.Errorf("refusing symlinked path %s", filepath.Base(p))
		}
		if !info.IsDir() {
			return false, fmt.Errorf("%s must be a directory", filepath.Base(p))
		}
		return true, nil
	}

	if _, err := checkNoSymlink(dev0Dir); err != nil {
		return "", "", err
	}
	exists, err := checkNoSymlink(queriesDir)
	if err != nil {
		return "", "", err
	}
	if !exists {
		if !create {
			return canonRoot, "", nil
		}
		if err := os.MkdirAll(queriesDir, 0o755); err != nil {
			return "", "", fmt.Errorf("create %s: %w", QueriesRelDir, err)
		}
		if _, err := checkNoSymlink(dev0Dir); err != nil {
			return "", "", err
		}
		if _, err := checkNoSymlink(queriesDir); err != nil {
			return "", "", err
		}
	}

	canonQueries, err := filepath.EvalSymlinks(queriesDir)
	if err != nil {
		return "", "", fmt.Errorf("resolve %s: %w", QueriesRelDir, err)
	}
	rel, err := filepath.Rel(canonRoot, canonQueries)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", "", errors.New(".dev0/queries resolves outside workspace root")
	}
	return canonRoot, filepath.Clean(canonQueries), nil
}

func resolveQueryFilePath(canonQueriesDir, fileName string) (string, error) {
	safeName, err := validateQueryFileName(fileName)
	if err != nil {
		return "", err
	}
	target := filepath.Join(canonQueriesDir, safeName)
	if filepath.Dir(target) != canonQueriesDir {
		return "", fmt.Errorf("query path escapes %s", QueriesRelDir)
	}
	if info, err := os.Lstat(target); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("refusing symlinked query file %q", safeName)
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("query target %q is not a regular file", safeName)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return target, nil
}

func applyFrontmatterKV(q *WorkspaceSQLQuery, body string) {
	idxs := frontKeyRe.FindAllStringSubmatchIndex(body, -1)
	if len(idxs) == 0 {
		return
	}
	for i, m := range idxs {
		key := strings.ToLower(body[m[2]:m[3]])
		valStart := m[1]
		valEnd := len(body)
		if i+1 < len(idxs) {
			valEnd = idxs[i+1][0]
		}
		val := cleanHeaderValue(body[valStart:valEnd])
		switch key {
		case "name":
			if val != "" {
				q.Name = val
			}
		case "connection":
			q.Connection = val
		case "database":
			q.Database = val
		case "folder":
			q.Folder = val
		case "description":
			q.Description = val
		}
	}
}

// ParseWorkspaceSQLQuery extracts leading `-- @dev0 ...` metadata lines from raw SQL text.
// Supports both inline (`-- @dev0 name: Users connection: app-pg`) and multi-line headers.
func ParseWorkspaceSQLQuery(fileName, raw string) WorkspaceSQLQuery {
	q := WorkspaceSQLQuery{
		FileName: fileName,
		Name:     strings.TrimSuffix(fileName, filepath.Ext(fileName)),
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	bodyStart := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if i == bodyStart {
				bodyStart = i + 1
				continue
			}
			bodyStart = i + 1
			break
		}
		if strings.HasPrefix(trimmed, "--") {
			comment := strings.TrimSpace(strings.TrimPrefix(trimmed, "--"))
			if strings.HasPrefix(strings.ToLower(comment), "@dev0") {
				rest := strings.TrimSpace(comment[len("@dev0"):])
				applyFrontmatterKV(&q, rest)
				bodyStart = i + 1
				continue
			}
		}
		break
	}
	q.SQL = strings.TrimSpace(strings.Join(lines[bodyStart:], "\n"))
	return q
}

// FormatWorkspaceSQLQuery serializes metadata frontmatter and SQL into a git-friendly .sql file.
func FormatWorkspaceSQLQuery(q WorkspaceSQLQuery) string {
	var b strings.Builder
	writeField := func(k, v string) {
		clean := cleanHeaderValue(v)
		if clean != "" {
			fmt.Fprintf(&b, "-- @dev0 %s: %s\n", k, clean)
		}
	}
	writeField("name", q.Name)
	writeField("connection", q.Connection)
	writeField("database", q.Database)
	writeField("folder", q.Folder)
	writeField("description", q.Description)
	if b.Len() > 0 {
		b.WriteByte('\n')
	}
	b.WriteString(strings.TrimSpace(q.SQL))
	b.WriteByte('\n')
	return b.String()
}

// ListWorkspaceQueries loads all valid `.dev0/queries/*.sql` files from projectDir.
func ListWorkspaceQueries(projectDir string) ([]WorkspaceSQLQuery, error) {
	_, queriesDir, err := resolveQueriesDir(projectDir, false)
	if err != nil {
		return nil, err
	}
	if queriesDir == "" {
		return []WorkspaceSQLQuery{}, nil
	}
	entries, err := fsutil.ReadDirCapped(queriesDir, maxSQLQueryFiles)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", QueriesRelDir, err)
	}
	out := make([]WorkspaceSQLQuery, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		name, verr := validateQueryFileName(e.Name())
		if verr != nil {
			continue
		}
		target, perr := resolveQueryFilePath(queriesDir, name)
		if perr != nil {
			continue
		}
		data, rerr := fsutil.ReadFileCapped(target, maxSQLQueryBytes)
		if rerr != nil {
			continue
		}
		q := ParseWorkspaceSQLQuery(name, string(data))
		if info, ierr := e.Info(); ierr == nil {
			q.UpdatedAt = info.ModTime().UTC().Format(time.RFC3339)
		}
		out = append(out, q)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Folder != out[j].Folder {
			return out[i].Folder < out[j].Folder
		}
		if out[i].Name != out[j].Name {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].FileName < out[j].FileName
	})
	return out, nil
}

// SaveWorkspaceQuery writes a team-shareable SQL query file atomically under `<projectDir>/.dev0/queries/`.
func SaveWorkspaceQuery(projectDir string, q WorkspaceSQLQuery) (WorkspaceSQLQuery, error) {
	q.SQL = strings.TrimSpace(q.SQL)
	if q.SQL == "" {
		return WorkspaceSQLQuery{}, errors.New("SQL query text is required")
	}
	if len(q.SQL) > maxSQLQueryBytes {
		return WorkspaceSQLQuery{}, fmt.Errorf("SQL query exceeds %d MiB limit", maxSQLQueryBytes>>20)
	}
	q.Name = cleanHeaderValue(q.Name)
	q.Connection = cleanHeaderValue(q.Connection)
	q.Database = cleanHeaderValue(q.Database)
	q.Folder = cleanHeaderValue(q.Folder)
	q.Description = cleanHeaderValue(q.Description)

	if strings.TrimSpace(q.FileName) == "" {
		if q.Name == "" {
			return WorkspaceSQLQuery{}, errors.New("query name or fileName is required")
		}
		q.FileName = slugifyQueryFileName(q.Name)
	}
	safeName, err := validateQueryFileName(q.FileName)
	if err != nil {
		return WorkspaceSQLQuery{}, err
	}
	q.FileName = safeName
	if q.Name == "" {
		q.Name = strings.TrimSuffix(safeName, filepath.Ext(safeName))
	}

	_, queriesDir, err := resolveQueriesDir(projectDir, true)
	if err != nil {
		return WorkspaceSQLQuery{}, err
	}
	target, err := resolveQueryFilePath(queriesDir, safeName)
	if err != nil {
		return WorkspaceSQLQuery{}, err
	}

	payload := []byte(FormatWorkspaceSQLQuery(q))
	if len(payload) > maxSQLQueryBytes {
		return WorkspaceSQLQuery{}, fmt.Errorf("formatted SQL query exceeds %d MiB limit", maxSQLQueryBytes>>20)
	}
	if err := fsutil.WriteAtomicTemp(queriesDir, ".dev0-query-*.tmp", target, payload, 0o644); err != nil {
		return WorkspaceSQLQuery{}, fmt.Errorf("write query file: %w", err)
	}
	q.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return q, nil
}

// DeleteWorkspaceQuery removes a single `.dev0/queries/<fileName>` file after strict traversal validation.
func DeleteWorkspaceQuery(projectDir, fileName string) error {
	_, queriesDir, err := resolveQueriesDir(projectDir, false)
	if err != nil {
		return err
	}
	if queriesDir == "" {
		return os.ErrNotExist
	}
	target, err := resolveQueryFilePath(queriesDir, fileName)
	if err != nil {
		return err
	}
	return os.Remove(target)
}
