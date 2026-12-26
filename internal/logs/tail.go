package logs

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dev0hq/dev0/internal/store"
)

// TailFile reads up to maxLines from the end of a log file in 64 KiB backward chunks,
// folding stack-trace continuation lines into Details.
func TailFile(path, parserName string, maxLines int) ([]Entry, error) {
	if maxLines <= 0 {
		maxLines = 250
	} else if maxLines > maxTailLines {
		maxLines = maxTailLines
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	stat, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := stat.Size()
	if size == 0 {
		return nil, nil
	}

	readBufSize := tailChunkSize
	if size < int64(readBufSize) {
		readBufSize = int(size)
	}
	readBuf := make([]byte, readBufSize)
	var (
		buf       []byte
		acc       []byte
		totalSize int
		newlines  int
	)
	pos := size
	for pos > 0 && totalSize < maxTailReadBytes {
		readSize := int64(len(readBuf))
		if readSize > pos {
			readSize = pos
		}
		pos -= readSize
		chunk := readBuf[:readSize]
		if _, err := f.ReadAt(chunk, pos); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		endIdx := len(chunk) - 1
		if pos+readSize == size && len(chunk) > 0 && chunk[endIdx] == '\n' {
			endIdx--
		}
		cut := -1
		for i := endIdx; i >= 0; i-- {
			if chunk[i] == '\n' {
				newlines++
				if newlines == maxLines {
					cut = i + 1
					break
				}
			}
		}
		slice := chunk
		if cut >= 0 {
			slice = chunk[cut:]
		}
		if len(acc) == 0 && (cut >= 0 || pos == 0) {
			buf = slice
			break
		}
		slices.Reverse(slice)
		acc = append(acc, slice...)
		totalSize += len(slice)
		if cut >= 0 {
			break
		}
	}

	if len(acc) > 0 {
		slices.Reverse(acc)
		buf = acc
	}
	if len(buf) > 0 && buf[len(buf)-1] == '\n' {
		buf = buf[:len(buf)-1]
	}
	lines := strings.Split(string(buf), "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}

	p, ok := parsers.Get(parserName)
	if !ok {
		p = parsePlain
	}
	source := filepath.Base(path)
	var (
		entries       []Entry
		detailBuilder strings.Builder
		detailDirty   bool
		detailCapped  bool
	)
	flushDetails := func() {
		if detailDirty && len(entries) > 0 {
			entries[len(entries)-1].Details = detailBuilder.String()
			detailBuilder.Reset()
			detailDirty = false
			detailCapped = false
		}
	}
	for i, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		// Fold stack-trace lines into the previous entry's Details field.
		if len(entries) > 0 && (strings.HasPrefix(line, "#") || strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t")) && strings.Contains(line, ":") {
			if !detailDirty {
				detailBuilder.Reset()
				detailBuilder.WriteString(entries[len(entries)-1].Details)
				detailDirty = true
				detailCapped = detailBuilder.Len() >= maxStackDetailsBytes
			}
			if !detailCapped {
				redacted := store.Redact(line)
				sep := 0
				if detailBuilder.Len() > 0 {
					sep = 1
				}
				rem := maxStackDetailsBytes - detailBuilder.Len() - sep
				if rem <= 0 {
					detailCapped = true
				} else {
					if sep == 1 {
						detailBuilder.WriteByte('\n')
					}
					if len(redacted) > rem {
						detailBuilder.WriteString(redacted[:rem])
						detailBuilder.WriteString("... [truncated]")
						detailCapped = true
					} else {
						detailBuilder.WriteString(redacted)
					}
				}
			}
			continue
		}
		flushDetails()
		e := p(source, line)
		e.ID = int64(i + 1)
		entries = append(entries, e)
	}
	flushDetails()
	return entries, nil
}
