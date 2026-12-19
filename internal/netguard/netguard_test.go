package netguard

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestIsDisallowedIPAndLoopback(t *testing.T) {
	disallowed := []string{
		"10.0.0.1",
		"172.16.0.5",
		"192.168.1.1",
		"169.254.169.254",
		"100.64.0.1",
		"0.0.0.0",
		"fc00::1",
		"fe80::1",
	}
	for _, s := range disallowed {
		ip := net.ParseIP(s)
		if !IsDisallowedIP(ip, false) || !IsDisallowedIP(ip, true) {
			t.Errorf("expected %s disallowed regardless of allowLoopback", s)
		}
	}
	if !IsDisallowedIP(net.ParseIP("127.0.0.1"), false) {
		t.Error("expected 127.0.0.1 disallowed when allowLoopback=false")
	}
	if IsDisallowedIP(net.ParseIP("127.0.0.1"), true) {
		t.Error("expected 127.0.0.1 allowed when allowLoopback=true")
	}
	if IsDisallowedIP(net.ParseIP("93.184.216.34"), false) {
		t.Error("expected public IP allowed")
	}
}

func TestNewDialContextBlocksPrivateAndControlsLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)

	blockAll := NewDialContext(2*time.Second, 2*time.Second, false)
	if _, err := blockAll(context.Background(), "tcp", u.Host); err == nil || !strings.Contains(err.Error(), "disallowed IP") {
		t.Fatalf("expected loopback blocked, got %v", err)
	}
	if _, err := blockAll(context.Background(), "tcp", "169.254.169.254:80"); err == nil || !strings.Contains(err.Error(), "disallowed IP") {
		t.Fatalf("expected metadata IP blocked, got %v", err)
	}
	if _, err := blockAll(context.Background(), "tcp", "10.0.0.1:443"); err == nil || !strings.Contains(err.Error(), "disallowed IP") {
		t.Fatalf("expected private IP blocked, got %v", err)
	}

	allowLoop := NewDialContext(2*time.Second, 2*time.Second, true)
	conn, err := allowLoop(context.Background(), "tcp", u.Host)
	if err != nil {
		t.Fatalf("expected explicit loopback allowed, got %v", err)
	}
	_ = conn.Close()
	if _, err := allowLoop(context.Background(), "tcp", "169.254.169.254:80"); err == nil {
		t.Fatal("expected metadata IP still blocked when allowExplicitLoopback=true")
	}
}
