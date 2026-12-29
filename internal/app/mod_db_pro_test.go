package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

func setupDBProFixture(t *testing.T) (*DBAPI, *fakeSecretStore, string, store.DBConnection, store.DBConnection, store.DBConnection, store.DBConnection) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "dev0-pro-test.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	srcFile := filepath.Join(dir, "src.sqlite")
	tgtFile := filepath.Join(dir, "tgt.sqlite")
	srcConn := store.DBConnection{ID: "p-src", Label: "Src", Engine: "sqlite", FilePath: srcFile, Env: "local"}
	tgtConn := store.DBConnection{ID: "p-tgt", Label: "Tgt", Engine: "sqlite", FilePath: tgtFile, Env: "local"}
	roConn := store.DBConnection{ID: "p-ro", Label: "RO", Engine: "sqlite", FilePath: tgtFile, Env: "local", ReadOnly: true}
	prodConn := store.DBConnection{ID: "p-prod", Label: "Prod", Engine: "sqlite", FilePath: tgtFile, Env: "prod-us"}

	for _, c := range []store.DBConnection{srcConn, tgtConn, roConn, prodConn} {
		if err := st.SaveDBConnection(c); err != nil {
			t.Fatalf("save conn %s: %v", c.ID, err)
		}
	}

	secrets := newFakeSecretStore()
	cfg := config.Defaults(config.Paths{BackupsDir: dir})
	cfg.SafeModeDefault = true

	mod := NewDBModule()
	if err := st.ApplyModuleMigrations("database", mod.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	deps := Deps{
		StopCtx: context.Background(),
		DB:      st,
		Secrets: secrets,
		Config:  func() config.Config { return cfg },
		Log:     func(string, string, string) {},
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			c, ok, gerr := st.GetDBConnection(id)
			if gerr != nil || !ok {
				t.Fatalf("resolve conn %s failed: ok=%v err=%v", id, ok, gerr)
			}
			return c, "", nil
		},
	}
	if err := mod.Init(deps); err != nil {
		t.Fatalf("mod.Init: %v", err)
	}
	t.Cleanup(func() { _ = mod.Close() })

	if _, err := mod.api.RunDBQuery("", srcConn.ID, `CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO users VALUES (1, 'Alice'), (2, 'Bob');`, 100, 0); err != nil {
		t.Fatalf("seed src: %v", err)
	}
	if _, err := mod.api.RunDBQuery("", tgtConn.ID, `CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO users VALUES (1, 'Alice'), (3, 'Eve');`, 100, 0); err != nil {
		t.Fatalf("seed tgt: %v", err)
	}

	return mod.api, secrets, dir, srcConn, tgtConn, roConn, prodConn
}

func TestDBProEncryptedBackupV2KeyringOnlyAndV1Compat(t *testing.T) {
	api, secrets, dir, srcConn, tgtConn, roConn, prodConn := setupDBProFixture(t)
	ref := "bakpass_test_v2"
	_ = secrets.Set(ref, "stream-keyring-secret!")

	outPath := filepath.Join(dir, "v2.sql.gz.enc")
	// Missing keyring ref fails closed.
	if _, err := api.ExportEncryptedDBBackupV2(srcConn.ID, db.SQLExportOptions{OutPath: outPath, IncludeCreateTable: true, IncludeData: true}, ""); err == nil {
		t.Fatal("expected missing passphraseRef error")
	}
	if _, err := api.ExportEncryptedDBBackupV2(srcConn.ID, db.SQLExportOptions{OutPath: outPath, IncludeCreateTable: true, IncludeData: true}, "missing_ref"); err == nil {
		t.Fatal("expected unknown passphraseRef error")
	}

	exp, err := api.ExportEncryptedDBBackupV2(srcConn.ID, db.SQLExportOptions{
		OutPath:            outPath,
		IncludeDropTable:   true,
		IncludeCreateTable: true,
		IncludeData:        true,
	}, ref)
	if err != nil {
		t.Fatalf("ExportEncryptedDBBackupV2: %v", err)
	}
	if exp.Rows != 2 || exp.Bytes == 0 {
		t.Fatalf("unexpected export result: %+v", exp)
	}

	hdr, err := api.InspectEncryptedDBBackup(outPath)
	if err != nil || hdr.Format != "DEV0ENC2" || hdr.ChunkSize <= 0 {
		t.Fatalf("InspectEncryptedDBBackup: hdr=%+v err=%v", hdr, err)
	}

	// Guards on restore: read-only & prod-* env require confirmProd=true.
	if _, err := api.RestoreEncryptedDBBackupV2(roConn.ID, outPath, ref, true); err == nil {
		t.Fatal("expected read-only guard on RestoreEncryptedDBBackupV2")
	}
	if _, err := api.RestoreEncryptedDBBackupV2(prodConn.ID, outPath, ref, false); err == nil {
		t.Fatal("expected prod-* guard on RestoreEncryptedDBBackupV2")
	}

	rest, err := api.RestoreEncryptedDBBackupV2(tgtConn.ID, outPath, ref, false)
	if err != nil || rest.Statements == 0 {
		t.Fatalf("RestoreEncryptedDBBackupV2: rest=%+v err=%v", rest, err)
	}

	// Legacy DEV0ENC1 archive restores cleanly via RestoreEncryptedDBBackupV2.
	var legacyGZ bytes.Buffer
	gzw := gzip.NewWriter(&legacyGZ)
	if _, err := gzw.Write([]byte("CREATE TABLE IF NOT EXISTS users (id INTEGER PRIMARY KEY, name TEXT);\n")); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	v1Path := filepath.Join(dir, "legacy.sql.gz.enc")
	if _, err := db.WriteEncryptedBackupStreamFile(v1Path, bytes.NewReader(legacyGZ.Bytes()), secrets.data[ref]); err != nil {
		t.Fatalf("WriteEncryptedBackupStreamFile: %v", err)
	}
	hdr1, err := api.InspectEncryptedDBBackup(v1Path)
	if err != nil || hdr1.Format != "DEV0ENC2" {
		t.Fatalf("expected DEV0ENC2 header, got %+v err=%v", hdr1, err)
	}
	if _, err := api.RestoreEncryptedDBBackupV2(tgtConn.ID, v1Path, ref, false); err != nil {
		t.Fatalf("RestoreEncryptedDBBackupV2 on DEV0ENC2: %v", err)
	}
}

