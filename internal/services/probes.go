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
	"sync"
	"text/template"
	"time"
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
