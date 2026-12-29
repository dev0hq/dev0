package db

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/winproc"
)

// DumpOptions configures SSH tunneling, gzip compression, and table filtering for database dumps.
type DumpOptions struct {
	DialSSH DialFunc
	Gzip    bool
	Tables  []string
}

// FindDumpTool locates mysqldump or pg_dump near known runtime binaries or on PATH.
func FindDumpTool(engine string, extraBinDirs []string) (string, error) {
	var names []string
	switch strings.ToLower(engine) {
	case "mysql", "mariadb":
		names = []string{"mysqldump.exe", "mysqldump", "mariadb-dump.exe", "mariadb-dump"}
	case "postgres":
		names = []string{"pg_dump.exe", "pg_dump"}
	default:
		return "", fmt.Errorf("dump tool not used for engine %q", engine)
	}

	for _, dir := range extraBinDirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		for _, name := range names {
			cand := filepath.Join(dir, name)
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				return cand, nil
			}
		}
	}
	for _, pat := range []string{
		`C:\laragon\bin\mysql\*\bin\mysqldump.exe`,
		`D:\laragon\bin\mysql\*\bin\mysqldump.exe`,
		`C:\xampp\mysql\bin\mysqldump.exe`,
		`C:\Program Files\PostgreSQL\*\bin\pg_dump.exe`,
	} {
		if (isMySQLFamily(engine) && strings.Contains(pat, "mysql")) ||
			(strings.EqualFold(engine, "postgres") && strings.Contains(pat, "pg_dump")) {
			if matches, err := filepath.Glob(pat); err == nil && len(matches) > 0 {
				return matches[len(matches)-1], nil
			}
		}
	}
	for _, name := range names {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s binary not found (checked service folders, Laragon, XAMPP, Program Files, PATH)", names[0])
}

func validateDumpArg(field, val string, isPostgresDB bool) error {
	if val == "" {
		return nil
	}
	if strings.HasPrefix(val, "-") {
		return fmt.Errorf("invalid %s: must not start with '-'", field)
	}
	for _, r := range val {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return fmt.Errorf("invalid %s: contains whitespace or control characters", field)
		}
	}
	if isPostgresDB && (strings.Contains(val, "=") || strings.Contains(val, "://")) {
		return fmt.Errorf("invalid %s: must be a database name, not a connection string", field)
	}
	return nil
}

func minimalDumpEnv(extra ...string) []string {
	allow := []string{"SystemRoot", "WINDIR", "PATH", "TEMP", "TMP", "HOME", "USERPROFILE"}
	env := make([]string, 0, len(allow)+len(extra))
	for _, key := range allow {
		if v, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+v)
		}
	}
	return append(env, extra...)
}

