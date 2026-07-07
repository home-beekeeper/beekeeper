//go:build fuzz

// RELEASE GATE (SDEF-02): This file is required to exist for the v1.6.0
// "Corpus Flywheel" release. FuzzParsePushEnvelope must pass (seed corpus
// run) in CI before any release tag.
// Run: go test -tags fuzz -run=FuzzParsePushEnvelope ./internal/aggregate/...
// Fuzz: go test -tags fuzz -fuzz=FuzzParsePushEnvelope -fuzztime=30s ./internal/aggregate/...

package aggregate

import (
	"bytes"
	"testing"
)

// FuzzParsePushEnvelope is the RELEASE GATE fuzz test for the aggregator's
// inbound push-envelope parser.
//
// Contract: parsePushEnvelope must NEVER panic on any input. Every return
// path is either (env, nil) or (corpus.PushEnvelope{}, error) — the fuzz
// body's only assertion is the absence of a panic; it does not assert on
// the returned values themselves (those are covered by
// TestParsePushEnvelope in push_parser_test.go).
//
// Seed corpus covers:
//   - a valid full push envelope (populated signature + signing block)
//   - `{}` (missing required fields)
//   - empty bytes
//   - a raw non-const `action_hint` smuggling case (Pitfall 5 — the typed
//     ActionHint const guard does nothing at the JSON decode boundary; the
//     runtime string-equality enforcement lives in the handler, plan 33-05)
//   - an oversized (maxPushBody+1) body
func FuzzParsePushEnvelope(f *testing.F) {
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
			"issued_at": "2026-07-06T12:00:00Z",
			"nonce": "cryptorandomnoncebytes"
		}
	}`))

	// Missing required fields.
	f.Add([]byte(`{}`))

	// Empty body.
	f.Add([]byte(``))

	// Raw action_hint smuggling: an unrecognized string bypasses the typed
	// ActionHint const at the JSON boundary (Pitfall 5). Must decode without
	// panic; the parser does not reject this — string-equality enforcement is
	// the ingestion handler's job (plan 33-05).
	f.Add([]byte(`{"signature":{"package_or_extension_id":"npm:x","version":"1.0.0","behavior_signature_hash":"abc"},"action_hint":"auto_purge"}`))

	// Oversized body (maxPushBody+1 bytes).
	oversized := make([]byte, maxPushBody+1)
	for i := range oversized {
		oversized[i] = 'a'
	}
	f.Add(oversized)

	f.Fuzz(func(t *testing.T, data []byte) {
		// parsePushEnvelope must never panic regardless of input. Both return
		// values are discarded — the only assertion is the absence of a panic.
		_, _ = parsePushEnvelope(bytes.NewReader(data))
	})
}
