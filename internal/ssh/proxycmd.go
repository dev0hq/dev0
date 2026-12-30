package ssh

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	// ProxyTemplateAWSSSM matches allowlisted `aws ssm start-session` commands.
	ProxyTemplateAWSSSM = "aws-ssm"
	// ProxyTemplateCloudflared matches allowlisted `cloudflared access ssh` commands.
	ProxyTemplateCloudflared = "cloudflared"
	// ProxyTemplateSSHStdio matches allowlisted `ssh -W` jump commands.
	ProxyTemplateSSHStdio = "ssh-stdio"

	maxProxyCommandLen = 512
	maxProxyCommandArg = 128
)

var (
	// ErrProxyCommandRejected indicates a ProxyCommand failed allowlist or argument validation.
	ErrProxyCommandRejected = errors.New("proxy command rejected")
	// ErrProxyCommandPinMismatch indicates a ProxyCommand's SHA-256 no longer matches its pinned digest.
	ErrProxyCommandPinMismatch = errors.New("proxy command sha256 pin mismatch")

	ssmTargetRe    = regexp.MustCompile(`^(?:m?i-[0-9a-f]{8,17}|%h)$`)
	ssmRegionRe    = regexp.MustCompile(`^[a-z]{2}(?:-[a-z]+)+-\d+$`)
	ssmProfileRe   = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)
	ssmParamsRe    = regexp.MustCompile(`^portNumber=(?:%p|[1-9][0-9]{0,4})$`)
	proxyHostArgRe = regexp.MustCompile(`^(?:%h|[a-zA-Z0-9][a-zA-Z0-9._-]{0,252}|\[[0-9a-fA-F:]+\])$`)
	proxyUserArgRe = regexp.MustCompile(`^(?:%r|[a-zA-Z0-9][a-zA-Z0-9._-]{0,63})$`)
	proxyHostPort  = regexp.MustCompile(`^(?:%h|[a-zA-Z0-9][a-zA-Z0-9._-]{0,252}|\[[0-9a-fA-F:]+\]):(?:%p|[1-9][0-9]{0,4})$`)
	proxyTargetSSH = regexp.MustCompile(`^(?:(?:[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}@)?[a-zA-Z0-9][a-zA-Z0-9._-]{0,252})$`)
	proxyLogLvlRe  = regexp.MustCompile(`^(?:debug|info|warn|error|fatal)$`)
	proxySafePath  = regexp.MustCompile(`^[a-zA-Z0-9_./~:\\-]+$`)
	sha256HexRe    = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

// ProxyCommandSpec is a validated, allowlisted ProxyCommand parsed into binary + argv + SHA-256 pin.
type ProxyCommandSpec struct {
	Template  string   `json:"template"`
	Command   string   `json:"command"`
	Binary    string   `json:"binary"`
	Args      []string `json:"args"`
	SHA256    string   `json:"sha256"`
	Canonical string   `json:"canonical"`
}

// ProxyCommandConfig holds an allowlisted ProxyCommand and its pinned SHA-256 for a saved host.
type ProxyCommandConfig struct {
	Command string `json:"proxyCommand"`
	SHA256  string `json:"proxyCommandSha256"`
}

// ProxyCommandLookup resolves an optional allowlisted ProxyCommand configuration for hostID.
type ProxyCommandLookup func(hostID string) (ProxyCommandConfig, error)

func hasProxyShellMeta(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f {
			return true
		}
		switch c {
		case ';', '|', '&', '$', '`', '(', ')', '{', '}', '<', '>', '*', '?', '!', '"', '\'':
			return true
		}
	}
	return false
}

