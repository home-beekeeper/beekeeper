package corpus

import (
	"crypto/ed25519"
	"path/filepath"
	"testing"
)

// testEnvelope returns a populated PushEnvelope suitable for signing tests.
func testEnvelope() PushEnvelope {
	return PushEnvelope{
		Signature: EnvelopeSignature{
			PackageOrExtensionID:  "npm:test-pkg",
			Version:               "1.2.3",
			BehaviorSignatureHash: BehaviorSigHash("bash", "~/.ssh/id_rsa", ""),
		},
		TrueLabel:      "malicious",
		ConfidenceTier: "enforce",
		SourceCount:    2,
		Scope:          ScopeOrgOnly,
		ActionHint:     ActionHintWatchAndBlock,
	}
}

// TestVerifyEnvelopeSignatureRoundTrip verifies that SignEnvelope → assign Signing →
// VerifyEnvelopeSignature returns true with the matching public key.
func TestVerifyEnvelopeSignatureRoundTrip(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "corpus-signing.key")

	env := testEnvelope()

	block, err := SignEnvelope(env, keyPath)
	if err != nil {
		t.Fatalf("SignEnvelope: %v", err)
	}
	env.Signing = &block

	priv, err := LoadOrCreateSigningKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSigningKey: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)

	if !VerifyEnvelopeSignature(env, pub) {
		t.Fatal("VerifyEnvelopeSignature returned false for valid round-trip (want true)")
	}
}

// TestVerifyEnvelopeSignatureNonceTamper verifies that replacing env.Signing.Nonce
// with a different value causes VerifyEnvelopeSignature to return false.
func TestVerifyEnvelopeSignatureNonceTamper(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "corpus-signing.key")

	env := testEnvelope()

	block, err := SignEnvelope(env, keyPath)
	if err != nil {
		t.Fatalf("SignEnvelope: %v", err)
	}
	env.Signing = &block

	priv, err := LoadOrCreateSigningKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSigningKey: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)

	// Tamper: replace nonce with a different value.
	tampered := *env.Signing
	tampered.Nonce = "deadbeefdeadbeefdeadbeefdeadbeef"
	env.Signing = &tampered

	if VerifyEnvelopeSignature(env, pub) {
		t.Fatal("VerifyEnvelopeSignature returned true after nonce tamper (want false)")
	}
}

// TestVerifyEnvelopeSignatureIssuedAtTamper verifies that replacing
// env.Signing.IssuedAt with a different timestamp causes VerifyEnvelopeSignature
// to return false.
func TestVerifyEnvelopeSignatureIssuedAtTamper(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "corpus-signing.key")

	env := testEnvelope()

	block, err := SignEnvelope(env, keyPath)
	if err != nil {
		t.Fatalf("SignEnvelope: %v", err)
	}
	env.Signing = &block

	priv, err := LoadOrCreateSigningKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSigningKey: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)

	// Tamper: replace issuedAt with a different timestamp.
	tampered := *env.Signing
	tampered.IssuedAt = "2020-01-01T00:00:00Z"
	env.Signing = &tampered

	if VerifyEnvelopeSignature(env, pub) {
		t.Fatal("VerifyEnvelopeSignature returned true after issuedAt tamper (want false)")
	}
}

// TestVerifyEnvelopeSignatureNilSigning verifies that VerifyEnvelopeSignature
// returns false when env.Signing is nil (fail-closed: no signing block = reject).
func TestVerifyEnvelopeSignatureNilSigning(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "corpus-signing.key")

	priv, err := LoadOrCreateSigningKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSigningKey: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)

	env := testEnvelope()
	// env.Signing is nil by construction.

	if VerifyEnvelopeSignature(env, pub) {
		t.Fatal("VerifyEnvelopeSignature returned true with nil Signing (want false, fail-closed)")
	}
}

// TestVerifyEnvelopeSignatureWrongKey verifies that VerifyEnvelopeSignature
// returns false when called with a different public key than the one that signed.
func TestVerifyEnvelopeSignatureWrongKey(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "corpus-signing.key")
	wrongKeyPath := filepath.Join(dir, "wrong.key")

	env := testEnvelope()

	block, err := SignEnvelope(env, keyPath)
	if err != nil {
		t.Fatalf("SignEnvelope: %v", err)
	}
	env.Signing = &block

	// Load a different key to use as the "wrong" public key.
	wrongPriv, err := LoadOrCreateSigningKey(wrongKeyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSigningKey (wrong): %v", err)
	}
	wrongPub := wrongPriv.Public().(ed25519.PublicKey)

	if VerifyEnvelopeSignature(env, wrongPub) {
		t.Fatal("VerifyEnvelopeSignature returned true with wrong key (want false)")
	}
}
