package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/store"
)

const (
	streamEventQueueCap = 256
	maxRESPLineBytes    = 64 << 10
	maxRESPBulkBytes    = 128 << 10
	maxRESPArrayItems   = 4096
	redisPoolIdleTTL    = 2 * time.Minute
	maxDev0dRedisPools  = 16
	monitorAutoStopTTL  = 5 * time.Minute
)

var (
	dpSafeBlockedRedis = map[string]bool{
		"EVAL": true, "EVALSHA": true, "FUNCTION": true, "FCALL": true, "SCRIPT": true,
		"MODULE": true, "CONFIG": true, "SLAVEOF": true, "REPLICAOF": true, "ACL": true,
		"SWAPDB": true, "RESTORE": true, "MIGRATE": true, "SAVE": true, "BGSAVE": true,
		"BGREWRITEAOF": true, "CLIENT": true, "CLUSTER": true, "FAILOVER": true, "MONITOR": true,
		"KEYS": true, "DEBUG": true, "SHUTDOWN": true, "FLUSHDB": true, "FLUSHALL": true,
		"MULTI": true, "SELECT": true, "SUBSCRIBE": true, "PSUBSCRIBE": true, "SSUBSCRIBE": true,
		"PSYNC": true, "SYNC": true, "RESTORE-ASKING": true,
	}
	dpROAllowedRedis = map[string]bool{
		"GET": true, "MGET": true, "EXISTS": true, "TYPE": true, "TTL": true, "PTTL": true,
		"STRLEN": true, "GETRANGE": true, "SUBSTR": true, "HGET": true, "HMGET": true,
		"HGETALL": true, "HKEYS": true, "HVALS": true, "HLEN": true, "HEXISTS": true, "HSTRLEN": true,
		"LLEN": true, "LRANGE": true, "LINDEX": true, "SCARD": true, "SMEMBERS": true,
		"SISMEMBER": true, "SMISMEMBER": true, "ZCARD": true, "ZRANGE": true, "ZREVRANGE": true,
		"ZRANGEBYSCORE": true, "ZSCORE": true, "ZCOUNT": true, "ZRANK": true, "ZREVRANK": true,
		"SCAN": true, "HSCAN": true, "SSCAN": true, "ZSCAN": true, "DBSIZE": true, "INFO": true,
		"PING": true, "TIME": true, "OBJECT": true, "ECHO": true, "COMMAND": true, "PFCOUNT": true,
		"XLEN": true, "XRANGE": true, "XREVRANGE": true, "XINFO": true, "XPENDING": true,
		"XREAD": true, "BITCOUNT": true, "BITPOS": true, "GETBIT": true, "MEMORY": true,
		"SLOWLOG": true, "LATENCY": true, "RANDOMKEY": true,
	}
)

type respDialFunc func(ctx context.Context, sshHostID, network, addr string) (net.Conn, error)

type respReplyError struct {
	msg string
}

func (e *respReplyError) Error() string { return e.msg }

type pooledRESPConn struct {
	cfgHash  string
	mu       sync.Mutex
	conn     net.Conn
	r        *bufio.Reader
	lastUsed atomic.Int64 // UnixNano
}

func (p *pooledRESPConn) closeLocked() {
	if p.conn != nil {
		_ = p.conn.Close()
		p.conn, p.r = nil, nil
	}
}

func tokenizeRESPCommand(line string) ([]string, error) {
	var args []string
	var cur strings.Builder
	var quote byte
	inTok := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if quote != 0 {
			if ch == '\\' && quote == '"' && i+1 < len(line) {
				i++
				cur.WriteByte(line[i])
			} else if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			if inTok {
				args, inTok = append(args, cur.String()), false
				cur.Reset()
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			quote, inTok = ch, true
			continue
		}
		cur.WriteByte(ch)
		inTok = true
	}
	if quote != 0 {
		return nil, errors.New("unterminated quoted argument")
	}
	if inTok {
		args = append(args, cur.String())
	}
	return args, nil
}

