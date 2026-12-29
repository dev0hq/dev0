package ssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	xssh "golang.org/x/crypto/ssh"
)

var validKeyNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// GeneratedKeyInfo describes a newly generated Ed25519 SSH keypair.
type GeneratedKeyInfo struct {
	Name        string `json:"name"`
	PrivatePath string `json:"privatePath"`
	PublicPath  string `json:"publicPath"`
	PublicKey   string `json:"publicKey"`
	Fingerprint string `json:"fingerprint"`
}

// GenerateEd25519Key generates an OpenSSH Ed25519 keypair inside sshDir using exclusive file creation.
func GenerateEd25519Key(sshDir, name, passphrase, comment string) (GeneratedKeyInfo, error) {
	cleanName := strings.TrimSpace(name)
	if !validKeyNameRe.MatchString(cleanName) || strings.Contains(cleanName, "..") {
		return GeneratedKeyInfo{}, fmt.Errorf("invalid key name %q (use letters, digits, ., _, -)", name)
	}
	dir := strings.TrimSpace(sshDir)
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return GeneratedKeyInfo{}, fmt.Errorf("resolve home directory: %w", err)
		}
		dir = filepath.Join(home, ".ssh")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return GeneratedKeyInfo{}, err
	}

	privPath := filepath.Join(dir, cleanName)
	pubPath := privPath + ".pub"
	if _, err := os.Stat(privPath); err == nil {
		return GeneratedKeyInfo{}, fmt.Errorf("key %q already exists", privPath)
	}
	if _, err := os.Stat(pubPath); err == nil {
		return GeneratedKeyInfo{}, fmt.Errorf("public key %q already exists", pubPath)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return GeneratedKeyInfo{}, fmt.Errorf("generate ed25519 key: %w", err)
	}
	cleanComment := strings.NewReplacer("\r", "", "\n", "").Replace(strings.TrimSpace(comment))
	var pemBlock *pem.Block
	if passphrase != "" {
		pemBlock, err = xssh.MarshalPrivateKeyWithPassphrase(priv, cleanComment, []byte(passphrase))
	} else {
		pemBlock, err = xssh.MarshalPrivateKey(priv, cleanComment)
	}
	if err != nil {
		return GeneratedKeyInfo{}, fmt.Errorf("marshal private key: %w", err)
	}
	privBytes := pem.EncodeToMemory(pemBlock)

	sshPub, err := xssh.NewPublicKey(pub)
	if err != nil {
		return GeneratedKeyInfo{}, fmt.Errorf("build ssh public key: %w", err)
	}
	pubLine := strings.TrimSpace(string(xssh.MarshalAuthorizedKey(sshPub)))
	if cleanComment != "" {
		pubLine += " " + cleanComment
	}
	pubLine += "\n"

	privFile, err := os.OpenFile(privPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return GeneratedKeyInfo{}, err
	}
	if _, err := privFile.Write(privBytes); err != nil {
		_ = privFile.Close()
		_ = os.Remove(privPath)
		return GeneratedKeyInfo{}, err
	}
	if err := privFile.Close(); err != nil {
		_ = os.Remove(privPath)
		return GeneratedKeyInfo{}, err
	}

	// #nosec G302 -- SSH public key (.pub) is intentionally world-readable.
	pubFile, err := os.OpenFile(pubPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		_ = os.Remove(privPath)
		return GeneratedKeyInfo{}, err
	}
	if _, err := pubFile.WriteString(pubLine); err != nil {
		_ = pubFile.Close()
		_ = os.Remove(privPath)
		_ = os.Remove(pubPath)
		return GeneratedKeyInfo{}, err
	}
	if err := pubFile.Close(); err != nil {
		_ = os.Remove(privPath)
		_ = os.Remove(pubPath)
		return GeneratedKeyInfo{}, err
	}

	return GeneratedKeyInfo{
		Name:        cleanName,
		PrivatePath: privPath,
		PublicPath:  pubPath,
		PublicKey:   strings.TrimSpace(pubLine),
		Fingerprint: xssh.FingerprintSHA256(sshPub),
	}, nil
}
