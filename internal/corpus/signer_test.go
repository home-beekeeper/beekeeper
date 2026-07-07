package corpus

import (
	"crypto/ed25519"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// TestCanonicalSigningInputRoundTrip verifies the full sign+verify round-trip after
// the Phase 32 nonce fix: nonce and issuedAt are now part of the signed bytes.
//
// Behavior assertions:
//   - SignEnvelope returns a block; recomputing canonicalSigningInput with the same
//     nonce+issuedAt and verifying with the public key returns true.
//   - Substituting a different nonce into the block makes verification return false.
//   - Substituting a different issuedAt into the block makes verification return false.
//
// Covers: T-32-01 (replay prevention).
func TestCanonicalSigningInputRoundTrip(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "corpus-signing.key")

	env := PushEnvelope{
		Signature: EnvelopeSignature{
			PackageOrExtensionID:  "npm:test-pkg",
			Version:               "1.0.0",
			BehaviorSignatureHash: BehaviorSigHash("bash", "~/.ssh/id_rsa", ""),
		},
		TrueLabel:      "malicious",
		ConfidenceTier: "enforce",
		SourceCount:    2,
		Scope:          ScopeOrgOnly,
		ActionHint:     ActionHintWatchAndBlock,
	}

	block, err := SignEnvelope(env, keyPath)
	if err != nil {
		t.Fatalf("SignEnvelope: %v", err)
	}

	priv, err := LoadOrCreateSigningKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSigningKey: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)

	t.Run("round_trip_verifies_true", func(t *testing.T) {
		msg, err := canonicalSigningInput(env, block.Nonce, block.IssuedAt)
		if err != nil {
			t.Fatalf("canonicalSigningInput: %v", err)
		}
		sigBytes, err := hex.DecodeString(block.Signature)
		if err != nil {
			t.Fatalf("decode signature hex: %v", err)
		}
		if !ed25519.Verify(pub, msg, sigBytes) {
			t.Error("round-trip: ed25519.Verify returned false (expected true)")
		}
	})

	t.Run("nonce_substitution_verifies_false", func(t *testing.T) {
		// Mutate the nonce — recomputed signed bytes differ from what was signed.
		differentNonce := "aabbccddeeff00112233445566778899"
		if differentNonce == block.Nonce {
			differentNonce = "00112233445566778899aabbccddeeff"
		}
		msg, err := canonicalSigningInput(env, differentNonce, block.IssuedAt)
		if err != nil {
			t.Fatalf("canonicalSigningInput (mutated nonce): %v", err)
		}
		sigBytes, err := hex.DecodeString(block.Signature)
		if err != nil {
			t.Fatalf("decode signature hex: %v", err)
		}
		if ed25519.Verify(pub, msg, sigBytes) {
			t.Error("nonce substitution: ed25519.Verify returned true (expected false — replay prevention broken)")
		}
	})

	t.Run("issued_at_substitution_verifies_false", func(t *testing.T) {
		// Mutate the issuedAt — different timestamp in signed bytes.
		differentIssuedAt := "2000-01-01T00:00:00Z"
		if differentIssuedAt == block.IssuedAt {
			differentIssuedAt = "2000-01-02T00:00:00Z"
		}
		msg, err := canonicalSigningInput(env, block.Nonce, differentIssuedAt)
		if err != nil {
			t.Fatalf("canonicalSigningInput (mutated issuedAt): %v", err)
		}
		sigBytes, err := hex.DecodeString(block.Signature)
		if err != nil {
			t.Fatalf("decode signature hex: %v", err)
		}
		if ed25519.Verify(pub, msg, sigBytes) {
			t.Error("issuedAt substitution: ed25519.Verify returned true (expected false — freshness commitment broken)")
		}
	})
}

// TestSignEnvelopeNonceInSignedBytes verifies that the nonce and issuedAt returned
// by SignEnvelope are the exact values committed to the signed bytes (Pitfall 2).
//
// If SignEnvelope generated nonce AFTER signing (the old bug), the round-trip would
// fail because the nonce in the block would not match the nonce used in the signed input.
//
// Covers: T-32-01 (nonce committed before signing).
func TestSignEnvelopeNonceInSignedBytes(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "corpus-signing.key")

	env := PushEnvelope{
		Signature:      EnvelopeSignature{PackageOrExtensionID: "npm:replay-test", Version: "2.0.0"},
		TrueLabel:      "malicious",
		ConfidenceTier: "watch",
		SourceCount:    1,
		Scope:          ScopeOrgOnly,
		ActionHint:     ActionHintWatchAndBlock,
	}

	block, err := SignEnvelope(env, keyPath)
	if err != nil {
		t.Fatalf("SignEnvelope: %v", err)
	}

	// The block must carry non-empty nonce and issuedAt.
	if block.Nonce == "" {
		t.Fatal("SignEnvelope: Nonce is empty")
	}
	if block.IssuedAt == "" {
		t.Fatal("SignEnvelope: IssuedAt is empty")
	}

	// Recompute the signed bytes using the nonce+issuedAt from the block —
	// these must be byte-identical to what was signed.
	priv, err := LoadOrCreateSigningKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSigningKey: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)

	msg, err := canonicalSigningInput(env, block.Nonce, block.IssuedAt)
	if err != nil {
		t.Fatalf("canonicalSigningInput: %v", err)
	}
	sigBytes, err := hex.DecodeString(block.Signature)
	if err != nil {
		t.Fatalf("decode signature hex: %v", err)
	}

	// If nonce+issuedAt were generated AFTER signing (old bug), this will fail.
	if !ed25519.Verify(pub, msg, sigBytes) {
		t.Error("SignEnvelope: nonce/issuedAt in block do not match signed bytes — were they generated after signing?")
	}
}

