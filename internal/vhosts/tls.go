package vhosts

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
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

// LeafCertRenewWindow is the expiry horizon inside which leaf certificates are automatically renewed.
const LeafCertRenewWindow = 30 * 24 * time.Hour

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

func inspectLocalCA(certPath, keyPath string, requiredTLDs []string, now time.Time) (valid bool, err error) {
	if now.IsZero() {
		now = time.Now()
	}
	kp, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil || len(kp.Certificate) == 0 {
		if err == nil {
			err = errors.New("empty CA certificate chain")
		}
		return false, fmt.Errorf("invalid existing local CA: %w", err)
	}
	caCert, err := x509.ParseCertificate(kp.Certificate[0])
	if err != nil {
		return false, fmt.Errorf("parse existing local CA certificate: %w", err)
	}
	if !caCert.IsCA {
		return false, errors.New("existing local CA certificate is missing IsCA constraint")
	}
	if now.Before(caCert.NotBefore) || !caCert.NotAfter.After(now) {
		return false, nil
	}
	if len(requiredTLDs) > 0 {
		if len(caCert.PermittedDNSDomains) == 0 {
			return false, nil
		}
		permitted := make(map[string]struct{}, len(caCert.PermittedDNSDomains))
		for _, d := range caCert.PermittedDNSDomains {
			permitted[strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), ".")] = struct{}{}
		}
		for _, tld := range requiredTLDs {
			want := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(tld)), ".")
			if _, ok := permitted[want]; !ok {
				return false, nil
			}
		}
	}
	return true, nil
}

// EnsureLocalCA creates a name-constrained local development ECDSA Root CA inside certsDir if missing,
// expired, or missing any requested allowed TLD in PermittedDNSDomains. Corrupt existing CA files fail closed.
func EnsureLocalCA(certsDir string, allowedTLDs ...string) (certPath, keyPath string, err error) {
	if err := os.MkdirAll(certsDir, 0o755); err != nil {
		return "", "", err
	}
	tlds := normalizeAllowedTLDs(allowedTLDs)
	certPath = filepath.Join(certsDir, "dev0-root-ca.crt")
	keyPath = filepath.Join(certsDir, "dev0-root-ca.key")
	if _, e1 := os.Stat(certPath); e1 == nil {
		if _, e2 := os.Stat(keyPath); e2 == nil {
			valid, verr := inspectLocalCA(certPath, keyPath, tlds, time.Now())
			if verr != nil {
				return "", "", verr
			}
			if valid {
				return certPath, keyPath, nil
			}
		}
	}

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

// LeafCertNeedsRenewal reports whether the existing leaf certificate/key pair at certPath/keyPath
// is missing, unreadable, mismatched, expired, within LeafCertRenewWindow (30 days) of expiry,
// or has DNS SANs that do not match domain + *.domain + aliases.
func LeafCertNeedsRenewal(certPath, keyPath, domain string, aliases []string, now time.Time) bool {
	if now.IsZero() {
		now = time.Now()
	}
	kp, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil || len(kp.Certificate) == 0 {
		return true
	}
	leaf, err := x509.ParseCertificate(kp.Certificate[0])
	if err != nil {
		return true
	}
	if now.Before(leaf.NotBefore) {
		return true
	}
	if !leaf.NotAfter.After(now.Add(LeafCertRenewWindow)) {
		return true
	}

	wantSANs := expectedLeafDNSNames(domain, aliases)
	if len(leaf.DNSNames) != len(wantSANs) {
		return true
	}
	got := make(map[string]struct{}, len(leaf.DNSNames))
	for _, san := range leaf.DNSNames {
		got[strings.ToLower(strings.TrimSpace(san))] = struct{}{}
	}
	for _, want := range wantSANs {
		if _, ok := got[want]; !ok {
			return true
		}
	}
	return false
}

func expectedLeafDNSNames(domain string, aliases []string) []string {
	normDomain := strings.ToLower(strings.TrimSpace(domain))
	dnsNames := []string{normDomain, "*." + normDomain}
	seenSAN := map[string]struct{}{
		normDomain:        {},
		"*." + normDomain: {},
	}
	for _, a := range aliases {
		norm := strings.ToLower(strings.TrimSpace(a))
		if norm == "" {
			continue
		}
		if _, dup := seenSAN[norm]; !dup {
			seenSAN[norm] = struct{}{}
			dnsNames = append(dnsNames, norm)
		}
	}
	return dnsNames
}

// EnsureSiteCert ensures a valid leaf TLS certificate exists for domain + aliases inside certsDir.
// If an existing leaf cert/key pair is valid for more than 30 days and its SANs match, it is kept as-is
// (renewed=false). If missing, expired, within 30 days of expiry, or SANs changed, it is cleanly renewed (renewed=true).
func EnsureSiteCert(certsDir, domain string, aliases []string, allowedTLDs ...string) (certPath, keyPath string, renewed bool, err error) {
	return ensureSiteCertAt(certsDir, domain, aliases, time.Now(), allowedTLDs...)
}

func ensureSiteCertAt(certsDir, domain string, aliases []string, now time.Time, allowedTLDs ...string) (certPath, keyPath string, renewed bool, err error) {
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
		return "", "", false, fmt.Errorf("domain %q is not permitted under allowed local TLDs %v", domain, tlds)
	}
	validatedAliases, err := ValidateAliases(aliases)
	if err != nil {
		return "", "", false, err
	}
	for _, a := range validatedAliases {
		if !validDomain(a) {
			return "", "", false, fmt.Errorf("alias %q is not permitted under allowed local TLDs %v", a, tlds)
		}
	}

	certPath = filepath.Join(certsDir, domain+".crt")
	keyPath = filepath.Join(certsDir, domain+".key")
	if !LeafCertNeedsRenewal(certPath, keyPath, domain, validatedAliases, now) {
		return certPath, keyPath, false, nil
	}
	crt, key, genErr := GenerateSiteCertWithAliases(certsDir, domain, validatedAliases, tlds...)
	if genErr != nil {
		return "", "", false, genErr
	}
	return crt, key, true, nil
}

// RenewExpiringSiteCerts checks all TLS-enabled sites and renews any leaf certs expiring within 30 days
// or whose aliases changed, returning the list of renewed domains.
func RenewExpiringSiteCerts(certsDir string, sites []Site, allowedTLDs ...string) ([]string, error) {
	var renewed []string
	var errs []error
	for _, s := range sites {
		if !s.TLSEnabled {
			continue
		}
		_, _, didRenew, err := EnsureSiteCert(certsDir, s.Domain, s.Aliases, allowedTLDs...)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.Domain, err))
			continue
		}
		if didRenew {
			renewed = append(renewed, s.Domain)
		}
	}
	return renewed, errors.Join(errs...)
}

func writePEM(path, blockType string, der []byte, mode os.FileMode) error {
	var buf bytes.Buffer
	if err := pem.Encode(&buf, &pem.Block{Type: blockType, Bytes: der}); err != nil {
		return err
	}
	return fsutil.WriteAtomicTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*", path, buf.Bytes(), mode)
}
