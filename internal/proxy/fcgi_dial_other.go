//go:build !windows

package proxy

import (
	"context"
	"fmt"
	"net"
	"time"
)

var unixFCGIDialer = &net.Dialer{
	Timeout:   10 * time.Second,
	KeepAlive: 30 * time.Second,
}

func dialFastCGI(ctx context.Context, addr string) (net.Conn, error) {
	network, target, _, err := ParseFastCGIAddr(addr)
	if err != nil {
		return nil, err
	}
	if network == "unix" {
		conn, dErr := unixFCGIDialer.DialContext(ctx, "unix", target)
		if dErr != nil {
			return nil, fmt.Errorf("dial fastcgi unix %s: %w", target, dErr)
		}
		return conn, nil
	}
	conn, dErr := fcgiDialContext(ctx, "tcp", target)
	if dErr != nil {
		return nil, fmt.Errorf("dial fastcgi %s: %w", target, dErr)
	}
	return conn, nil
}
