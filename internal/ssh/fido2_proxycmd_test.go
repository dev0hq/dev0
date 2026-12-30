package ssh

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
	xssh "golang.org/x/crypto/ssh"
)

func appendSSHString(buf *bytes.Buffer, b []byte) {
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(b)))
	buf.Write(lenBuf[:])
	buf.Write(b)
}

func makeTestSKEd25519PubBlob(t *testing.T, app string) []byte {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	appendSSHString(&buf, []byte(KeyTypeSKEd25519))
	appendSSHString(&buf, pub)
	appendSSHString(&buf, []byte(app))
	return buf.Bytes()
}

func makeTestSKECDSAPubBlob(t *testing.T, app string) []byte {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// Uncompressed SEC1 point encoding: 0x04 || X(32) || Y(32)
	q, err := priv.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	appendSSHString(&buf, []byte(KeyTypeSKECDSA))
	appendSSHString(&buf, []byte("nistp256"))
	appendSSHString(&buf, q)
	appendSSHString(&buf, []byte(app))
	return buf.Bytes()
}

func makeTestOpenSSHPrivateKeyPEM(pubBlob []byte) []byte {
	var body bytes.Buffer
	body.WriteString("openssh-key-v1\x00")
	appendSSHString(&body, []byte("none"))
	appendSSHString(&body, []byte("none"))
	appendSSHString(&body, nil)
	var cnt [4]byte
	binary.BigEndian.PutUint32(cnt[:], 1)
	body.Write(cnt[:])
	appendSSHString(&body, pubBlob)
	appendSSHString(&body, []byte("placeholder-handle-bytes"))
	return pem.EncodeToMemory(&pem.Block{
		Type:  "OPENSSH PRIVATE KEY",
		Bytes: body.Bytes(),
	})
}