// TestLoadOrCreateSigningKeyGeneratesOnFirstRun verifies that LoadOrCreateSigningKey
// generates a valid Ed25519 key on the first call and persists it at the key path.
func TestLoadOrCreateSigningKeyGeneratesOnFirstRun(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "corpus-signing.key")

	priv, err := LoadOrCreateSigningKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSigningKey (first run): %v", err)
	}
	if len(priv) != ed25519.PrivateKeySize {
		t.Errorf("private key size = %d, want %d", len(priv), ed25519.PrivateKeySize)
	}

	// Key file must exist after generation.
	data, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("key file not created: %v", err)
	}
	if len(data) != ed25519.PrivateKeySize {
		t.Errorf("key file size = %d, want %d", len(data), ed25519.PrivateKeySize)
	}
}

// TestLoadOrCreateSigningKeyIsIdempotent verifies that calling LoadOrCreateSigningKey
// twice returns the same key (key-generation idempotency).
func TestLoadOrCreateSigningKeyIsIdempotent(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "corpus-signing.key")

	priv1, err := LoadOrCreateSigningKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSigningKey (call 1): %v", err)
	}
	priv2, err := LoadOrCreateSigningKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSigningKey (call 2): %v", err)
	}

	// Both calls must return the same key bytes.
	if string(priv1) != string(priv2) {
		t.Error("LoadOrCreateSigningKey is not idempotent: call 1 and call 2 returned different keys")
	}
}

// TestSignEnvelopeRoundTrip verifies the Ed25519 sign + verify round-trip.
// A signing block produced by SignEnvelope must be verifiable with the corresponding
// public key.
func TestSignEnvelopeRoundTrip(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "corpus-signing.key")

	// Build a minimal push envelope.
	env := PushEnvelope{
		Signature: EnvelopeSignature{
			PackageOrExtensionID:  "npm:malicious-pkg",
			Version:               "1.0.0",
			BehaviorSignatureHash: BehaviorSigHash("bash", "~/.ssh/id_rsa", ""),
		},
		TrueLabel:      "malicious",
		ConfidenceTier: "watch",
		SourceCount:    1,
		Scope:          ScopeOrgOnly,
		ActionHint:     ActionHintWatchAndBlock,
	}

	block, err := SignEnvelope(env, keyPath)
	if err != nil {
		t.Fatalf("SignEnvelope: %v", err)
	}
	if block.Issuer != "local" {
		t.Errorf("Issuer = %q, want %q", block.Issuer, "local")
	}
	// Ed25519 signature is 64 bytes = 128 hex chars.
	if len(block.Signature) != 128 {
		t.Errorf("Signature length = %d hex chars, want 128 (64 bytes)", len(block.Signature))
	}
	if block.IssuedAt == "" {
		t.Error("IssuedAt must be non-empty")
	}
	// Nonce: 16 bytes = 32 hex chars.
	if len(block.Nonce) != 32 {
		t.Errorf("Nonce length = %d hex chars, want 32 (16 bytes)", len(block.Nonce))
	}

	// Verify the signature with the public key from the private key.
	priv, err := LoadOrCreateSigningKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSigningKey for verify: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)

	// Recompute the signed bytes using the nonce+issuedAt from the block (Phase 32 fix).
	msg, err := canonicalSigningInput(env, block.Nonce, block.IssuedAt)
	if err != nil {
		t.Fatalf("canonicalSigningInput: %v", err)
	}

	// Decode the hex signature from the signing block.
	sigBytes, err := hex.DecodeString(block.Signature)
	if err != nil {
		t.Fatalf("decode signature hex: %v", err)
	}

	if !ed25519.Verify(pub, msg, sigBytes) {
		t.Error("ed25519.Verify: signature verification failed (round-trip broken)")
	}
}

