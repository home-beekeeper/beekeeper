package corpus

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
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

// --- Task 2: PushNewlyConfirmed — no-op gate, enrollment-key signing, fail-open ---

func TestPushNewlyConfirmedNoOpWhenURLEmpty(t *testing.T) {
	var calls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	cfg := newTestPushClientConfig(t, "machine-empty-url")
	cfg.AggregatorURL = "" // PUSH-02 no-op gate

	rec := CorpusRecord{
		TrueLabel: "malicious",
		PushEnvelope: &PushEnvelope{
			TrueLabel:  "malicious",
			ActionHint: ActionHintWatchAndBlock,
		},
	}

	if err := PushNewlyConfirmed(context.Background(), cfg, rec); err != nil {
		t.Fatalf("PushNewlyConfirmed(empty URL): expected nil, got %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Errorf("PushNewlyConfirmed(empty URL): expected zero HTTP calls, got %d", got)
	}
}

func TestPushNewlyConfirmedFailOpen(t *testing.T) {
	cfg := newTestPushClientConfig(t, "machine-unreachable")
	cfg.AggregatorURL = "https://127.0.0.1:1" // nothing listens here; connection refused

	rec := CorpusRecord{
		TrueLabel: "malicious",
		PushEnvelope: &PushEnvelope{
			TrueLabel:  "malicious",
			ActionHint: ActionHintWatchAndBlock,
		},
	}

	if err := PushNewlyConfirmed(context.Background(), cfg, rec); err != nil {
		t.Fatalf("PushNewlyConfirmed(unreachable aggregator): expected nil (fail-open), got %v", err)
	}
}

func TestPushEnvelopeSigningBlockComplete(t *testing.T) {
	cfg := newTestPushClientConfig(t, "machine-signing-block")
	cfg.AggregatorURL = "https://aggregator.invalid" // never dialed; seam intercepts postPushEnvelope

	var captured PushEnvelope
	var calls int
	orig := postPushEnvelopeFn
	postPushEnvelopeFn = func(_ context.Context, _ PushClientConfig, env PushEnvelope) error {
		calls++
		captured = env
		return nil
	}
	defer func() { postPushEnvelopeFn = orig }()

	rec := CorpusRecord{
		TrueLabel: "malicious",
		PushEnvelope: &PushEnvelope{
			TrueLabel:  "malicious",
			ActionHint: ActionHintWatchAndBlock,
		},
	}

	if err := PushNewlyConfirmed(context.Background(), cfg, rec); err != nil {
		t.Fatalf("PushNewlyConfirmed: unexpected error: %v", err)
	}
	if calls != 1 {
		t.Fatalf("postPushEnvelopeFn calls = %d, want 1", calls)
	}
	if captured.Signing == nil {
		t.Fatal("transmitted envelope Signing block is nil")
	}

	wantIssuer := mustReadCertCommonName(cfg.EnrollmentCertPath)
	if wantIssuer == "" {
		t.Fatal("test setup error: mustReadCertCommonName returned empty for a valid cert")
	}
	if captured.Signing.Issuer != wantIssuer {
		t.Errorf("Signing.Issuer = %q, want %q (enrollment cert CommonName)", captured.Signing.Issuer, wantIssuer)
	}
	if captured.Signing.Signature == "" {
		t.Error("Signing.Signature must be non-empty")
	}
	if captured.Signing.IssuedAt == "" {
		t.Error("Signing.IssuedAt must be non-empty")
	}
	if captured.Signing.Nonce == "" {
		t.Error("Signing.Nonce must be non-empty")
	}
}

func TestPushUsesEnrollmentKeyNotCorpusSigningKey(t *testing.T) {
	cfg := newTestPushClientConfig(t, "machine-key-check")
	cfg.AggregatorURL = "https://aggregator.invalid"

	var captured PushEnvelope
	orig := postPushEnvelopeFn
	postPushEnvelopeFn = func(_ context.Context, _ PushClientConfig, env PushEnvelope) error {
		captured = env
		return nil
	}
	defer func() { postPushEnvelopeFn = orig }()

	envelope := &PushEnvelope{
		TrueLabel:  "malicious",
		ActionHint: ActionHintWatchAndBlock,
	}
	rec := CorpusRecord{TrueLabel: "malicious", PushEnvelope: envelope}

	if err := PushNewlyConfirmed(context.Background(), cfg, rec); err != nil {
		t.Fatalf("PushNewlyConfirmed: unexpected error: %v", err)
	}

	// The transmitted signature must verify under the enrollment public key
	// (the one at cfg.EnrollmentKeyPath).
	enrollPriv, err := LoadOrCreateEnrollmentKey(cfg.EnrollmentKeyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateEnrollmentKey: %v", err)
	}
	enrollPub, ok := enrollPriv.Public().(ed25519.PublicKey)
	if !ok {
		t.Fatal("enrollment private key Public() did not return an ed25519.PublicKey")
	}
	if !VerifyEnvelopeSignature(captured, enrollPub) {
		t.Error("transmitted envelope signature does not verify under the enrollment public key")
	}

	// Behavioral proof of key selection: signing the SAME envelope content with
	// a DIFFERENT key must NOT verify under the enrollment public key.
	otherKeyPath := filepath.Join(t.TempDir(), "other.key")
	otherBlock, err := SignEnvelope(*envelope, otherKeyPath)
	if err != nil {
		t.Fatalf("SignEnvelope(other key): %v", err)
	}
	otherEnv := *envelope
	otherEnv.Signing = &otherBlock
	if VerifyEnvelopeSignature(otherEnv, enrollPub) {
		t.Error("envelope signed with a DIFFERENT key must NOT verify under the enrollment public key")
	}
}

func TestPushSkipsNonMaliciousOrNilEnvelope(t *testing.T) {
	var httpCalls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&httpCalls, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	cfg := newTestPushClientConfig(t, "machine-skip-gate")
	cfg.AggregatorURL = ts.URL

	// Defense-in-depth: also intercept the seam so the test fails loudly (not
	// just via a stray real HTTP call) if the defensive gate regresses.
	var seamCalls int32
	orig := postPushEnvelopeFn
	postPushEnvelopeFn = func(_ context.Context, _ PushClientConfig, _ PushEnvelope) error {
		atomic.AddInt32(&seamCalls, 1)
		return nil
	}
	defer func() { postPushEnvelopeFn = orig }()

	// Case 1: nil PushEnvelope.
	rec1 := CorpusRecord{TrueLabel: "malicious", PushEnvelope: nil}
	if err := PushNewlyConfirmed(context.Background(), cfg, rec1); err != nil {
		t.Fatalf("PushNewlyConfirmed(nil envelope): expected nil, got %v", err)
	}

	// Case 2: non-malicious TrueLabel on the outer record.
	rec2 := CorpusRecord{
		TrueLabel: "benign",
		PushEnvelope: &PushEnvelope{
			TrueLabel:  "malicious",
			ActionHint: ActionHintWatchAndBlock,
		},
	}
	if err := PushNewlyConfirmed(context.Background(), cfg, rec2); err != nil {
		t.Fatalf("PushNewlyConfirmed(non-malicious TrueLabel): expected nil, got %v", err)
	}

	if got := atomic.LoadInt32(&seamCalls); got != 0 {
		t.Errorf("PushNewlyConfirmed: expected zero seam calls for skipped records, got %d", got)
	}
	if got := atomic.LoadInt32(&httpCalls); got != 0 {
		t.Errorf("PushNewlyConfirmed: expected zero HTTP calls for skipped records, got %d", got)
	}
}
