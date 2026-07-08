package corpus

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// generateTestCert generates a self-signed Ed25519 cert for use in unit tests.
// Returns (certDER, privKey, error). Does NOT import internal/aggregate.
func generateTestCert(t *testing.T, cn string) ([]byte, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generateTestCert: GenerateKey: %v", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatalf("generateTestCert: random serial: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().UTC().Add(-time.Hour),
		NotAfter:              time.Now().UTC().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, pub, priv)
	if err != nil {
		t.Fatalf("generateTestCert: CreateCertificate: %v", err)
	}
	return certDER, priv
}

// testTLSServer creates an httptest.Server using a custom cert (not the default
// httptest localhost cert). Returns the server and the TLS config that uses the cert.
func testTLSServerWithCert(t *testing.T, handler http.Handler, certDER []byte, priv ed25519.PrivateKey) *httptest.Server {
	t.Helper()
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("testTLSServerWithCert: MarshalPKCS8PrivateKey: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8DER})
	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("testTLSServerWithCert: X509KeyPair: %v", err)
	}
	ts := httptest.NewUnstartedServer(handler)
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{tlsCert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts
}

// TestBuildEnrollmentTLSConfigFingerprintMatch verifies that the VerifyPeerCertificate
// callback in buildEnrollmentTLSConfig returns nil when the cert's SubjectPublicKeyInfo
// fingerprint matches the expected value (T-32-17).
func TestBuildEnrollmentTLSConfigFingerprintMatch(t *testing.T) {
	certDER, _ := generateTestCert(t, "test-ca")
	cert, _ := x509.ParseCertificate(certDER)
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	fp := formatFingerprintHex(sum[:])

	cfg := buildEnrollmentTLSConfig(fp)
	if cfg.VerifyPeerCertificate == nil {
		t.Fatal("buildEnrollmentTLSConfig: VerifyPeerCertificate must not be nil")
	}
	if !cfg.InsecureSkipVerify {
		t.Fatal("buildEnrollmentTLSConfig: InsecureSkipVerify must be true (paired with callback)")
	}

	// Callback must accept the matching cert.
	if err := cfg.VerifyPeerCertificate([][]byte{certDER}, nil); err != nil {
		t.Errorf("VerifyPeerCertificate(match): expected nil, got %v", err)
	}

	// Verify colon-insensitive: strip colons from the expected fingerprint.
	cfgNoColons := buildEnrollmentTLSConfig(strings.ReplaceAll(fp, ":", ""))
	if err := cfgNoColons.VerifyPeerCertificate([][]byte{certDER}, nil); err != nil {
		t.Errorf("VerifyPeerCertificate(match, no colons): expected nil, got %v", err)
	}

	// Verify case-insensitive: lowercase the expected fingerprint.
	cfgLower := buildEnrollmentTLSConfig(strings.ToLower(fp))
	if err := cfgLower.VerifyPeerCertificate([][]byte{certDER}, nil); err != nil {
		t.Errorf("VerifyPeerCertificate(match, lowercase): expected nil, got %v", err)
	}
}

// TestBuildEnrollmentTLSConfigFingerprintMismatch verifies that the callback
// returns an error containing "fingerprint mismatch" when the cert does not match
// the expected fingerprint (T-32-15).
func TestBuildEnrollmentTLSConfigFingerprintMismatch(t *testing.T) {
	certDER, _ := generateTestCert(t, "test-ca")
	wrongFP := "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99"

	cfg := buildEnrollmentTLSConfig(wrongFP)

	err := cfg.VerifyPeerCertificate([][]byte{certDER}, nil)
	if err == nil {
		t.Fatal("VerifyPeerCertificate(mismatch): expected error, got nil")
	}
	if !strings.Contains(err.Error(), "fingerprint mismatch") {
		t.Errorf("VerifyPeerCertificate(mismatch): error %q must contain 'fingerprint mismatch'", err.Error())
	}

	// Empty rawCerts must also error.
	err = cfg.VerifyPeerCertificate(nil, nil)
	if err == nil {
		t.Fatal("VerifyPeerCertificate(empty certs): expected error, got nil")
	}
}

// TestVerifyPeerCertificateRejectsForeignLeafWithRealCA is the T-36-MITM
// regression test (NEW-1, HIGH): an on-path attacker who serves the real,
// publicly-fetchable org CA cert ALONGSIDE its own independent leaf (a
// distinct keypair, NOT signed by that CA) must be rejected. Before the
// chain-verification fix, VerifyPeerCertificate matched the pinned
// fingerprint against ANY cert in the presented chain — including the CA
// entry — and accepted the handshake without ever checking that rawCerts[0]
// (the leaf whose key possession TLS actually proves) chains to that CA.
// This test FAILS if that fix is reverted, proving the match-any-in-chain
// bypass stays closed.
func TestVerifyPeerCertificateRejectsForeignLeafWithRealCA(t *testing.T) {
	// The real org CA, self-signed, whose fingerprint the operator pins.
	realCADER, _ := generateTestCert(t, "real-org-ca")
	realCACert, err := x509.ParseCertificate(realCADER)
	if err != nil {
		t.Fatalf("parse real CA: %v", err)
	}
	sum := sha256.Sum256(realCACert.RawSubjectPublicKeyInfo)
	pinnedFingerprint := formatFingerprintHex(sum[:])

	// The attacker's leaf: an INDEPENDENT keypair/cert, self-signed with its
	// own key — critically, NOT issued by realCADER's key. An on-path
	// attacker holds this key; it fetched realCADER from the unauthenticated
	// GET /api/v1/ca.crt endpoint and is replaying it verbatim alongside its
	// own leaf, hoping the fingerprint-match-anywhere-in-chain bug lets it
	// through.
	attackerLeafDER, _ := generateTestCert(t, "attacker-leaf")

	cfg := buildEnrollmentTLSConfig(pinnedFingerprint)

	// rawCerts[0] (the leaf TLS actually proved key-possession of) is the
	// attacker's own cert; rawCerts[1] is the real CA — the exact
	// [attacker-leaf, real-CA] shape described in NEW-1.
	err = cfg.VerifyPeerCertificate([][]byte{attackerLeafDER, realCADER}, nil)
	if err == nil {
		t.Fatal("VerifyPeerCertificate([attacker-leaf, real-CA]): expected rejection (leaf does not chain to pinned CA), got nil error — MITM bypass is open")
	}
}

// TestEnrollFingerprintMismatchAborts starts a TLS server and calls Enroll with a
// wrong --ca-fingerprint; the enroll flow must abort with "fingerprint mismatch" and
// must write no cert file (T-32-15).
func TestEnrollFingerprintMismatchAborts(t *testing.T) {
	certDER, priv := generateTestCert(t, "test-ca")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})

	ts := testTLSServerWithCert(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/ca.crt" {
			w.Header().Set("Content-Type", "application/x-pem-file")
			_, _ = w.Write(certPEM)
			return
		}
		http.NotFound(w, r)
	}), certDER, priv)

	dir := t.TempDir()
	wrongFP := "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99"

	cfg := EnrollConfig{
		AggregatorURL:      ts.URL,
		CAFingerprintHex:   wrongFP,
		EnrollmentToken:    "tok",
		EnrollmentKeyPath:  filepath.Join(dir, "enroll.key"),
		EnrollmentCertPath: filepath.Join(dir, "enroll.crt"),
		OrgCACertPath:      filepath.Join(dir, "org-ca.crt"),
		Hostname:           "testhost",
		Stdin:              strings.NewReader(""),
		Stdout:             &bytes.Buffer{},
	}

	err := Enroll(t.Context(), cfg)
	if err == nil {
		t.Fatal("Enroll(wrong fingerprint): expected error, got nil")
	}
	if !strings.Contains(err.Error(), "fingerprint mismatch") {
		t.Errorf("Enroll(wrong fingerprint): error %q must contain 'fingerprint mismatch'", err.Error())
	}

	// No cert file must have been written.
	if _, statErr := os.Stat(cfg.EnrollmentCertPath); !os.IsNotExist(statErr) {
		t.Errorf("Enroll(wrong fingerprint): enrollment cert file must not exist after abort, got stat err: %v", statErr)
	}
	if _, statErr := os.Stat(cfg.OrgCACertPath); !os.IsNotExist(statErr) {
		t.Errorf("Enroll(wrong fingerprint): org CA cert file must not exist after abort, got stat err: %v", statErr)
	}
}

