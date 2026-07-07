package corpus

import (
	"crypto/ed25519"
	"testing"
)

// TestVerifyEnvelopeSignatureFailsClosedOnBadKey asserts the fail-closed guards:
// a nil signing block, an empty key, and — critically — a NON-empty wrong-size
// key (which would panic ed25519.Verify without the exact-length guard) all
// return false rather than panicking.
func TestVerifyEnvelopeSignatureFailsClosedOnBadKey(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	// A genuinely signed envelope so we isolate the key-guard behavior.
	signed := testEnvelope()
	block, err := SignEnvelopeWithIssuer(signed, priv, "test-issuer")
	if err != nil {
		t.Fatalf("SignEnvelopeWithIssuer: %v", err)
	}
	signed.Signing = &block

	// Sanity: the correct key verifies.
	if !VerifyEnvelopeSignature(signed, pub) {
		t.Fatal("correct key failed to verify a validly signed envelope")
	}

	// nil signing block -> false.
	noSigning := signed
	noSigning.Signing = nil
	if VerifyEnvelopeSignature(noSigning, pub) {
		t.Error("nil signing block verified true, want false")
	}

	// empty key -> false.
	if VerifyEnvelopeSignature(signed, ed25519.PublicKey{}) {
		t.Error("empty key verified true, want false")
	}

	// non-empty wrong-size key -> false, MUST NOT panic.
	shortKey := ed25519.PublicKey(make([]byte, 16))
	if VerifyEnvelopeSignature(signed, shortKey) {
		t.Error("wrong-size key verified true, want false")
	}
}
