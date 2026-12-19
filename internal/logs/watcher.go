package logs

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// WatchFile tails path incrementally using bounded polling (500ms), handling truncation
// and rotation cleanly without external OS watcher dependencies.
func WatchFile(ctx context.Context, path, parserName string, onEntry func(Entry)) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	offset := info.Size()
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
			st, err := os.Stat(path)
			if err != nil {
				continue
			}
			size := st.Size()
			if size < offset {
				offset = 0
				partial = ""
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
				partial = lines[len(lines)-1]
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
