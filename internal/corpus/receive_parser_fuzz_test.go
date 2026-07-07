//go:build fuzz

// RELEASE GATE (SDEF-01): This file is required to exist for the v1.6.0
// "Corpus Flywheel" release. FuzzParseReceivedEnvelope must pass (seed
// corpus run) in CI before any release tag.
// Run: go test -tags fuzz -run=FuzzParseReceivedEnvelope ./internal/corpus/...
// Fuzz: go test -tags fuzz -fuzz=FuzzParseReceivedEnvelope -fuzztime=30s ./internal/corpus/...

package corpus

import (
	"bytes"
	"testing"
)

// FuzzParseReceivedEnvelope is the RELEASE GATE fuzz test for the
// receive-side push-envelope parser (mirroring
// internal/aggregate/push_parser_fuzz_test.go's FuzzParsePushEnvelope).
//
// Contract: ParseReceivedEnvelope must NEVER panic on any input. Every
// return path is either (env, nil) or (PushEnvelope{}, error) — the fuzz
// body's only assertion is the absence of a panic; it does not assert on
// the returned values themselves (those are covered by
// TestParseReceivedEnvelope in receive_parser_test.go).
//
// Seed corpus covers:
//   - a valid full push envelope (populated signature + signing block)
//   - `{}` (missing required fields)
//   - empty bytes
//   - the Pitfall smuggled-hint case: a raw JSON body carrying an
//     action_hint of a destructive non-allowlisted string (auto_purge)
//     alongside a populated signature — the typed ActionHint const guard
//     does nothing at the JSON decode boundary; the runtime
//     string-equality allowlist enforcement is a distinct actuator step
//     (plan 35-07), never this parser
//   - an oversized (maxReceivedBody+1) body
func FuzzParseReceivedEnvelope(f *testing.F) {
	// Valid full envelope: populated signature + signing block.
	f.Add([]byte(`{
		"signature": {
			"package_or_extension_id": "npm:malicious-pkg",
			"version": "1.2.3",
			"behavior_signature_hash": "deadbeefcafebabe",
			"iocs": {
				"domains": ["evil.example.com"],
				"dns_tunnel_pattern": "*.evil.example.com",
				"dead_drop_pattern": "https://evil.example.com/drop"
			}
		},
		"true_label": "malicious",
		"confidence_tier": "enforce",
		"source_count": 2,
		"scope": "org_only",
		"action_hint": "watch_and_block",
		"signing": {
			"issuer": "spiffe://beekeeper/machine-01",
			"signature": "base64signaturebytes==",
			"issued_at": "2026-07-07T12:00:00Z",
			"nonce": "cryptorandomnoncebytes"
		}
	}`))

	// Missing required fields.
	f.Add([]byte(`{}`))

	// Empty body.
	f.Add([]byte(``))

	// Pitfall: raw action_hint smuggling. An unrecognized string bypasses
	// the typed ActionHint const at the JSON boundary. Must decode without
	// panic; this parser does not reject it — string-equality enforcement
	// is the receive-side actuator's job, not the parser's.
	f.Add([]byte(`{"signature":{"package_or_extension_id":"npm:x","version":"1.0.0","behavior_signature_hash":"abc"},"signing":{"issuer":"spiffe://beekeeper/machine-01","signature":"sig==","issued_at":"2026-07-07T12:00:00Z","nonce":"n"},"action_hint":"auto_purge"}`))

	// Oversized body (maxReceivedBody+1 bytes).
	oversized := make([]byte, maxReceivedBody+1)
	for i := range oversized {
		oversized[i] = 'a'
	}
	f.Add(oversized)

	f.Fuzz(func(t *testing.T, data []byte) {
		// ParseReceivedEnvelope must never panic regardless of input. Both
		// return values are discarded — the only assertion is the absence
		// of a panic.
		_, _ = ParseReceivedEnvelope(bytes.NewReader(data))
	})
}
