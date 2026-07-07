package aggregate

// Internal test package (package aggregate, not aggregate_test) so tests can
// reach unexported symbols and reuse startPushAggServer (extended by this
// plan's Task 3 to wire subscribers + register GET /api/v1/events and
// GET /api/v1/state) plus the cert/enrollment/push helpers already defined
// in server_test.go / push_handler_test.go / events_handler_test.go.

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
	"github.com/home-beekeeper/beekeeper/internal/policy"
)

// ---------------------------------------------------------------------------
// GET /api/v1/state
// ---------------------------------------------------------------------------

// TestStateSnapshotSigned proves AGG-06: the /api/v1/state response body's
// org_signature_hex verifies against the org public key over the marshalled
// entries, and issued_at is populated.
func TestStateSnapshotSigned(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startPushAggServer(t, tc)

	machineID := "state-signed-machine"
	priv, cert := enrollTestMachine(t, addr, tc, machineID)
	client := buildMTLSClient(t, tc.caCertPEM, &cert)

	env := buildSignedPushEnvelope(t, priv, machineID, "npm:state-signed-pkg", "1.0.0", "behSTATE")
	pushResp := postPush(t, client, addr, env)
	if pushResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(pushResp.Body)
		pushResp.Body.Close()
		t.Fatalf("push: status = %d, want 200; body: %q", pushResp.StatusCode, body)
	}
	pushResp.Body.Close()

	resp, err := client.Get("https://" + addr + "/api/v1/state")
	if err != nil {
		t.Fatalf("GET /api/v1/state: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want 200; body: %q", resp.StatusCode, body)
	}

	var result stateResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode state response: %v", err)
	}
	if result.IssuedAt == "" {
		t.Error("issued_at is empty")
	}
	if result.Nonce == "" {
		t.Error("nonce is empty (WR-05: freshness must be committed inside the signature)")
	}

	sigBytes, err := hex.DecodeString(result.OrgSignatureHex)
	if err != nil {
		t.Fatalf("decode org_signature_hex: %v", err)
	}
	// WR-05: the signature is over the canonical {entries, issued_at, nonce}
	// bytes, so the receiver reconstructs signedStateSnapshot verbatim.
	marshalled, err := json.Marshal(signedStateSnapshot{
		Entries:  result.Entries,
		IssuedAt: result.IssuedAt,
		Nonce:    result.Nonce,
	})
	if err != nil {
		t.Fatalf("re-marshal signing input: %v", err)
	}
	orgPub := agg.orgSigningKey.Public().(ed25519.PublicKey)
	if !ed25519.Verify(orgPub, marshalled, sigBytes) {
		t.Error("org_signature_hex does not verify against the org public key and canonical {entries, issued_at, nonce}")
	}
}

