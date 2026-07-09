package aggregate

// server_chain_test.go — 36-07 gap_closure regression test.
//
// The 36-04 two-machine E2E surfaced a release-blocker: `aggregate init`
// advertises the ORG CA's SPKI fingerprint for the operator to confirm
// out-of-band, but buildTLSConfig presented ONLY the issued serving leaf
// cert during the TLS handshake — a distinct Ed25519 keypair from the CA
// (GenerateServingCert generates a fresh keypair per invocation). Because
// corpus.buildEnrollmentTLSConfig's VerifyPeerCertificate loops over the
// PRESENTED chain looking for the pinned CA fingerprint, CA-fingerprint
// enrollment could never succeed against a real (distinct-cert) deployment.
// It was masked everywhere by tests using a self-signed single cert
// (leaf == CA, one keypair).
//
// This file proves the fix using newTestCerts' DISTINCT CA + serving cert
// (the exact shape that exposed the bug) — never a self-signed single-cert
// double — at both the config-shape level and the full handshake level via
// the real corpus.Enroll client path.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
)

// TestBuildTLSConfigPresentsCAInChain verifies that buildTLSConfig, given a
// DISTINCT CA + serving cert (newTestCerts), presents a two-cert chain:
// [servingLeaf, CA]. The second cert's SHA-256(SubjectPublicKeyInfo) must
// equal the CA fingerprint that `aggregate init` advertises to the operator
// (aggregate.FingerprintHex over the CA DER).
func TestBuildTLSConfigPresentsCAInChain(t *testing.T) {
	tc := newTestCerts(t)

	caCertPEM := tc.caCertPEM
	servingCertPEM, err := os.ReadFile(tc.cfg.ServingCertPath)
	if err != nil {
		t.Fatalf("read serving cert: %v", err)
	}
	rawKey, err := os.ReadFile(tc.cfg.ServingKeyPath)
	if err != nil {
		t.Fatalf("read serving key: %v", err)
	}
	servingKeyPEM := ed25519PrivToPKCS8PEM(t, rawKey)

	tlsCfg, err := buildTLSConfig(caCertPEM, servingCertPEM, servingKeyPEM)
	if err != nil {
		t.Fatalf("buildTLSConfig: %v", err)
	}

	if len(tlsCfg.Certificates) != 1 {
		t.Fatalf("Certificates got %d entries, want 1 (single tls.Certificate holding the chain)", len(tlsCfg.Certificates))
	}
	chain := tlsCfg.Certificates[0].Certificate
	if len(chain) != 2 {
		t.Fatalf("presented chain length got %d, want 2 ([servingLeaf, CA])", len(chain))
	}

	// First entry must be the serving leaf (distinct SPKI from the CA —
	// GenerateServingCert always generates a fresh keypair).
	leafCert, err := x509.ParseCertificate(chain[0])
	if err != nil {
		t.Fatalf("parse presented leaf: %v", err)
	}
	leafSum := sha256.Sum256(leafCert.RawSubjectPublicKeyInfo)

	// Second entry must be the CA, and its SPKI fingerprint must equal
	// aggregate.FingerprintHex(caDER) — the exact value `aggregate init`
	// advertises for out-of-band operator confirmation.
	wantCAFingerprint, err := FingerprintHex(tc.caCertDER)
	if err != nil {
		t.Fatalf("FingerprintHex(caCertDER): %v", err)
	}
	gotCAFingerprint, err := FingerprintHex(chain[1])
	if err != nil {
		t.Fatalf("FingerprintHex(chain[1]): %v", err)
	}
	if gotCAFingerprint != wantCAFingerprint {
		t.Fatalf("presented chain[1] fingerprint got %s, want CA fingerprint %s", gotCAFingerprint, wantCAFingerprint)
	}

	caCert, err := x509.ParseCertificate(chain[1])
	if err != nil {
		t.Fatalf("parse presented CA entry: %v", err)
	}
	caSum := sha256.Sum256(caCert.RawSubjectPublicKeyInfo)
	if leafSum == caSum {
		t.Fatal("leaf and CA SPKI must be DISTINCT (fixture bug: not exercising the real two-cert shape)")
	}
}

// TestBuildTLSConfigNoCACertBlockFailsClosed verifies buildTLSConfig returns
// an error (fails closed) when the CA cert PEM has no CERTIFICATE block,
// rather than silently presenting a leaf-only chain.
func TestBuildTLSConfigNoCACertBlockFailsClosed(t *testing.T) {
	tc := newTestCerts(t)

	servingCertPEM, err := os.ReadFile(tc.cfg.ServingCertPath)
	if err != nil {
		t.Fatalf("read serving cert: %v", err)
	}
	rawKey, err := os.ReadFile(tc.cfg.ServingKeyPath)
	if err != nil {
		t.Fatalf("read serving key: %v", err)
	}
	servingKeyPEM := ed25519PrivToPKCS8PEM(t, rawKey)

	_, err = buildTLSConfig([]byte("not a PEM block"), servingCertPEM, servingKeyPEM)
	if err == nil {
		t.Fatal("buildTLSConfig with no CA CERTIFICATE block must fail closed, not silently omit the CA from the chain")
	}
}

