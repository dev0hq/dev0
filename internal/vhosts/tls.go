package vhosts

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
)

func normalizeAllowedTLDs(allowedTLDs []string) []string {
	var out []string
	seen := make(map[string]struct{})
	for _, raw := range allowedTLDs {
		t := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), ".")
		if t == "" {
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	if len(out) == 0 {
		return []string{"test"}
	}
	return out
}

// EnsureLocalCA creates a name-constrained local development ECDSA Root CA inside certsDir if missing.
func EnsureLocalCA(certsDir string, allowedTLDs ...string) (certPath, keyPath string, err error) {
	if err := os.MkdirAll(certsDir, 0o755); err != nil {
		return "", "", err
	}
	certPath = filepath.Join(certsDir, "dev0-root-ca.crt")
	keyPath = filepath.Join(certsDir, "dev0-root-ca.key")
	if _, e1 := os.Stat(certPath); e1 == nil {
		if _, e2 := os.Stat(keyPath); e2 == nil {
			return certPath, keyPath, nil
		}
	}

	tlds := normalizeAllowedTLDs(allowedTLDs)
	permitted := make([]string, 0, len(tlds))
	for _, t := range tlds {
		permitted = append(permitted, "."+t)
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return "", "", fmt.Errorf("generate CA serial: %w", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:                serial,
		Subject:                     pkix.Name{CommonName: "dev0 Local Development CA", Organization: []string{"dev0"}},
		NotBefore:                   time.Now().Add(-time.Hour),
		NotAfter:                    time.Now().AddDate(10, 0, 0),
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid:       true,
		IsCA:                        true,
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         permitted,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return "", "", err
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return "", "", err
	}
	if err := writePEM(certPath, "CERTIFICATE", der, 0o644); err != nil {
		return "", "", err
	}
	if err := writePEM(keyPath, "EC PRIVATE KEY", keyDER, 0o600); err != nil {
		_ = os.Remove(certPath)
		return "", "", err
	}
	return certPath, keyPath, nil
}

// GenerateSiteCert signs a leaf TLS certificate for a local domain using the local Root CA.
func GenerateSiteCert(certsDir, domain string, allowedTLDs ...string) (certPath, keyPath string, err error) {
	return GenerateSiteCertWithAliases(certsDir, domain, nil, allowedTLDs...)
}

// GenerateSiteCertWithAliases signs a leaf TLS certificate for a local domain and its validated aliases.
func GenerateSiteCertWithAliases(certsDir, domain string, aliases []string, allowedTLDs ...string) (certPath, keyPath string, err error) {
	tlds := normalizeAllowedTLDs(allowedTLDs)
	validDomain := func(name string) bool {
		for _, tld := range tlds {
			if ValidateLocalDomain(name, tld) == nil {
				return true
			}
		}
		return false
	}
	if !validDomain(domain) {
		return "", "", fmt.Errorf("domain %q is not permitted under allowed local TLDs %v", domain, tlds)
	}
	validatedAliases, err := ValidateAliases(aliases)
	if err != nil {
		return "", "", err
	}
	for _, a := range validatedAliases {
		if !validDomain(a) {
			return "", "", fmt.Errorf("alias %q is not permitted under allowed local TLDs %v", a, tlds)
		}
	}
	caCertPath, caKeyPath, err := EnsureLocalCA(certsDir, tlds...)
	if err != nil {
		return "", "", err
	}
	caCertPEM, err := os.ReadFile(caCertPath)
	if err != nil {
		return "", "", err
	}
	caKeyPEM, err := os.ReadFile(caKeyPath)
	if err != nil {
		return "", "", err
	}
	caBlock, _ := pem.Decode(caCertPEM)
	if caBlock == nil {
		return "", "", errors.New("invalid CA certificate PEM")
	}
	caCert, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil {
		return "", "", err
	}
	keyBlock, _ := pem.Decode(caKeyPEM)
	if keyBlock == nil {
		return "", "", errors.New("invalid CA private key PEM")
	}
	caKey, err := x509.ParseECPrivateKey(keyBlock.Bytes)
	if err != nil {
		return "", "", err
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return "", "", fmt.Errorf("generate site cert serial: %w", err)
	}
	dnsNames := []string{domain, "*." + domain}
	seenSAN := map[string]struct{}{
		domain:        {},
		"*." + domain: {},
	}
	for _, a := range validatedAliases {
		if _, dup := seenSAN[a]; !dup {
			seenSAN[a] = struct{}{}
			dnsNames = append(dnsNames, a)
		}
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: domain},
		DNSNames:     dnsNames,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(2, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		return "", "", err
	}
	leafDER, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		return "", "", err
	}
	certPath = filepath.Join(certsDir, domain+".crt")
	keyPath = filepath.Join(certsDir, domain+".key")
	if err := writePEM(certPath, "CERTIFICATE", der, 0o644); err != nil {
		return "", "", err
	}
	if err := writePEM(keyPath, "EC PRIVATE KEY", leafDER, 0o600); err != nil {
		_ = os.Remove(certPath)
		return "", "", err
	}
	return certPath, keyPath, nil
}

func writePEM(path, blockType string, der []byte, mode os.FileMode) error {
	var buf bytes.Buffer
	if err := pem.Encode(&buf, &pem.Block{Type: blockType, Bytes: der}); err != nil {
		return err
	}
	return fsutil.WriteAtomicTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*", path, buf.Bytes(), mode)
}
