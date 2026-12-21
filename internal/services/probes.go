package services

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"text/template"
	"time"

	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	maxProbeClientProfiles = 16
	maxArgTemplateCache    = 256
)

var (
	probeTransport = http.DefaultTransport.(*http.Transport).Clone()

	probeClientsMu sync.RWMutex
	probeClients   = make(map[time.Duration]*http.Client)

	argTemplatesMu sync.RWMutex
	argTemplates   = make(map[string]*template.Template)

	// allowedProbeCmds strictly limits cmd: health probes to safe, non-shell diagnostic binaries.
	allowedProbeCmds = map[string]bool{
		"redis-cli":   true,
		"mysqladmin":  true,
		"pg_isready":  true,
		"php":         true,
		"php-cgi":     true,
		"nginx":       true,
		"caddy":       true,
		"httpd":       true,
		"mailpit":     true,
		"meilisearch": true,
		"minio":       true,
		"mc":          true,
		"mongosh":     true,
		"psql":        true,
		"curl":        true,
	}

	probeCmdRunner = runProbeCommand
)

func noRedirectProbe(_ *http.Request, _ []*http.Request) error {
	return http.ErrUseLastResponse
}

func probeHTTPClient(timeout time.Duration) *http.Client {
	probeClientsMu.RLock()
	if c, ok := probeClients[timeout]; ok {
		probeClientsMu.RUnlock()
		return c
	}
	probeClientsMu.RUnlock()

	c := &http.Client{
		Timeout:       timeout,
		Transport:     probeTransport,
		CheckRedirect: noRedirectProbe,
	}
	probeClientsMu.Lock()
	if existing, ok := probeClients[timeout]; ok {
		probeClientsMu.Unlock()
		return existing
	}
	if len(probeClients) < maxProbeClientProfiles {
		probeClients[timeout] = c
	}
	probeClientsMu.Unlock()
	return c
}

func compiledArgTemplate(raw string) (*template.Template, error) {
	argTemplatesMu.RLock()
	if tpl, ok := argTemplates[raw]; ok {
		argTemplatesMu.RUnlock()
		return tpl, nil
	}
	argTemplatesMu.RUnlock()

	tpl, err := template.New("arg").Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("parse arg template %q: %w", raw, err)
	}
	argTemplatesMu.Lock()
	if len(argTemplates) >= maxArgTemplateCache {
		clear(argTemplates)
	}
	argTemplates[raw] = tpl
	argTemplatesMu.Unlock()
	return tpl, nil
}

// ProbeHealth executes a tcp:<port>, http:<url>, or allowlisted cmd:<bin args...> probe.
func ProbeHealth(probe, bindAddr string, timeout time.Duration) bool {
	ok, _ := ProbeHealthWithLatency(probe, bindAddr, timeout)
	return ok
}

// ProbeHealthWithLatency executes a tcp:<port>, http:<url>, or allowlisted cmd:<bin args...> probe
// and returns whether the probe succeeded along with elapsed duration in milliseconds.
func ProbeHealthWithLatency(probe, bindAddr string, timeout time.Duration) (bool, int64) {
	if probe == "" {
		return false, 0
	}
	start := time.Now()
	ok := executeProbe(probe, bindAddr, timeout)
	return ok, time.Since(start).Milliseconds()
}

func executeProbe(probe, bindAddr string, timeout time.Duration) bool {
	if strings.HasPrefix(probe, "tcp:") {
		port, err := strconv.Atoi(strings.TrimPrefix(probe, "tcp:"))
		if err != nil || port < 1 || port > 65535 {
			return false
		}
		return IsPortOpen(bindAddr, port, timeout)
	}
	if strings.HasPrefix(probe, "cmd:") {
		return runAllowlistedCmdProbe(strings.TrimPrefix(probe, "cmd:"), timeout)
	}
	target := strings.TrimPrefix(probe, "http:")
	if strings.HasPrefix(strings.ToLower(target), "http://") || strings.HasPrefix(strings.ToLower(target), "https://") {
		u, err := url.Parse(target)
		if err != nil || u.User != nil {
			return false
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" {
			return false
		}
		host := strings.ToLower(u.Hostname())
		if host != "127.0.0.1" && host != "::1" && host != "localhost" {
			return false
		}
		if timeout <= 0 {
			timeout = 2 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return false
		}
		resp, err := probeHTTPClient(timeout).Do(req)
		if err != nil {
			return false
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
		return resp.StatusCode < 500
	}
	return false
}

// ValidateProbeCommand validates a cmd: probe payload against shell metacharacters and the binary allowlist.
func ValidateProbeCommand(raw string) (string, []string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil, errors.New("empty cmd probe")
	}
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c < 0x20 || c == 0x7f {
			return "", nil, errors.New("cmd probe contains control characters")
		}
	}
	if strings.ContainsAny(trimmed, ";|&`$><()\r\n") {
		return "", nil, errors.New("cmd probe contains disallowed shell metacharacters")
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return "", nil, errors.New("empty cmd probe")
	}
	bin := fields[0]
	if strings.Contains(bin, "..") {
		return "", nil, errors.New("cmd probe binary path cannot contain traversal")
	}
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(bin)), ".exe")
	if !allowedProbeCmds[base] {
		return "", nil, fmt.Errorf("cmd probe binary %q is not allowlisted", base)
	}
	return bin, fields[1:], nil
}

func runAllowlistedCmdProbe(raw string, timeout time.Duration) bool {
	bin, args, err := ValidateProbeCommand(raw)
	if err != nil {
		return false
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	if timeout > 5*time.Second {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return probeCmdRunner(ctx, bin, args) == nil
}

func runProbeCommand(ctx context.Context, bin string, args []string) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	winproc.ConfigureHiddenWindow(cmd)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run()
}

// IsPortOpen checks whether host:port currently accepts TCP connections.
func IsPortOpen(host string, port int, timeout time.Duration) bool {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// RenderArgs evaluates Go text/template placeholders inside ArgsTemplate safely.
func RenderArgs(tmplArgs []string, vars map[string]string) ([]string, error) {
	out := make([]string, 0, len(tmplArgs))
	for _, raw := range tmplArgs {
		if !strings.Contains(raw, "{{") {
			out = append(out, raw)
			continue
		}
		tpl, err := compiledArgTemplate(raw)
		if err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		if err := tpl.Execute(&buf, vars); err != nil {
			return nil, fmt.Errorf("render arg template %q: %w", raw, err)
		}
		out = append(out, buf.String())
	}
	return out, nil
}
