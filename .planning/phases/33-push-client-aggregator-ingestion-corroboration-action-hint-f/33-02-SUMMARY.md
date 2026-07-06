---
phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f
plan: 02
subsystem: aggregate
tags: [fuzz, release-gate, ci, bounded-decode, sdef-02]

# Dependency graph
requires:
  - phase: 32-key-infrastructure-aggregator-scaffold-enrollment-tls-gate
    provides: internal/aggregate package scaffold (server.go, store.go)
  - phase: 22-schema-envelope-lock
    provides: corpus.PushEnvelope frozen wire format (internal/corpus/types.go)
provides:
  - "parsePushEnvelope(r io.Reader) (corpus.PushEnvelope, error): bounded decode + never-panic contract for the aggregator's inbound push-envelope parser"
  - "maxPushBody/maxIOCDomains/maxPushStringLen bounds constants"
  - "FuzzParsePushEnvelope: release-gate fuzz target with adversarial seed corpus"
  - "fuzz-push CI job wired into release-gate.needs"
affects: [33-03, 33-04, 33-05, 33-06]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Decode+bounds isolated into a standalone function so a fuzz target can exercise only the parser, not network/TLS/store machinery — mirrors internal/gateway.ParseMessage / FuzzParseMessage exactly"
    - "io.LimitReader(r, maxBody+1) + explicit len check, same convention as gateway.maxRequestBody"

key-files:
  created:
    - internal/aggregate/push_parser.go
    - internal/aggregate/push_parser_test.go
    - internal/aggregate/push_parser_fuzz_test.go
  modified:
    - .github/workflows/ci.yml

key-decisions:
  - "parsePushEnvelope treats a missing/empty PackageOrExtensionID as a required-field error — this is what makes `{}` (valid JSON, zero-value struct) rejected per the plan's behavior spec, not just malformed-JSON bodies"
  - "The fuzz target's only assertion is absence-of-panic (both return values discarded); value-level correctness (oversized body, {}, invalid JSON, over-count IOCs, oversized strings) is covered by the separate TestParsePushEnvelope unit test, matching the FuzzParseMessage/TestParseMessage split already used by internal/gateway"
  - "fuzz-push job copies the fuzz-sentry job shape verbatim (same pinned harden-runner/checkout/setup-go SHAs, ubuntu-22.04, cache) — only the final run step and job name/comment differ"

requirements-completed: [SDEF-02]

# Metrics
duration: ~15min
completed: 2026-07-06
status: complete
---

# Phase 33 Plan 02: Push-Envelope Fuzz Gate Summary

**Isolated `parsePushEnvelope` bounded-decode function in `internal/aggregate` plus `FuzzParsePushEnvelope`, wired into `ci.yml` as a blocking release gate (SDEF-02).**

## Performance

- **Duration:** ~15 min
- **Completed:** 2026-07-06
- **Tasks:** 3/3
- **Files modified:** 4 (3 created, 1 modified)

## Accomplishments

- `parsePushEnvelope(r io.Reader) (corpus.PushEnvelope, error)` in `internal/aggregate/push_parser.go`: decode-only, bounds-only (`maxPushBody = 1MB`, `maxIOCDomains = 50`, `maxPushStringLen = 4096`), performing zero network/store/signature work. Every return path is `(env, nil)` or `(corpus.PushEnvelope{}, error)` — never a panic.
- `TestParsePushEnvelope` (8 subtests) proves the bounded-decode contract: valid decode, oversized body, empty body, `{}`, invalid JSON, over-count IOC domains, oversized `PackageOrExtensionID`/`Version` all correctly error with a zero-value envelope.
- `FuzzParsePushEnvelope` (`//go:build fuzz`) in `internal/aggregate/push_parser_fuzz_test.go`, seeded with a valid full envelope (populated signature + signing block), `{}`, empty bytes, a raw non-const `action_hint` smuggling case (`"auto_purge"` — Pitfall 5), and an oversized `maxPushBody+1` body. Seed-corpus run green; a local 5s fuzz run (12,943 execs/sec, 38,926 total execs) found zero panics.
- `fuzz-push` CI job added to `.github/workflows/ci.yml` immediately after `fuzz-sentry`, mirroring its shape exactly (pinned `harden-runner`/`checkout`/`setup-go` action SHAs, `ubuntu-22.04`, Go module cache), running `FuzzParsePushEnvelope` with a 30s fuzztime. `release-gate.needs` now includes `fuzz-push` — a fuzz failure blocks release per CLAUDE.md.

