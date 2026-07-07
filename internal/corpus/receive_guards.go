package corpus

import "time"

// SigningBlockComplete reports whether sb has all four signing-block fields
// populated: Issuer, Signature, IssuedAt, Nonce.
//
// This is the canonical, single implementation of the AGG-03 completeness
// gap closed in Phase 33: SigningBlock.Issuer is NOT part of
// canonicalSigningInput's signed bytes (internal/corpus/signer.go), so
// VerifyEnvelopeSignature alone cannot detect a crafted envelope with an
// empty/partial signing block — an attacker could submit an empty-Issuer
// envelope that still passes crypto verification. This check MUST run
// BEFORE VerifyEnvelopeSignature in any ingestion/receive pipeline (mirrors
// plan 33-05 task 2, SC-1, and is reused unchanged on the receive side,
// Phase 35).
//
// internal/aggregate delegates to this function — no second copy of this
// logic may exist anywhere else in the codebase (35-PATTERNS.md "Reuse,
// don't re-copy").
func SigningBlockComplete(sb *SigningBlock) bool {
	return sb != nil &&
		sb.Issuer != "" &&
		sb.Signature != "" &&
		sb.IssuedAt != "" &&
		sb.Nonce != ""
}

// EnvelopeFresh reports whether issuedAtRFC3339 parses as a valid RFC3339
// timestamp and falls within the freshness window:
// [now-maxAgeSec, now+clockSkewSec].
//
// An unparseable timestamp is treated as not fresh (fail-closed) — this
// covers both a malformed IssuedAt and the AGG-03 completeness gate not
// having run yet (empty string never parses).
//
// The window is parameterized (unlike the aggregator's hard-coded
// maxPushEnvelopeAgeSec/pushEnvelopeClockSkewSec constants) because the
// receive side reads its max-age bound from config
// (config.Config.MaxEnvelopeAgeSec()) while the aggregator's policy is a
// fixed package-local constant — both callers pass their own bound into
// this one canonical implementation.
//
// internal/aggregate delegates to this function — no second copy of this
// logic may exist anywhere else in the codebase.
func EnvelopeFresh(issuedAtRFC3339 string, now time.Time, maxAgeSec, clockSkewSec int) bool {
	issuedAt, err := time.Parse(time.RFC3339, issuedAtRFC3339)
	if err != nil {
		return false
	}
	age := now.Sub(issuedAt)
	if age > time.Duration(maxAgeSec)*time.Second {
		return false // too old
	}
	if age < -time.Duration(clockSkewSec)*time.Second {
		return false // issued too far in the future
	}
	return true
}
