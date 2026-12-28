package redisx

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/redis/go-redis/v9"
)

const (
	// MonitorAutoStopTTL caps a single live Redis MONITOR stream to prevent forgotten prod load.
	MonitorAutoStopTTL  = 5 * time.Minute
	maxMonitorLineBytes = 2048
	monitorChannelCap   = 256
)

type monitorSession struct {
	cancel context.CancelFunc
	done   chan struct{}
}

type monitorKey struct {
	client *Client
	connID string
}

var (
	pkgMonitorMu sync.Mutex
	pkgMonitors  = make(map[monitorKey]*monitorSession)
)

func sanitizeRedisCommandLine(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return ""
	}
	if args, err := TokenizeCommand(trimmed); err == nil && len(args) > 0 {
		redacted := redactRedisArgs(args)
		for i, a := range redacted {
			if strings.ContainsAny(a, " \t\r\n\"'") {
				redacted[i] = fmt.Sprintf("%q", a)
			}
		}
		trimmed = strings.Join(redacted, " ")
	}
	return store.Redact(trimmed)
}

// SanitizeMonitorLine redacts credentials and secrets from a raw Redis MONITOR line and bounds its length.
func SanitizeMonitorLine(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return ""
	}
	if bracketEnd := strings.Index(trimmed, "] "); bracketEnd >= 0 {
		prefix := trimmed[:bracketEnd+2]
		if args, err := TokenizeCommand(trimmed[bracketEnd+2:]); err == nil && len(args) > 0 {
			rebuilt := redactRedisArgs(args)
			for i, a := range rebuilt {
				rebuilt[i] = fmt.Sprintf("%q", a)
			}
			trimmed = prefix + strings.Join(rebuilt, " ")
		}
	}
	out := store.Redact(trimmed)
	if len(out) > maxMonitorLineBytes {
		return out[:maxMonitorLineBytes] + " ...[truncated]"
	}
	return out
}

