package aggregate

// Internal test package (package aggregate, not aggregate_test) so tests can
// call the unexported signFanoutEnvelope directly.

import (
	"crypto/ed25519"
	"testing"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
)

// testFanoutEnvelope returns a minimal, valid PushEnvelope for signer tests.
func testFanoutEnvelope() corpus.PushEnvelope {
	return corpus.PushEnvelope{
		Signature: corpus.EnvelopeSignature{
			PackageOrExtensionID:  "npm:fanout-test-pkg",
			Version:               "1.0.0",
			BehaviorSignatureHash: corpus.BehaviorSigHash("bash", "~/.ssh/id_rsa", ""),
		},
		TrueLabel:      "malicious",
		ConfidenceTier: "enforce",
		SourceCount:    2,
		Scope:          corpus.ScopeOrgOnly,
		ActionHint:     corpus.ActionHintWatchAndBlock,
	}
}

// TestSignFanoutEnvelope verifies the org re-sign wrapper:
//   - The returned copy's Signing block has Issuer "org", a fresh nonce, and a
//     signature verifiable against orgPriv.Public().
//   - The input env is not mutated (its Signing pointer is unchanged).
//   - The returned envelope passes signingBlockComplete.
func TestSignFanoutEnvelope(t *testing.T) {
	_, orgPriv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	orgPub := orgPriv.Public().(ed25519.PublicKey)

	env := testFanoutEnvelope()
	originalSigningPtr := env.Signing // nil for a freshly-built envelope

	out, err := signFanoutEnvelope(env, orgPriv, orgSignerIssuer)
	if err != nil {
		t.Fatalf("signFanoutEnvelope: %v", err)
	}

	if out.Signing == nil {
		t.Fatal("signFanoutEnvelope: out.Signing is nil, want populated SigningBlock")
	}
	if out.Signing.Issuer != "org" {
		t.Errorf("Issuer = %q, want %q", out.Signing.Issuer, "org")
	}
	if !corpus.VerifyEnvelopeSignature(out, orgPub) {
		t.Error("VerifyEnvelopeSignature returned false for a signFanoutEnvelope-issued block (expected true)")
	}
	if !signingBlockComplete(out.Signing) {
		t.Error("signingBlockComplete returned false for the fanout-signed envelope (expected true)")
	}

	// The INPUT env must not be mutated — its Signing pointer must be unchanged.
	if env.Signing != originalSigningPtr {
		t.Error("signFanoutEnvelope mutated the input env's Signing pointer (expected the input untouched)")
	}
}

// TestSignFanoutEnvelopeFreshNoncePerCall verifies that two calls to
// signFanoutEnvelope on the same env yield DISTINCT nonces (SC-2: fresh nonce
// per machine/recipient, not reused across subscribers).
func TestSignFanoutEnvelopeFreshNoncePerCall(t *testing.T) {
	_, orgPriv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}

	env := testFanoutEnvelope()

	out1, err := signFanoutEnvelope(env, orgPriv, orgSignerIssuer)
	if err != nil {
		t.Fatalf("signFanoutEnvelope (call 1): %v", err)
	}
	out2, err := signFanoutEnvelope(env, orgPriv, orgSignerIssuer)
	if err != nil {
		t.Fatalf("signFanoutEnvelope (call 2): %v", err)
	}

	if out1.Signing.Nonce == out2.Signing.Nonce {
		t.Error("two signFanoutEnvelope calls on the same env produced the SAME nonce (expected distinct nonces per recipient)")
	}
}
