package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/workspace"
)

func TestSaveScheduledJobValidatesWorkDir(t *testing.T) {
	a, _ := newTestApp(t)
	svcAPI := testMod[*ServicesModule](t, a, "services").api

	validDir := t.TempDir()
	filePath := filepath.Join(validDir, "not-a-dir.txt")
	if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	badDirs := []string{
		`\\evil-server\share\dir`,
		`//evil-server/share/dir`,
		`\\.\pipe\dev0`,
		`../escape`,
		validDir + string(filepath.Separator) + ".." + string(filepath.Separator) + filepath.Base(validDir),
		filepath.Join(validDir, "does-not-exist"),
		filePath,
		validDir + "\nEVIL",
	}
	for _, bad := range badDirs {
		_, err := svcAPI.SaveScheduledJob(services.ScheduledJob{
			Name:     "bad-job",
			Command:  "echo hi",
			WorkDir:  bad,
			Schedule: "@hourly",
			Enabled:  true,
		})
		if err == nil {
			t.Errorf("expected SaveScheduledJob to reject workDir %q", bad)
		}
	}

	// Empty workDir is allowed.
	j1, err := svcAPI.SaveScheduledJob(services.ScheduledJob{
		Name:     "no-dir-job",
		Command:  "echo hi",
		WorkDir:  "",
		Schedule: "@hourly",
		Enabled:  true,
	})
	if err != nil || j1.ID == "" || j1.WorkDir != "" {
		t.Fatalf("expected empty workDir accepted, got job=%+v err=%v", j1, err)
	}

	// Valid existing directory is accepted and canonicalized.
	j2, err := svcAPI.SaveScheduledJob(services.ScheduledJob{
		Name:     "valid-dir-job",
		Command:  "echo hi",
		WorkDir:  validDir,
		Schedule: "@hourly",
		Enabled:  true,
	})
	if err != nil || j2.ID == "" || j2.WorkDir == "" {
		t.Fatalf("expected valid workDir accepted, got job=%+v err=%v", j2, err)
	}
}

func TestCreateSiteScaffoldEmitsValidWorkspaceManifestV4(t *testing.T) {
	a, _ := newTestApp(t)
	sitesAPI := testMod[*SitesModule](t, a, "sites").api

	for _, kind := range []string{"php", "laravel", "go", "node", "static"} {
		name := "scaffold-" + kind
		site, err := sitesAPI.CreateSiteScaffold(name, kind)
		if err != nil {
			t.Fatalf("CreateSiteScaffold(%s) failed: %v", kind, err)
		}
		manifest, needsMig, err := config.LoadWorkspaceManifest(site.Path)
		if err != nil || manifest == nil || needsMig {
			t.Fatalf("LoadWorkspaceManifest(%s): manifest=%+v needsMig=%v err=%v", kind, manifest, needsMig, err)
		}
		if manifest.SchemaVersion != config.WorkspaceSchemaVersionV4 {
			t.Fatalf("expected schemaVersion 4 for %s, got %d", kind, manifest.SchemaVersion)
		}
		insp, err := workspace.Inspect(site.Path, nil)
		if err != nil || !insp.HasManifest || !insp.NeedsMigration {
			t.Fatalf("workspace.Inspect(%s): insp=%+v err=%v", kind, insp, err)
		}
		doc, err := workspace.Doctor(site.Path, nil, nil)
		if err != nil || !doc.OK {
			t.Fatalf("workspace.Doctor(%s): doc=%+v err=%v", kind, doc, err)
		}
	}
}