## Task Commits

Task 1 followed the RED → GREEN TDD cycle with paired commits; Tasks 2 and 3 are additive (fuzz test / CI wiring) over the already-correct Task 1 implementation.

1. **Task 1: parsePushEnvelope bounded decode**
   - `bd223dc` test(33-02): add failing test for parsePushEnvelope bounded decode (RED)
   - `d65bb72` feat(33-02): implement parsePushEnvelope bounded decode (GREEN)
2. **Task 2: FuzzParsePushEnvelope release-gate fuzz target**
   - `1147115` test(33-02): add FuzzParsePushEnvelope release-gate fuzz target
3. **Task 3: Wire fuzz-push into ci.yml as a release gate**
   - `957c0e8` chore(33-02): wire fuzz-push into ci.yml as a release gate

## Files Created/Modified

- `internal/aggregate/push_parser.go` (79 lines) - `maxPushBody`/`maxIOCDomains`/`maxPushStringLen` constants + `parsePushEnvelope`
- `internal/aggregate/push_parser_test.go` (125 lines) - `TestParsePushEnvelope`, 8 subtests
- `internal/aggregate/push_parser_fuzz_test.go` (83 lines, `//go:build fuzz`) - `FuzzParsePushEnvelope` with 5-entry adversarial seed corpus
- `.github/workflows/ci.yml` - new `fuzz-push` job (21 lines added) + `fuzz-push` appended to `release-gate.needs`

## TDD Gate Compliance

Task 1 (`tdd="true"`): `test(...)` commit `bd223dc` (RED, confirmed failing — `undefined: parsePushEnvelope`) precedes `feat(...)` commit `d65bb72` (GREEN, confirmed passing). Gate sequence satisfied.

Task 2 (`tdd="true"`): the fuzz target was written after Task 1's implementation already existed and already satisfies the no-panic contract, so the seed-corpus run passed immediately on first execution rather than failing first. This is expected — Task 2's fuzz target validates behavior established by Task 1, not new behavior of its own; there is no separate implementation step to gate against. No RED phase was forced artificially.

## Decisions Made

- `parsePushEnvelope` rejects a missing/empty `PackageOrExtensionID` as a required-field error, which is what makes `{}` a rejected input per the plan's `<behavior>` spec (a bare bounds check alone would let `{}` decode successfully as a zero-value envelope).
- Kept the fuzz body's assertion surface minimal (discard both return values, assert only no-panic) — mirrors `internal/gateway`'s split of `FuzzParseMessage` (invariant-only) vs `TestParseMessage`-style unit coverage (value-level correctness), rather than duplicating `TestParsePushEnvelope`'s assertions inside the fuzz body.

## Deviations from Plan

None — plan executed exactly as written.

## Threat Flags

None — this plan's only new surface (`parsePushEnvelope`, `FuzzParsePushEnvelope`, `fuzz-push` CI job) is explicitly covered by the plan's own `<threat_model>` (T-33-05, T-33-06, T-33-07); no additional undocumented surface was introduced.

## Issues Encountered

None.

## User Setup Required

None — this plan is a pure CI/library change with zero external service configuration and zero new dependencies (verified: `go.mod`/`go.sum` unchanged).

## Next Phase Readiness

- `parsePushEnvelope` is ready to be called from the aggregator ingestion handler in plan 33-05 (the handler owns `signingBlockComplete()`, `VerifyEnvelopeSignature`, freshness, and `action_hint` string-equality enforcement — none of that lives in the parser by design).
- `FuzzParsePushEnvelope` is now a standing release gate; any future change to `parsePushEnvelope` or `corpus.PushEnvelope` that introduces a panic will be caught by `fuzz-push` before a release tag.
- No blockers.

---
*Phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f*
*Completed: 2026-07-06*

## Self-Check: PASSED

- FOUND: internal/aggregate/push_parser.go
- FOUND: internal/aggregate/push_parser_test.go
- FOUND: internal/aggregate/push_parser_fuzz_test.go
- FOUND: .github/workflows/ci.yml
- FOUND: .planning/phases/33-push-client-aggregator-ingestion-corroboration-action-hint-f/33-02-SUMMARY.md
- FOUND commits: bd223dc, d65bb72, 1147115, 957c0e8