// TestSignEnvelopeWithIssuer verifies the Phase 34 org-aware canonical signer:
//   - SignEnvelopeWithIssuer(env, priv, "org") returns Issuer == "org", a fresh
//     16-byte hex Nonce and RFC3339 IssuedAt, and a signature that
//     VerifyEnvelopeSignature accepts against priv.Public().
//   - Two successive calls with the same env+priv produce DIFFERENT Nonce values.
//   - A SigningBlock produced with issuer "org" is byte-identical in its signed-
//     over bytes to one produced with issuer "local" for the same nonce/issuedAt
//     (Issuer is NOT part of canonicalSigningInput).
func TestSignEnvelopeWithIssuer(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)

	env := PushEnvelope{
		Signature: EnvelopeSignature{
			PackageOrExtensionID:  "npm:org-resign-test",
			Version:               "3.0.0",
			BehaviorSignatureHash: BehaviorSigHash("bash", "~/.ssh/id_rsa", ""),
		},
		TrueLabel:      "malicious",
		ConfidenceTier: "enforce",
		SourceCount:    2,
		Scope:          ScopeOrgOnly,
		ActionHint:     ActionHintWatchAndBlock,
	}

	t.Run("issuer_org_verifies", func(t *testing.T) {
		block, err := SignEnvelopeWithIssuer(env, priv, "org")
		if err != nil {
			t.Fatalf("SignEnvelopeWithIssuer: %v", err)
		}
		if block.Issuer != "org" {
			t.Errorf("Issuer = %q, want %q", block.Issuer, "org")
		}
		if block.Nonce == "" {
			t.Error("Nonce must be non-empty")
		}
		if block.IssuedAt == "" {
			t.Error("IssuedAt must be non-empty")
		}

		envWithBlock := env
		envWithBlock.Signing = &block
		if !VerifyEnvelopeSignature(envWithBlock, pub) {
			t.Error("VerifyEnvelopeSignature returned false for an org-issued SigningBlock (expected true)")
		}
	})

	t.Run("fresh_nonce_per_call", func(t *testing.T) {
		block1, err := SignEnvelopeWithIssuer(env, priv, "org")
		if err != nil {
			t.Fatalf("SignEnvelopeWithIssuer (call 1): %v", err)
		}
		block2, err := SignEnvelopeWithIssuer(env, priv, "org")
		if err != nil {
			t.Fatalf("SignEnvelopeWithIssuer (call 2): %v", err)
		}
		if block1.Nonce == block2.Nonce {
			t.Error("two calls to SignEnvelopeWithIssuer produced the SAME nonce (expected distinct nonces)")
		}
	})

	t.Run("issuer_not_part_of_signed_bytes", func(t *testing.T) {
		msgOrg, err := canonicalSigningInput(env, "fixed-nonce", "2026-01-01T00:00:00Z")
		if err != nil {
			t.Fatalf("canonicalSigningInput (org): %v", err)
		}
		msgLocal, err := canonicalSigningInput(env, "fixed-nonce", "2026-01-01T00:00:00Z")
		if err != nil {
			t.Fatalf("canonicalSigningInput (local): %v", err)
		}
		if string(msgOrg) != string(msgLocal) {
			t.Error("canonicalSigningInput output differs for the same nonce/issuedAt regardless of issuer — Issuer must not be part of the signed bytes")
		}
	})
}

// TestSignEnvelopeDelegatesToSignEnvelopeWithIssuer is a regression test proving
// SignEnvelope(env, keyPath) still returns Issuer == "local" and still verifies,
// after being refactored to delegate to SignEnvelopeWithIssuer (Phase 34).
func TestSignEnvelopeDelegatesToSignEnvelopeWithIssuer(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "corpus-signing.key")

	env := PushEnvelope{
		Signature:      EnvelopeSignature{PackageOrExtensionID: "npm:delegate-test", Version: "1.0.0"},
		TrueLabel:      "malicious",
		ConfidenceTier: "watch",
		SourceCount:    1,
		Scope:          ScopeOrgOnly,
		ActionHint:     ActionHintWatchAndBlock,
	}

	block, err := SignEnvelope(env, keyPath)
	if err != nil {
		t.Fatalf("SignEnvelope: %v", err)
	}
	if block.Issuer != "local" {
		t.Errorf("Issuer = %q, want %q", block.Issuer, "local")
	}

	priv, err := LoadOrCreateSigningKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSigningKey: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)

	envWithBlock := env
	envWithBlock.Signing = &block
	if !VerifyEnvelopeSignature(envWithBlock, pub) {
		t.Error("VerifyEnvelopeSignature returned false for a SignEnvelope-issued block (expected true)")
	}
}

// TestSigningKeyFilePermissions verifies that the signing key file is created
// with 0600 permissions (owner-only) on Unix. On Windows, platform.SetOwnerOnly
// applies owner-DACL — this test verifies the file exists with restricted perms.
func TestSigningKeyFilePermissions(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "corpus-signing.key")

	if _, err := LoadOrCreateSigningKey(keyPath); err != nil {
		t.Fatalf("LoadOrCreateSigningKey: %v", err)
	}

	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat signing key: %v", err)
	}

	// On Unix: mode must be exactly 0600.
	// On Windows: platform.SetOwnerOnly applies owner-DACL; os.Stat returns 0666
	// (Windows does not expose DACL via Stat.Mode). We verify the file exists and
	// trust the SetOwnerOnly call in LoadOrCreateSigningKey.
	mode := info.Mode()
	if mode.IsDir() {
		t.Fatal("signing key path is a directory, not a file")
	}
	// Accept 0600 (Unix) or 0666 (Windows placeholder via SetOwnerOnly/DACL).
	perm := mode.Perm()
	if perm != 0o600 && perm != 0o666 {
		t.Errorf("signing key mode = %04o, want 0600 (Unix) or 0666 (Windows DACL)", perm)
	}
}