func writeSecretTempFile(pattern, content string) (string, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", err
	}
	path := f.Name()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func escapeMySQLOptionValue(s string) (string, error) {
	if strings.ContainsAny(s, "\r\n\x00") {
		return "", fmt.Errorf("password contains invalid control characters")
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`, nil
}

func appendMySQLDumpTLSArgs(args []string, engine, tlsMode string) []string {
	mode := strings.ToLower(strings.TrimSpace(tlsMode))
	isMaria := strings.EqualFold(strings.TrimSpace(engine), "mariadb")
	switch mode {
	case "disable":
		if isMaria {
			return append(args, "--skip-ssl")
		}
		return append(args, "--ssl-mode=DISABLED")
	case "require":
		if isMaria {
			return append(args, "--ssl")
		}
		return append(args, "--ssl-mode=REQUIRED")
	case "verify-ca":
		if isMaria {
			return append(args, "--ssl")
		}
		return append(args, "--ssl-mode=VERIFY_CA")
	case "verify-full":
		if isMaria {
			return append(args, "--ssl-verify-server-cert")
		}
		return append(args, "--ssl-mode=VERIFY_IDENTITY")
	default:
		return args
	}
}

func pgSSLModeEnv(tlsMode string) string {
	switch strings.ToLower(strings.TrimSpace(tlsMode)) {
	case "disable", "require", "verify-ca", "verify-full":
		return "PGSSLMODE=" + strings.ToLower(strings.TrimSpace(tlsMode))
	default:
		return ""
	}
}

func escapePGPassField(s string) (string, error) {
	if strings.ContainsAny(s, "\r\n\x00") {
		return "", fmt.Errorf("pgpass field contains invalid control characters")
	}
	r := strings.NewReplacer(`\`, `\\`, `:`, `\:`)
	return r.Replace(s), nil
}

// DumpDatabase writes a .sql backup using mysqldump or pg_dump (supports SQLite via SnapshotSQLite).
func DumpDatabase(conn store.DBConnection, password, backupDir string, extraBinDirs []string) (BackupInfo, error) {
	return DumpDatabaseWithOptions(conn, password, backupDir, extraBinDirs, DumpOptions{})
}

func startEphemeralSSHTunnel(ctx context.Context, dial DialFunc, sshHostID, remoteAddr string) (string, int, func(), error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", 0, nil, fmt.Errorf("listen ephemeral dump tunnel: %w", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			localConn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go func(lc net.Conn) {
				defer func() { _ = lc.Close() }()
				remoteConn, derr := dial(ctx, sshHostID, "tcp", remoteAddr)
				if derr != nil {
					return
				}
				defer func() { _ = remoteConn.Close() }()
				copyDone := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(remoteConn, lc); copyDone <- struct{}{} }()
				go func() { _, _ = io.Copy(lc, remoteConn); copyDone <- struct{}{} }()
				<-copyDone
			}(localConn)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	cleanup := func() {
		_ = ln.Close()
		<-done
	}
	return "127.0.0.1", addr.Port, cleanup, nil
}

// DumpDatabaseWithOptions writes a .sql (or .sql.gz) backup supporting SSH tunneling and table filters.
func DumpDatabaseWithOptions(conn store.DBConnection, password, backupDir string, extraBinDirs []string, opts DumpOptions) (BackupInfo, error) {
	if strings.EqualFold(conn.Engine, "sqlite") {
		return SnapshotSQLite(conn, backupDir)
	}
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return BackupInfo{}, fmt.Errorf("create backup dir: %w", err)
	}
	tool, err := FindDumpTool(conn.Engine, extraBinDirs)
	if err != nil {
		return BackupInfo{}, err
	}

	safeTables := make([]string, 0, len(opts.Tables))
	for _, t := range opts.Tables {
		clean := strings.TrimSpace(t)
		if clean == "" {
			continue
		}
		if !identRe.MatchString(clean) {
			return BackupInfo{}, fmt.Errorf("invalid table filter %q", t)
		}
		safeTables = append(safeTables, clean)
	}

	safeLabel := sanitizeBackupName(conn.Label)
	stamp := time.Now().Format("20060102-150405")
	ext := ".sql"
	if opts.Gzip {
		ext = ".sql.gz"
	}
	outPath := filepath.Join(backupDir, fmt.Sprintf("%s-%s-%s%s", safeLabel, strings.ToLower(conn.Engine), stamp, ext))

	host := conn.Host
	if host == "" {
		host = "127.0.0.1"
	}
	port := conn.Port
	if port <= 0 {
		if strings.EqualFold(conn.Engine, "postgres") {
			port = 5432
		} else {
			port = 3306
		}
	}
	if err := validateDumpArg("host", host, false); err != nil {
		return BackupInfo{}, err
	}
	if err := validateDumpArg("username", conn.Username, false); err != nil {
		return BackupInfo{}, err
	}
	isPG := strings.EqualFold(conn.Engine, "postgres")
	if err := validateDumpArg("databaseName", conn.DatabaseName, isPG); err != nil {
		return BackupInfo{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	dumpHost := host
	dumpPort := port
	if strings.TrimSpace(conn.SSHHostID) != "" {
		if opts.DialSSH == nil {
			return BackupInfo{}, fmt.Errorf("SSH-tunneled database dump requires an active SSH dialer")
		}
		remoteAddr := net.JoinHostPort(host, strconv.Itoa(port))
		tHost, tPort, closeTunnel, terr := startEphemeralSSHTunnel(ctx, opts.DialSSH, conn.SSHHostID, remoteAddr)
		if terr != nil {
			return BackupInfo{}, terr
		}
		defer closeTunnel()
		dumpHost = tHost
		dumpPort = tPort
	}

	var (
		cmd        *exec.Cmd
		secretFile string
	)
	defer func() {
		if secretFile != "" {
			_ = os.Remove(secretFile)
		}
	}()

	switch strings.ToLower(conn.Engine) {
	case "mysql", "mariadb":
		if conn.DatabaseName == "" {
			return BackupInfo{}, fmt.Errorf("MySQL dump requires an explicit databaseName (refusing implicit --all-databases)")
		}
		var args []string
		if password != "" {
			escaped, err := escapeMySQLOptionValue(password)
			if err != nil {
				return BackupInfo{}, err
			}
			secretFile, err = writeSecretTempFile("dev0-my-*.cnf", "[client]\npassword="+escaped+"\n")
			if err != nil {
				return BackupInfo{}, fmt.Errorf("create MySQL credential file: %w", err)
			}
			args = append(args, "--defaults-extra-file="+secretFile)
		}
		args = append(args,
			"--host="+dumpHost,
			"--port="+strconv.Itoa(dumpPort),
			"--single-transaction",
			"--routines",
			"--triggers",
		)
		if conn.Username != "" {
			args = append(args, "--user="+conn.Username)
		}
		args = appendMySQLDumpTLSArgs(args, conn.Engine, conn.TLSMode)
		args = append(args, "--", conn.DatabaseName)
		args = append(args, safeTables...)
		cmd = exec.CommandContext(ctx, tool, args...)
		winproc.ConfigureHiddenWindow(cmd)
		cmd.Env = minimalDumpEnv()
	case "postgres":
		args := []string{
			"-h", dumpHost,
			"-p", strconv.Itoa(dumpPort),
			"--no-owner",
			"--no-privileges",
		}
		if conn.Username != "" {
			args = append(args, "-U", conn.Username)
		}
		for _, t := range safeTables {
			args = append(args, "-t", t)
		}
		if conn.DatabaseName != "" {
			args = append(args, "--", conn.DatabaseName)
		}
		var extraEnv []string
		if password != "" {
			eHost, err := escapePGPassField(dumpHost)
			if err != nil {
				return BackupInfo{}, err
			}
			eDB := "*"
			if conn.DatabaseName != "" {
				eDB, err = escapePGPassField(conn.DatabaseName)
				if err != nil {
					return BackupInfo{}, err
				}
			}
			eUser := "*"
			if conn.Username != "" {
				eUser, err = escapePGPassField(conn.Username)
				if err != nil {
					return BackupInfo{}, err
				}
			}
			ePass, err := escapePGPassField(password)
			if err != nil {
				return BackupInfo{}, err
			}
			line := fmt.Sprintf("%s:%d:%s:%s:%s\n", eHost, dumpPort, eDB, eUser, ePass)
			secretFile, err = writeSecretTempFile("dev0-pg-*.pgpass", line)
			if err != nil {
				return BackupInfo{}, fmt.Errorf("create Postgres credential file: %w", err)
			}
			extraEnv = append(extraEnv, "PGPASSFILE="+secretFile)
		}
		if sslEnv := pgSSLModeEnv(conn.TLSMode); sslEnv != "" {
			extraEnv = append(extraEnv, sslEnv)
		}
		cmd = exec.CommandContext(ctx, tool, args...)
		winproc.ConfigureHiddenWindow(cmd)
		cmd.Env = minimalDumpEnv(extraEnv...)
	default:
		return BackupInfo{}, fmt.Errorf("unsupported dump engine %q", conn.Engine)
	}

	outFile, err := os.OpenFile(outPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return BackupInfo{}, err
	}
	stderr := &cappedBuffer{limit: 64 << 10}
	var gzWriter *gzip.Writer
	if opts.Gzip {
		gzWriter = gzip.NewWriter(outFile)
		cmd.Stdout = gzWriter
	} else {
		cmd.Stdout = outFile
	}
	cmd.Stderr = stderr
	cmd.WaitDelay = 3 * time.Second
	runErr := cmd.Run()
	var gzCloseErr error
	if gzWriter != nil {
		gzCloseErr = gzWriter.Close()
	}
	closeErr := outFile.Close()
	if runErr != nil {
		_ = os.Remove(outPath)
		errText := stderr.String()
		if password != "" {
			errText = strings.ReplaceAll(errText, password, "[REDACTED]")
		}
		errText = store.Redact(errText)
		return BackupInfo{}, fmt.Errorf("%s failed: %w %s", filepath.Base(tool), runErr, errText)
	}
	if gzCloseErr != nil {
		_ = os.Remove(outPath)
		return BackupInfo{}, fmt.Errorf("finalize gzip dump: %w", gzCloseErr)
	}
	if closeErr != nil {
		_ = os.Remove(outPath)
		return BackupInfo{}, fmt.Errorf("close dump file: %w", closeErr)
	}
	info, err := os.Stat(outPath)
	if err != nil {
		_ = os.Remove(outPath)
		return BackupInfo{}, err
	}
	return BackupInfo{
		Name:      filepath.Base(outPath),
		Path:      outPath,
		Size:      info.Size(),
		CreatedAt: info.ModTime().Format(time.RFC3339),
	}, nil
}

type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	if c.buf.Len() < c.limit {
		rem := c.limit - c.buf.Len()
		if len(p) > rem {
			p = p[:rem]
			c.truncated = true
		}
		_, _ = c.buf.Write(p)
	} else {
		c.truncated = true
	}
	return origLen, nil
}

func (c *cappedBuffer) String() string {
	s := strings.TrimSpace(c.buf.String())
	if c.truncated {
		return s + " ...[stderr truncated]"
	}
	return s
}

func sanitizeBackupName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "database"
	}
	return res
}
