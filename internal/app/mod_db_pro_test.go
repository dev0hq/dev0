package app

import (
	"context"
	"path/filepath"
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
	v1Path := filepath.Join(dir, "legacy.sql.gz.enc")
	if _, err := api.ExportEncryptedDBBackup(srcConn.ID, db.SQLExportOptions{
		OutPath:            v1Path,
		IncludeDropTable:   true,
		IncludeCreateTable: true,
		IncludeData:        true,
	}, secrets.data[ref]); err != nil {
		t.Fatalf("ExportEncryptedDBBackup v1: %v", err)
	}
	hdr1, err := api.InspectEncryptedDBBackup(v1Path)
	if err != nil || hdr1.Format != "DEV0ENC1" {
		t.Fatalf("expected DEV0ENC1 header, got %+v err=%v", hdr1, err)
	}
	if _, err := api.RestoreEncryptedDBBackupV2(tgtConn.ID, v1Path, ref, false); err != nil {
		t.Fatalf("RestoreEncryptedDBBackupV2 on DEV0ENC1: %v", err)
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
