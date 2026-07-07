package corpus

import "testing"

// TestCorpusSchemaVersion pins CorpusSchemaVersion to exactly "1.1".
//
// Any future unplanned bump (or accidental revert) causes this test to fail,
// making the wire-format boundary explicit in CI.
//
// Version history:
//   - "1.0" — Phase 22 freeze (schema frozen; normalizeNetworkDest IPv6 bug deferred).
//   - "1.1" — Phase 32 PUSH-01 (nonce+issued_at committed to canonicalSigningInput;
//     normalizeNetworkDest bracket-aware IPv6 fix batched in same bump).
//
// Covers: T-32-02 (schema bump pin).
func TestCorpusSchemaVersion(t *testing.T) {
	const want = "1.1"
	if CorpusSchemaVersion != want {
		t.Errorf("CorpusSchemaVersion = %q, want %q — unplanned schema bump detected; update this test and add a migration plan", CorpusSchemaVersion, want)
	}
}
