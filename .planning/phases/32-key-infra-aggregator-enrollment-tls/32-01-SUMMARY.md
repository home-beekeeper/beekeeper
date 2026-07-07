---
phase: 32-key-infra-aggregator-enrollment-tls
plan: "01"
subsystem: internal/corpus
tags: [signing, schema, ipv6, replay-prevention, tdd, wire-format]
status: complete

dependency_graph:
  requires: []
  provides:
    - "corpus.canonicalSigningInput(env, nonce, issuedAt) — 3-arg, nonce+issuedAt committed to signed bytes"
    - "CorpusSchemaVersion == \"1.1\" (was \"1.0\")"
    - "normalizeNetworkDest bracket-aware — bare IPv6 preserved"
  affects:
    - "internal/corpus/signer.go — SignEnvelope wire format (BREAKING vs 1.0)"
    - "internal/corpus/behavior_sig.go — BehaviorSignatureHash for bare IPv6 destinations (BREAKING vs 1.0)"

tech_stack:
  added: []
  patterns:
    - "TDD RED/GREEN for both signing-input and IPv6 normalization changes"
    - "generate-before-sign ordering: nonce+issuedAt generated first, then passed to canonicalSigningInput"
    - "bracket-aware port stripping: count colons vs check for '[' bracket form"

key_files:
  modified:
    - internal/corpus/signer.go
    - internal/corpus/signer_test.go
    - internal/corpus/schema_version.go
    - internal/corpus/behavior_sig.go
    - internal/corpus/behavior_sig_test.go
  created:
    - internal/corpus/schema_version_test.go

decisions:
  - "canonicalSigningInput 3-arg: nonce and issuedAt appended AFTER existing fields to minimize wire-format delta while committing them to signed bytes"
  - "SignEnvelope reorder: generate-before-sign order is the only correct order — Pitfall 2 prevention"
  - "schema_version.go doc comment: KNOWN DEFERRED ISSUE paragraph replaced with RESOLVED + schema history table"
  - "normalizeNetworkDest: bracket-detection (strings.Contains '[') plus colon-count (== 1) is the minimal correct rule per RFC 3986"
  - "nx_console fixture BehaviorSignatureHash unchanged: fixture uses hostname (no colons), not bare IPv6"

metrics:
  duration: "17 minutes"
  completed: "2026-07-01T07:14:43Z"
  tasks_completed: 3
  tasks_total: 3
  files_changed: 6
---

# Phase 32 Plan 01: Wire-Format Nonce Fix + Schema 1.1 + IPv6 Normalization Summary

**One-liner:** Ed25519 nonce+issuedAt committed to canonicalSigningInput (replay fix), CorpusSchemaVersion bumped 1.0→1.1, normalizeNetworkDest bracket-aware (bare IPv6 preserved) — all in one atomic bump.

## Tasks

| Task | Name | Commit | Files |
|------|------|--------|-------|
| 1 (RED) | Failing tests for 3-arg canonicalSigningInput | 65a99a1 | internal/corpus/signer_test.go |
| 1 (GREEN) | Commit nonce+issuedAt into canonicalSigningInput | 67c8c84 | internal/corpus/signer.go, signer_test.go |
| 2 | Bump CorpusSchemaVersion 1.0→1.1, pin test | 43cfe4b | internal/corpus/schema_version.go, schema_version_test.go |
| 3 (RED) | Failing test for bracket-aware IPv6 | 047b804 | internal/corpus/behavior_sig_test.go |
| 3 (GREEN) | Bracket-aware normalizeNetworkDest | bf85cd6 | internal/corpus/behavior_sig.go |

## What Was Built

**Task 1 — canonicalSigningInput nonce fix (PUSH-01):**

The existing `canonicalSigningInput` explicitly excluded `Nonce` and `IssuedAt` from the signed bytes (documented at signer.go:85 as "they are output fields"). This made any signed push envelope replayable — an attacker could capture a signed block, substitute a fresh nonce+timestamp, and the signature would still verify.

The fix changes `canonicalSigningInput` to a 3-arg function `canonicalSigningInput(env PushEnvelope, nonce, issuedAt string)` that appends `nonce` and `issued_at` JSON fields to the signed struct (after the existing `action_hint` field). `SignEnvelope` is reordered to generate nonce+issuedAt FIRST, then call `canonicalSigningInput(env, nonce, issuedAt)`, then `ed25519.Sign`. The returned `SigningBlock` carries the byte-identical values.

Two TDD tests added:
- `TestCanonicalSigningInputRoundTrip`: round-trip verifies true; nonce substitution → false; issuedAt substitution → false.
- `TestSignEnvelopeNonceInSignedBytes`: confirms the block's nonce/issuedAt match the signed bytes (detects generate-after-sign regression).