// TestCAFingerprintEnrollmentSucceedsAgainstDistinctCertChain is the
// handshake-level regression proof: a real corpus.Enroll client (which
// internally builds its TLS config via the unexported
// buildEnrollmentTLSConfig, pinned to the CA fingerprint) must complete
// enrollment against a listener built from buildTLSConfig, using DISTINCT
// CA + serving certs (newTestCerts / startAggServer) — the exact shape that
// exposed the original bug. Before the 36-07 fix this failed with
// "aggregator CA fingerprint mismatch" because only the serving leaf was
// presented.
func TestCAFingerprintEnrollmentSucceedsAgainstDistinctCertChain(t *testing.T) {
	tc := newTestCerts(t)
	addr, _ := startAggServer(t, tc)

	caFingerprint, err := FingerprintHex(tc.caCertDER)
	if err != nil {
		t.Fatalf("FingerprintHex: %v", err)
	}

	dir := t.TempDir()
	stdout := &bytes.Buffer{}
	cfg := corpus.EnrollConfig{
		AggregatorURL:      "https://" + addr,
		CAFingerprintHex:   caFingerprint,
		EnrollmentToken:    tc.cfg.EnrollmentToken,
		EnrollmentKeyPath:  filepath.Join(dir, "enroll.key"),
		EnrollmentCertPath: filepath.Join(dir, "enroll.crt"),
		OrgCACertPath:      filepath.Join(dir, "org-ca.crt"),
		Hostname:           "distinct-chain-test-host",
		// Enroll's typed-confirmation step compares Stdin input against the
		// fingerprint it computes over the FETCHED ca.crt response body,
		// i.e. the real CA cert content — which is the same CA fingerprint
		// pinned above.
		Stdin:  strings.NewReader(caFingerprint + "\n"),
		Stdout: stdout,
	}

	if err := corpus.Enroll(context.Background(), cfg); err != nil {
		t.Fatalf("CA-fingerprint-pinned enrollment must succeed against a real [leaf, CA] chain (36-07 fix): %v\nstdout:\n%s", err, stdout.String())
	}

	if _, err := os.Stat(cfg.EnrollmentCertPath); err != nil {
		t.Fatalf("enrollment cert not written: %v", err)
	}
	if _, err := os.Stat(cfg.OrgCACertPath); err != nil {
		t.Fatalf("org CA cert not written: %v", err)
	}
}

// TestCAFingerprintEnrollmentWrongFingerprintRejected verifies that a client
// pinned to a fingerprint that matches NEITHER the presented leaf NOR the
// presented CA is rejected at the TLS handshake — proving the fix does not
// weaken fingerprint verification into an accept-anything path.
func TestCAFingerprintEnrollmentWrongFingerprintRejected(t *testing.T) {
	tc := newTestCerts(t)
	addr, _ := startAggServer(t, tc)

	// A syntactically valid but definitely-wrong fingerprint (all zeros).
	wrongFingerprint := strings.Repeat("00:", 31) + "00"

	dir := t.TempDir()
	stdout := &bytes.Buffer{}
	cfg := corpus.EnrollConfig{
		AggregatorURL:      "https://" + addr,
		CAFingerprintHex:   wrongFingerprint,
		EnrollmentToken:    tc.cfg.EnrollmentToken,
		EnrollmentKeyPath:  filepath.Join(dir, "enroll.key"),
		EnrollmentCertPath: filepath.Join(dir, "enroll.crt"),
		OrgCACertPath:      filepath.Join(dir, "org-ca.crt"),
		Hostname:           "distinct-chain-wrong-fp-test-host",
		Stdin:              strings.NewReader(wrongFingerprint + "\n"),
		Stdout:             stdout,
	}

	err := corpus.Enroll(context.Background(), cfg)
	if err == nil {
		t.Fatal("enrollment pinned to a fingerprint matching no presented cert must fail")
	}
	if !strings.Contains(err.Error(), "fingerprint mismatch") {
		t.Fatalf("expected a fingerprint-mismatch error, got: %v", err)
	}
	if _, statErr := os.Stat(cfg.EnrollmentCertPath); statErr == nil {
		t.Fatal("enrollment cert must NOT be written when the fingerprint pin fails")
	}
}
