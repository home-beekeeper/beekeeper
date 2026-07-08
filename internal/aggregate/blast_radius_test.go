package aggregate

// blast_radius_test.go delivers the aggregator-tier SDEF-03 (D-03)
// adversarial coverage for 36-05-PLAN.md Task 1 (the SDEF-06 standing
// source/import/key gates are added by Task 2 below, in a later commit).
//
// TestHandlePushRejectsDestructiveHintLiteral complements, and does not
// duplicate, TestHandlePushRejectsWrongActionHint (push_handler_test.go),
// which already posts an "auto_purge"-shaped raw envelope and asserts the
// FleetStore source_count stays zero. This file's test additionally asserts
// the in-memory replay-defense nonce set (seenNonces) is left untouched —
// broadening the zero-state-mutation proof beyond fleet corroboration state
// to every piece of ingest-side state handlePush can mutate.

import (
	"net/http"
	"testing"
)

// TestHandlePushRejectsDestructiveHintLiteral POSTs an otherwise-shaped push
// envelope whose raw action_hint is the destructive literal "auto_purge" and
// asserts: (a) a 400 rejection, (b) zero FleetStore corroboration state
// mutation, and (c) zero in-memory replay-nonce-set mutation (SDEF-03
// aggregator tier).
func TestHandlePushRejectsDestructiveHintLiteral(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startPushAggServer(t, tc)

	machineID := "machine-destructive-hint"
	_, cert := enrollTestMachine(t, addr, tc, machineID)
	client := buildMTLSClient(t, tc.caCertPEM, &cert)

	body := `{
		"signature": {
			"package_or_extension_id": "npm:destructive-hint-pkg",
			"version": "1.0.0",
			"behavior_signature_hash": "behDESTRUCTIVE"
		},
		"action_hint": "auto_purge",
		"signing": {
			"issuer": "` + machineID + `",
			"signature": "deadbeef",
			"issued_at": "2026-07-06T12:00:00Z",
			"nonce": "destructive-nonce-1"
		}
	}`

	agg.seenNonces.mu.Lock()
	nonceCountBefore := len(agg.seenNonces.seen)
	agg.seenNonces.mu.Unlock()

	resp := postPushRaw(t, client, addr, body)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", resp.StatusCode)
	}
	if got := fleetSourceCount(agg.fleet, "npm:destructive-hint-pkg", "1.0.0", "behDESTRUCTIVE"); got != 0 {
		t.Errorf("fleet source_count = %d, want 0 (zero fleet-state mutation)", got)
	}

	agg.seenNonces.mu.Lock()
	nonceCountAfter := len(agg.seenNonces.seen)
	agg.seenNonces.mu.Unlock()
	if nonceCountAfter != nonceCountBefore {
		t.Errorf("seenNonces size changed from %d to %d; want unchanged (zero replay-defense state mutation on a rejected destructive hint)", nonceCountBefore, nonceCountAfter)
	}
}