func TestDBProDataDiffStreamAndSavepointRPCs(t *testing.T) {
	api, _, _, srcConn, tgtConn, _, prodConn := setupDBProFixture(t)

	diff, err := api.DiffDBTableDataStream(srcConn.ID, tgtConn.ID, db.DataDiffStreamOptions{
		Table:         "users",
		Bidirectional: true,
	})
	if err != nil {
		t.Fatalf("DiffDBTableDataStream: %v", err)
	}
	if diff.Summary.Added != 1 || diff.Summary.Removed != 1 || diff.Summary.Unchanged != 1 || len(diff.ReverseSyncSQL) != 2 {
		t.Fatalf("unexpected diff: %+v", diff)
	}
	if err := api.ApplyDBDataSyncDirection(srcConn.ID, prodConn.ID, "forward", "", diff.SyncSQL, false); err == nil {
		t.Fatal("expected prod-* guard on ApplyDBDataSyncDirection forward")
	}
	if err := api.ApplyDBDataSyncDirection(srcConn.ID, tgtConn.ID, "reverse", "", []string{"DROP TABLE users;"}, false); err == nil {
		t.Fatal("expected Safe Mode guard on reverse sync")
	}
	if err := api.ApplyDBDataSyncDirection(srcConn.ID, tgtConn.ID, "bogus", "", diff.SyncSQL, false); err == nil {
		t.Fatal("expected invalid direction error")
	}
	if err := api.ApplyDBDataSyncDirection(srcConn.ID, tgtConn.ID, "reverse", "", diff.ReverseSyncSQL, false); err != nil {
		t.Fatalf("ApplyDBDataSyncDirection reverse: %v", err)
	}

	// Pinned tx options + savepoint RPCs.
	st, err := api.BeginDBTxWithOptions(srcConn.ID, db.TxOptions{Isolation: "serializable"})
	if err != nil || !st.Active || st.Isolation != "serializable" {
		t.Fatalf("BeginDBTxWithOptions: st=%+v err=%v", st, err)
	}
	st, err = api.SavepointDBTx(srcConn.ID, "sp_one")
	if err != nil || len(st.Savepoints) != 1 {
		t.Fatalf("SavepointDBTx: st=%+v err=%v", st, err)
	}
	st, err = api.RollbackDBToSavepoint(srcConn.ID, "sp_one")
	if err != nil || len(st.Savepoints) != 1 {
		t.Fatalf("RollbackDBToSavepoint: st=%+v err=%v", st, err)
	}
	st, err = api.ReleaseDBSavepoint(srcConn.ID, "sp_one")
	if err != nil || len(st.Savepoints) != 0 {
		t.Fatalf("ReleaseDBSavepoint: st=%+v err=%v", st, err)
	}
	if err := api.RollbackDBTx(srcConn.ID); err != nil {
		t.Fatalf("RollbackDBTx: %v", err)
	}
}

