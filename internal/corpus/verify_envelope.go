package corpus

import (
	"crypto/ed25519"
	"encoding/hex"
)

// VerifyEnvelopeSignature verifies the Ed25519 signature in env.Signing against
// pubKey and returns true only when the signature is cryptographically valid over
// the committed nonce and issuedAt.
//
// Fail-closed: returns false immediately on ANY error:
//   - env.Signing == nil (no signing block present)
//   - len(pubKey) != ed25519.PublicKeySize (missing OR malformed/corrupt trusted key)
//   - env.Signing.Signature is not valid hex (malformed signature)
//   - ed25519.Verify returns false (signature mismatch, tampered payload, wrong key)
//
// The signed bytes are reconstructed by calling canonicalSigningInput(env,
// env.Signing.Nonce, env.Signing.IssuedAt) — the same function used by
// SignEnvelope. Because both nonce and issuedAt are committed to the signed bytes
// (PUSH-01 / Phase 32 nonce fix), substituting either value in the SigningBlock
// causes verification to fail, preventing replay attacks.
//
// Callers MUST additionally check IssuedAt freshness (envelope age within
// MaxEnvelopeAgeSec) and nonce uniqueness (durable store lookup) before accepting
// a verified envelope. Those checks land in phases 33/35; this function proves
// only signature integrity over the committed nonce+issued_at values.
//
// Mirrors the fail-closed shape of catalog.VerifySignatureWithKey (catalog/verify.go:50).
func VerifyEnvelopeSignature(env PushEnvelope, pubKey ed25519.PublicKey) bool {
	// Fail-closed: no signing block, or a missing/malformed trusted public key.
	// The length check must be exact: ed25519.Verify PANICS when len(pubKey) is
	// non-zero but != PublicKeySize (e.g. a truncated/corrupt pinned key file),
	// so guarding only len==0 would turn a corrupt key into a crash instead of a
	// rejection.
	if env.Signing == nil || len(pubKey) != ed25519.PublicKeySize {
		return false
	}

	// Reconstruct the signed bytes using the nonce and issuedAt from the block.
	// Both values are committed to the signed bytes (PUSH-01 nonce fix);
	// tampering either field causes a different input → signature mismatch.
	msg, err := canonicalSigningInput(env, env.Signing.Nonce, env.Signing.IssuedAt)
	if err != nil {
		return false
	}

	// Hex-decode the signature (fail-closed on malformed input).
	sigBytes, err := hex.DecodeString(env.Signing.Signature)
	if err != nil {
		return false
	}

	return ed25519.Verify(pubKey, msg, sigBytes)
}