// ValidateProxyCommand strictly validates raw against the 3 allowlisted ProxyCommand templates:
//   - `aws ssm start-session --target <instance|%h> --document-name AWS-StartSSHSession --parameters portNumber=%p`
//   - `cloudflared access ssh --hostname <host|%h>`
//   - `ssh -W <host|%h>:<port|%p> <bastion>`
//
// Shell metacharacters, arbitrary binaries, command chaining, and unknown flags are rejected.
func ValidateProxyCommand(raw string) (ProxyCommandSpec, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ProxyCommandSpec{}, fmt.Errorf("%w: empty command", ErrProxyCommandRejected)
	}
	if len(trimmed) > maxProxyCommandLen {
		return ProxyCommandSpec{}, fmt.Errorf("%w: exceeds %d characters", ErrProxyCommandRejected, maxProxyCommandLen)
	}
	if hasProxyShellMeta(trimmed) {
		return ProxyCommandSpec{}, fmt.Errorf("%w: shell metacharacters, quotes, or control characters are forbidden", ErrProxyCommandRejected)
	}

	tokens := strings.Fields(trimmed)
	if len(tokens) < 3 {
		return ProxyCommandSpec{}, fmt.Errorf("%w: incomplete command", ErrProxyCommandRejected)
	}
	for _, tok := range tokens {
		if len(tok) > maxProxyCommandArg {
			return ProxyCommandSpec{}, fmt.Errorf("%w: argument exceeds %d chars", ErrProxyCommandRejected, maxProxyCommandArg)
		}
	}

	bin := strings.ToLower(tokens[0])
	var (
		template string
		err      error
	)
	switch bin {
	case "aws":
		template, err = validateAWSSSMArgs(tokens[1:])
	case "cloudflared":
		template, err = validateCloudflaredArgs(tokens[1:])
	case "ssh":
		template, err = validateSSHStdioArgs(tokens[1:])
	default:
		return ProxyCommandSpec{}, fmt.Errorf("%w: binary %q is not allowlisted (allowed: aws, cloudflared, ssh)", ErrProxyCommandRejected, tokens[0])
	}
	if err != nil {
		return ProxyCommandSpec{}, fmt.Errorf("%w: %w", ErrProxyCommandRejected, err)
	}

	canonical := strings.Join(tokens, " ")
	sum := sha256.Sum256([]byte(canonical))
	return ProxyCommandSpec{
		Template:  template,
		Command:   canonical,
		Binary:    bin,
		Args:      append([]string(nil), tokens[1:]...),
		SHA256:    hex.EncodeToString(sum[:]),
		Canonical: canonical,
	}, nil
}

func validateAWSSSMArgs(args []string) (string, error) {
	if len(args) < 4 || args[0] != "ssm" || args[1] != "start-session" {
		return "", errors.New("expected `aws ssm start-session ...`")
	}
	hasTarget := false
	hasDoc := false
	for i := 2; i < len(args); i++ {
		flag := args[i]
		if i+1 >= len(args) {
			return "", fmt.Errorf("flag %q missing value", flag)
		}
		val := args[i+1]
		i++
		switch flag {
		case "--target":
			if !ssmTargetRe.MatchString(val) {
				return "", fmt.Errorf("invalid --target %q", val)
			}
			hasTarget = true
		case "--document-name":
			if val != "AWS-StartSSHSession" {
				return "", fmt.Errorf("disallowed --document-name %q (must be AWS-StartSSHSession)", val)
			}
			hasDoc = true
		case "--parameters":
			if !ssmParamsRe.MatchString(val) {
				return "", fmt.Errorf("disallowed --parameters %q (must be portNumber=%%p or portNumber=<port>)", val)
			}
			if !strings.HasSuffix(val, "%p") {
				p, err := strconv.Atoi(strings.TrimPrefix(val, "portNumber="))
				if err != nil || p < 1 || p > 65535 {
					return "", fmt.Errorf("invalid portNumber in %q", val)
				}
			}
		case "--region":
			if !ssmRegionRe.MatchString(val) {
				return "", fmt.Errorf("invalid --region %q", val)
			}
		case "--profile":
			if !ssmProfileRe.MatchString(val) {
				return "", fmt.Errorf("invalid --profile %q", val)
			}
		default:
			return "", fmt.Errorf("disallowed aws ssm flag %q", flag)
		}
	}
	if !hasTarget {
		return "", errors.New("aws ssm start-session requires --target")
	}
	if !hasDoc {
		return "", errors.New("aws ssm start-session requires --document-name AWS-StartSSHSession")
	}
	return ProxyTemplateAWSSSM, nil
}

