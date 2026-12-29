package logs

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	// WatchBackoffMin is the active polling interval when new log bytes are arriving.
	WatchBackoffMin = 100 * time.Millisecond
	// WatchBackoffMax is the idle polling ceiling reached via exponential backoff.
	WatchBackoffMax = 2 * time.Second
	// WatchMaxEntriesPerSec caps emitted entries per second during burst log storms.
	WatchMaxEntriesPerSec = 200
)

// WatchBackoffConfig tunes adaptive polling backoff, rate-limiting, and optional plugin parsing.
type WatchBackoffConfig struct {
	MinInterval      time.Duration
	MaxInterval      time.Duration
	MaxEntriesPerSec int
	PluginParser     PluginLogParserFunc
}

func normalizeWatchBackoff(cfg WatchBackoffConfig) WatchBackoffConfig {
	if cfg.MinInterval <= 0 {
		cfg.MinInterval = WatchBackoffMin
	}
	if cfg.MaxInterval < cfg.MinInterval {
		cfg.MaxInterval = max(WatchBackoffMax, cfg.MinInterval)
	}
	if cfg.MaxEntriesPerSec <= 0 {
		cfg.MaxEntriesPerSec = WatchMaxEntriesPerSec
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

func isContinuationLine(line string) bool {
	return (strings.HasPrefix(line, "#") || strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t")) && strings.Contains(line, ":")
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
		MinInterval:      WatchBackoffMin,
		MaxInterval:      WatchBackoffMax,
		MaxEntriesPerSec: WatchMaxEntriesPerSec,
	}, onEntry)
}

// WatchFileWithConfig tails path using custom adaptive polling backoff bounds,
// plugin: parser support, stack-trace folding, and per-second burst rate-limiting.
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
	isPlugin := strings.HasPrefix(parserName, "plugin:")
	parser, ok := parsers.Get(parserName)
	if !ok {
		parser = parsePlain
	}
	source := filepath.Base(path)
	interval := cfg.MinInterval
	timer := time.NewTimer(interval)
	defer timer.Stop()

	var (
		partial      string
		pending      *Entry
		detailBuf    strings.Builder
		detailCapped bool
		winStart     = time.Now()
		winEmitted   int
		winDropped   int
	)

	emit := func(e Entry) {
		if onEntry == nil {
			return
		}
		now := time.Now()
		if now.Sub(winStart) >= time.Second {
			if winDropped > 0 {
				onEntry(Entry{
					TS:          now.Format("15:04:05"),
					TSUnixMilli: now.UnixMilli(),
					Source:      source,
					Level:       "warn",
					Message:     fmt.Sprintf("rate limit: dropped %d log line(s) from %s in last second", winDropped, source),
					Raw:         fmt.Sprintf("rate limit: dropped %d log line(s) from %s in last second", winDropped, source),
				})
				winDropped = 0
			}
			winStart = now
			winEmitted = 0
		}
		if winEmitted >= cfg.MaxEntriesPerSec {
			winDropped++
			return
		}
		winEmitted++
		onEntry(e)
	}

	flushPending := func() {
		if pending == nil {
			return
		}
		if detailBuf.Len() > 0 {
			pending.Details = detailBuf.String()
		}
		emit(*pending)
		pending = nil
		detailBuf.Reset()
		detailCapped = false
	}

	appendFold := func(line string) {
		if detailCapped {
			return
		}
		redacted := store.Redact(line)
		sep := 0
		if detailBuf.Len() > 0 {
			sep = 1
		}
		rem := maxStackDetailsBytes - detailBuf.Len() - sep
		if rem <= 0 {
			detailCapped = true
			return
		}
		if sep == 1 {
			detailBuf.WriteByte('\n')
		}
		if len(redacted) > rem {
			detailBuf.WriteString(redacted[:rem])
			detailBuf.WriteString("... [truncated]")
			detailCapped = true
		} else {
			detailBuf.WriteString(redacted)
		}
	}

	parseBatch := func(rawLines []string) []Entry {
		if !isPlugin {
			out := make([]Entry, 0, len(rawLines))
			for _, ln := range rawLines {
				out = append(out, parser(source, ln))
			}
			return out
		}
		var (
			parsed []Entry
			err    error
		)
		if cfg.PluginParser != nil {
			parsed, err = ParseLinesWithPluginFunc(ctx, source, rawLines, cfg.PluginParser)
		} else {
			parsed, err = ParseLinesWithPlugin(ctx, parserName, source, rawLines)
		}
		if err != nil {
			out := make([]Entry, 0, len(rawLines))
			for _, ln := range rawLines {
				out = append(out, parsePlain(source, ln))
			}
			return out
		}
		return parsed
	}

	for {
		select {
		case <-ctx.Done():
			flushPending()
			return nil
		case <-timer.C:
			active := false
			st, err := os.Lstat(path)
			if err == nil && st.Mode().IsRegular() {
				size := st.Size()
				if !os.SameFile(lastInfo, st) || size < offset {
					flushPending()
					offset = 0
					partial = ""
					lastInfo = st
					active = true
				}
				if size > offset {
					if f, oerr := os.Open(path); oerr == nil {
						fdInfo, ferr := f.Stat()
						if ferr != nil || !os.SameFile(st, fdInfo) || !fdInfo.Mode().IsRegular() {
							_ = f.Close()
							interval = nextWatchInterval(interval, true, cfg.MinInterval, cfg.MaxInterval)
							timer.Reset(interval)
							continue
						}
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
								topLines := make([]string, 0, len(lines))
								for _, rawLine := range lines {
									line := strings.TrimSuffix(rawLine, "\r")
									if line == "" {
										continue
									}
									topLines = append(topLines, line)
								}
								if isPlugin {
									var batch []string
									flushBatch := func() {
										if len(batch) == 0 {
											return
										}
										for _, e := range parseBatch(batch) {
											flushPending()
											ev := e
											pending = &ev
											if ev.Details != "" {
												detailBuf.WriteString(ev.Details)
											}
										}
										batch = batch[:0]
									}
									for _, ln := range topLines {
										if (len(batch) > 0 || pending != nil) && isContinuationLine(ln) {
											flushBatch()
											appendFold(ln)
											continue
										}
										batch = append(batch, ln)
									}
									flushBatch()
								} else {
									for _, ln := range topLines {
										if pending != nil && isContinuationLine(ln) {
											appendFold(ln)
											continue
										}
										flushPending()
										ev := parser(source, ln)
										pending = &ev
										if ev.Details != "" {
											detailBuf.WriteString(ev.Details)
										}
									}
								}
							}
						} else {
							_ = f.Close()
						}
					}
				}
			}
			// Flush trailing folded entry once the poll tick goes idle.
			if !active {
				flushPending()
			}
			interval = nextWatchInterval(interval, active, cfg.MinInterval, cfg.MaxInterval)
			timer.Reset(interval)
		}
	}
}
