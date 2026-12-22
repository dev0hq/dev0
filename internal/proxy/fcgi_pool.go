package proxy

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	fcgiKeepConn            = 1
	fcgiDefaultMaxIdleConns = 8
	fcgiDefaultIdleTimeout  = 60 * time.Second
	fcgiStdinChunkLen       = 32 << 10
)

var fcgiChunkBufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, fcgiStdinChunkLen)
		return &buf
	},
}

type pooledFCGIConn struct {
	conn     net.Conn
	lastUsed time.Time
}

func (c *FCGIClient) effectiveMaxIdleConns() int {
	if c.MaxIdleConns > 0 {
		return c.MaxIdleConns
	}
	return fcgiDefaultMaxIdleConns
}

func (c *FCGIClient) effectiveIdleTimeout() time.Duration {
	if c.IdleTimeout > 0 {
		return c.IdleTimeout
	}
	return fcgiDefaultIdleTimeout
}

func (c *FCGIClient) acquireConn(ctx context.Context, addr string) (net.Conn, bool, error) {
	if c.KeepAlive {
		if conn := c.popIdleConn(addr); conn != nil {
			return conn, true, nil
		}
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, false, fmt.Errorf("dial fastcgi %s: %w", addr, err)
	}
	return conn, false, nil
}

func (c *FCGIClient) popIdleConn(addr string) net.Conn {
	idleTimeout := c.effectiveIdleTimeout()
	now := time.Now()
	var expired []net.Conn
	var picked net.Conn

	c.poolMu.Lock()
	if !c.poolClosed && len(c.idle[addr]) > 0 {
		list := c.idle[addr]
		for len(list) > 0 {
			last := list[len(list)-1]
			list = list[:len(list)-1]
			if now.Sub(last.lastUsed) > idleTimeout {
				expired = append(expired, last.conn)
				continue
			}
			picked = last.conn
			break
		}
		if len(list) == 0 {
			delete(c.idle, addr)
		} else {
			c.idle[addr] = list
		}
	}
	c.poolMu.Unlock()

	for _, conn := range expired {
		_ = conn.Close()
	}
	return picked
}

func (c *FCGIClient) releaseConn(addr string, conn net.Conn) {
	if conn == nil {
		return
	}
	if !c.KeepAlive {
		_ = conn.Close()
		return
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		return
	}

	maxIdle := c.effectiveMaxIdleConns()
	idleTimeout := c.effectiveIdleTimeout()
	now := time.Now()
	var toClose []net.Conn

	c.poolMu.Lock()
	if c.poolClosed {
		c.poolMu.Unlock()
		_ = conn.Close()
		return
	}
	if c.idle == nil {
		c.idle = make(map[string][]pooledFCGIConn)
	}
	list := c.idle[addr]
	kept := list[:0]
	for _, pc := range list {
		if now.Sub(pc.lastUsed) > idleTimeout {
			toClose = append(toClose, pc.conn)
			continue
		}
		kept = append(kept, pc)
	}
	if len(kept) >= maxIdle {
		toClose = append(toClose, conn)
	} else {
		kept = append(kept, pooledFCGIConn{conn: conn, lastUsed: now})
	}
	if len(kept) == 0 {
		delete(c.idle, addr)
	} else {
		c.idle[addr] = kept
	}
	c.poolMu.Unlock()

	for _, stale := range toClose {
		_ = stale.Close()
	}
}

// CloseIdleConnections closes all currently pooled idle FastCGI connections.
func (c *FCGIClient) CloseIdleConnections() {
	if c == nil {
		return
	}
	var conns []net.Conn
	c.poolMu.Lock()
	for addr, list := range c.idle {
		for _, pc := range list {
			conns = append(conns, pc.conn)
		}
		delete(c.idle, addr)
	}
	c.poolMu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

// Close shuts down the connection pool and closes all idle FastCGI connections.
func (c *FCGIClient) Close() error {
	if c == nil {
		return nil
	}
	var conns []net.Conn
	c.poolMu.Lock()
	c.poolClosed = true
	for addr, list := range c.idle {
		for _, pc := range list {
			conns = append(conns, pc.conn)
		}
		delete(c.idle, addr)
	}
	c.poolMu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
	return nil
}

// IdleCount returns the number of pooled idle connections for addr (or total across all addresses if addr is empty).
func (c *FCGIClient) IdleCount(addr string) int {
	if c == nil {
		return 0
	}
	c.poolMu.Lock()
	defer c.poolMu.Unlock()
	if addr != "" {
		return len(c.idle[addr])
	}
	total := 0
	for _, list := range c.idle {
		total += len(list)
	}
	return total
}

// writeFCGIStreamReader streams chunks directly from r as FastCGI records without pre-buffering
// the entire body in memory, enforcing maxBytes strictly before writing each chunk.
func writeFCGIStreamReader(w io.Writer, recType byte, reqID uint16, r io.Reader, maxBytes int64) (int64, error) {
	if r == nil || r == http.NoBody {
		err := EncodeFCGIRecord(w, FCGIRecord{
			Type:      recType,
			RequestID: reqID,
		})
		return 0, err
	}

	bufPtr := fcgiChunkBufPool.Get().(*[]byte)
	buf := *bufPtr
	defer fcgiChunkBufPool.Put(bufPtr)

	var total int64
	for {
		n, readErr := r.Read(buf)
		if n > 0 {
			if total+int64(n) > maxBytes {
				return total, fmt.Errorf("%w: exceeds %d byte limit", ErrFCGIBodyTooLarge, maxBytes)
			}
			if err := EncodeFCGIRecord(w, FCGIRecord{
				Type:      recType,
				RequestID: reqID,
				Content:   buf[:n],
			}); err != nil {
				return total, err
			}
			total += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return total, fmt.Errorf("read request body: %w", readErr)
		}
	}

	if err := EncodeFCGIRecord(w, FCGIRecord{
		Type:      recType,
		RequestID: reqID,
	}); err != nil {
		return total, err
	}
	return total, nil
}