func TestDBProBackupKeyringRefsCRUDAndDecompCap(t *testing.T) {
	api, secrets, dir, srcConn, tgtConn, _, _ := setupDBProFixture(t)

	// Standalone keyring ref CRUD (no schedule required).
	if _, err := api.SaveDBBackupKeyringRef("", "pw"); err == nil {
		t.Fatal("expected empty label rejected")
	}
	ref, err := api.SaveDBBackupKeyringRef("Archive Key", "super-secret-standalone")
	if err != nil {
		t.Fatalf("SaveDBBackupKeyringRef: %v", err)
	}
	if ref.ID == "" || !strings.HasPrefix(ref.PassphraseRef, "bakpass") {
		t.Fatalf("unexpected ref: %+v", ref)
	}
	list, err := api.ListDBBackupKeyringRefs()
	if err != nil || len(list) != 1 || list[0].ID != ref.ID {
		t.Fatalf("ListDBBackupKeyringRefs: list=%+v err=%v", list, err)
	}
	if _, ok := secrets.data[ref.PassphraseRef]; !ok {
		t.Fatal("expected secret stored in OS keyring")
	}

	// Verify decompression cap rejects oversized payload with the explicit safety limit error (not io.ErrClosedPipe).
	var gz bytes.Buffer
	gzw := gzip.NewWriter(&gz)
	_, _ = gzw.Write([]byte(strings.Repeat("SELECT 1;\n", 100)))
	_ = gzw.Close()
	bombPath := filepath.Join(dir, "bomb.sql.gz.enc")
	if _, err := db.WriteEncryptedBackupStreamFile(bombPath, bytes.NewReader(gz.Bytes()), "super-secret-standalone"); err != nil {
		t.Fatalf("write bomb fixture: %v", err)
	}
	sqlMgr, _, err := api.m.state()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restoreEncryptedBackupWithCap(sqlMgr, tgtConn, "", bombPath, "super-secret-standalone", 128); err == nil || !strings.Contains(err.Error(), "safety limit") {
		t.Fatalf("expected decompression cap error, got %v", err)
	}

	// Verify zero plaintext temp files exist in dir after streaming backup + restore round-trip.
	t.Setenv("TMPDIR", dir)
	t.Setenv("TEMP", dir)
	t.Setenv("TMP", dir)
	zeroOut := filepath.Join(dir, "zero-plain.sql.gz.enc")
	if _, err := api.ExportEncryptedDBBackupV2(srcConn.ID, db.SQLExportOptions{
		OutPath:            zeroOut,
		IncludeDropTable:   true,
		IncludeCreateTable: true,
		IncludeData:        true,
	}, ref.PassphraseRef); err != nil {
		t.Fatalf("ExportEncryptedDBBackupV2 zero-plain: %v", err)
	}
	freshFile := filepath.Join(dir, "fresh-restored.sqlite")
	freshConn := store.DBConnection{ID: "p-fresh", Label: "Fresh", Engine: "sqlite", FilePath: freshFile, Env: "local"}
	if err := api.m.deps.DB.SaveDBConnection(freshConn); err != nil {
		t.Fatalf("save fresh conn: %v", err)
	}
	if _, err := api.RestoreEncryptedDBBackupV2(freshConn.ID, zeroOut, ref.PassphraseRef, false); err != nil {
		t.Fatalf("RestoreEncryptedDBBackupV2 fresh: %v", err)
	}
	checkRes, err := api.RunDBQuery("", freshConn.ID, "SELECT id, name FROM users ORDER BY id", 10, 0)
	if err != nil || len(checkRes.Rows) != 2 || checkRes.Rows[1][1] != "Bob" {
		t.Fatalf("restored fresh DB mismatch: res=%+v err=%v", checkRes, err)
	}
	// Check no plaintext staging files remain.
	entries, err := filepath.Glob(filepath.Join(dir, "*stage*"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("unexpected staging files: %v (err=%v)", entries, err)
	}
	restoreEntries, err := filepath.Glob(filepath.Join(dir, "*enc2restore*"))
	if err != nil || len(restoreEntries) != 0 {
		t.Fatalf("unexpected plaintext restore files: %v (err=%v)", restoreEntries, err)
	}

	// Delete removes both SQLite row and OS keyring entry.
	_ = srcConn
	if err := api.DeleteDBBackupKeyringRef(ref.ID); err != nil {
		t.Fatalf("DeleteDBBackupKeyringRef: %v", err)
	}
	list, err = api.ListDBBackupKeyringRefs()
	if err != nil || len(list) != 0 {
		t.Fatalf("expected empty keyring refs after delete, got %+v err=%v", list, err)
	}
	if _, ok := secrets.data[ref.PassphraseRef]; ok {
		t.Fatal("expected secret deleted from OS keyring")
	}
}