func validateRedisCmd(args []string, readOnly, safeMode bool) error {
	if len(args) == 0 {
		return errors.New("command is empty")
	}
	op := strings.ToUpper(args[0])
	if safeMode && dpSafeBlockedRedis[op] {
		return fmt.Errorf("blocked by Safe Mode: %s is disabled (use SCAN instead of KEYS)", op)
	}
	if !readOnly {
		return nil
	}
	if !dpROAllowedRedis[op] {
		return fmt.Errorf("blocked by read-only lock: %s is not in the read-only command allowlist", op)
	}
	if len(args) > 1 {
		sub := strings.ToUpper(args[1])
		if (op == "SLOWLOG" && sub != "GET" && sub != "LEN") ||
			(op == "MEMORY" && sub != "USAGE" && sub != "STATS" && sub != "DOCTOR" && sub != "HELP") ||
			(op == "LATENCY" && sub != "LATEST" && sub != "HISTORY" && sub != "GRAPH" && sub != "DOCTOR" && sub != "HELP") {
			return fmt.Errorf("blocked by read-only lock: %s %s is not permitted", op, sub)
		}
	}
	return nil
}

func writeRESPCommand(w io.Writer, args []string) error {
	var sb strings.Builder
	fmt.Fprintf(&sb, "*%d\r\n", len(args))
	for _, a := range args {
		fmt.Fprintf(&sb, "$%d\r\n%s\r\n", len(a), a)
	}
	_, err := io.WriteString(w, sb.String())
	return err
}

func readRESPLine(r *bufio.Reader, maxBytes int) (string, error) {
	var buf []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(buf)+len(frag) > maxBytes {
			return "", errors.New("RESP line exceeds maximum length")
		}
		if err == nil {
			if len(buf) == 0 {
				return string(frag), nil
			}
			buf = append(buf, frag...)
			return string(buf), nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			buf = append(buf, frag...)
			continue
		}
		return "", err
	}
}