// TestStateSnapshotFreshnessBoundToSignature verifies WR-05: issued_at is
// committed INSIDE the signed bytes, so a captured signed body cannot have its
// issued_at rewritten to look "current" without invalidating the signature, and
// two snapshots produce distinct nonces (no fixed replayable body).
func TestStateSnapshotFreshnessBoundToSignature(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startPushAggServer(t, tc)

	machineID := "state-freshness-machine"
	_, cert := enrollTestMachine(t, addr, tc, machineID)
	client := buildMTLSClient(t, tc.caCertPEM, &cert)
	orgPub := agg.orgSigningKey.Public().(ed25519.PublicKey)

	fetch := func() stateResponse {
		resp, err := client.Get("https://" + addr + "/api/v1/state")
		if err != nil {
			t.Fatalf("GET /api/v1/state: %v", err)
		}
		defer resp.Body.Close()
		var r stateResponse
		if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
			t.Fatalf("decode state response: %v", err)
		}
		return r
	}

	first := fetch()
	second := fetch()

	// Distinct nonces per snapshot: no single fixed signed body to replay.
	if first.Nonce == second.Nonce {
		t.Error("two snapshots shared a nonce; want a fresh nonce per snapshot")
	}

	sigBytes, err := hex.DecodeString(first.OrgSignatureHex)
	if err != nil {
		t.Fatalf("decode signature: %v", err)
	}

	// Tampering with issued_at (the replay attack: rewrite a captured stale
	// snapshot's timestamp to "now") must break verification, because issued_at
	// is inside the signed bytes.
	forged, err := json.Marshal(signedStateSnapshot{
		Entries:  first.Entries,
		IssuedAt: "2999-01-01T00:00:00Z", // attacker-chosen "fresh" timestamp
		Nonce:    first.Nonce,
	})
	if err != nil {
		t.Fatalf("marshal forged signing input: %v", err)
	}
	if ed25519.Verify(orgPub, forged, sigBytes) {
		t.Error("a snapshot with a rewritten issued_at still verified — freshness is NOT bound to the signature")
	}

	// Sanity: the genuine issued_at DOES verify.
	genuine, err := json.Marshal(signedStateSnapshot{
		Entries:  first.Entries,
		IssuedAt: first.IssuedAt,
		Nonce:    first.Nonce,
	})
	if err != nil {
		t.Fatalf("marshal genuine signing input: %v", err)
	}
	if !ed25519.Verify(orgPub, genuine, sigBytes) {
		t.Error("the genuine {entries, issued_at, nonce} did not verify")
	}
}

// TestStateSnapshotCatchUpNoEventReplay proves AGG-06 SC-5: after pushing
// broadcast events through the ring far beyond fanoutRingCapacity (so the
// earliest ones have definitely been evicted), GET /api/v1/state STILL
// returns the current, correct corroboration outcome for every known
// indicator — because the state snapshot is derived directly from
// FleetStore, not from a replay of individual fan-out events.
func TestStateSnapshotCatchUpNoEventReplay(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startPushAggServer(t, tc)

	machineID := "state-catchup-machine"
	_, cert := enrollTestMachine(t, addr, tc, machineID)
	client := buildMTLSClient(t, tc.caCertPEM, &cert)

	// Record several distinct indicators directly on the fleet store — the
	// exact state mutation a successful push performs (mirrors
	// TestFleetSnapshot*'s direct-Record convention).
	agg.fleet.Record("npm:catchup-a", "1.0.0", "behA", "cn-a1")
	agg.fleet.Record("npm:catchup-b", "1.0.0", "behB", "cn-b1")
	agg.fleet.Record("npm:catchup-b", "1.0.0", "behB", "cn-b2")
	agg.fleet.Record("npm:catchup-c", "2.0.0", "behC", "cn-c1")

	// Push far more broadcast events through the ring than it can hold —
	// proving the ring's bounded eviction has definitely occurred and
	// GET /api/v1/state's answer does NOT come from a ring replay.
	outcome := policy.CorroborationOutcome{SourceCount: 1, ConfidenceTier: "watch"}
	for i := 0; i < fanoutRingCapacity+50; i++ {
		agg.subscribers.Broadcast(testFanoutEnvelope(), outcome)
	}

	resp, err := client.Get("https://" + addr + "/api/v1/state")
	if err != nil {
		t.Fatalf("GET /api/v1/state: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want 200; body: %q", resp.StatusCode, body)
	}

	var result stateResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode state response: %v", err)
	}

	want := map[string]struct {
		sourceCount int
		tier        string
	}{
		"npm:catchup-a@1.0.0:behA": {1, "watch"},
		"npm:catchup-b@1.0.0:behB": {2, "enforce"},
		"npm:catchup-c@2.0.0:behC": {1, "watch"},
	}
	got := make(map[string]SnapshotEntry, len(result.Entries))
	for _, e := range result.Entries {
		key := e.PackageOrExtensionID + "@" + e.Version + ":" + e.BehaviorSignatureHash
		got[key] = e
	}
	for key, w := range want {
		e, ok := got[key]
		if !ok {
			t.Errorf("missing entry for %q", key)
			continue
		}
		if e.SourceCount != w.sourceCount || e.ConfidenceTier != w.tier {
			t.Errorf("%q: got source_count=%d confidence_tier=%q, want %d/%q",
				key, e.SourceCount, e.ConfidenceTier, w.sourceCount, w.tier)
		}
	}
}

