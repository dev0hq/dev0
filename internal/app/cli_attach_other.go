//go:build !windows

package app

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/term"
)

func watchTerminalResize(ctx context.Context, fd int, onResize func(cols, rows int)) func() {
	if onResize == nil || !term.IsTerminal(fd) {
		return func() {}
	}
	report := func() {
		if cols, rows, err := term.GetSize(fd); err == nil && cols > 0 && rows > 0 {
			onResize(cols, rows)
		}
	}
	report()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGWINCH)
	done := make(chan struct{})
	go func() {
		defer signal.Stop(sigCh)
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-sigCh:
				report()
			}
		}
	}()
	return func() { close(done) }
}
