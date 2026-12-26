package vhosts

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"
)

func parseLeafCert(t *testing.T, certPath string) *x509.Certificate {
	t.Helper()
	raw, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatalf("read cert %s: %v", certPath, err)
	}
	blk, _ := pem.Decode(raw)
	if blk == nil {
		t.Fatalf("invalid PEM in %s", certPath)
	}
	cert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatalf("parse cert %s: %v", certPath, err)
	}
	return cert
}

func writeCustomExpiryLeaf(t *testing.T, certsDir, domain string, aliases []string, notBefore, notAfter time.Time) (string, string, *big.Int) {
	t.Helper()
	caCertPath, caKeyPath, err := EnsureLocalCA(certsDir, "test")
	if err != nil {
		t.Fatalf("EnsureLocalCA: %v", err)
	}
	caCertPEM, _ := os.ReadFile(caCertPath)
	caKeyPEM, _ := os.ReadFile(caKeyPath)
	caBlk, _ := pem.Decode(caCertPEM)
	caCert, _ := x509.ParseCertificate(caBlk.Bytes)
	keyBlk, _ := pem.Decode(caKeyPEM)
	caKey, _ := x509.ParseECPrivateKey(keyBlk.Bytes)

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	serial := big.NewInt(424242)
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: domain},
		DNSNames:     expectedLeafDNSNames(domain, aliases),
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	leafDER, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		t.Fatalf("MarshalECPrivateKey: %v", err)
	}
	certPath := filepath.Join(certsDir, domain+".crt")
	keyPath := filepath.Join(certsDir, domain+".key")
	if err := writePEM(certPath, "CERTIFICATE", der, 0o644); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := writePEM(keyPath, "EC PRIVATE KEY", leafDER, 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	return certPath, keyPath, serial
}

func TestEnsureSiteCertKeepsValidCertOver30Days(t *testing.T) {
	certsDir := t.TempDir()
	aliases := []string{"api.shop.test", "admin.shop.test"}

	crt1, key1, renewed1, err := EnsureSiteCert(certsDir, "shop.test", aliases, "test")
	if err != nil {
		t.Fatalf("first EnsureSiteCert: %v", err)
	}
	if !renewed1 {
		t.Fatal("expected initial generation to report renewed=true")
	}
	leaf1 := parseLeafCert(t, crt1)

	crt2, key2, renewed2, err := EnsureSiteCert(certsDir, "shop.test", []string{"admin.shop.test", "api.shop.test"}, "test")
	if err != nil {
		t.Fatalf("second EnsureSiteCert: %v", err)
	}
	if renewed2 {
		t.Fatal("expected valid >30d cert with matching SANs to be kept (renewed=false)")
	}
	if crt1 != crt2 || key1 != key2 {
		t.Fatalf("paths changed: (%s,%s) vs (%s,%s)", crt1, key1, crt2, key2)
	}
	leaf2 := parseLeafCert(t, crt2)
	if leaf1.SerialNumber.Cmp(leaf2.SerialNumber) != 0 {
		t.Fatalf("serial changed unexpectedly: %s -> %s", leaf1.SerialNumber, leaf2.SerialNumber)
	}
}

func TestEnsureSiteCertRenewsWithin30DaysAndExpired(t *testing.T) {
	certsDir := t.TempDir()
	now := time.Now()

	// 1. Expiring in 15 days (within 30-day window) -> must renew.
	crtPath, _, oldSerial := writeCustomExpiryLeaf(t, certsDir, "soon.test", nil, now.Add(-24*time.Hour), now.Add(15*24*time.Hour))
	gotCrt, _, renewed, err := EnsureSiteCert(certsDir, "soon.test", nil, "test")
	if err != nil {
		t.Fatalf("EnsureSiteCert soon.test: %v", err)
	}
	if !renewed {
		t.Fatal("expected cert expiring in 15 days to renew")
	}
	if gotCrt != crtPath {
		t.Fatalf("cert path = %s, want %s", gotCrt, crtPath)
	}
	leaf := parseLeafCert(t, gotCrt)
	if leaf.SerialNumber.Cmp(oldSerial) == 0 {
		t.Fatal("expected new serial after renewal")
	}
	if !leaf.NotAfter.After(now.Add(365 * 24 * time.Hour)) {
		t.Fatalf("expected renewed cert validity > 1 year, got NotAfter=%v", leaf.NotAfter)
	}

	// 2. Already expired cert -> must renew cleanly.
	_, _, expiredSerial := writeCustomExpiryLeaf(t, certsDir, "expired.test", nil, now.Add(-48*time.Hour), now.Add(-2*time.Hour))
	expCrt, _, renewedExp, err := EnsureSiteCert(certsDir, "expired.test", nil, "test")
	if err != nil {
		t.Fatalf("EnsureSiteCert expired.test: %v", err)
	}
	if !renewedExp {
		t.Fatal("expected expired cert to renew")
	}
	expLeaf := parseLeafCert(t, expCrt)
	if expLeaf.SerialNumber.Cmp(expiredSerial) == 0 || !expLeaf.NotAfter.After(now.Add(LeafCertRenewWindow)) {
		t.Fatalf("expired cert did not renew cleanly: serial=%s notAfter=%v", expLeaf.SerialNumber, expLeaf.NotAfter)
	}
}