func readRESPValue(r *bufio.Reader, depth int) (any, error) {
	if depth > 8 {
		return nil, errors.New("RESP nesting limit exceeded")
	}
	line, err := readRESPLine(r, maxRESPLineBytes)
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return nil, errors.New("empty RESP reply")
	}
	body := line[1:]
	switch line[0] {
	case '+':
		return body, nil
	case '-':
		if depth == 0 {
			return nil, &respReplyError{msg: body}
		}
		return nil, errors.New(body)
	case ':':
		return strconv.ParseInt(body, 10, 64)
	case '$':
		n, err := strconv.Atoi(body)
		if err != nil || n < -1 || n > maxRESPBulkBytes {
			return nil, errors.New("invalid or oversized RESP bulk string")
		}
		if n == -1 {
			return nil, nil
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		return string(buf[:n]), nil
	case '*':
		n, err := strconv.Atoi(body)
		if err != nil || n < -1 || n > maxRESPArrayItems {
			return nil, errors.New("invalid or oversized RESP array")
		}
		if n == -1 {
			return nil, nil
		}
		out := make([]any, n)
		for i := range n {
			if out[i], err = readRESPValue(r, depth+1); err != nil {
				return nil, err
			}
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unexpected RESP type byte %q", line[0])
	}
}

func respRoundTrip(c net.Conn, r *bufio.Reader, args []string, pw string) error {
	if err := writeRESPCommand(c, args); err != nil {
		return scrubDPErr(err, pw)
	}
	_, err := readRESPValue(r, 0)
	return scrubDPErr(err, pw)
}

func hashRESPConfig(conn store.DBConnection, password string) string {
	h := sha256.New()
	for _, f := range []string{conn.Host, strconv.Itoa(conn.Port), conn.Username, conn.DatabaseName, conn.SSHHostID, conn.TLSMode, password} {
		fmt.Fprintf(h, "%d:%s|", len(f), f)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (e *dev0DataPlaneExecutor) openRESPConn(ctx context.Context, conn store.DBConnection, password string) (net.Conn, *bufio.Reader, error) {
	if strings.EqualFold(strings.TrimSpace(conn.Mode), "cluster") {
		return nil, nil, errors.New("redis cluster mode is not supported in dev0d lightweight RESP2 pool")
	}
	host := strings.TrimSpace(conn.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	port := conn.Port
	if port <= 0 {
		port = 6379
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	var (
		c   net.Conn
		err error
	)
	if conn.SSHHostID != "" && e.dial != nil {
		c, err = e.dial(dCtx, conn.SSHHostID, "tcp", addr)
	} else {
		var nd net.Dialer
		c, err = nd.DialContext(dCtx, "tcp", addr)
	}
	if err != nil {
		return nil, nil, scrubDPErr(err, password)
	}
	mode := strings.ToLower(strings.TrimSpace(conn.TLSMode))
	isLoop := host == "127.0.0.1" || host == "::1" || strings.EqualFold(host, "localhost")
	if mode != "disable" && (mode != "" || (conn.SSHHostID == "" && !isLoop)) {
		tc := tls.Client(c, &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, InsecureSkipVerify: mode == "require" || mode == "skip-verify"}) // #nosec G402 -- opt-in user TLSMode
		if err := tc.HandshakeContext(dCtx); err != nil {
			_ = c.Close()
			return nil, nil, scrubDPErr(err, password)
		}
		c = tc
	}
	_ = c.SetDeadline(time.Now().Add(6 * time.Second))
	r := bufio.NewReader(c)
	if password != "" {
		cmd := []string{"AUTH", password}
		if u := strings.TrimSpace(conn.Username); u != "" {
			cmd = []string{"AUTH", u, password}
		}
		if err := respRoundTrip(c, r, cmd, password); err != nil {
			_ = c.Close()
			return nil, nil, err
		}
	}
	if idx := strings.TrimSpace(conn.DatabaseName); idx != "" && idx != "0" {
		if n, nErr := strconv.Atoi(idx); nErr != nil || n < 0 {
			_ = c.Close()
			return nil, nil, fmt.Errorf("invalid redis database index %q", conn.DatabaseName)
		}
		if err := respRoundTrip(c, r, []string{"SELECT", idx}, password); err != nil {
			_ = c.Close()
			return nil, nil, err
		}
	}
	_ = c.SetDeadline(time.Time{})
	return c, r, nil
}

func (e *dev0DataPlaneExecutor) acquireRESP(ctx context.Context, conn store.DBConnection, password string) (*pooledRESPConn, error) {
	cfgHash := hashRESPConfig(conn, password)
	e.mu.Lock()
	if p, ok := e.redisPools[conn.ID]; ok {
		if p.cfgHash == cfgHash && time.Since(time.Unix(0, p.lastUsed.Load())) < redisPoolIdleTTL {
			p.lastUsed.Store(time.Now().UnixNano())
			e.mu.Unlock()
			return p, nil
		}
		delete(e.redisPools, conn.ID)
		p.mu.Lock()
		p.closeLocked()
		p.mu.Unlock()
	}
	for len(e.redisPools) >= maxDev0dRedisPools {
		var oldID string
		var oldAt int64
		for k, v := range e.redisPools {
			if vAt := v.lastUsed.Load(); oldID == "" || vAt < oldAt {
				oldID, oldAt = k, vAt
			}
		}
		if p := e.redisPools[oldID]; p != nil {
			p.mu.Lock()
			p.closeLocked()
			p.mu.Unlock()
		}
		delete(e.redisPools, oldID)
	}
	e.mu.Unlock()

	c, r, err := e.openRESPConn(ctx, conn, password)
	if err != nil {
		return nil, err
	}
	fresh := &pooledRESPConn{cfgHash: cfgHash, conn: c, r: r}
	fresh.lastUsed.Store(time.Now().UnixNano())
	e.mu.Lock()
	if winner, ok := e.redisPools[conn.ID]; ok && winner.cfgHash == cfgHash {
		winner.lastUsed.Store(time.Now().UnixNano())
		e.mu.Unlock()
		_ = c.Close()
		return winner, nil
	}
	e.redisPools[conn.ID] = fresh
	e.mu.Unlock()
	return fresh, nil
}

func isSensitiveDPKey(s string) bool {
	low := strings.ToLower(s)
	for _, kw := range []string{"password", "passwd", "requirepass", "masterauth", "pwd", "secret", "token", "api_key", "apikey", "auth", "credential", "cookie"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func sanitizeDPMonitorLine(line string) string {
	s := strings.TrimSpace(line)
	if idx := strings.Index(s, "] "); idx >= 0 {
		if args, err := tokenizeRESPCommand(s[idx+2:]); err == nil && len(args) > 0 {
			switch strings.ToUpper(args[0]) {
			case "AUTH":
				for i := 1; i < len(args); i++ {
					args[i] = "[REDACTED]"
				}
			case "HELLO":
				for i := 1; i < len(args); i++ {
					if strings.EqualFold(args[i], "AUTH") {
						for j := i + 1; j < len(args) && j <= i+2; j++ {
							args[j] = "[REDACTED]"
						}
						break
					}
				}
			case "ACL":
				if len(args) >= 3 && strings.EqualFold(args[1], "SETUSER") {
					for i := 3; i < len(args); i++ {
						if len(args[i]) > 0 && strings.ContainsRune("><#!", rune(args[i][0])) {
							args[i] = "[REDACTED]"
						}
					}
				}
			case "CONFIG":
				for i := 2; len(args) >= 4 && strings.EqualFold(args[1], "SET") && i+1 < len(args); i += 2 {
					if isSensitiveDPKey(args[i]) {
						args[i+1] = "[REDACTED]"
					}
				}
			case "SET", "SETNX", "GETSET", "APPEND", "PUBLISH":
				if len(args) >= 3 && isSensitiveDPKey(args[1]) {
					args[2] = "[REDACTED]"
				}
			case "MSET", "MSETNX", "HSET", "HMSET", "HSETNX":
				start := 1
				if strings.HasPrefix(strings.ToUpper(args[0]), "H") {
					start = 2
				}
				for i := start; i+1 < len(args); i += 2 {
					if isSensitiveDPKey(args[i]) || (start == 2 && isSensitiveDPKey(args[1])) {
						args[i+1] = "[REDACTED]"
					}
				}
			}
			for i, a := range args {
				args[i] = fmt.Sprintf("%q", a)
			}
			s = s[:idx+2] + strings.Join(args, " ")
		}
	}
	if s = store.Redact(s); len(s) > 2048 {
		return s[:2048] + " ...[truncated]"
	}
	return s
}

func (e *dev0DataPlaneExecutor) pumpRESPStream(
	ctx context.Context, c net.Conn, r *bufio.Reader,
	send func(daemon.DataPlaneStreamEvent) error,
	parse func(any) (daemon.DataPlaneStreamEvent, bool),
	meta daemon.DataPlanePoolMeta,
	ready *daemon.DataPlaneStreamEvent,
) (daemon.DataPlanePoolMeta, uint64, int64, error) {
	ch := make(chan daemon.DataPlaneStreamEvent, streamEventQueueCap)
	var dropped atomic.Int64
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	go func() {
		defer close(done)
		defer close(ch)
		for {
			v, rErr := readRESPValue(r, 0)
			if rErr != nil {
				return
			}
			ev, ok := parse(v)
			if !ok {
				continue
			}
			select {
			case ch <- ev:
			default:
				dropped.Add(1)
			}
		}
	}()
	defer func() { stop(); _ = c.Close(); <-done }()

	var events uint64
	var nbytes int64
	if ready != nil {
		if err := send(*ready); err != nil {
			return meta, 0, 0, err
		}
		events++
	}
	for {
		select {
		case <-ctx.Done():
			return meta, events, nbytes, nil
		case ev, ok := <-ch:
			if !ok {
				return meta, events, nbytes, nil
			}
			ev.Dropped = dropped.Swap(0)
			if err := send(ev); err != nil {
				return meta, events, nbytes, err
			}
			events++
			nbytes += int64(len(ev.Line) + len(ev.Payload))
		}
	}
}