func TestFIDO2KeyRecognitionAndKnownHosts(t *testing.T) {
	if !IsFIDO2KeyType(KeyTypeSKEd25519) || !IsFIDO2KeyType(KeyTypeSKECDSA) {
		t.Fatal("expected sk-ssh-ed25519 and sk-ecdsa-sha2-nistp256 to be recognized as FIDO2")
	}
	if IsFIDO2KeyType("ssh-ed25519") || IsFIDO2KeyType("ssh-rsa") {
		t.Fatal("non-sk key types must not be flagged as FIDO2")
	}

	edBlob := makeTestSKEd25519PubBlob(t, "ssh:")
	edLine := FormatFIDO2AuthorizedLine(KeyTypeSKEd25519, edBlob, "yubikey-ed")
	edInfo, err := InspectPublicKey([]byte(edLine))
	if err != nil {
		t.Fatalf("InspectPublicKey sk-ed25519: %v", err)
	}
	if !edInfo.IsFIDO2 || !edInfo.RequiresTouch || edInfo.KeyType != KeyTypeSKEd25519 || edInfo.Application != "ssh:" || edInfo.Comment != "yubikey-ed" {
		t.Fatalf("unexpected sk-ed25519 KeyInfo: %+v", edInfo)
	}
	if !strings.HasPrefix(edInfo.Fingerprint, "SHA256:") {
		t.Fatalf("expected SHA256 fingerprint, got %q", edInfo.Fingerprint)
	}

	ecBlob := makeTestSKECDSAPubBlob(t, "ssh:prod")
	ecLine := FormatFIDO2AuthorizedLine(KeyTypeSKECDSA, ecBlob, "yubikey-ec")
	ecInfo, err := InspectPublicKey([]byte(ecLine))
	if err != nil {
		t.Fatalf("InspectPublicKey sk-ecdsa: %v", err)
	}
	if !ecInfo.IsFIDO2 || ecInfo.KeyType != KeyTypeSKECDSA || ecInfo.Application != "ssh:prod" {
		t.Fatalf("unexpected sk-ecdsa KeyInfo: %+v", ecInfo)
	}

	// Private key handle inspection recognizes FIDO2 keys stored in openssh-key-v1 format.
	tmpDir := t.TempDir()
	keyPath := filepath.Join(tmpDir, "id_ed25519_sk")
	if err := os.WriteFile(keyPath, makeTestOpenSSHPrivateKeyPEM(edBlob), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath+".pub", []byte(edLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	privInfo, err := InspectKeyFile(keyPath)
	if err != nil {
		t.Fatalf("InspectKeyFile FIDO2 private handle: %v", err)
	}
	if !privInfo.IsFIDO2 || privInfo.Fingerprint != edInfo.Fingerprint || privInfo.Comment != "yubikey-ed" {
		t.Fatalf("unexpected private handle KeyInfo: %+v", privInfo)
	}

	// known_hosts validation & fingerprint lookup with FIDO2 key.
	khPath := filepath.Join(tmpDir, "known_hosts")
	khLine := "bastion.example.internal " + KeyTypeSKEd25519 + " " + base64.StdEncoding.EncodeToString(edBlob)
	if _, err := validateKnownHostsLine(khLine); err != nil {
		t.Fatalf("validateKnownHostsLine rejected valid FIDO2 key: %v", err)
	}
	if err := os.WriteFile(khPath, []byte(khLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fp, err := LookupKnownHostFingerprint(khPath, "bastion.example.internal", 22)
	if err != nil {
		t.Fatalf("LookupKnownHostFingerprint: %v", err)
	}
	if fp != edInfo.Fingerprint {
		t.Fatalf("fingerprint mismatch: want %s, got %s", edInfo.Fingerprint, fp)
	}

	// Verify AuthTypeFIDO2 returns clear actionable error when agent is absent or has no sk-* keys.
	_, _, cfgErr := buildClientConfig(store.SSHHost{
		Host:     "bastion.example.internal",
		Port:     22,
		Username: "deploy",
		AuthType: AuthTypeFIDO2,
	}, "", xssh.InsecureIgnoreHostKey())
	if cfgErr == nil {
		// Only possible if host machine actually has a FIDO2 key loaded in its live SSH agent.
		t.Log("live SSH agent had a FIDO2 key loaded; skipping missing-agent assertion")
	} else if !strings.Contains(strings.ToLower(cfgErr.Error()), "fido2") {
		t.Fatalf("expected FIDO2 guidance error, got: %v", cfgErr)
	}
}

func TestValidateAndVerifyAllowlistedProxyCommands(t *testing.T) {
	validCases := []struct {
		cmd      string
		template string
	}{
		{
			cmd:      "aws ssm start-session --target i-0123456789abcdef0 --document-name AWS-StartSSHSession --parameters portNumber=%p",
			template: ProxyTemplateAWSSSM,
		},
		{
			cmd:      "aws ssm start-session --target %h --document-name AWS-StartSSHSession --parameters portNumber=22 --region us-east-1 --profile dev-sso",
			template: ProxyTemplateAWSSSM,
		},
		{
			cmd:      "cloudflared access ssh --hostname %h",
			template: ProxyTemplateCloudflared,
		},
		{
			cmd:      "cloudflared access ssh --hostname app.example.com --destination 127.0.0.1:22 --log-level info",
			template: ProxyTemplateCloudflared,
		},
		{
			cmd:      "ssh -W %h:%p bastion.example.internal",
			template: ProxyTemplateSSHStdio,
		},
		{
			cmd:      "ssh -p 2222 -l jumpuser -W %h:%p jump.internal",
			template: ProxyTemplateSSHStdio,
		},
	}

	for _, tc := range validCases {
		spec, err := ValidateProxyCommand(tc.cmd)
		if err != nil {
			t.Fatalf("ValidateProxyCommand(%q) failed: %v", tc.cmd, err)
		}
		if spec.Template != tc.template {
			t.Fatalf("template mismatch for %q: want %q, got %q", tc.cmd, tc.template, spec.Template)
		}
		if len(spec.SHA256) != 64 {
			t.Fatalf("expected 64-char sha256, got %q", spec.SHA256)
		}
		if _, err := VerifyPinnedProxyCommand(tc.cmd, spec.SHA256); err != nil {
			t.Fatalf("VerifyPinnedProxyCommand valid pin failed: %v", err)
		}
		// Tampered pin MUST fail closed.
		badPin := strings.Repeat("0", 64)
		if badPin == spec.SHA256 {
			badPin = strings.Repeat("1", 64)
		}
		if _, err := VerifyPinnedProxyCommand(tc.cmd, badPin); !errors.Is(err, ErrProxyCommandPinMismatch) {
			t.Fatalf("expected ErrProxyCommandPinMismatch, got %v", err)
		}
		// Placeholder expansion works cleanly.
		bin, args, err := ExpandProxyCommand(spec, "app.internal", 2222, "deploy")
		if err != nil || bin == "" || len(args) == 0 {
			t.Fatalf("ExpandProxyCommand failed: bin=%q args=%v err=%v", bin, args, err)
		}
		for _, a := range args {
			if strings.Contains(a, "%h") || strings.Contains(a, "%p") {
				t.Fatalf("unexpanded placeholder left in %v", args)
			}
		}
	}

	rejected := []string{
		"",
		"nc %h %p",
		"sh -c 'ssh -W %h:%p bastion'",
		"cmd /c whoami",
		"ssh -W %h:%p bastion; id",
		"ssh -W %h:%p bastion | cat /etc/passwd",
		"ssh -W %h:%p $(whoami)",
		"ssh -W %h:%p `id`",
		"ssh -o ProxyCommand=evil -W %h:%p bastion",
		"ssh -W %h:%p bastion1 bastion2",
		"ssh -i ../../../etc/passwd -W %h:%p bastion",
		"aws ssm start-session --target i-0123456789abcdef0 --document-name AWS-RunShellScript --parameters portNumber=%p",
		"aws ssm start-session --target i-0123456789abcdef0 --document-name AWS-StartSSHSession --parameters commands=whoami",
		"cloudflared tunnel run evil",
		"cloudflared access ssh --hostname evil;id",
		"cloudflared access ssh --hostname %h --exec evil",
		"aws ssm start-session --target i-0123456789abcdef0 --document-name AWS-StartSSHSession\nid",
	}
	for _, bad := range rejected {
		if _, err := ValidateProxyCommand(bad); !errors.Is(err, ErrProxyCommandRejected) {
			t.Errorf("expected ErrProxyCommandRejected for %q, got %v", bad, err)
		}
	}

	// Flag injection via host placeholder must be rejected on expansion.
	spec, err := ValidateProxyCommand("cloudflared access ssh --hostname %h")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ExpandProxyCommand(spec, "-oProxyCommand=id", 22, "root"); err == nil {
		t.Fatal("expected flag-like host to be rejected during expansion")
	}

	// Missing user for %r placeholder must fail closed instead of passing literal %r.
	rSpec, err := ValidateProxyCommand("ssh -l %r -W %h:%p bastion.internal")
	if err != nil {
		t.Fatalf("ValidateProxyCommand %%r: %v", err)
	}
	if _, _, err := ExpandProxyCommand(rSpec, "app.internal", 22, ""); !errors.Is(err, ErrProxyCommandRejected) {
		t.Fatalf("expected ErrProxyCommandRejected when user is empty for %%r, got %v", err)
	}
	_, expanded, err := ExpandProxyCommand(rSpec, "app.internal", 22, "deploy")
	if err != nil {
		t.Fatalf("ExpandProxyCommand %%r with user: %v", err)
	}
	for _, a := range expanded {
		if strings.Contains(a, "%r") {
			t.Fatalf("unexpanded %%r left in %v", expanded)
		}
	}
}

func TestParseSSHConfigCapturesProxyCommand(t *testing.T) {
	raw := `
Host ssm-box
  HostName i-0123456789abcdef0
  User ec2-user
  ProxyCommand aws ssm start-session --target %h --document-name AWS-StartSSHSession --parameters portNumber=%p
`
	hosts := ParseSSHConfigText(raw)
	if len(hosts) != 1 {
		t.Fatalf("expected 1 host, got %d", len(hosts))
	}
	if !strings.HasPrefix(hosts[0].ProxyCommand, "aws ssm start-session") {
		t.Fatalf("expected ProxyCommand parsed, got %q", hosts[0].ProxyCommand)
	}
}
