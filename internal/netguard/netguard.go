package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// IsLoopbackHost reports whether host is an explicit loopback hostname or IP literal.
func IsLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// IsDisallowedIP reports whether ip is non-public (private, link-local/metadata,
// CGNAT 100.64.0.0/10, multicast, unspecified, or loopback when !allowLoopback).
func IsDisallowedIP(ip net.IP, allowLoopback bool) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
		// CGNAT 100.64.0.0/10
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return true
		}
	}
	if ip.IsLoopback() {
		return !allowLoopback
	}
	return ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified()
}

// NewDialContext returns a net.Dialer DialContext that blocks connections and DNS resolutions
// targeting private, link-local/metadata, CGNAT, multicast, or unspecified IP ranges.
// When allowExplicitLoopback is true, explicit loopback hosts (localhost, 127.0.0.1, ::1)
// are permitted while non-loopback hostnames still cannot resolve to loopback (DNS rebinding).
func NewDialContext(timeout, keepAlive time.Duration, allowExplicitLoopback bool) func(context.Context, string, string) (net.Conn, error) {
	dialer := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: keepAlive,
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		allowLoop := allowExplicitLoopback && IsLoopbackHost(host)
		if ip := net.ParseIP(host); ip != nil {
			if IsDisallowedIP(ip, allowLoop) {
				return nil, fmt.Errorf("refusing connection to disallowed IP %s", ip)
			}
			return dialer.DialContext(ctx, network, addr)
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("no IP addresses resolved for %s", host)
		}
		for _, ipAddr := range ips {
			if IsDisallowedIP(ipAddr.IP, allowLoop) {
				return nil, fmt.Errorf("refusing connection to disallowed IP %s for host %s", ipAddr.IP, host)
			}
		}
		var lastErr error
		for _, ipAddr := range ips {
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, errors.New("dial failed")
	}
}