// TestEnrollConfirmationRequired verifies that Enroll aborts before submitting the
// CSR when the operator's stdin input does not match the displayed fingerprint.
// No POST /api/v1/enroll must be called (T-32-15).
func TestEnrollConfirmationRequired(t *testing.T) {
	certDER, priv := generateTestCert(t, "test-ca")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})

	// Compute the correct fingerprint so TLS verification passes.
	cert, _ := x509.ParseCertificate(certDER)
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	correctFP := formatFingerprintHex(sum[:])

	// Track whether POST /api/v1/enroll was called.
	enrollCalled := false
	ts := testTLSServerWithCert(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/ca.crt":
			w.Header().Set("Content-Type", "application/x-pem-file")
			_, _ = w.Write(certPEM)
		case "/api/v1/enroll":
			enrollCalled = true
			// Should never reach here in this test.
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"cert_pem":    string(certPEM),
				"ca_cert_pem": string(certPEM),
			})
		default:
			http.NotFound(w, r)
		}
	}), certDER, priv)

	dir := t.TempDir()
	// Stdin provides a WRONG confirmation (not matching the fingerprint).
	wrongConfirm := strings.NewReader("WRONG:FINGERPRINT:INPUT\n")

	cfg := EnrollConfig{
		AggregatorURL:      ts.URL,
		CAFingerprintHex:   correctFP,
		EnrollmentToken:    "tok",
		EnrollmentKeyPath:  filepath.Join(dir, "enroll.key"),
		EnrollmentCertPath: filepath.Join(dir, "enroll.crt"),
		OrgCACertPath:      filepath.Join(dir, "org-ca.crt"),
		Hostname:           "testhost",
		Stdin:              wrongConfirm,
		Stdout:             &bytes.Buffer{},
	}

	err := Enroll(t.Context(), cfg)
	if err == nil {
		t.Fatal("Enroll(wrong confirmation): expected error, got nil")
	}
	if enrollCalled {
		t.Error("Enroll(wrong confirmation): POST /api/v1/enroll must NOT be called before confirmation")
	}

	// No cert must be written.
	if _, statErr := os.Stat(cfg.EnrollmentCertPath); !os.IsNotExist(statErr) {
		t.Errorf("Enroll(wrong confirmation): enrollment cert must not exist: %v", statErr)
	}
}

