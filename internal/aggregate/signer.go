// signer.go — org re-sign wrapper for aggregator fan-out envelopes (AGG-05).
//
// This file does NOT define a signing-input struct or reimplement
// canonicalSigningInput. All signing routes through the single canonical
// corpus.SignEnvelopeWithIssuer (internal/corpus/signer.go) — see 34-PATTERNS.md
// "Don't Hand-Roll" and 34-RESEARCH.md Assumption A3.
package aggregate

import (
	"crypto/ed25519"
	"fmt"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
)

// orgSignerIssuer identifies the aggregator's org-level re-signature in the
// SigningBlock.Issuer field. Issuer is informational only and is NOT part of
// the signed bytes (see corpus.canonicalSigningInput) — it cannot be used to
// forge or alter verification.
const orgSignerIssuer = "org"

// signFanoutEnvelope returns a COPY of env whose Signing block has been
// re-signed with orgPriv under the given issuer, with a FRESH nonce for this
// call. The input env is not mutated — env.Signing keeps pointing at its
// original block; only the returned copy's Signing pointer is replaced.
//
// Callers MUST call this once per subscriber dispatch (not once per broadcast)
// so that every recipient gets an independent nonce (RESEARCH.md Pattern 3 /
// Pitfall 1 — a captured envelope must not be replayable machine-to-machine).
// This function does not read a key path per call; the caller passes the
// already-loaded orgPriv (loaded once at server Start()).
func signFanoutEnvelope(env corpus.PushEnvelope, orgPriv ed25519.PrivateKey, issuer string) (corpus.PushEnvelope, error) {
	out := env // shallow copy; Signing is a pointer, replaced below, never mutated in place.

	block, err := corpus.SignEnvelopeWithIssuer(out, orgPriv, issuer)
	if err != nil {
		return corpus.PushEnvelope{}, fmt.Errorf("aggregate: signFanoutEnvelope: %w", err)
	}

	out.Signing = &block
	return out, nil
}
