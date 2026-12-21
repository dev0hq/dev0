package logs

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// WatchFile tails path incrementally using bounded polling (500ms), handling truncation
// and rotation cleanly without external OS watcher dependencies.
func WatchFile(ctx context.Context, path, parserName string, onEntry func(Entry)) error {
	return WatchFileFrom(ctx, path, parserName, nil, onEntry)
}

// WatchFileFrom is like WatchFile, optionally reusing an os.FileInfo captured before
// spawning the watcher goroutine so lines appended immediately after watch setup are not skipped.
func WatchFileFrom(ctx context.Context, path, parserName string, initialInfo os.FileInfo, onEntry func(Entry)) error {
	const maxPartialBytes = 256 << 10
	info := initialInfo
	if info == nil {
		var err error
		info, err = os.Lstat(path)
		if err != nil {
			return err
		}
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("log path %q is not a regular file", path)
	}
	offset := info.Size()
	lastInfo := info
	parser, ok := parsers.Get(parserName)
	if !ok {
		parser = parsePlain
	}
	source := filepath.Base(path)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	var partial string
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			st, err := os.Lstat(path)
			if err != nil || !st.Mode().IsRegular() {
				continue
			}
			size := st.Size()
			if !os.SameFile(lastInfo, st) || size < offset {
				offset = 0
				partial = ""
				lastInfo = st
			}
			if size == offset {
				continue
			}
			f, err := os.Open(path)
			if err != nil {
				continue
			}
			_, serr := f.Seek(offset, io.SeekStart)
			if serr != nil {
				_ = f.Close()
				continue
			}
			readLen := size - offset
			if readLen > 256<<10 {
				readLen = 256 << 10
			}
			buf := make([]byte, readLen)
			n, _ := io.ReadFull(f, buf)
			_ = f.Close()
			if n <= 0 {
				continue
			}
			offset += int64(n)
			combined := partial + string(buf[:n])
			lines := strings.Split(combined, "\n")
			if !strings.HasSuffix(combined, "\n") {
				tail := lines[len(lines)-1]
				if len(tail) > maxPartialBytes {
					tail = tail[len(tail)-maxPartialBytes:]
				}
				partial = tail
				lines = lines[:len(lines)-1]
			} else {
				partial = ""
				lines = lines[:len(lines)-1]
			}
			for _, rawLine := range lines {
				line := strings.TrimSuffix(rawLine, "\r")
				if line == "" {
					continue
				}
				e := parser(source, line)
				if onEntry != nil {
					onEntry(e)
				}
			}
		}
	}
}