func isSensitiveRedisKey(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	for _, kw := range []string{"password", "passwd", "requirepass", "masterauth", "pwd", "secret", "token", "api_key", "apikey", "auth", "credential", "cookie"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return low == "pass" || strings.HasSuffix(low, "_pass") || strings.HasSuffix(low, "-pass") || strings.HasPrefix(low, "pass_") || strings.HasPrefix(low, "pass-")
}

// RedactCommandArgs returns a copy of args with sensitive Redis credentials and values scrubbed.
func RedactCommandArgs(args []string) []string {
	if len(args) == 0 {
		return nil
	}
	out := redactRedisArgs(args)
	for i, a := range out {
		if a != "[REDACTED]" {
			out[i] = store.Redact(a)
		}
	}
	return out
}

func redactRedisArgs(args []string) []string {
	if len(args) == 0 {
		return nil
	}
	out := append([]string(nil), args...)
	switch strings.ToUpper(out[0]) {
	case "AUTH":
		for i := 1; i < len(out); i++ {
			out[i] = "[REDACTED]"
		}
	case "HELLO":
		for i := 1; i < len(out); i++ {
			if strings.EqualFold(out[i], "AUTH") {
				for j := i + 1; j < len(out) && j <= i+2; j++ {
					out[j] = "[REDACTED]"
				}
				break
			}
		}
	case "ACL":
		if len(out) >= 3 && strings.EqualFold(out[1], "SETUSER") {
			for i := 3; i < len(out); i++ {
				if len(out[i]) == 0 {
					continue
				}
				switch out[i][0] {
				case '>', '<', '#', '!':
					out[i] = "[REDACTED]"
				}
			}
		}
	case "MIGRATE":
		for i := 1; i < len(out); i++ {
			if strings.EqualFold(out[i], "KEYS") {
				break
			}
			if strings.EqualFold(out[i], "AUTH") && i+1 < len(out) {
				out[i+1] = "[REDACTED]"
				i++
			} else if strings.EqualFold(out[i], "AUTH2") {
				for j := i + 1; j < len(out) && j <= i+2; j++ {
					out[j] = "[REDACTED]"
				}
				i += 2
			}
		}
	case "CONFIG":
		if len(out) >= 4 && strings.EqualFold(out[1], "SET") {
			for i := 2; i+1 < len(out); i += 2 {
				if isSensitiveRedisKey(out[i]) {
					out[i+1] = "[REDACTED]"
				}
			}
		}
	case "SET", "SETNX", "GETSET", "APPEND":
		if len(out) >= 3 && isSensitiveRedisKey(out[1]) {
			out[2] = "[REDACTED]"
		}
	case "MSET", "MSETNX":
		for i := 1; i+1 < len(out); i += 2 {
			if isSensitiveRedisKey(out[i]) {
				out[i+1] = "[REDACTED]"
			}
		}
	case "SETEX", "PSETEX":
		if len(out) >= 4 && isSensitiveRedisKey(out[1]) {
			out[3] = "[REDACTED]"
		}
	case "HSET", "HMSET", "HSETNX":
		for i := 2; i+1 < len(out); i += 2 {
			if isSensitiveRedisKey(out[1]) || isSensitiveRedisKey(out[i]) {
				out[i+1] = "[REDACTED]"
			}
		}
	case "XADD":
		if len(out) >= 4 && isSensitiveRedisKey(out[1]) {
			for i := 3; i+1 < len(out); i += 2 {
				out[i+1] = "[REDACTED]"
			}
		} else {
			for i := 3; i+1 < len(out); i += 2 {
				if isSensitiveRedisKey(out[i]) {
					out[i+1] = "[REDACTED]"
				}
			}
		}
	case "JSON.SET":
		if len(out) >= 4 && (isSensitiveRedisKey(out[1]) || isSensitiveRedisKey(out[2])) {
			out[3] = "[REDACTED]"
		}
	case "LPUSH", "RPUSH", "SADD", "PUBLISH":
		if len(out) >= 3 && isSensitiveRedisKey(out[1]) {
			for i := 2; i < len(out); i++ {
				out[i] = "[REDACTED]"
			}
		}
	case "ZADD":
		if len(out) >= 4 && isSensitiveRedisKey(out[1]) {
			for i := 3; i < len(out); i += 2 {
				out[i] = "[REDACTED]"
			}
		}
	}
	return out
}

// StartMonitor starts a bounded, redacted Redis MONITOR stream for connID on a dedicated unpooled connection.
// At most one monitor may be active per connID, and streams auto-stop after 5 minutes.
func (c *Client) StartMonitor(ctx context.Context, connID string, conn store.DBConnection, password string, onLine func(string)) error {
	id := strings.TrimSpace(connID)
	if id == "" {
		return fmt.Errorf("redis connection id required")
	}
	if normalizeRedisMode(conn.Mode) == "cluster" {
		return fmt.Errorf("MONITOR is not supported in Redis Cluster mode")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	key := monitorKey{client: c, connID: id}
	pkgMonitorMu.Lock()
	if _, exists := pkgMonitors[key]; exists {
		pkgMonitorMu.Unlock()
		return fmt.Errorf("monitor already active for connection %q", id)
	}
	monCtx, cancel := context.WithTimeout(ctx, MonitorAutoStopTTL)
	sess := &monitorSession{cancel: cancel, done: make(chan struct{})}
	pkgMonitors[key] = sess
	pkgMonitorMu.Unlock()

	cleanupKey := func() {
		pkgMonitorMu.Lock()
		if cur, ok := pkgMonitors[key]; ok && cur == sess {
			delete(pkgMonitors, key)
		}
		pkgMonitorMu.Unlock()
	}

	opts, mode, err := buildUniversalOptions(conn, password, c.dial)
	if err != nil {
		cancel()
		cleanupKey()
		close(sess.done)
		return fmt.Errorf("%s", store.Redact(err.Error()))
	}
	if mode == "cluster" {
		cancel()
		cleanupKey()
		close(sess.done)
		return fmt.Errorf("MONITOR is not supported in Redis Cluster mode")
	}
	// Disable read timeout so idle MONITOR streams do not disconnect after 6 seconds.
	opts.ReadTimeout = -1
	opts.PoolSize = 1
	rc := redis.NewUniversalClient(opts)
	single, ok := rc.(*redis.Client)
	if !ok {
		_ = rc.Close()
		cancel()
		cleanupKey()
		close(sess.done)
		return fmt.Errorf("MONITOR requires a standalone or sentinel Redis client")
	}

	ch := make(chan string, monitorChannelCap)
	cmd := single.Monitor(monCtx, ch)
	cmd.Start()

	go func() {
		defer func() {
			cmd.Stop()
			_ = single.Close()
			cancel()
			cleanupKey()
			close(sess.done)
		}()
		for {
			select {
			case <-monCtx.Done():
				return
			case raw, ok := <-ch:
				if !ok {
					return
				}
				if safe := SanitizeMonitorLine(raw); safe != "" && onLine != nil {
					onLine(safe)
				}
			}
		}
	}()
	return nil
}

// StopMonitor cancels any active Redis MONITOR stream for connID and waits for shutdown.
func (c *Client) StopMonitor(connID string) bool {
	key := monitorKey{client: c, connID: strings.TrimSpace(connID)}
	pkgMonitorMu.Lock()
	sess, exists := pkgMonitors[key]
	if exists {
		delete(pkgMonitors, key)
	}
	pkgMonitorMu.Unlock()
	if !exists {
		return false
	}
	sess.cancel()
	select {
	case <-sess.done:
	case <-time.After(3 * time.Second):
	}
	return true
}

// StopAllMonitors stops every active Redis MONITOR stream opened by this Client.
func (c *Client) StopAllMonitors() {
	var sessions []*monitorSession
	pkgMonitorMu.Lock()
	for k, s := range pkgMonitors {
		if k.client == c {
			sessions = append(sessions, s)
			delete(pkgMonitors, k)
		}
	}
	pkgMonitorMu.Unlock()
	for _, s := range sessions {
		s.cancel()
	}
	for _, s := range sessions {
		select {
		case <-s.done:
		case <-time.After(3 * time.Second):
		}
	}
}
