//go:build windows

package proxy

import (
	"context"
	"fmt"
	"net"
)

func dialFastCGI(ctx context.Context, addr string) (net.Conn, error) {
	network, target, _, err := ParseFastCGIAddr(addr)
	if err != nil {
		return nil, err
	}
	if network == "unix" {
		return nil, fmt.Errorf("%w: %s", ErrUnixSocketUnsupported, target)
	}
	conn, dErr := fcgiDialContext(ctx, "tcp", target)
	if dErr != nil {
		return nil, fmt.Errorf("dial fastcgi %s: %w", target, dErr)
	}
	return conn, nil
}