// TestStateRejectsRevoked proves a revoked machine's GET /api/v1/state
// request returns 403 (mirrors handleEvents/handlePush).
func TestStateRejectsRevoked(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startPushAggServer(t, tc)

	machineID := "state-revoked-machine"
	_, cert := enrollTestMachine(t, addr, tc, machineID)
	if err := agg.store.Revoke(machineID, time.Now().UTC()); err != nil {
		t.Fatalf("store.Revoke: %v", err)
	}
	client := buildMTLSClient(t, tc.caCertPEM, &cert)

	resp, err := client.Get("https://" + addr + "/api/v1/state")
	if err != nil {
		t.Fatalf("GET /api/v1/state (revoked): %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		body, _ := io.ReadAll(resp.Body)
		t.Errorf("status = %d, want 403; body: %q", resp.StatusCode, body)
	}
}

// TestStateRequiresClientCert proves a request with no client cert to
// GET /api/v1/state returns 401 (requireClientCert middleware).
func TestStateRequiresClientCert(t *testing.T) {
	tc := newTestCerts(t)
	addr, _ := startPushAggServer(t, tc)

	client := buildMTLSClient(t, tc.caCertPEM, nil)
	resp, err := client.Get("https://" + addr + "/api/v1/state")
	if err != nil {
		t.Fatalf("GET /api/v1/state (no cert): %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", resp.StatusCode)
	}
}

// ---------------------------------------------------------------------------
// handlePush -> Broadcast wiring
// ---------------------------------------------------------------------------

// TestPushTriggersFanout proves the handlePush -> Broadcast wiring: an
// SSE-subscribed machine receives an event after a DIFFERENT machine's
// successful POST /api/v1/push, signed by the org key.
func TestPushTriggersFanout(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startPushAggServer(t, tc)

	subMachineID := "fanout-subscriber-machine"
	_, subCert := enrollTestMachine(t, addr, tc, subMachineID)
	subClient := buildMTLSClient(t, tc.caCertPEM, &subCert)

	resp, br := openSSE(t, subClient, addr, "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE connect: status = %d, want 200", resp.StatusCode)
	}

	pushMachineID := "fanout-pusher-machine"
	priv, pushCert := enrollTestMachine(t, addr, tc, pushMachineID)
	pushClient := buildMTLSClient(t, tc.caCertPEM, &pushCert)

	env := buildSignedPushEnvelope(t, priv, pushMachineID, "npm:fanout-trigger-pkg", "1.0.0", "behFANOUT")
	pushResp := postPush(t, pushClient, addr, env)
	if pushResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(pushResp.Body)
		pushResp.Body.Close()
		t.Fatalf("push: status = %d, want 200; body: %q", pushResp.StatusCode, body)
	}
	pushResp.Body.Close()

	frame, ok := readSSEFrame(br)
	if !ok {
		t.Fatal("subscriber did not receive a fan-out event")
	}

	var fannedOut corpus.PushEnvelope
	if err := json.Unmarshal([]byte(frame.data), &fannedOut); err != nil {
		t.Fatalf("unmarshal fanned-out envelope: %v", err)
	}
	if fannedOut.Signature.PackageOrExtensionID != "npm:fanout-trigger-pkg" {
		t.Errorf("fanned-out package = %q, want npm:fanout-trigger-pkg", fannedOut.Signature.PackageOrExtensionID)
	}

	orgPub := agg.orgSigningKey.Public().(ed25519.PublicKey)
	if !corpus.VerifyEnvelopeSignature(fannedOut, orgPub) {
		t.Error("fanned-out envelope does not verify against the org public key")
	}
}
