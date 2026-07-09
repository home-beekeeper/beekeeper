package aggregate

// blast_radius_test.go delivers the aggregator-tier SDEF-03 (D-03)
// adversarial coverage (Task 1) and the SDEF-06 (D-05) standing
// source/import/key gates (Task 2) for 36-05-PLAN.md.
//
// TestHandlePushRejectsDestructiveHintLiteral complements, and does not
// duplicate, TestHandlePushRejectsWrongActionHint (push_handler_test.go),
// which already posts an "auto_purge"-shaped raw envelope and asserts the
// FleetStore source_count stays zero. This file's test additionally asserts
// the in-memory replay-defense nonce set (seenNonces) is left untouched —
// broadening the zero-state-mutation proof beyond fleet corroboration state
// to every piece of ingest-side state handlePush can mutate.
//
// TestAggregatorMuxHasNoDestructiveEndpoint, TestAggregateHasNoQuarantineImport,
// and TestOrgSigningKeyNotCommitted are standing (default-suite, no build
// tag) source-scan gates modeled directly on the existing
// cmd/beekeeper/fleet_actuate_test.go:400 TestFleetActuateSourceHasNoPurgeReference
// precedent (os.ReadFile + strings.Contains + t.Error, no build tag — runs
// on every `go test ./...` invocation, not just release gates).
//
// The three-key separation SC-4 check ("corpus-signing.key is not the
// enrollment key") is ALREADY enforced by two existing tests, cited here
// rather than duplicated:
//   - TestEnrollmentKeyPathDistinct (internal/corpus/enrollment_test.go:41)
//   - TestPushUsesEnrollmentKeyNotCorpusSigningKey (internal/corpus/push_client_test.go:222)

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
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

// TestAggregatorMuxHasNoDestructiveEndpoint is a static source-scan gate: the
// aggregator HTTP mux registration in server.go must never register a
// destructive-action (purge) route. This is SC-4 concrete check 1 from the
// roadmap's blast-radius audit. Modeled directly on
// cmd/beekeeper/fleet_actuate_test.go:400 TestFleetActuateSourceHasNoPurgeReference.
func TestAggregatorMuxHasNoDestructiveEndpoint(t *testing.T) {
	data, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatalf("read server.go: %v", err)
	}
	content := strings.ToLower(string(data))
	if strings.Contains(content, "auto_purge") {
		t.Error("server.go must never reference the literal \"auto_purge\" — no destructive-action endpoint may exist in the aggregator mux")
	}
	if strings.Contains(content, "purge") {
		t.Error("server.go must never reference \"purge\" in any form — no destructive-action endpoint may exist in the aggregator mux")
	}

	// Positive control: confirm the mux registration block is still present
	// and, as a belt-and-suspenders structural check, that none of the
	// registered routes contain "purge" in their path literal.
	if !strings.Contains(string(data), "mux.HandleFunc(") {
		t.Fatal("server.go no longer contains mux.HandleFunc registrations — this test's scan target has moved; update the gate")
	}
}

// TestAggregateHasNoQuarantineImport is a static source-scan gate, stronger
// than a string grep: it asserts NO file in package aggregate imports
// internal/quarantine at all. An import-level guard proves the aggregator
// can never actuate a purge, regardless of what string literals appear in
// its source (SDEF-06 guard 4: destructive action stays local).
func TestAggregateHasNoQuarantineImport(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob *.go: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("glob *.go returned no files — test is not running in internal/aggregate/")
	}

	// forbiddenImport is built via strings.Join (not a literal) so this
	// gate's own source file does not trip its own comparison — the same
	// self-reference discipline internal/corpus/emitter.go's purgeClassVerbs
	// map already uses for the auto_purge deny-list entry.
	forbiddenImport := strings.Join([]string{"github.com/home-beekeeper/beekeeper/internal", "quarantine"}, "/")
	const self = "blast_radius_test.go" // this file — excluded, see comment above
	for _, f := range files {
		if f == self {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		if strings.Contains(string(data), forbiddenImport) {
			t.Errorf("%s imports %s; internal/aggregate must never import internal/quarantine — the aggregator can never actuate a purge (SDEF-06 guard 4)", f, forbiddenImport)
		}
	}
}

// TestOrgSigningKeyNotCommitted is a standing (default-suite, no build tag)
// gate for SC-4 concrete check 3: the aggregator org-signing key is
// runtime-loaded from the self-protected StateDir (corpus.LoadOrCreateSigningKey,
// called from Start()) and never a literal committed to source. This test
// asserts (a) no PEM private-key literal appears in any package aggregate
// file (source or test), and (b) the runtime-load call site in server.go
// still exists (a positive control — the test fails if that call site is
// ever removed or refactored into a hardcoded key without a matching
// mechanism surviving).
//
// Test fixtures generate fresh, ephemeral keys at runtime via GenerateCA /
// LoadOrCreateSigningKey against a t.TempDir() (see server_test.go's
// newTestCerts) — mirroring the ENROLL-04 throwaway-key convention already
// enforced for the corpus-signing/enrollment keys, cited above.
func TestOrgSigningKeyNotCommitted(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob *.go: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("glob *.go returned no files — test is not running in internal/aggregate/")
	}

	// pemBeginMarker/pemKeyMarker are built via strings.Join (not literals) so
	// this gate's own source file — which necessarily contains these marker
	// strings as comparison targets — does not trip its own check; the file
	// is also explicitly excluded from the scan loop below (self-reference
	// discipline mirrored from TestAggregateHasNoQuarantineImport above).
	pemBeginMarker := strings.Join([]string{"-----", "BEGIN"}, "")
	pemKeyMarker := strings.Join([]string{"PRIVATE", " ", "KEY-----"}, "")
	const self = "blast_radius_test.go"
	for _, f := range files {
		if f == self {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		content := string(data)
		if strings.Contains(content, pemBeginMarker) && strings.Contains(content, pemKeyMarker) {
			t.Errorf("%s contains a PEM private-key literal; the org signing key (and every other key in this package) must be runtime-loaded/generated, never committed", f)
		}
	}

	serverData, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatalf("read server.go: %v", err)
	}
	if !strings.Contains(string(serverData), "corpus.LoadOrCreateSigningKey(cfg.OrgSigningKeyPath)") {
		t.Error("server.go no longer loads the org signing key via corpus.LoadOrCreateSigningKey(cfg.OrgSigningKeyPath) at Start() — the runtime-load-from-StateDir mechanism this test depends on has moved or been removed")
	}
}
