package aggregate

import (
	"sync"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
)

// maxPushEnvelopeAgeSec is the O-5 (locked) hardcoded freshness bound for an
// inbound push envelope's IssuedAt timestamp — a package-local constant
// mirroring machineValidityDays' style (NOT a new config field; no per-org
// configurability has been requested this phase).
//
// pushEnvelopeClockSkewSec is a small forward-clock-skew allowance so a
// legitimately fresh envelope from a machine whose clock is slightly ahead of
// the aggregator's is not rejected as "issued in the future".
const (
	maxPushEnvelopeAgeSec    = 900 // 15 minutes
	pushEnvelopeClockSkewSec = 30  // seconds
)

// signingBlockComplete reports whether sb has all four signing-block fields
// populated: Issuer, Signature, IssuedAt, Nonce.
//
// This closes the AGG-03 completeness gap left open by Phase 32:
// SigningBlock.Issuer is NOT part of canonicalSigningInput's signed bytes
// (internal/corpus/signer.go), so VerifyEnvelopeSignature alone cannot
// detect a crafted envelope with an empty/partial signing block — an
// attacker could submit an empty-Issuer envelope that still passes crypto
// verification. This check MUST run BEFORE VerifyEnvelopeSignature in the
// ingestion pipeline (plan 33-05 task 2, SC-1) to close that gap.
//
// Phase 35 lifted the canonical implementation into
// corpus.SigningBlockComplete so the receive-side actuator shares the exact
// same completeness check — this delegates rather than duplicating the
// body (35-PATTERNS.md "Reuse, don't re-copy").
func signingBlockComplete(sb *corpus.SigningBlock) bool {
	return corpus.SigningBlockComplete(sb)
}

// envelopeFresh reports whether issuedAtRFC3339 parses as a valid RFC3339
// timestamp and falls within the freshness window:
// [now-maxPushEnvelopeAgeSec, now+pushEnvelopeClockSkewSec].
//
// An unparseable timestamp is treated as not fresh (fail-closed) — this
// covers both a malformed IssuedAt and the AGG-03 completeness gate not
// having run yet (empty string never parses).
//
// Phase 35 lifted the canonical implementation into corpus.EnvelopeFresh,
// parameterized on maxAgeSec/clockSkewSec so the receive-side actuator can
// pass its own config-derived bound; the aggregator keeps its fixed-policy
// constants and passes them through here.
func envelopeFresh(issuedAtRFC3339 string, now time.Time) bool {
	return corpus.EnvelopeFresh(issuedAtRFC3339, now, maxPushEnvelopeAgeSec, pushEnvelopeClockSkewSec)
}

// seenNonceSet is an in-memory, mutex-guarded set of nonces observed within
// the current aggregator uptime (O-4, locked).
//
// This is defense-in-depth against replay-driven rate-limit exhaustion
// within a single uptime period: a captured, validly-signed envelope cannot
// be replayed to keep consuming a machine's rate-limit budget once its
// nonce has been seen. It is cleared on aggregator restart — the DURABLE
// (bbolt, survives restart) nonce store is Phase 35 and will supersede this;
// do NOT add bbolt or any other on-disk store here.
type seenNonceSet struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// newSeenNonceSet constructs an empty seenNonceSet.
func newSeenNonceSet() *seenNonceSet {
	return &seenNonceSet{seen: make(map[string]time.Time)}
}

// SeenThenAdd prunes entries older than the freshness window (entries that
// could no longer pass envelopeFresh anyway), then reports whether nonce is
// already present (a replay within the window). If not present, it records
// nonce at now and returns false. If present, it returns true without
// re-adding (the original record is left untouched).
//
// This is intentionally a single atomic check-and-add operation (not a
// separate peek + add) to avoid a TOCTOU race where two concurrent requests
// carrying the same nonce could both observe "not seen" before either adds
// it, defeating the replay defense.
func (s *seenNonceSet) SeenThenAdd(nonce string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	cutoff := now.Add(-time.Duration(maxPushEnvelopeAgeSec) * time.Second)
	for n, t := range s.seen {
		if t.Before(cutoff) {
			delete(s.seen, n)
		}
	}

	if _, ok := s.seen[nonce]; ok {
		return true
	}
	s.seen[nonce] = now
	return false
}
