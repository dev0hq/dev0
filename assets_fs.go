package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"
)

const (
	maxEmbeddedAssetFileBytes  int64 = 8 << 20  // 8 MiB per asset
	maxEmbeddedAssetTotalBytes int64 = 32 << 20 // 32 MiB total uncompressed
)

//go:embed frontend/dist/embed.tar.gz
var assetsArchive []byte

type memAssetFS struct {
	files map[string][]byte
	dirs  map[string][]fs.DirEntry
}

func loadEmbeddedAssets(archive []byte) (fs.FS, error) {
	gr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("open embedded asset archive: %w", err)
	}
	defer func() { _ = gr.Close() }()

	tr := tar.NewReader(gr)
	files := make(map[string][]byte)
	var total int64

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read embedded asset header: %w", err)
		}
		clean := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		if clean == "." || clean == "" {
			continue
		}
		if strings.HasPrefix(clean, "/") || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(hdr.Name, "\\") {
			return nil, fmt.Errorf("invalid embedded asset path: %q", hdr.Name)
		}
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("unsupported embedded asset entry type %d for %q", hdr.Typeflag, clean)
		}
		if hdr.Size < 0 || hdr.Size > maxEmbeddedAssetFileBytes {
			return nil, fmt.Errorf("embedded asset %q exceeds per-file limit (%d bytes)", clean, maxEmbeddedAssetFileBytes)
		}
		if total+hdr.Size > maxEmbeddedAssetTotalBytes {
			return nil, fmt.Errorf("embedded assets exceed total limit (%d bytes)", maxEmbeddedAssetTotalBytes)
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxEmbeddedAssetFileBytes+1))
		if err != nil {
			return nil, fmt.Errorf("read embedded asset %q: %w", clean, err)
		}
		if int64(len(data)) > maxEmbeddedAssetFileBytes {
			return nil, fmt.Errorf("embedded asset %q exceeds per-file limit", clean)
		}
		total += int64(len(data))
		if total > maxEmbeddedAssetTotalBytes {
			return nil, fmt.Errorf("embedded assets exceed total limit")
		}
		files[clean] = data
	}

	dirSets := map[string]map[string]fs.DirEntry{
		".": {},
	}
	for name, data := range files {
		dir := path.Dir(name)
		base := path.Base(name)
		if dirSets[dir] == nil {
			dirSets[dir] = make(map[string]fs.DirEntry)
		}
		dirSets[dir][base] = memDirEntry{name: base, size: int64(len(data))}
		for cur := dir; cur != "." && cur != "/"; {
			parent := path.Dir(cur)
			if dirSets[parent] == nil {
				dirSets[parent] = make(map[string]fs.DirEntry)
			}
			dBase := path.Base(cur)
			dirSets[parent][dBase] = memDirEntry{name: dBase, isDir: true}
			cur = parent
		}
	}

	dirs := make(map[string][]fs.DirEntry, len(dirSets))
	for d, entries := range dirSets {
		list := make([]fs.DirEntry, 0, len(entries))
		for _, e := range entries {
			list = append(list, e)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Name() < list[j].Name() })
		dirs[d] = list
	}
	return &memAssetFS{files: files, dirs: dirs}, nil
}

func (m *memAssetFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if data, ok := m.files[name]; ok {
		return &memAssetFile{
			Reader: bytes.NewReader(data),
			info:   memFileInfo{name: path.Base(name), size: int64(len(data))},
		}, nil
	}
	if entries, ok := m.dirs[name]; ok {
		base := "."
		if name != "." {
			base = path.Base(name)
		}
		return &memAssetDir{
			info:    memFileInfo{name: base, isDir: true},
			entries: entries,
		}, nil
	}
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

func (m *memAssetFS) ReadFile(name string) ([]byte, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readfile", Path: name, Err: fs.ErrInvalid}
	}
	data, ok := m.files[name]
	if !ok {
		if _, isDir := m.dirs[name]; isDir {
			return nil, &fs.PathError{Op: "readfile", Path: name, Err: errors.New("is a directory")}
		}
		return nil, &fs.PathError{Op: "readfile", Path: name, Err: fs.ErrNotExist}
	}
	out := make([]byte, len(data))
	copy(out, data)
	return out, nil
}

func (m *memAssetFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	entries, ok := m.dirs[name]
	if !ok {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	out := make([]fs.DirEntry, len(entries))
	copy(out, entries)
	return out, nil
}

func (m *memAssetFS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	if data, ok := m.files[name]; ok {
		return memFileInfo{name: path.Base(name), size: int64(len(data))}, nil
	}
	if _, ok := m.dirs[name]; ok {
		base := "."
		if name != "." {
			base = path.Base(name)
		}
		return memFileInfo{name: base, isDir: true}, nil
	}
	return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
}

type memAssetFile struct {
	*bytes.Reader
	info memFileInfo
}

func (f *memAssetFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *memAssetFile) Close() error               { return nil }

type memAssetDir struct {
	info    memFileInfo
	entries []fs.DirEntry
	offset  int
}

func (d *memAssetDir) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *memAssetDir) Read([]byte) (int, error)   { return 0, errors.New("is a directory") }
func (d *memAssetDir) Close() error               { return nil }
func (d *memAssetDir) ReadDir(n int) ([]fs.DirEntry, error) {
	if d.offset >= len(d.entries) {
		if n <= 0 {
			return nil, nil
		}
		return nil, io.EOF
	}
	if n <= 0 || d.offset+n > len(d.entries) {
		out := d.entries[d.offset:]
		d.offset = len(d.entries)
		return out, nil
	}
	out := d.entries[d.offset : d.offset+n]
	d.offset += n
	return out, nil
}

type memFileInfo struct {
	name  string
	size  int64
	isDir bool
}

func (fi memFileInfo) Name() string { return fi.name }
func (fi memFileInfo) Size() int64  { return fi.size }
func (fi memFileInfo) Mode() fs.FileMode {
	if fi.isDir {
		return fs.ModeDir | 0o555
	}
	return 0o444
}
func (fi memFileInfo) ModTime() time.Time { return time.Time{} }
func (fi memFileInfo) IsDir() bool        { return fi.isDir }
func (fi memFileInfo) Sys() any           { return nil }

type memDirEntry struct {
	name  string
	size  int64
	isDir bool
}

func (de memDirEntry) Name() string { return de.name }
func (de memDirEntry) IsDir() bool  { return de.isDir }
func (de memDirEntry) Type() fs.FileMode {
	if de.isDir {
		return fs.ModeDir
	}
	return 0
}
func (de memDirEntry) Info() (fs.FileInfo, error) {
	return memFileInfo(de), nil
}
