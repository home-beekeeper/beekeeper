package aggregate

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
)

// writeJSONError writes a JSON error body {"error": msg} with the given HTTP
// status code, mirroring the inline writer pattern already used by
// handleEnroll/handleWhoami in server.go.
func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Error string `json:"error"`
	}{Error: msg})
}

// handlePush implements POST /api/v1/push: the aggregator's inbound
// push-envelope ingestion route. requireClientCert middleware (server.go)
// guarantees r.TLS.VerifiedChains is non-empty before this handler runs.
//
// The pipeline below enforces a STRICT order (plan 33-05 must_haves; the
// security correction from 33-RESEARCH). Every rejection returns BEFORE the
// fleet-corroboration store is touched (SC-1, SC-3):
//
//  1. parsePushEnvelope (1MB cap)                                 -> 400
//  2. action_hint != corpus.ActionHintWatchAndBlock                -> 400 (AGG-07/SDEF-02)
//  3. empty BehaviorSignatureHash                                  -> 400 (O-1 empty-hash guard)
//  4. signingBlockComplete false                                   -> 400 (AGG-03)
//  5. non-enrolled or revoked machine (cn from the verified cert)  -> 403
//  6. VerifyEnvelopeSignature with the cert-derived public key     -> 401 (O-3)
//  7. envelopeFresh false                                          -> 400 (O-5)
//  8. seenNonces.SeenThenAdd replay                                -> 409 (O-4)
//  9. rateLimiter.Allow(cn) false                                  -> 429 (SC-5)
//
// success -> s.fleet.Record(...) -> 200 {source_count, confidence_tier}
func (s *server) handlePush(w http.ResponseWriter, r *http.Request) {
	// Bound the request body before any parsing (belt-and-suspenders with the
	// LimitReader already inside parsePushEnvelope).
	r.Body = http.MaxBytesReader(w, r.Body, maxPushBody)

	env, err := parsePushEnvelope(r.Body)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid push envelope: "+err.Error())
		return
	}

	// AGG-07/SDEF-02: exact action_hint string equality. This typed-const
	// comparison is defense in depth over the wire boundary — the raw JSON
	// body was already decoded into the typed corpus.ActionHint field by
	// parsePushEnvelope, so any non-allowlisted string literal on the wire
	// fails this comparison regardless of the Go type system's compile-time
	// guarantee (which only protects code that constructs a PushEnvelope
	// in-process).
	if env.ActionHint != corpus.ActionHintWatchAndBlock {
		writeJSONError(w, http.StatusBadRequest, "action_hint must be exactly \"watch_and_block\"")
		return
	}

	// O-1 empty-hash guard: an empty BehaviorSignatureHash must never be
	// accepted — it would collapse unrelated incidents into a shared
	// indicator bucket in FleetStore's behavior-hash-keyed corroboration.
	if env.Signature.BehaviorSignatureHash == "" {
		writeJSONError(w, http.StatusBadRequest, "behavior_signature_hash is required")
		return
	}

	// AGG-03 completeness gate — MUST run before VerifyEnvelopeSignature.
	// SigningBlock.Issuer is not part of the signed bytes (see
	// internal/corpus/signer.go canonicalSigningInput), so an empty/partial
	// signing block can otherwise pass crypto verification (SC-1).
	if !signingBlockComplete(env.Signing) {
		writeJSONError(w, http.StatusBadRequest, "signing block is incomplete")
		return
	}

	// Machine identity is derived ONLY from the mTLS-verified client cert —
	// never from a client-supplied field in the request body.
	leaf := r.TLS.VerifiedChains[0][0]
	cn := leaf.Subject.CommonName

	if _, enrolled := s.store.Get(cn); !enrolled || s.store.IsRevoked(cn) {
		writeJSONError(w, http.StatusForbidden, "machine not enrolled or revoked")
		return
	}

	// O-3 (locked): verify with the public key derived from the TLS client
	// cert (VerifiedChains[0][0].PublicKey), never the stored PublicKeyHex
	// or any client-supplied key. PublicKeyHex remains operator display/audit
	// only.
	certPubKey, ok := leaf.PublicKey.(ed25519.PublicKey)
	if !ok || !corpus.VerifyEnvelopeSignature(env, certPubKey) {
		writeJSONError(w, http.StatusUnauthorized, "signature verification failed")
		return
	}

	now := time.Now().UTC()

	// O-5: freshness bound on IssuedAt.
	if !envelopeFresh(env.Signing.IssuedAt, now) {
		writeJSONError(w, http.StatusBadRequest, "envelope is stale or issued too far in the future")
		return
	}

	// O-4: in-memory replay defense. SeenThenAdd is an atomic check-and-add,
	// so a first-time nonce is recorded here (not deferred to a later
	// "success" step) to avoid a TOCTOU race between concurrent requests
	// carrying the same nonce.
	if s.seenNonces.SeenThenAdd(env.Signing.Nonce, now) {
		writeJSONError(w, http.StatusConflict, "nonce already seen (replay)")
		return
	}

	// SC-5: per-machine token-bucket rate limit, isolated per CommonName.
	if !s.rateLimiter.Allow(cn) {
		writeJSONError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}

	// Success path: the ONLY point at which the fleet-corroboration store is
	// mutated (AGG-04).
	outcome := s.fleet.Record(
		env.Signature.PackageOrExtensionID,
		env.Signature.Version,
		env.Signature.BehaviorSignatureHash,
		cn,
	)

	// AGG-05: fan out to subscribers. Fire-and-forget — Broadcast dispatches
	// per-subscriber delivery on its own bounded pool/goroutines and returns
	// immediately, so this never delays or blocks the submitter's response
	// below (34-RESEARCH.md anti-pattern: never gate the push response on
	// fan-out delivery). Nil-guarded so test harnesses that don't construct
	// a subscriber registry keep working unchanged.
	if s.subscribers != nil {
		s.subscribers.Broadcast(env, outcome)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		SourceCount    int    `json:"source_count"`
		ConfidenceTier string `json:"confidence_tier"`
	}{
		SourceCount:    outcome.SourceCount,
		ConfidenceTier: outcome.ConfidenceTier,
	})
}
