package corpus

import (
	"crypto/tls"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

// newTestPushClientConfig writes a self-signed enrollment cert/key (CommonName
// = cn) and a CA cert (reusing the same self-signed cert, mirroring the
// enroll_flow_test.go pattern) to a fresh t.TempDir(), and returns a
// PushClientConfig pointing at those files. AggregatorURL is left empty; the
// caller sets it as needed per test.
func newTestPushClientConfig(t *testing.T, cn string) PushClientConfig {
	t.Helper()
	dir := t.TempDir()

	certDER, priv := generateTestCert(t, cn)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})

	certPath := filepath.Join(dir, "enroll.crt")
	keyPath := filepath.Join(dir, "enroll.key")
	caCertPath := filepath.Join(dir, "ca.crt")

	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatalf("write enrollment cert: %v", err)
	}
	if err := os.WriteFile(keyPath, []byte(priv), 0o600); err != nil {
		t.Fatalf("write enrollment key: %v", err)
	}
	if err := os.WriteFile(caCertPath, certPEM, 0o600); err != nil {
		t.Fatalf("write CA cert: %v", err)
	}

	return PushClientConfig{
		EnrollmentKeyPath:  keyPath,
		EnrollmentCertPath: certPath,
		OrgCACertPath:      caCertPath,
	}
}

// --- Task 1: PushClientConfig + mTLS transport helpers ---

func TestPushTLSConfigNeverSkipsVerify(t *testing.T) {
	cfg := newTestPushClientConfig(t, "machine-tls-config")

	tlsCfg, err := buildPushTLSConfig(cfg.EnrollmentCertPath, cfg.EnrollmentKeyPath, cfg.OrgCACertPath)
	if err != nil {
		t.Fatalf("buildPushTLSConfig: unexpected error: %v", err)
	}
	if tlsCfg.InsecureSkipVerify {
		t.Error("buildPushTLSConfig: InsecureSkipVerify must be false")
	}
	if tlsCfg.MinVersion != tls.VersionTLS13 {
		t.Errorf("buildPushTLSConfig: MinVersion = %d, want tls.VersionTLS13 (%d)", tlsCfg.MinVersion, tls.VersionTLS13)
	}
	if len(tlsCfg.Certificates) != 1 {
		t.Errorf("buildPushTLSConfig: Certificates len = %d, want 1", len(tlsCfg.Certificates))
	}
	if tlsCfg.RootCAs == nil {
		t.Error("buildPushTLSConfig: RootCAs must be non-nil (org CA pin)")
	}
}

func TestMustReadCertCommonName(t *testing.T) {
	dir := t.TempDir()
	certDER, _ := generateTestCert(t, "machine-cn-42")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})

	certPath := filepath.Join(dir, "enroll.crt")
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}

	if got := mustReadCertCommonName(certPath); got != "machine-cn-42" {
		t.Errorf("mustReadCertCommonName(valid) = %q, want %q", got, "machine-cn-42")
	}

	// Missing file -> "" never panics.
	if got := mustReadCertCommonName(filepath.Join(dir, "missing.crt")); got != "" {
		t.Errorf("mustReadCertCommonName(missing) = %q, want empty", got)
	}

	// Malformed file -> "" never panics.
	malformedPath := filepath.Join(dir, "malformed.crt")
	if err := os.WriteFile(malformedPath, []byte("not a pem cert"), 0o600); err != nil {
		t.Fatalf("write malformed cert: %v", err)
	}
	if got := mustReadCertCommonName(malformedPath); got != "" {
		t.Errorf("mustReadCertCommonName(malformed) = %q, want empty", got)
	}
}

func TestBuildPushTLSConfigRejectsBadKeySize(t *testing.T) {
	dir := t.TempDir()
	certDER, _ := generateTestCert(t, "machine-bad-key")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})

	certPath := filepath.Join(dir, "enroll.crt")
	keyPath := filepath.Join(dir, "enroll.key")
	caCertPath := filepath.Join(dir, "ca.crt")

	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := os.WriteFile(caCertPath, certPEM, 0o600); err != nil {
		t.Fatalf("write CA cert: %v", err)
	}
	// Bad key size: 32 bytes instead of the required 64 (ed25519.PrivateKeySize).
	if err := os.WriteFile(keyPath, make([]byte, 32), 0o600); err != nil {
		t.Fatalf("write bad key: %v", err)
	}

	if _, err := buildPushTLSConfig(certPath, keyPath, caCertPath); err == nil {
		t.Fatal("buildPushTLSConfig(bad key size): expected error, got nil")
	}
}
