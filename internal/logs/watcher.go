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

const (
	// WatchBackoffMin is the active polling interval when new log bytes are arriving.
	WatchBackoffMin = 100 * time.Millisecond
	// WatchBackoffMax is the idle polling ceiling reached via exponential backoff.
	WatchBackoffMax = 2 * time.Second
)

// WatchBackoffConfig tunes adaptive polling backoff between active and idle states.
type WatchBackoffConfig struct {
	MinInterval time.Duration
	MaxInterval time.Duration
}

func normalizeWatchBackoff(cfg WatchBackoffConfig) WatchBackoffConfig {
	if cfg.MinInterval <= 0 {
		cfg.MinInterval = WatchBackoffMin
	}
	if cfg.MaxInterval < cfg.MinInterval {
		cfg.MaxInterval = max(WatchBackoffMax, cfg.MinInterval)
	}
	return cfg
}

// nextWatchInterval resets immediately to minInterval on activity and doubles up to maxInterval when idle.
func nextWatchInterval(current time.Duration, active bool, minInterval, maxInterval time.Duration) time.Duration {
	if active {
		return minInterval
	}
	if current < minInterval {
		return minInterval
	}
	next := current * 2
	if next > maxInterval {
		return maxInterval
	}
	return next
}

// WatchFile tails path incrementally using adaptive polling (100ms active -> 2s idle),
// handling truncation and rotation cleanly without external OS watcher dependencies.
func WatchFile(ctx context.Context, path, parserName string, onEntry func(Entry)) error {
	return WatchFileFrom(ctx, path, parserName, nil, onEntry)
}

// WatchFileFrom is like WatchFile, optionally reusing an os.FileInfo captured before
// spawning the watcher goroutine so lines appended immediately after watch setup are not skipped.
func WatchFileFrom(ctx context.Context, path, parserName string, initialInfo os.FileInfo, onEntry func(Entry)) error {
	return WatchFileWithConfig(ctx, path, parserName, initialInfo, WatchBackoffConfig{
		MinInterval: WatchBackoffMin,
		MaxInterval: WatchBackoffMax,
	}, onEntry)
}

// WatchFileWithConfig tails path using custom adaptive polling backoff bounds.
func WatchFileWithConfig(ctx context.Context, path, parserName string, initialInfo os.FileInfo, backoff WatchBackoffConfig, onEntry func(Entry)) error {
	const maxPartialBytes = 256 << 10
	cfg := normalizeWatchBackoff(backoff)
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
	interval := cfg.MinInterval
	timer := time.NewTimer(interval)
	defer timer.Stop()

	var partial string
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
			active := false
			st, err := os.Lstat(path)
			if err == nil && st.Mode().IsRegular() {
				size := st.Size()
				if !os.SameFile(lastInfo, st) || size < offset {
					offset = 0
					partial = ""
					lastInfo = st
					active = true
				}
				if size > offset {
					if f, oerr := os.Open(path); oerr == nil {
						if _, serr := f.Seek(offset, io.SeekStart); serr == nil {
							readLen := size - offset
							if readLen > 256<<10 {
								readLen = 256 << 10
							}
							buf := make([]byte, readLen)
							n, _ := io.ReadFull(f, buf)
							_ = f.Close()
							if n > 0 {
								active = true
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
						} else {
							_ = f.Close()
						}
					}
				}
			}
			interval = nextWatchInterval(interval, active, cfg.MinInterval, cfg.MaxInterval)
			timer.Reset(interval)
		}
	}
}
