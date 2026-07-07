// state_handler.go — GET /api/v1/state signed snapshot handler (AGG-06).
//
// This is the deliberate backstop for AGG-05's bounded ring: a machine whose
// Last-Event-ID has aged out of the ring (or one that was offline entirely
// and never held a Last-Event-ID) catches up via a single signed
// whole-snapshot GET rather than an unbounded replay log.
package aggregate

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"
)

// stateResponse is the wire format for GET /api/v1/state: the current
// per-indicator snapshot plus one detached signature over the marshalled
// entries (NOT an envelope — this is a plain whole-body signature, distinct
// from the per-subscriber SigningBlock used on fan-out envelopes).
type stateResponse struct {
	Entries         []SnapshotEntry `json:"entries"`
	OrgSignatureHex string          `json:"org_signature_hex"`
	IssuedAt        string          `json:"issued_at"`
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
// The signature is computed over exactly the JSON bytes marshalled from
// Entries — a receiver re-marshals the SAME entries (or, more robustly,
// verifies against the raw bytes it received) and checks
// ed25519.Verify(orgPub, body, sig). This is intentionally NOT routed through
// corpus.canonicalSigningInput/SignEnvelopeWithIssuer: the state snapshot is
// not a PushEnvelope and has no nonce/issuer/action_hint fields to carry —
// it is a single detached signature over the whole array, signed once, not
// once per entry (34-RESEARCH.md, state_handler.go section).
func (s *server) handleState(w http.ResponseWriter, r *http.Request) {
	leaf := r.TLS.VerifiedChains[0][0]
	cn := leaf.Subject.CommonName

	if _, enrolled := s.store.Get(cn); !enrolled || s.store.IsRevoked(cn) {
		writeJSONError(w, http.StatusForbidden, "machine not enrolled or revoked")
		return
	}

	entries := s.fleet.Snapshot()

	body, err := json.Marshal(entries)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "marshal snapshot entries")
		return
	}

	sig := ed25519.Sign(s.orgSigningKey, body)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(stateResponse{
		Entries:         entries,
		OrgSignatureHex: hex.EncodeToString(sig),
		IssuedAt:        time.Now().UTC().Format(time.RFC3339),
	})
}