func validateCloudflaredArgs(args []string) (string, error) {
	if len(args) < 4 || args[0] != "access" || args[1] != "ssh" {
		return "", errors.New("expected `cloudflared access ssh ...`")
	}
	hasHost := false
	for i := 2; i < len(args); i++ {
		flag := args[i]
		if i+1 >= len(args) {
			return "", fmt.Errorf("flag %q missing value", flag)
		}
		val := args[i+1]
		i++
		switch flag {
		case "--hostname":
			if !proxyHostArgRe.MatchString(val) {
				return "", fmt.Errorf("invalid --hostname %q", val)
			}
			hasHost = true
		case "--destination":
			if !proxyHostPort.MatchString(val) {
				return "", fmt.Errorf("invalid --destination %q", val)
			}
		case "--log-level":
			if !proxyLogLvlRe.MatchString(strings.ToLower(val)) {
				return "", fmt.Errorf("invalid --log-level %q", val)
			}
		default:
			return "", fmt.Errorf("disallowed cloudflared flag %q", flag)
		}
	}
	if !hasHost {
		return "", errors.New("cloudflared access ssh requires --hostname")
	}
	return ProxyTemplateCloudflared, nil
}

func validateSSHStdioArgs(args []string) (string, error) {
	hasW := false
	targetCount := 0
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if !strings.HasPrefix(tok, "-") {
			if !proxyTargetSSH.MatchString(tok) {
				return "", fmt.Errorf("invalid ssh bastion target %q", tok)
			}
			targetCount++
			if targetCount > 1 {
				return "", errors.New("ssh -W accepts exactly one bastion target")
			}
			continue
		}
		if i+1 >= len(args) {
			return "", fmt.Errorf("flag %q missing value", tok)
		}
		val := args[i+1]
		i++
		switch tok {
		case "-W":
			if !proxyHostPort.MatchString(val) {
				return "", fmt.Errorf("invalid -W destination %q (expected host:port or %%h:%%p)", val)
			}
			if !strings.HasSuffix(val, ":%p") {
				idx := strings.LastIndexByte(val, ':')
				p, err := strconv.Atoi(val[idx+1:])
				if err != nil || p < 1 || p > 65535 {
					return "", fmt.Errorf("invalid -W port in %q", val)
				}
			}
			hasW = true
		case "-p":
			p, err := strconv.Atoi(val)
			if err != nil || p < 1 || p > 65535 {
				return "", fmt.Errorf("invalid -p port %q", val)
			}
		case "-l":
			if !proxyUserArgRe.MatchString(val) {
				return "", fmt.Errorf("invalid -l user %q", val)
			}
		case "-i":
			if !proxySafePath.MatchString(val) || strings.Contains(val, "..") {
				return "", fmt.Errorf("invalid -i identity path %q", val)
			}
		case "-J":
			if !proxyTargetSSH.MatchString(val) {
				return "", fmt.Errorf("invalid -J jump target %q", val)
			}
		default:
			return "", fmt.Errorf("disallowed ssh flag %q (only -W, -p, -l, -i, -J are allowed)", tok)
		}
	}
	if !hasW {
		return "", errors.New("ssh proxy command requires -W <host:port>")
	}
	if targetCount != 1 {
		return "", errors.New("ssh -W proxy command requires one bastion host")
	}
	return ProxyTemplateSSHStdio, nil
}

// VerifyPinnedProxyCommand validates raw and checks its canonical SHA-256 against expectedSHA256 in constant time.
// Fails closed if expectedSHA256 is empty, malformed, or does not match.
func VerifyPinnedProxyCommand(raw, expectedSHA256 string) (ProxyCommandSpec, error) {
	spec, err := ValidateProxyCommand(raw)
	if err != nil {
		return ProxyCommandSpec{}, err
	}
	want := strings.ToLower(strings.TrimSpace(expectedSHA256))
	if !sha256HexRe.MatchString(want) {
		return ProxyCommandSpec{}, fmt.Errorf("%w: missing or invalid pinned sha256", ErrProxyCommandPinMismatch)
	}
	if subtle.ConstantTimeCompare([]byte(spec.SHA256), []byte(want)) != 1 {
		return ProxyCommandSpec{}, fmt.Errorf("%w: expected %s, got %s", ErrProxyCommandPinMismatch, want, spec.SHA256)
	}
	return spec, nil
}

