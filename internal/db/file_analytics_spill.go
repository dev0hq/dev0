package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sync"
)

// AnalyticsSpillThresholdBytes is the cumulative input byte threshold (64 MiB) beyond which
// analytics queries spill temporary SQLite tables from :memory: to a 0600 temp file on disk.
const AnalyticsSpillThresholdBytes int64 = 64 << 20

// AnalyticsSpillHandle owns an analytics SQLite connection (either in-memory or a temp file on disk)
// and guarantees cleanup of the temp database and any sidecar files on Close.
type AnalyticsSpillHandle struct {
	DB             *sql.DB
	Path           string
	Spilled        bool
	ThresholdBytes int64
	once           sync.Once
	closeErr       error
}

// SumAnalyticsSourceBytes computes the total regular file size across sources.
func SumAnalyticsSourceBytes(sources []AnalyticsSourceSpec) (int64, error) {
	var total int64
	for _, src := range sources {
		_, info, err := validateAnalyticsFilePath(src.Path)
		if err != nil {
			return 0, err
		}
		total += info.Size()
	}
	return total, nil
}

// OpenAnalyticsSpillDB opens an in-memory SQLite engine when totalInputBytes <= thresholdBytes,
// or spills to a 0600 temporary SQLite file when totalInputBytes exceeds thresholdBytes.
// Passing thresholdBytes <= 0 defaults to AnalyticsSpillThresholdBytes (64 MiB).
func OpenAnalyticsSpillDB(totalInputBytes, thresholdBytes int64) (*AnalyticsSpillHandle, error) {
	if thresholdBytes <= 0 {
		thresholdBytes = AnalyticsSpillThresholdBytes
	}
	if totalInputBytes <= thresholdBytes {
		mem, err := sql.Open("sqlite", ":memory:")
		if err != nil {
			return nil, fmt.Errorf("open in-memory analytics engine: %w", err)
		}
		mem.SetMaxOpenConns(1)
		return &AnalyticsSpillHandle{
			DB:             mem,
			Spilled:        false,
			ThresholdBytes: thresholdBytes,
		}, nil
	}

	tmp, err := os.CreateTemp("", "dev0-analytics-spill-*.sqlite")
	if err != nil {
		return nil, fmt.Errorf("create analytics spill file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanupFile := func() {
		_ = removeSpillFiles(tmpPath)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanupFile()
		return nil, fmt.Errorf("restrict analytics spill file permissions: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanupFile()
		return nil, fmt.Errorf("prepare analytics spill file: %w", err)
	}

	conn, err := sql.Open("sqlite", tmpPath)
	if err != nil {
		cleanupFile()
		return nil, fmt.Errorf("open analytics spill engine: %w", err)
	}
	conn.SetMaxOpenConns(1)
	for _, pragma := range []string{
		`PRAGMA temp_store = FILE`,
		`PRAGMA journal_mode = DELETE`,
		`PRAGMA synchronous = OFF`,
	} {
		if _, err := conn.ExecContext(context.Background(), pragma); err != nil {
			_ = conn.Close()
			cleanupFile()
			return nil, fmt.Errorf("configure analytics spill engine: %w", err)
		}
	}
	return &AnalyticsSpillHandle{
		DB:             conn,
		Path:           tmpPath,
		Spilled:        true,
		ThresholdBytes: thresholdBytes,
	}, nil
}

// Close closes the SQLite connection and removes any spilled temporary database and sidecars.
// Safe to call multiple times.
func (h *AnalyticsSpillHandle) Close() error {
	if h == nil {
		return nil
	}
	h.once.Do(func() {
		var errs []error
		if h.DB != nil {
			if err := h.DB.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		if h.Spilled && h.Path != "" {
			if err := removeSpillFiles(h.Path); err != nil {
				errs = append(errs, err)
			}
		}
		h.closeErr = errors.Join(errs...)
	})
	return h.closeErr
}

// RunWithAnalyticsSpillDB opens an analytics SQLite handle (spilling if totalInputBytes > thresholdBytes),
// executes fn, and guarantees cleanup on both success and error.
func RunWithAnalyticsSpillDB(totalInputBytes, thresholdBytes int64, fn func(*AnalyticsSpillHandle) error) error {
	h, err := OpenAnalyticsSpillDB(totalInputBytes, thresholdBytes)
	if err != nil {
		return err
	}
	fnErr := fn(h)
	closeErr := h.Close()
	if fnErr != nil {
		return fnErr
	}
	return closeErr
}

func removeSpillFiles(base string) error {
	var errs []error
	for _, p := range []string{base, base + "-wal", base + "-shm", base + "-journal"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
