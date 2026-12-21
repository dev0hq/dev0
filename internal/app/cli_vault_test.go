package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/workspace"
)

func TestCLIVaultSealUnsealStatusZeroPlaintext(t *testing.T) {
	wsDir := t.TempDir()
	envFile := filepath.Join(t.TempDir(), "team.env")
	secretDBPass := "super-secret-db-pass-98765"
	secretAPIKey := "sk_live_never_print_this_value"
	passphrase := "strong-team-vault-passphrase-2026"

	envContent := "# team secrets\nDB_PASSWORD=\"" + secretDBPass + "\"\nexport API_KEY=" + secretAPIKey + "\n"
	if err := os.WriteFile(envFile, []byte(envContent), 0o600); err != nil {
		t.Fatal(err)
	}

	ringA := newMemSecrets()
	ioDeps := cliVaultIO{
		getenv: func(k string) string {
			if k == "DEV0_VAULT_PASSPHRASE" {
				return passphrase
			}
			return ""
		},
	}

	// 1. Seal from --from-env into .dev0.vault + ringA.
	sealAny, err := runCLIVaultWithIO([]string{"seal", "--dir", wsDir, "--from-env", envFile}, ringA, ioDeps)
	if err != nil {
		t.Fatalf("vault seal failed: %v", err)
	}
	sealRes, ok := sealAny.(CLIVaultResult)
	if !ok {
		t.Fatalf("expected CLIVaultResult, got %T", sealAny)
	}
	if sealRes.Action != "seal" || sealRes.SecretCount != 2 || !sealRes.StoredInRing {
		t.Fatalf("unexpected seal result: %+v", sealRes)
	}
	if !reflect.DeepEqual(sealRes.Keys, []string{"API_KEY", "DB_PASSWORD"}) {
		t.Fatalf("unexpected sealed keys: %v", sealRes.Keys)
	}

	// Formatted CLI JSON output must NEVER contain plaintext secrets or passphrase.
	stdout, stderr, code := FormatCLIResponse("vault", sealRes, nil, false)
	if code != 0 || stderr != "" {
		t.Fatalf("FormatCLIResponse seal: code=%d stderr=%q", code, stderr)
	}
	for _, sensitive := range []string{secretDBPass, secretAPIKey, passphrase} {
		if strings.Contains(string(stdout), sensitive) {
			t.Fatalf("seal CLI output leaked sensitive value %q:\n%s", sensitive, stdout)
		}
	}

	// 2. Unseal into a fresh OS keyring (ringB) via --passphrase-stdin.
	ringB := newMemSecrets()
	unsealAny, err := runCLIVaultWithIO(
		[]string{"unseal", "--dir", wsDir, "--passphrase-stdin"},
		ringB,
		cliVaultIO{stdin: strings.NewReader(passphrase + "\n")},
	)
	if err != nil {
		t.Fatalf("vault unseal failed: %v", err)
	}
	unsealRes := unsealAny.(CLIVaultResult)
	if unsealRes.Action != "unseal" || unsealRes.SecretCount != 2 || !unsealRes.StoredInRing {
		t.Fatalf("unexpected unseal result: %+v", unsealRes)
	}
	stdoutUnseal, _, code := FormatCLIResponse("vault", unsealRes, nil, false)
	if code != 0 {
		t.Fatalf("FormatCLIResponse unseal code=%d", code)
	}
	for _, sensitive := range []string{secretDBPass, secretAPIKey, passphrase} {
		if strings.Contains(string(stdoutUnseal), sensitive) {
			t.Fatalf("unseal CLI output leaked sensitive value %q:\n%s", sensitive, stdoutUnseal)
		}
	}

	// Verify decrypted secrets landed in ringB under the canonical workspace vault refs.
	canon, err := workspace.CanonicalProjectPath(wsDir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ringB.Get(workspaceVaultSecretRef(canon, "DB_PASSWORD")); err != nil || got != secretDBPass {
		t.Fatalf("ringB DB_PASSWORD = (%q, %v), want %q", got, err, secretDBPass)
	}
	if got, err := ringB.Get(workspaceVaultSecretRef(canon, "API_KEY")); err != nil || got != secretAPIKey {
		t.Fatalf("ringB API_KEY = (%q, %v), want %q", got, err, secretAPIKey)
	}

	// 3. Status reports vault existence and key names only (zero plaintext).
	stAny, err := runCLIVaultWithIO([]string{"status", "--dir", wsDir}, ringB, cliVaultIO{})
	if err != nil {
		t.Fatalf("vault status failed: %v", err)
	}
	st := stAny.(CLIVaultStatus)
	if !st.VaultExists || st.SizeBytes <= 0 || !reflect.DeepEqual(st.UnsealedKeys, []string{"API_KEY", "DB_PASSWORD"}) {
		t.Fatalf("unexpected vault status: %+v", st)
	}
	rawSt, _ := json.Marshal(st)
	for _, sensitive := range []string{secretDBPass, secretAPIKey, passphrase} {
		if strings.Contains(string(rawSt), sensitive) {
			t.Fatalf("status output leaked sensitive value %q", sensitive)
		}
	}
}

func TestCLIVaultSealFromJSONAndEnvKeyAndPassphraseFile(t *testing.T) {
	wsDir := t.TempDir()
	jsonPath := filepath.Join(t.TempDir(), "secrets.json")
	if err := os.WriteFile(jsonPath, []byte(`{"STRIPE_KEY":"sk_test_json_secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	passFile := filepath.Join(t.TempDir(), "pass.txt")
	if err := os.WriteFile(passFile, []byte("file-passphrase-12345\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ring := newMemSecrets()
	resAny, err := runCLIVaultWithIO(
		[]string{"seal", "--dir", wsDir, "--from-json", jsonPath, "--key", "EXTRA_TOKEN", "--passphrase-file", passFile},
		ring,
		cliVaultIO{
			getenv: func(k string) string {
				if k == "EXTRA_TOKEN" {
					return "tok_extra_secret"
				}
				return ""
			},
		},
	)
	if err != nil {
		t.Fatalf("seal from json+key+passphrase-file failed: %v", err)
	}
	res := resAny.(CLIVaultResult)
	if !reflect.DeepEqual(res.Keys, []string{"EXTRA_TOKEN", "STRIPE_KEY"}) {
		t.Fatalf("unexpected sealed keys: %v", res.Keys)
	}

	// Wrong passphrase fails closed without touching keyring.
	ringWrong := newMemSecrets()
	if _, err := runCLIVaultWithIO(
		[]string{"unseal", "--dir", wsDir, "--passphrase-stdin"},
		ringWrong,
		cliVaultIO{stdin: strings.NewReader("wrong-passphrase-12345\n")},
	); err == nil {
		t.Fatal("expected unseal with wrong passphrase to fail")
	}
	if len(ringWrong.data) != 0 {
		t.Fatalf("expected keyring untouched on failed unseal, got %d entries", len(ringWrong.data))
	}
}

func TestCLIVaultValidationAndCoreRegistration(t *testing.T) {
	a := newCLITestApp(t)
	a.secrets = newMemSecrets()

	found := false
	for _, cmd := range a.coreCLICommands() {
		if cmd.Name == CLIVaultCommandName {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected 'vault' command registered in coreCLICommands()")
	}

	if _, ok, err := a.runCoreCLI("vault", nil); !ok || err == nil {
		t.Fatalf("expected usage error for empty vault args, got ok=%v err=%v", ok, err)
	}
	if _, ok, err := a.runCoreCLI("vault", []string{"bogus"}); !ok || err == nil {
		t.Fatalf("expected error for unknown vault subcommand, got ok=%v err=%v", ok, err)
	}
	if _, ok, err := a.runCoreCLI("vault", []string{"seal", "--passphrase", "plaintext-on-argv"}); !ok || err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("expected argv passphrase rejection, got ok=%v err=%v", ok, err)
	}
	// Dispatch through App.runCoreCLI("vault", ["status", dir]) succeeds on an empty workspace dir.
	emptyDir := t.TempDir()
	res, ok, err := a.runCoreCLI("vault", []string{"status", "--dir", emptyDir})
	if !ok || err != nil {
		t.Fatalf("runCoreCLI vault status: ok=%v err=%v", ok, err)
	}
	st := res.(CLIVaultStatus)
	if st.VaultExists || filepath.Base(st.VaultPath) != config.WorkspaceVaultFilename {
		t.Fatalf("unexpected empty vault status: %+v", st)
	}
}