// ExpandProxyCommand safely expands %h, %p, and %r placeholders in a validated ProxyCommandSpec.
func ExpandProxyCommand(spec ProxyCommandSpec, host string, port int, user string) (string, []string, error) {
	cleanHost := strings.TrimSpace(host)
	if cleanHost == "" || strings.HasPrefix(cleanHost, "-") || !proxyHostArgRe.MatchString(cleanHost) {
		return "", nil, fmt.Errorf("%w: unsafe host %q for placeholder expansion", ErrProxyCommandRejected, host)
	}
	if port < 1 || port > 65535 {
		return "", nil, fmt.Errorf("%w: invalid port %d", ErrProxyCommandRejected, port)
	}
	cleanUser := strings.TrimSpace(user)
	if cleanUser != "" && (strings.HasPrefix(cleanUser, "-") || !proxyUserArgRe.MatchString(cleanUser)) {
		return "", nil, fmt.Errorf("%w: unsafe user %q for placeholder expansion", ErrProxyCommandRejected, user)
	}
	portStr := strconv.Itoa(port)
	expanded := make([]string, len(spec.Args))
	for i, arg := range spec.Args {
		a := strings.ReplaceAll(arg, "%h", cleanHost)
		a = strings.ReplaceAll(a, "%p", portStr)
		if strings.Contains(a, "%r") {
			if cleanUser == "" {
				return "", nil, fmt.Errorf("%w: missing user for %%r placeholder expansion", ErrProxyCommandRejected)
			}
			a = strings.ReplaceAll(a, "%r", cleanUser)
		}
		if hasProxyShellMeta(a) {
			return "", nil, fmt.Errorf("%w: expanded argument contains forbidden characters", ErrProxyCommandRejected)
		}
		expanded[i] = a
	}
	return spec.Binary, expanded, nil
}

// DialProxyCommand validates and verifies pinnedSHA256, expands placeholders, and spawns the
// allowlisted binary directly (never via a shell), returning its stdin/stdout as a net.Conn.
func DialProxyCommand(ctx context.Context, raw, pinnedSHA256, host string, port int, user string) (net.Conn, error) {
	spec, err := VerifyPinnedProxyCommand(raw, pinnedSHA256)
	if err != nil {
		return nil, err
	}
	bin, args, err := ExpandProxyCommand(spec, host, port, user)
	if err != nil {
		return nil, err
	}
	return startProxyCommandConn(ctx, bin, args, net.JoinHostPort(host, strconv.Itoa(port)))
}

func startProxyCommandConn(ctx context.Context, bin string, args []string, remoteAddr string) (net.Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = 2 * time.Second
	winproc.ConfigureHiddenProcessGroup(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("proxy command stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("proxy command stdout pipe: %w", err)
	}
	jobObj, _ := winproc.NewJobObject()
	if err := cmd.Start(); err != nil {
		if jobObj != nil {
			_ = jobObj.Close()
		}
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("start proxy command %q: %w", bin, err)
	}
	if jobObj != nil {
		_ = jobObj.Assign(cmd)
	}
	return &proxyCmdConn{
		cmd:        cmd,
		jobObj:     jobObj,
		stdin:      stdin,
		stdout:     stdout,
		remoteAddr: proxyAddr(remoteAddr),
	}, nil
}

type proxyAddr string

func (a proxyAddr) Network() string { return "proxycmd" }
func (a proxyAddr) String() string  { return string(a) }

type proxyCmdConn struct {
	cmd        *exec.Cmd
	jobObj     *winproc.JobObject
	stdin      io.WriteCloser
	stdout     io.ReadCloser
	remoteAddr net.Addr
	closeOnce  sync.Once
}

func (c *proxyCmdConn) Read(p []byte) (int, error)  { return c.stdout.Read(p) }
func (c *proxyCmdConn) Write(p []byte) (int, error) { return c.stdin.Write(p) }
func (c *proxyCmdConn) LocalAddr() net.Addr         { return proxyAddr("local") }
func (c *proxyCmdConn) RemoteAddr() net.Addr        { return c.remoteAddr }
func (c *proxyCmdConn) SetDeadline(_ time.Time) error {
	return nil
}
func (c *proxyCmdConn) SetReadDeadline(_ time.Time) error  { return nil }
func (c *proxyCmdConn) SetWriteDeadline(_ time.Time) error { return nil }

func (c *proxyCmdConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		_ = c.stdin.Close()
		_ = c.stdout.Close()
		if c.jobObj != nil {
			_ = c.jobObj.Close()
		}
		if c.cmd != nil && c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
			err = c.cmd.Wait()
		}
	})
	return err
}
