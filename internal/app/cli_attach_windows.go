//go:build windows

package app

import (
	"context"
	"time"

	"golang.org/x/term"
)

func watchTerminalResize(ctx context.Context, fd int, onResize func(cols, rows int)) func() {
	if onResize == nil || !term.IsTerminal(fd) {
		return func() {}
	}
	var lastCols, lastRows int
	report := func() {
		cols, rows, err := term.GetSize(fd)
		if err != nil || cols <= 0 || rows <= 0 {
			return
		}
		if cols == lastCols && rows == lastRows {
			return
		}
		lastCols, lastRows = cols, rows
		onResize(cols, rows)
	}
	report()

	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				report()
			}
		}
	}()
	return func() { close(done) }
}
