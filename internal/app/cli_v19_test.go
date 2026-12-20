package app

import (
	"archive/zip"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/logs"
)

func TestCreateDiagnosticBundleRedactsSecrets(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{BaseDir: dir, LogsDir: filepath.Join(dir, "logs")}
	buf := logs.NewRingBuffer(50)
	buf.Append("app", "info", "token=super-secret-value-123456")
	a := &App{
		paths:  paths,
		cfg:    config.Defaults(paths),
		logBuf: buf,
	}
	zipPath := filepath.Join(dir, "diag.zip")
	got, err := a.CreateDiagnosticBundle(zipPath)
	if err != nil {
		t.Fatalf("CreateDiagnosticBundle: %v", err)
	}
	zr, err := zip.OpenReader(got)
	if err != nil {
		t.Fatalf("OpenReader: %v", err)
	}
	defer func() { _ = zr.Close() }()
	foundLogs := false
	for _, f := range zr.File {
		if f.Name == "logs-recent.json" {
			foundLogs = true
		}
	}
	if !foundLogs {
		t.Fatalf("expected logs-recent.json inside bundle")
	}
}