**Task 2 — CorpusSchemaVersion 1.0→1.1:**

`CorpusSchemaVersion` const updated from `"1.0"` to `"1.1"`. The `KNOWN DEFERRED ISSUE` paragraph about the IPv6 normalization bug is replaced with a `RESOLVED` note and a schema history table documenting both breaking changes in this bump.

`TestCorpusSchemaVersion` added: pins the constant to exactly `"1.1"` so any unplanned future drift fails CI.

`TestSchemaLockNxConsoleTrace` (SCHEMA-06) re-confirmed passing: the test uses the const (not a literal) so it auto-updated; the `"signing"` absent assertion still holds because no plan-01 code sets `env.Signing`; the nx_console fixture hash is unchanged.

**Task 3 — bracket-aware normalizeNetworkDest (folded IPv6 todo):**

The old implementation used `strings.LastIndex(s, ":")` for all inputs: for `"::1"`, LastIndex found the second colon (position 1), saw `"1"` (all-digits) after it, and stripped → `":"` (collision with any other bare IPv6 whose last segment was purely decimal).

The fix uses bracket-awareness per RFC 3986:
- If the input contains `[`: bracketed IPv6 form. Strip `:port` only after `]`.
- Otherwise: count colons. `== 1` → hostname:port or IPv4:port, strip. `>= 2` → bare IPv6, return unchanged.

`TestNormalizeNetworkDestIPv6` table covers all 8 plan behavior rows. nx_console fixture hash verified unchanged (fixture uses `"malicious-collector.example.com"` — a hostname with no colons).

## Verification Results

```
go build ./... && go vet ./...           PASS (no output)
go test ./internal/corpus/... -count=1   PASS (ok 3.856s)
git diff --stat go.mod go.sum            (empty — zero new deps)
grep 'CorpusSchemaVersion = "1.1"'       1 match in schema_version.go
grep 'canonicalSigningInput(env, nonce, issuedAt)' 1 match in signer.go (inside SignEnvelope)
```

All 5 plan must-haves verified:
- [x] Round-trip: sign → verify with same nonce+issuedAt → true
- [x] CorpusSchemaVersion is "1.1"
- [x] normalizeNetworkDest("::1") == "::1"
- [x] TestSchemaLockNxConsoleTrace (SCHEMA-06) passes; nx_console hash unchanged
- [x] Signing absent from local corpus records (Signing stays nil; SCHEMA-06 "signing must be absent" passes)

## TDD Gate Compliance

Plan was declared `tdd: true` for Tasks 1 and 3.

- Task 1 RED: `test(32-01): add failing tests for nonce+issuedAt commitment in canonicalSigningInput` (65a99a1) — compile failure (too many arguments to canonicalSigningInput).
- Task 1 GREEN: `feat(32-01): commit nonce+issuedAt into canonicalSigningInput (PUSH-01 replay fix)` (67c8c84) — all tests pass.
- Task 3 RED: `test(32-01): add failing test for bracket-aware normalizeNetworkDest IPv6 fix` (047b804) — 2 failures (::1 and fe80::1 mis-normalized).
- Task 3 GREEN: `feat(32-01): bracket-aware normalizeNetworkDest — bare IPv6 preserved (T-32-03)` (bf85cd6) — all tests pass.

RED/GREEN gate sequence: compliant.

## Deviations from Plan

None — plan executed exactly as written.

The doc comment in schema_version.go described the IPv6 bug as producing `"::"` from `"::1"`. The actual buggy output was `":"` (stripping `":1"` starting at the second colon, not the first). The fix is identical regardless — ensure `"::1"` → `"::1"`. Documented as implementation-vs-comment discrepancy only; no behavioral deviation.

## Threat Flags

No new network endpoints, auth paths, file access patterns, or schema changes at trust boundaries introduced. All changes are pure logic edits within `internal/corpus` (no I/O, no goroutines, no new deps — maintains `internal/corpus` purity as per CLAUDE.md). T-32-01, T-32-02, and T-32-03 all mitigated as specified.

## Self-Check: PASSED

| Item | Status |
|------|--------|
| internal/corpus/signer.go | FOUND |
| internal/corpus/schema_version.go | FOUND |
| internal/corpus/schema_version_test.go | FOUND |
| internal/corpus/behavior_sig.go | FOUND |
| 32-01-SUMMARY.md | FOUND |
| 65a99a1 (RED: signer tests) | FOUND |
| 67c8c84 (GREEN: canonicalSigningInput fix) | FOUND |
| 43cfe4b (schema bump + pin test) | FOUND |
| 047b804 (RED: IPv6 tests) | FOUND |
| bf85cd6 (GREEN: normalizeNetworkDest fix) | FOUND |
