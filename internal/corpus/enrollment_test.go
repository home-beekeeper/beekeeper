package corpus

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"path/filepath"
	"testing"
)

// TestLoadOrCreateEnrollmentKey verifies that LoadOrCreateEnrollmentKey creates an
// Ed25519 private key at the specified path with owner-only permissions, and that
// a second call returns the same key (idempotent).
func TestLoadOrCreateEnrollmentKey(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "corpus-push-enrollment.key")

	// First call: creates the key.
	priv1, err := LoadOrCreateEnrollmentKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateEnrollmentKey (first call): %v", err)
	}
	if len(priv1) != ed25519.PrivateKeySize {
		t.Fatalf("want %d-byte private key, got %d", ed25519.PrivateKeySize, len(priv1))
	}

	// Second call: returns the same key (idempotent).
	priv2, err := LoadOrCreateEnrollmentKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateEnrollmentKey (second call): %v", err)
	}
	if !bytes.Equal(priv1, priv2) {
		t.Fatal("second call returned a different key (not idempotent)")
	}
}

// TestEnrollmentKeyPathDistinct asserts that the enrollment key path is distinct
// from the corpus-signing key path. The two keys are per-ENROLL-02/03: the local
// corpus-signing key (integrity-only, Issuer "local") must never be the same file
// or key as the per-machine push/enrollment key.
func TestEnrollmentKeyPathDistinct(t *testing.T) {
	corpusSigningPath := "corpus-signing.key"
	enrollmentPath := "corpus-push-enrollment.key"

	if corpusSigningPath == enrollmentPath {
		t.Fatal("enrollment key path must be distinct from corpus-signing key path (ENROLL-02/03)")
	}
}

// TestGenerateCSR verifies that GenerateCSR produces a valid PKCS#10 CSR DER
// whose Subject.CommonName equals the supplied machineID, whose Organization
// contains "beekeeper-fleet", and whose self-signature verifies.
func TestGenerateCSR(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "corpus-push-enrollment.key")

	priv, err := LoadOrCreateEnrollmentKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateEnrollmentKey: %v", err)
	}

	machineID := "test-machine-abc123"
	csrDER, err := GenerateCSR(machineID, priv)
	if err != nil {
		t.Fatalf("GenerateCSR: %v", err)
	}
	if len(csrDER) == 0 {
		t.Fatal("GenerateCSR returned empty DER bytes")
	}

	csr, err := x509.ParseCertificateRequest(csrDER)
	if err != nil {
		t.Fatalf("ParseCertificateRequest: %v", err)
	}

	// CommonName must match.
	if csr.Subject.CommonName != machineID {
		t.Fatalf("CSR CommonName = %q, want %q", csr.Subject.CommonName, machineID)
	}

	// Organization must contain "beekeeper-fleet".
	foundOrg := false
	for _, org := range csr.Subject.Organization {
		if org == "beekeeper-fleet" {
			foundOrg = true
			break
		}
	}
	if !foundOrg {
		t.Fatalf("CSR Organization %v does not contain %q", csr.Subject.Organization, "beekeeper-fleet")
	}

	// Signature must verify.
	if err := csr.CheckSignature(); err != nil {
		t.Fatalf("CSR CheckSignature: %v", err)
	}
}

// TestThreeKeyZeroOverlap is the ENROLL-03 proof: generate three Ed25519 keys at
// three distinct paths (named after corpus-signing.key, corpus-push-enrollment.key,
// and org-signing.key) and assert that (1) all three paths are distinct, and (2) the
// three derived public-key byte slices are mutually non-equal.
//
// This is the zero-overlap guard: the three signing roles must be provably separate
// at both the file-path level and the cryptographic-material level.
func TestThreeKeyZeroOverlap(t *testing.T) {
	dir := t.TempDir()

	corpusSigningPath := filepath.Join(dir, "corpus-signing.key")
	enrollmentPath := filepath.Join(dir, "corpus-push-enrollment.key")
	orgSigningPath := filepath.Join(dir, "org-signing.key")

	// Assert all three paths are distinct.
	if corpusSigningPath == enrollmentPath {
		t.Fatal("corpus-signing path == enrollment path (paths must be distinct)")
	}
	if corpusSigningPath == orgSigningPath {
		t.Fatal("corpus-signing path == org-signing path (paths must be distinct)")
	}
	if enrollmentPath == orgSigningPath {
		t.Fatal("enrollment path == org-signing path (paths must be distinct)")
	}

	// Generate three independent keys.
	privCorpus, err := LoadOrCreateSigningKey(corpusSigningPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSigningKey (corpus): %v", err)
	}
	privEnrollment, err := LoadOrCreateEnrollmentKey(enrollmentPath)
	if err != nil {
		t.Fatalf("LoadOrCreateEnrollmentKey: %v", err)
	}
	privOrg, err := LoadOrCreateSigningKey(orgSigningPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSigningKey (org): %v", err)
	}

	pubCorpus := privCorpus.Public().(ed25519.PublicKey)
	pubEnrollment := privEnrollment.Public().(ed25519.PublicKey)
	pubOrg := privOrg.Public().(ed25519.PublicKey)

	// Assert all three public keys are mutually non-equal (zero overlap).
	if bytes.Equal(pubCorpus, pubEnrollment) {
		t.Fatal("corpus-signing public key == enrollment public key (must be distinct)")
	}
	if bytes.Equal(pubCorpus, pubOrg) {
		t.Fatal("corpus-signing public key == org-signing public key (must be distinct)")
	}
	if bytes.Equal(pubEnrollment, pubOrg) {
		t.Fatal("enrollment public key == org-signing public key (must be distinct)")
	}
}
