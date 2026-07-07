package aggregate_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/home-beekeeper/beekeeper/internal/aggregate"
)

// TestGenerateCA verifies that GenerateCA writes a key file, produces a parseable
// self-signed CA certificate with IsCA=true, CertSign, and CRLSign key usage.
func TestGenerateCA(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "ca.key")
	certPath := filepath.Join(dir, "ca.crt")

	derBytes, err := aggregate.GenerateCA("Test Org", keyPath, certPath)
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	if len(derBytes) == 0 {
		t.Fatal("GenerateCA: returned empty DER bytes")
	}

	// Key file must exist.
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatalf("CA key file missing: %v", err)
	}

	// Cert file must exist.
	if _, err := os.Stat(certPath); err != nil {
		t.Fatalf("CA cert file missing: %v", err)
	}

	// Cert must parse.
	cert, err := x509.ParseCertificate(derBytes)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}

	// Must be a CA with valid basic constraints.
	if !cert.IsCA {
		t.Error("expected IsCA to be true")
	}
	if !cert.BasicConstraintsValid {
		t.Error("expected BasicConstraintsValid to be true")
	}

	// Must have CertSign + CRLSign key usage.
	if cert.KeyUsage&x509.KeyUsageCertSign == 0 {
		t.Error("expected KeyUsageCertSign")
	}
	if cert.KeyUsage&x509.KeyUsageCRLSign == 0 {
		t.Error("expected KeyUsageCRLSign")
	}
}

