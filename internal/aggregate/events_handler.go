// events_handler.go — GET /api/v1/events SSE handler (AGG-05).
//
// This handler is the aggregator's outbound streaming route: an enrolled,
// non-revoked machine connects once and receives fan-out events as they are
// broadcast (subscribers.go's Broadcast), with Last-Event-ID reconnect
// support backed by the count-bounded ring (34-RESEARCH.md Pattern 1).
package aggregate

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
)

// maxLastEventIDLen bounds the Last-Event-ID request header length BEFORE
// parsing (T-34-10, ASVS V5): a header longer than this is treated as
// malformed and the connection proceeds as a first-connect (no replay
// attempted) rather than being fed to strconv.ParseUint — fail-closed,
// mirroring ingest_guards.go's envelopeFresh fail-closed-on-unparseable
// convention.
const maxLastEventIDLen = 32

// parseLastEventID parses h as a decimal uint64 sequence id. It fails
// closed: an empty string, a string longer than maxLastEventIDLen, or a
// non-numeric value all return (0, false) — the caller must treat this as
// "no valid Last-Event-ID" and behave as a first connect (no replay).
func parseLastEventID(h string) (uint64, bool) {
	if h == "" || len(h) > maxLastEventIDLen {
		return 0, false
	}
	id, err := strconv.ParseUint(h, 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

// writeSSEFrame writes one SSE "id:"/"data:" frame for env (already the
// per-recipient signed copy) and flushes it immediately so the client
// receives it without buffering delay.
func writeSSEFrame(w http.ResponseWriter, rc *http.ResponseController, seq uint64, env corpus.PushEnvelope) error {
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", seq, data); err != nil {
		return err
	}
	return rc.Flush()
}

// handleEvents implements GET /api/v1/events: the aggregator's outbound SSE
// fan-out stream. requireClientCert middleware (server.go) guarantees
// r.TLS.VerifiedChains is non-empty before this handler runs.
//
// Connect-time behavior:
//   - non-enrolled or revoked machine -> 403 (mirrors handlePush/handleWhoami)
//   - a parseable Last-Event-ID header within ring retention replays every
//     ring event with seq greater than that id (gap-free), each re-signed
//     fresh for THIS subscriber (Pattern 3 — the ring holds only the
//     unsigned template), THEN registers live
//   - a Last-Event-ID older than the ring's oldest retained seq emits one
//     "event: resync" frame (telling the client to call GET /api/v1/state)
//     THEN registers live
//   - a malformed/oversized/absent Last-Event-ID is treated as first-connect
//     (fail-closed: no replay attempted)
//
// Connection lifecycle: this handler's goroutine (no separate goroutine is
// spawned for the subscriber loop) exits ONLY on r.Context().Done() (client
// disconnect) or a closed delivery channel; Deregister runs on exit via
// defer — the ONLY place this subscriber is ever deregistered.
//
// action_hint is NOT re-checked here — handlePush already gated on it before
// any envelope ever reached Broadcast (34-RESEARCH.md anti-pattern: don't
// re-derive corroboration or ActionHint on the fan-out path).
func (s *server) handleEvents(w http.ResponseWriter, r *http.Request) {
	leaf := r.TLS.VerifiedChains[0][0]
	cn := leaf.Subject.CommonName

	if _, enrolled := s.store.Get(cn); !enrolled || s.store.IsRevoked(cn) {
		writeJSONError(w, http.StatusForbidden, "machine not enrolled or revoked")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	// Flush the response headers to the client immediately — otherwise Go's
	// http.Server buffers them until the first body write, and a client
	// waiting on the initial handshake (e.g. to confirm the subscribe
	// succeeded before triggering any event) would block indefinitely for a
	// live stream with no replay to perform.
	if err := rc.Flush(); err != nil {
		return
	}

	// WR-03: capture the replay tail AND register live under a SINGLE lock
	// acquisition (RegisterWithReplay) so no broadcast can slip through the gap
	// between the replay cursor and going live. Registration happens regardless
	// of the replay outcome (resync or replay), matching the pre-fix "…THEN
	// register live" behavior — but now atomically.
	id, hasLast := parseLastEventID(r.Header.Get("Last-Event-ID"))
	sub, replay, inRing := s.subscribers.RegisterWithReplay(cn, id, hasLast)
	defer s.subscribers.Deregister(sub)

	if hasLast && !inRing {
		// Aged out of the count-bounded ring: signal the client to resync via
		// GET /api/v1/state (AGG-06) instead of silently dropping the gap.
		if _, err := fmt.Fprint(w, "event: resync\ndata: {}\n\n"); err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
	} else {
		for _, ev := range replay {
			// Pattern 3 (fresh nonce per subscriber): the ring holds only the
			// unsigned template; re-sign a fresh, per-recipient copy before
			// writing — never replay a previously-signed copy verbatim to a
			// different machine.
			signed, err := signFanoutEnvelope(ev.env, s.subscribers.orgPriv, s.subscribers.issuer)
			if err != nil {
				continue
			}
			if err := writeSSEFrame(w, rc, ev.seq, signed); err != nil {
				return
			}
		}
	}

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return // client disconnected — a normal exit
		case <-sub.done:
			// Deregistered elsewhere (mid-stream revocation, or superseded by a
			// newer connection for the same CommonName) — end the stream.
			return
		case ev := <-sub.ch:
			// sub.ch is never closed (CR-01), so a receive here is always a real
			// event; teardown arrives via sub.done / ctx.Done above.
			if err := writeSSEFrame(w, rc, ev.seq, ev.env); err != nil {
				return // write failed — client gone
			}
		}
	}
}
