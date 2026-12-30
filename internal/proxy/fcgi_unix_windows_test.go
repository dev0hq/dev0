//go:build windows

package proxy

import (
	"context"
	"errors"
	"testing"
)

func TestFCGIUnixSocketUnsupportedOnWindows(t *testing.T) {
	_, err := dialFastCGI(context.Background(), "unix:///run/php/php-fpm.sock")
	if !errors.Is(err, ErrUnixSocketUnsupported) {
		t.Fatalf("expected ErrUnixSocketUnsupported on Windows, got %v", err)
	}
}
