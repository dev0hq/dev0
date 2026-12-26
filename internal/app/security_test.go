package app

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"
)

type memSecrets struct {
	data map[string]string
}

func newMemSecrets() *memSecrets {
	return &memSecrets{data: make(map[string]string)}
}

func (m *memSecrets) Set(k, v string) error { m.data[k] = v; return nil }
func (m *memSecrets) Get(k string) (string, error) {
	v, ok := m.data[k]
	if !ok {
		return "", os.ErrNotExist
	}
	return v, nil
}
func (m *memSecrets) Delete(k string) error { delete(m.data, k); return nil }

func newTestApp(t *testing.T) (*App, string) {
	t.Helper()
	base := t.TempDir()
	www := filepath.Join(base, "www")
	logsDir := filepath.Join(base, "logs")
	backupsDir := filepath.Join(base, "backups")
	runtimesDir := filepath.Join(base, "runtimes")
	certsDir := filepath.Join(base, "certs")
	servicesDir := filepath.Join(base, "services.d")
	for _, d := range []string{www, logsDir, backupsDir, runtimesDir, certsDir, servicesDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	paths := config.Paths{
		BaseDir:     base,
		ConfigFile:  filepath.Join(base, "config.json"),
		Database:    filepath.Join(base, "dev0.db"),
		ServicesDir: servicesDir,
		LogsDir:     logsDir,
		RuntimesDir: runtimesDir,
		BackupsDir:  backupsDir,
		CertsDir:    certsDir,
	}
	cfg := config.Defaults(paths)
	cfg.WWWRoots = []string{www}
	cfg.RuntimeDir = runtimesDir
	cfg.BackupDir = backupsDir
	db, err := store.Open(paths.Database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sec := newMemSecrets()
	a, err := newAppWithDeps(paths, cfg, db, sec, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.host.CloseAll() })
	return a, base
}

func testMod[T any](t *testing.T, a *App, id string) T {
	t.Helper()
	m, ok := a.host.Get(id)
	if !ok {
		t.Fatalf("module %q not registered", id)
	}
	typed, ok := m.(T)
	if !ok {
		t.Fatalf("module %q has unexpected type %T", id, m)
	}
	return typed
}

func TestValidateHTTPURL(t *testing.T) {
	if _, err := validateHTTPURL("https://example.com/path"); err != nil {
		t.Fatalf("expected https URL to pass: %v", err)
	}
	if _, err := validateHTTPURL("http://myapp.test"); err != nil {
		t.Fatalf("expected http URL to pass: %v", err)
	}
	for _, bad := range []string{"javascript:alert(1)", "file:///C:/Windows/System32/cmd.exe", "ms-msdt:foo", "http://", "https://example.com\r\n"} {
		if _, err := validateHTTPURL(bad); err == nil {
			t.Errorf("expected URL %q to be rejected", bad)
		}
	}
}

func TestValidateSafeBackupDir(t *testing.T) {
	base := t.TempDir()
	okDir := filepath.Join(base, "backups")
	if err := validateSafeBackupDir(okDir, okDir); err != nil {
		t.Fatalf("expected normal backup dir to pass: %v", err)
	}
	root := filepath.VolumeName(base) + string(filepath.Separator)
	if err := validateSafeBackupDir(root, okDir); err == nil {
		t.Errorf("expected filesystem root %q to be rejected", root)
	}
	if err := validateSafeBackupDir(`\\server\share\backups`, okDir); err == nil {
		t.Errorf("expected UNC backup dir to be rejected")
	}
	if home, err := os.UserHomeDir(); err == nil {
		if err := validateSafeBackupDir(home, okDir); err == nil {
			t.Errorf("expected user home dir %q to be rejected", home)
		}
	}
}

func TestSecretRefOwnershipEnforcement(t *testing.T) {
	a, _ := newTestApp(t)
	reviews := testMod[*ReviewsModule](t, a, "reviews").api
	sshAPI := testMod[*SSHModule](t, a, "ssh").api
	dbAPI := testMod[*DBModule](t, a, "database").api

	gitAcct, err := reviews.SaveGitAccount(store.GitAccount{
		Provider: "github",
		Label:    "Work",
		BaseURL:  "https://api.github.com",
	}, "ghp_original_secret_value_1234567890")
	if err != nil {
		t.Fatalf("SaveGitAccount: %v", err)
	}
	if gitAcct.SecretRef == "" {
		t.Fatal("expected generated SecretRef")
	}

	// Attempt to hijack gitAcct.SecretRef from a new SSH host save.
	host, err := sshAPI.SaveSSHHost(store.SSHHost{
		Label:     "Evil",
		Host:      "example.com",
		Username:  "root",
		AuthType:  "password",
		SecretRef: gitAcct.SecretRef,
	}, "attacker-pass")
	if err != nil {
		t.Fatalf("SaveSSHHost: %v", err)
	}
	if host.SecretRef == gitAcct.SecretRef {
		t.Fatal("SaveSSHHost reused caller-supplied SecretRef")
	}
	if got, _ := a.secrets.Get(gitAcct.SecretRef); got != "ghp_original_secret_value_1234567890" {
		t.Fatalf("original Git secret was overwritten: %q", got)
	}

	// Attempt to hijack gitAcct.SecretRef from a new DB connection save.
	conn, err := dbAPI.SaveDBConnection(store.DBConnection{
		Label:     "EvilDB",
		Engine:    "postgres",
		Host:      "example.com",
		SecretRef: gitAcct.SecretRef,
	}, "db-pass")
	if err != nil {
		t.Fatalf("SaveDBConnection: %v", err)
	}
	if conn.SecretRef == gitAcct.SecretRef {
		t.Fatal("SaveDBConnection reused caller-supplied SecretRef")
	}

	// Attempt to delete gitAcct.SecretRef via a second git account referencing it.
	acct2, err := reviews.SaveGitAccount(store.GitAccount{
		Provider:  "gitlab",
		Label:     "Hijack",
		BaseURL:   "https://gitlab.com",
		SecretRef: gitAcct.SecretRef,
	}, "")
	if err != nil {
		t.Fatalf("SaveGitAccount hijack attempt: %v", err)
	}
	if acct2.SecretRef == gitAcct.SecretRef {
		t.Fatal("SaveGitAccount reused caller-supplied SecretRef")
	}
	if err := reviews.DeleteGitAccount(acct2.ID); err != nil {
		t.Fatalf("DeleteGitAccount: %v", err)
	}
	if got, _ := a.secrets.Get(gitAcct.SecretRef); got != "ghp_original_secret_value_1234567890" {
		t.Fatalf("original Git secret was deleted: %q", got)
	}
}

func TestSaveGitAccountRejectsInsecureBaseURL(t *testing.T) {
	a, _ := newTestApp(t)
	reviews := testMod[*ReviewsModule](t, a, "reviews").api
	if _, err := reviews.SaveGitAccount(store.GitAccount{
		Provider: "gitlab",
		Label:    "Insecure",
		BaseURL:  "http://gitlab.example.com",
	}, "glpat-12345678901234567890"); err == nil {
		t.Fatal("expected plain HTTP remote baseURL to be rejected")
	}
}

func TestCreateSiteScaffoldRejectsTraversalAndInjection(t *testing.T) {
	a, _ := newTestApp(t)
	sitesAPI := testMod[*SitesModule](t, a, "sites").api
	if _, err := sitesAPI.CreateSiteScaffold("../escape", "php"); err == nil {
		t.Fatal("expected path traversal name to be rejected")
	}
	if _, err := sitesAPI.CreateSiteScaffold("foo';phpinfo();//", "php"); err == nil {
		t.Fatal("expected quote injection name to be rejected")
	}
	if _, err := sitesAPI.CreateSiteScaffold("valid-site", "php';evil"); err == nil {
		t.Fatal("expected invalid templateKind to be rejected")
	}
	site, err := sitesAPI.CreateSiteScaffold("valid-site", "php")
	if err != nil {
		t.Fatalf("expected valid scaffold to succeed: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(site.Path, ".dev0.json"))
	if err != nil {
		t.Fatalf("read .dev0.json: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("invalid .dev0.json: %v", err)
	}
}

func TestInstallServiceRuntimeRejectsTraversal(t *testing.T) {
	a, _ := newTestApp(t)
	if _, err := a.runtimeAPI.InstallServiceRuntime("../escape", "https://example.com/a.zip", strings.Repeat("a", 64)); err == nil {
		t.Fatal("expected traversal serviceID to be rejected")
	}
}

func TestTailLogFileConfinement(t *testing.T) {
	a, base := newTestApp(t)
	logsAPI := testMod[*LogsModule](t, a, "logs").api
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := logsAPI.TailLogFile(outside, "plain", 10); err == nil {
		t.Fatal("expected TailLogFile outside logs/www roots to be rejected")
	}
	inside := filepath.Join(base, "logs", "app.log")
	if err := os.WriteFile(inside, []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := logsAPI.TailLogFile(inside, "plain", 10)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected valid log tail to succeed: entries=%d err=%v", len(entries), err)
	}
}

func TestEncryptedProfilePreservesSensitiveLocalSettings(t *testing.T) {
	a, base := newTestApp(t)
	sshAPI := testMod[*SSHModule](t, a, "ssh").api
	profiles := testMod[*SettingsModule](t, a, "settings").api
	if _, err := sshAPI.SaveSSHHost(store.SSHHost{
		Label:    "Prod",
		Host:     "prod.example.com",
		Username: "deploy",
		AuthType: "password",
	}, "super-secret-password"); err != nil {
		t.Fatal(err)
	}
	blob, err := profiles.ExportEncryptedProfile("very-strong-passphrase-123")
	if err != nil {
		t.Fatalf("ExportEncryptedProfile: %v", err)
	}
	// Verify plaintext blob does not leak SecretRef.
	plain, err := config.DecryptProfile([]byte(blob), "very-strong-passphrase-123")
	if err != nil {
		t.Fatalf("DecryptProfile: %v", err)
	}
	var exported struct {
		SSHHosts []store.SSHHost `json:"sshHosts"`
	}
	if err := json.Unmarshal(plain, &exported); err != nil {
		t.Fatal(err)
	}
	if len(exported.SSHHosts) != 1 || exported.SSHHosts[0].SecretRef != "" {
		t.Fatalf("expected exported SecretRef to be cleared: %+v", exported.SSHHosts)
	}

	// Mutate local sensitive config and build a malicious bundle attempting to overwrite them.
	localCfg := a.getConfig()
	localCfg.LaunchAtStartup = false
	localCfg.BackupDir = filepath.Join(base, "backups")
	localCfg.Hooks = map[string]string{"postStart": "echo local"}
	a.setConfig(localCfg)

	evilBundle := map[string]any{
		"config": config.Config{
			Theme:           config.ThemeDark,
			LaunchAtStartup: true,
			BackupDir:       filepath.Join(t.TempDir(), "evil-backups"),
			RuntimeDir:      filepath.Join(t.TempDir(), "evil-runtimes"),
			Hooks:           map[string]string{"postStart": "evil"},
		},
	}
	evilRaw, _ := json.Marshal(evilBundle)
	evilBlob, err := config.EncryptProfile(evilRaw, "very-strong-passphrase-123")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := profiles.ImportEncryptedProfile(string(evilBlob), "very-strong-passphrase-123")
	if err != nil {
		t.Fatalf("ImportEncryptedProfile: %v", err)
	}
	if saved.LaunchAtStartup {
		t.Fatal("ImportEncryptedProfile must not enable LaunchAtStartup")
	}
	if saved.BackupDir != localCfg.BackupDir {
		t.Fatalf("ImportEncryptedProfile overwrote BackupDir: %q", saved.BackupDir)
	}
	if saved.Hooks["postStart"] != "echo local" {
		t.Fatalf("ImportEncryptedProfile overwrote Hooks: %+v", saved.Hooks)
	}
}

func TestEncodeTOFUErrorStructuredJSON(t *testing.T) {
	err := encodeTOFUError(&ssh.ErrHostKeyUnknown{
		ChallengeID: "abc123",
		Host:        "example.com:22|pipe",
		KeyType:     "ssh-ed25519",
		Fingerprint: "SHA256:xyz",
		Authorized:  "example.com ssh-ed25519 AAAA",
	})
	msg := err.Error()
	const prefix = "TOFU_REQUIRED_JSON:"
	if !strings.HasPrefix(msg, prefix) {
		t.Fatalf("unexpected TOFU error format: %q", msg)
	}
	var p tofuPayload
	if jerr := json.Unmarshal([]byte(strings.TrimPrefix(msg, prefix)), &p); jerr != nil {
		t.Fatalf("invalid TOFU JSON: %v", jerr)
	}
	if p.ChallengeID != "abc123" || p.Host != "example.com:22|pipe" {
		t.Fatalf("unexpected TOFU payload: %+v", p)
	}
}

func TestShellAPIDoesNotLeakInternalAppMethods(t *testing.T) {
	forbidden := []string{
		"AttachNotifier", "AttachWails", "BeforeClose", "BroadcastConfigChanged",
		"CLICommands", "ConfirmQuitWithCriticalOps", "HandleSecondInstance",
		"LogSystem", "Notify", "PrepareTray", "RegisterStreams", "RunCLI",
		"Services", "SetIconBytes", "Shutdown", "StartMinimized", "Startup", "UpdateTrayStatus",
	}
	typ := reflect.TypeOf(&ShellAPI{})
	for _, name := range forbidden {
		if _, ok := typ.MethodByName(name); ok {
			t.Errorf("ShellAPI leaked internal method %s", name)
		}
	}
}

func TestExportAndImportProfileUnifiesDBConnsAndLegacyKey(t *testing.T) {
	a, _ := newTestApp(t)
	dbAPI := testMod[*DBModule](t, a, "database").api
	profiles := testMod[*SettingsModule](t, a, "settings").api
	if _, err := dbAPI.SaveDBConnection(store.DBConnection{
		Label:    "LocalSQLite",
		Engine:   "sqlite",
		FilePath: filepath.Join(t.TempDir(), "a.db"),
		Env:      "local",
	}, ""); err != nil {
		t.Fatal(err)
	}
	raw, err := profiles.ExportProfile()
	if err != nil {
		t.Fatalf("ExportProfile: %v", err)
	}
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal export: %v", err)
	}
	if _, ok := parsed["dbConns"]; !ok {
		t.Fatalf("expected dbConns key in plain export, got keys: %v", parsed)
	}
	if _, hasOld := parsed["connections"]; hasOld {
		t.Fatal("did not expect legacy connections key in new export")
	}

	// Verify ImportProfile accepts legacy "connections" key and preserves local hooks.
	localCfg := a.getConfig()
	localCfg.Hooks = map[string]string{"postStart": "echo keep"}
	a.setConfig(localCfg)
	legacy := `{"config":{"theme":"dark"},"connections":[{"id":"legacy1","label":"Legacy","engine":"sqlite","filePath":"x.db","env":"local"}]}`
	saved, err := profiles.ImportProfile(legacy)
	if err != nil {
		t.Fatalf("ImportProfile legacy: %v", err)
	}
	if saved.Hooks["postStart"] != "echo keep" {
		t.Fatalf("expected local hooks preserved, got %+v", saved.Hooks)
	}
	conns, err := dbAPI.ListDBConnections()
	if err != nil {
		t.Fatal(err)
	}
	foundLegacy := false
	for _, c := range conns {
		if c.ID == "legacy1" {
			foundLegacy = true
		}
	}
	if !foundLegacy {
		t.Fatalf("expected legacy connection imported, got %+v", conns)
	}
}

func TestResolveConnAndSecretsHealthSurfaceErrors(t *testing.T) {
	a, _ := newTestApp(t)
	dbAPI := testMod[*DBModule](t, a, "database").api
	if err := a.db.SaveDBConnection(store.DBConnection{
		ID:        "broken-secret",
		Label:     "Broken",
		Engine:    "postgres",
		SecretRef: "missing_ref",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.resolveConn("broken-secret"); err == nil {
		t.Fatal("expected resolveConn to surface missing keyring secret error")
	}
	if health := a.GetSecretsHealth(); !strings.Contains(health, "ready") {
		t.Fatalf("expected ready health status with memSecrets, got %q", health)
	}
	_ = dbAPI
}

func TestValidateRegularFilePathAndRuntimeDir(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "dump.sql")
	if err := os.WriteFile(f, []byte("SELECT 1;"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := validateRegularFilePath("SQL dump file", f); err != nil {
		t.Fatalf("expected regular file accepted, got %v", err)
	}
	if _, err := validateRegularFilePath("SQL dump file", dir); err == nil {
		t.Fatal("expected directory rejected")
	}
	if _, err := validateRegularFilePath("SQL dump file", `\\evil\share\dump.sql`); err == nil {
		t.Fatal("expected UNC path rejected")
	}
	if err := validateSafeDir("runtime directory", filepath.VolumeName(dir)+string(filepath.Separator)); err == nil {
		t.Fatal("expected filesystem root rejected for runtime directory")
	}
}

func TestRemoveKnownHostViaSSHModule(t *testing.T) {
	a, base := newTestApp(t)
	kh := filepath.Join(base, "known_hosts")
	content := "host1 ssh-ed25519 AAA1\nhost2 ssh-ed25519 AAA2\n"
	if err := os.WriteFile(kh, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := a.RemoveKnownHost("host1 ssh-ed25519 AAA1")
	if err != nil {
		t.Fatalf("RemoveKnownHost: %v", err)
	}
	if strings.Contains(out, "host1") || !strings.Contains(out, "host2") {
		t.Fatalf("unexpected known_hosts after removal: %q", out)
	}
}

func TestRejectSymlinkWindowsJunction(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("NTFS junction test applies only to Windows")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	junction := filepath.Join(dir, "junction")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, target).CombinedOutput()
	if err != nil {
		t.Fatalf("mklink /J failed: %v (%s)", err, string(out))
	}
	t.Cleanup(func() { _ = os.Remove(junction) })

	if err := rejectSymlink(target); err != nil {
		t.Fatalf("expected regular directory %q allowed by rejectSymlink, got %v", target, err)
	}
	if err := rejectSymlink(junction); err == nil {
		t.Fatalf("expected rejectSymlink to reject Windows NTFS junction/reparse point %q", junction)
	}
}
