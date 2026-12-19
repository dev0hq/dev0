package services

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/template"
	"time"
)

// ProbeHealth executes a tcp:<port> or http:<url> probe.
func ProbeHealth(probe, bindAddr string, timeout time.Duration) bool {
	if probe == "" {
		return false
	}
	if strings.HasPrefix(probe, "tcp:") {
		port, err := strconv.Atoi(strings.TrimPrefix(probe, "tcp:"))
		if err != nil || port < 1 || port > 65535 {
			return false
		}
		return IsPortOpen(bindAddr, port, timeout)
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
		client := &http.Client{
			Timeout: timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
		return resp.StatusCode < 500
	}
	return false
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
		tpl, err := template.New("arg").Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("parse arg template %q: %w", raw, err)
		}
		var buf bytes.Buffer
		if err := tpl.Execute(&buf, vars); err != nil {
			return nil, fmt.Errorf("render arg template %q: %w", raw, err)
		}
		out = append(out, buf.String())
	}
	return out, nil
}
