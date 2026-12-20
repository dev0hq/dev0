package ssh

import (
	"os"
	"strings"
	"testing"
)

func TestGenerateEd25519Key(t *testing.T) {
	dir := t.TempDir()
	info, err := GenerateEd25519Key(dir, "id_dev0_test", "secret-pass", "dev0@test")
	if err != nil {
		t.Fatalf("GenerateEd25519Key: %v", err)
	}
	if !strings.HasPrefix(info.PublicKey, "ssh-ed25519 ") || !strings.HasSuffix(info.PublicKey, "dev0@test") {
		t.Fatalf("unexpected public key: %q", info.PublicKey)
	}
	if !strings.HasPrefix(info.Fingerprint, "SHA256:") {
		t.Fatalf("unexpected fingerprint: %q", info.Fingerprint)
	}
	if _, err := os.Stat(info.PrivatePath); err != nil {
		t.Fatalf("missing private key: %v", err)
	}
	// Duplicate name must fail safely (never overwrite).
	if _, err := GenerateEd25519Key(dir, "id_dev0_test", "", ""); err == nil {
		t.Fatalf("expected overwrite rejection")
	}
	// Traversal must fail.
	if _, err := GenerateEd25519Key(dir, "../evil", "", ""); err == nil {
		t.Fatalf("expected traversal rejection")
	}
}