// TestGenerateServingCert verifies that the serving cert issued by GenerateServingCert
// chains to the org CA via an x509.CertPool containing only ca.crt.
func TestGenerateServingCert(t *testing.T) {
	dir := t.TempDir()
	caKeyPath := filepath.Join(dir, "ca.key")
	caCertPath := filepath.Join(dir, "ca.crt")

	caDER, err := aggregate.GenerateCA("Test Org", caKeyPath, caCertPath)
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}

	caPriv, _, err := aggregate.LoadCA(caKeyPath, caCertPath)
	if err != nil {
		t.Fatalf("LoadCA: %v", err)
	}

	srvKeyPath := filepath.Join(dir, "serving.key")
	srvCertPath := filepath.Join(dir, "serving.crt")

	if err := aggregate.GenerateServingCert(caPriv, caDER, "localhost", srvKeyPath, srvCertPath); err != nil {
		t.Fatalf("GenerateServingCert: %v", err)
	}

	// Read back the serving cert PEM.
	srvCertPEM, err := os.ReadFile(srvCertPath)
	if err != nil {
		t.Fatalf("ReadFile serving cert: %v", err)
	}

	// Build a pool from the CA only.
	pool := x509.NewCertPool()
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("ParseCertificate CA: %v", err)
	}
	pool.AddCert(caCert)

	// Parse serving cert from PEM.
	block, _ := pem.Decode(srvCertPEM)
	if block == nil {
		t.Fatal("no PEM block in serving cert file")
	}
	srvCert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("ParseCertificate serving: %v", err)
	}

	// Verify serving cert against CA-only pool with ServerAuth.
	_, err = srvCert.Verify(x509.VerifyOptions{
		DNSName:   "localhost",
		Roots:     pool,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	if err != nil {
		t.Errorf("serving cert does not verify against CA: %v", err)
	}
}

// TestFingerprintHex verifies that FingerprintHex is stable (same cert → same result)
// and distinct (different CAs → different fingerprints).
func TestFingerprintHex(t *testing.T) {
	dir := t.TempDir()

	// Generate two different CAs.
	ca1DER, err := aggregate.GenerateCA("Org A", filepath.Join(dir, "ca1.key"), filepath.Join(dir, "ca1.crt"))
	if err != nil {
		t.Fatalf("GenerateCA A: %v", err)
	}
	ca2DER, err := aggregate.GenerateCA("Org B", filepath.Join(dir, "ca2.key"), filepath.Join(dir, "ca2.crt"))
	if err != nil {
		t.Fatalf("GenerateCA B: %v", err)
	}

	fp1a, err := aggregate.FingerprintHex(ca1DER)
	if err != nil {
		t.Fatalf("FingerprintHex ca1 first: %v", err)
	}
	fp1b, err := aggregate.FingerprintHex(ca1DER)
	if err != nil {
		t.Fatalf("FingerprintHex ca1 second: %v", err)
	}
	fp2, err := aggregate.FingerprintHex(ca2DER)
	if err != nil {
		t.Fatalf("FingerprintHex ca2: %v", err)
	}

	// Same CA → same fingerprint (stability).
	if fp1a != fp1b {
		t.Errorf("fingerprint not stable: %q != %q", fp1a, fp1b)
	}

	// Different CAs → different fingerprints.
	if fp1a == fp2 {
		t.Errorf("expected different fingerprints for different CAs, got %q", fp1a)
	}

	// SHA-256 is 32 bytes → colon-separated = 32*2 + 31 colons = 95 chars.
	if len(fp1a) != 95 {
		t.Errorf("expected fingerprint length 95, got %d: %q", len(fp1a), fp1a)
	}
}

// TestSignCSR verifies that SignCSR issues a valid ClientAuth leaf cert from a CSR,
// the leaf chains to the CA root, and a corrupted CSR signature is rejected.
func TestSignCSR(t *testing.T) {
	dir := t.TempDir()

	// Generate a throwaway CA for this test.
	caDER, err := aggregate.GenerateCA("Test Org", filepath.Join(dir, "ca.key"), filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	caPriv, _, err := aggregate.LoadCA(filepath.Join(dir, "ca.key"), filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("LoadCA: %v", err)
	}

	// Generate a throwaway machine Ed25519 key.
	_, machinePriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate machine key: %v", err)
	}

	// Build a CSR for "machine-test".
	csrTemplate := &x509.CertificateRequest{
		Subject: pkix.Name{
			CommonName:   "machine-test",
			Organization: []string{"beekeeper-fleet"},
		},
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, csrTemplate, machinePriv)
	if err != nil {
		t.Fatalf("CreateCertificateRequest: %v", err)
	}

	// SignCSR must succeed (365 = machineValidityDays).
	leafDER, err := aggregate.SignCSR(csrDER, caDER, caPriv, 365)
	if err != nil {
		t.Fatalf("SignCSR: %v", err)
	}

	// Parse the issued leaf.
	leaf, err := x509.ParseCertificate(leafDER)
	if err != nil {
		t.Fatalf("ParseCertificate leaf: %v", err)
	}

	// CommonName must match the CSR.
	if leaf.Subject.CommonName != "machine-test" {
		t.Errorf("leaf CommonName: got %q, want %q", leaf.Subject.CommonName, "machine-test")
	}

	// Leaf must NOT be a CA.
	if leaf.IsCA {
		t.Error("leaf cert must not be a CA")
	}

	// Leaf must verify against a pool containing only the org CA root with ClientAuth.
	pool := x509.NewCertPool()
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("ParseCertificate CA: %v", err)
	}
	pool.AddCert(caCert)
	_, err = leaf.Verify(x509.VerifyOptions{
		Roots:     pool,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	if err != nil {
		t.Errorf("leaf does not verify against CA: %v", err)
	}

	// Negative case: corrupted CSR signature must be rejected.
	corruptCSR := make([]byte, len(csrDER))
	copy(corruptCSR, csrDER)
	// Flip a byte near the end (signature region).
	corruptCSR[len(corruptCSR)-10] ^= 0xFF
	_, err = aggregate.SignCSR(corruptCSR, caDER, caPriv, 365)
	if err == nil {
		t.Error("SignCSR should reject a CSR with a corrupted signature")
	}
}

// TestOrgKeyRuntimeLoad verifies that GenerateCA then LoadCA round-trips the same
// private key and certificate — no hardcoded key literal is used.
func TestOrgKeyRuntimeLoad(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "ca.key")
	certPath := filepath.Join(dir, "ca.crt")

	// GenerateCA creates the key at runtime (no literal key bytes in source).
	derBytes, err := aggregate.GenerateCA("Test Org", keyPath, certPath)
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}

	// LoadCA must return the same key.
	priv, caCertDER, err := aggregate.LoadCA(keyPath, certPath)
	if err != nil {
		t.Fatalf("LoadCA: %v", err)
	}

	// Key must be a valid Ed25519 private key size.
	if len(priv) != ed25519.PrivateKeySize {
		t.Errorf("expected private key size %d, got %d", ed25519.PrivateKeySize, len(priv))
	}

	// Cert DER must match what GenerateCA returned.
	if !bytes.Equal(derBytes, caCertDER) {
		t.Error("LoadCA cert DER does not match GenerateCA DER")
	}

	// Public key extracted from the loaded private key must match the cert's public key.
	pub := priv.Public().(ed25519.PublicKey)
	cert, err := x509.ParseCertificate(caCertDER)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	certPub, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok {
		t.Fatal("cert public key is not Ed25519")
	}
	if !bytes.Equal(pub, certPub) {
		t.Error("loaded key public key does not match cert public key")
	}
}