// TestEnrollSuccess verifies the happy-path enrollment flow end-to-end:
// correct fingerprint + matching confirmation + valid server → certs written, machine ID printed.
func TestEnrollSuccess(t *testing.T) {
	// Generate server cert for the test aggregator.
	certDER, priv := generateTestCert(t, "test-ca")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})

	cert, _ := x509.ParseCertificate(certDER)
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	correctFP := formatFingerprintHex(sum[:])

	// The issued enrollment cert (same as CA cert in this test — content doesn't matter for unit test).
	issuedCertPEM := certPEM

	ts := testTLSServerWithCert(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/ca.crt":
			w.Header().Set("Content-Type", "application/x-pem-file")
			_, _ = w.Write(certPEM)
		case "/api/v1/enroll":
			// Verify bearer token.
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(struct {
				CertPEM   string `json:"cert_pem"`
				CACertPEM string `json:"ca_cert_pem"`
			}{
				CertPEM:   string(issuedCertPEM),
				CACertPEM: string(certPEM),
			})
		default:
			http.NotFound(w, r)
		}
	}), certDER, priv)

	dir := t.TempDir()
	out := &bytes.Buffer{}
	// Stdin provides the correct fingerprint as the confirmation.
	stdinInput := strings.NewReader(fmt.Sprintf("%s\n", correctFP))

	cfg := EnrollConfig{
		AggregatorURL:      ts.URL,
		CAFingerprintHex:   correctFP,
		EnrollmentToken:    "test-token",
		EnrollmentKeyPath:  filepath.Join(dir, "enroll.key"),
		EnrollmentCertPath: filepath.Join(dir, "enroll.crt"),
		OrgCACertPath:      filepath.Join(dir, "org-ca.crt"),
		Hostname:           "testhost",
		Stdin:              stdinInput,
		Stdout:             out,
	}

	err := Enroll(t.Context(), cfg)
	if err != nil {
		t.Fatalf("Enroll(success): unexpected error: %v", err)
	}

	// Enrollment cert must be written.
	if _, statErr := os.Stat(cfg.EnrollmentCertPath); statErr != nil {
		t.Errorf("Enroll(success): enrollment cert not written: %v", statErr)
	}
	// Org CA cert must be written.
	if _, statErr := os.Stat(cfg.OrgCACertPath); statErr != nil {
		t.Errorf("Enroll(success): org CA cert not written: %v", statErr)
	}
	// Output must mention machine ID and success.
	outStr := out.String()
	if !strings.Contains(outStr, "Enrollment successful") {
		t.Errorf("Enroll(success): output must contain 'Enrollment successful', got: %q", outStr)
	}
}
