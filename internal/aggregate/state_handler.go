// state_handler.go — GET /api/v1/state signed snapshot handler (AGG-06).
//
// This is the deliberate backstop for AGG-05's bounded ring: a machine whose
// Last-Event-ID has aged out of the ring (or one that was offline entirely
// and never held a Last-Event-ID) catches up via a single signed
// whole-snapshot GET rather than an unbounded replay log.
package aggregate

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"
)

// signedStateSnapshot is the EXACT canonical structure the org signature is
// computed over for GET /api/v1/state (WR-05). Freshness fields (IssuedAt +
// Nonce) are committed INSIDE the signed bytes so a receiver can detect a
// stale/replayed snapshot: an old signed body no longer verifies as "current"
// forever, and IssuedAt can no longer be rewritten without breaking the
// signature. A receiver reconstructs this struct verbatim (same field order,
// same json tags) from the response's Entries/IssuedAt/Nonce and checks
// ed25519.Verify(orgPub, json.Marshal(signedStateSnapshot{...}), sig), then
// rejects snapshots whose IssuedAt is older than its freshness bound.
//
// This mirrors the fan-out envelope's nonce+issued_at freshness commitment
// (corpus.canonicalSigningInput) in spirit, but the state snapshot is not a
// PushEnvelope (no signature/scope/action_hint fields), so it has its own small
// canonical struct rather than being forced through the envelope signer.
type signedStateSnapshot struct {
	Entries  []SnapshotEntry `json:"entries"`
	IssuedAt string          `json:"issued_at"`
	Nonce    string          `json:"nonce"`
}

// stateResponse is the wire format for GET /api/v1/state: the current
// per-indicator snapshot, the freshness fields, and one detached signature
// computed over the canonical signedStateSnapshot bytes (NOT an envelope — this
// is a plain whole-body signature, distinct from the per-subscriber
// SigningBlock used on fan-out envelopes).
type stateResponse struct {
	Entries         []SnapshotEntry `json:"entries"`
	OrgSignatureHex string          `json:"org_signature_hex"`
	IssuedAt        string          `json:"issued_at"`
	Nonce           string          `json:"nonce"`
}

// handleState implements GET /api/v1/state: returns the aggregator's current
// fleet watchlist (one entry per known indicator, each with its FRESHLY
// recomputed corroboration outcome — see FleetStore.Snapshot) signed once as
// a whole body with the org Ed25519 key.
//
// requireClientCert middleware (server.go) guarantees r.TLS.VerifiedChains is
// non-empty before this handler runs. Connect-time access control mirrors
// handleEvents/handlePush: a non-enrolled or revoked machine is rejected 403.
//
// WR-05: the signature is computed over the canonical signedStateSnapshot
// bytes — {entries, issued_at, nonce} — so freshness is committed INSIDE the
// signature. A receiver reconstructs signedStateSnapshot from the response's
// Entries/IssuedAt/Nonce and checks ed25519.Verify(orgPub, canonicalBytes,
// sig), then rejects snapshots older than its freshness bound. A captured
// signed body therefore cannot replay as "current" indefinitely, and IssuedAt
// cannot be rewritten without invalidating the signature.
//
// This is intentionally NOT routed through
// corpus.canonicalSigningInput/SignEnvelopeWithIssuer: the state snapshot is
// not a PushEnvelope and has no signature/scope/action_hint fields — it is a
// single detached signature over the whole {entries, issued_at, nonce} body,
// signed once, not once per entry (34-RESEARCH.md, state_handler.go section).
func (s *server) handleState(w http.ResponseWriter, r *http.Request) {
	leaf := r.TLS.VerifiedChains[0][0]
	cn := leaf.Subject.CommonName

	if _, enrolled := s.store.Get(cn); !enrolled || s.store.IsRevoked(cn) {
		writeJSONError(w, http.StatusForbidden, "machine not enrolled or revoked")
		return
	}

	entries := s.fleet.Snapshot()

	// Fresh 16-byte CSPRNG nonce + RFC3339 issued-at, both committed to the
	// signed bytes (fail-closed: a nonce-generation failure must not emit an
	// unbound-freshness snapshot).
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "generate snapshot nonce")
		return
	}
	nonce := hex.EncodeToString(nonceBytes)
	issuedAt := time.Now().UTC().Format(time.RFC3339)

	signingInput, err := json.Marshal(signedStateSnapshot{
		Entries:  entries,
		IssuedAt: issuedAt,
		Nonce:    nonce,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "marshal snapshot signing input")
		return
	}

	sig := ed25519.Sign(s.orgSigningKey, signingInput)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(stateResponse{
		Entries:         entries,
		OrgSignatureHex: hex.EncodeToString(sig),
		IssuedAt:        issuedAt,
		Nonce:           nonce,
	})
}