func TestEnsureSiteCertRenewsOnSANChangeAndRenewExpiringBatch(t *testing.T) {
	certsDir := t.TempDir()
	now := time.Now()

	// Initial cert without aliases.
	crt, _, renewed, err := EnsureSiteCert(certsDir, "app.test", nil, "test")
	if err != nil || !renewed {
		t.Fatalf("initial EnsureSiteCert: renewed=%v err=%v", renewed, err)
	}
	origSerial := parseLeafCert(t, crt).SerialNumber

	// Adding an alias must trigger renewal with updated SANs.
	crt2, _, renewed2, err := EnsureSiteCert(certsDir, "app.test", []string{"api.app.test"}, "test")
	if err != nil {
		t.Fatalf("EnsureSiteCert alias change: %v", err)
	}
	if !renewed2 {
		t.Fatal("expected SAN change to trigger cert renewal")
	}
	leaf2 := parseLeafCert(t, crt2)
	if leaf2.SerialNumber.Cmp(origSerial) == 0 {
		t.Fatal("expected new serial after SAN change")
	}
	gotSANs := append([]string(nil), leaf2.DNSNames...)
	wantSANs := []string{"*.app.test", "api.app.test", "app.test"}
	sort.Strings(gotSANs)
	sort.Strings(wantSANs)
	if !reflect.DeepEqual(gotSANs, wantSANs) {
		t.Fatalf("SANs = %v, want %v", gotSANs, wantSANs)
	}

	// Batch renewal only renews expiring TLS sites and ignores non-TLS or fresh sites.
	writeCustomExpiryLeaf(t, certsDir, "expiring.test", nil, now.Add(-24*time.Hour), now.Add(5*24*time.Hour))
	renewedList, err := RenewExpiringSiteCerts(certsDir, []Site{
		{Domain: "app.test", Aliases: []string{"api.app.test"}, TLSEnabled: true},
		{Domain: "expiring.test", TLSEnabled: true},
		{Domain: "plain.test", TLSEnabled: false},
	}, "test")
	if err != nil {
		t.Fatalf("RenewExpiringSiteCerts: %v", err)
	}
	if !reflect.DeepEqual(renewedList, []string{"expiring.test"}) {
		t.Fatalf("renewedList = %v, want [expiring.test]", renewedList)
	}

	// Disallowed TLD still rejected.
	if _, _, _, err := EnsureSiteCert(certsDir, "evil.com", nil, "test"); err == nil {
		t.Fatal("expected EnsureSiteCert to reject disallowed TLD")
	}
}

func TestEnsureLocalCAValidatesExpiryAndTLDMatch(t *testing.T) {
	certsDir := t.TempDir()
	caCertPath, caKeyPath, err := EnsureLocalCA(certsDir, "test")
	if err != nil {
		t.Fatalf("initial EnsureLocalCA: %v", err)
	}
	ca1 := parseLeafCert(t, caCertPath)

	// Re-calling with same TLD keeps existing CA.
	if _, _, err := EnsureLocalCA(certsDir, "test"); err != nil {
		t.Fatalf("second EnsureLocalCA: %v", err)
	}
	ca2 := parseLeafCert(t, caCertPath)
	if ca2.SerialNumber.Cmp(ca1.SerialNumber) != 0 {
		t.Fatal("expected valid matching CA to be preserved")
	}

	// Requesting a new TLD missing from PermittedDNSDomains regenerates CA.
	if _, _, err := EnsureLocalCA(certsDir, "test", "local"); err != nil {
		t.Fatalf("EnsureLocalCA new TLD: %v", err)
	}
	ca3 := parseLeafCert(t, caCertPath)
	if ca3.SerialNumber.Cmp(ca1.SerialNumber) == 0 {
		t.Fatal("expected CA regenerated when permitted TLD changed")
	}

	// Overwrite CA with an expired cert -> EnsureLocalCA must regenerate it.
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:                big.NewInt(999),
		Subject:                     pkix.Name{CommonName: "Expired dev0 CA"},
		NotBefore:                   time.Now().Add(-48 * time.Hour),
		NotAfter:                    time.Now().Add(-time.Hour),
		KeyUsage:                    x509.KeyUsageCertSign,
		BasicConstraintsValid:       true,
		IsCA:                        true,
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         []string{".test", ".local"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePEM(caCertPath, "CERTIFICATE", der, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writePEM(caKeyPath, "EC PRIVATE KEY", keyDER, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := EnsureLocalCA(certsDir, "test", "local"); err != nil {
		t.Fatalf("EnsureLocalCA expired: %v", err)
	}
	ca4 := parseLeafCert(t, caCertPath)
	if ca4.SerialNumber.Cmp(big.NewInt(999)) == 0 || !ca4.NotAfter.After(time.Now()) {
		t.Fatalf("expected expired CA regenerated, got serial=%s notAfter=%v", ca4.SerialNumber, ca4.NotAfter)
	}
}
