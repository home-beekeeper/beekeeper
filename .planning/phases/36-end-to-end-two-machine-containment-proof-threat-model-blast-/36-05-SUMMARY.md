---
phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast-
plan: 05
subsystem: testing
tags: [security-gate, blast-radius, adversarial-test, source-grep, ed25519, bbolt, fail-closed]

# Dependency graph
requires:
  - phase: 36-02
    provides: S1/S2 aggregator hardening (per-machine rate-limit ordering, enrollment CN allowlist) + internal/aggregate/allowlist.go keeping purge vocabulary out of server.go
  - phase: 36-03
    provides: receive-side actuator (fleet_actuate.go) and aggregator push_handler.go used as the scan targets for these standing gates
provides:
  - Explicit auto_purge adversarial rejection tests at sender (internal/corpus), aggregator ingest (internal/aggregate), and receiver (cmd/beekeeper), each proving zero state mutation
  - Standing default-suite source/import/key gates asserting no destructive endpoint in the aggregator mux, no internal/quarantine import in internal/aggregate, and no committed PEM private-key literal
  - A fail-closed adversarial test proving a nonce-store error (and a nil NonceStore) yields zero overlay/quarantine/IPC/scan side effects
  - A five-guard blast-radius audit summary comment (PROJECT.md §8) enumerating each guard's enforcement/citation site
affects: [36-06, threat-model-rewrite, release-gate-ci]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Standing source-grep CI gate (os.ReadFile + strings.Contains + t.Error, no build tag) modeled on the existing TestFleetActuateSourceHasNoPurgeReference precedent"
    - "Self-referential grep-gate discipline: a gate whose own source necessarily contains the forbidden literal/import path excludes its own filename from the scan loop and builds comparison markers via strings.Join (mirrors internal/corpus/emitter.go's purgeClassVerbs SCHEMA-04 tripwire-avoidance trick)"
    - "Deterministic nonce-store-error simulation via Close()-then-call on a real *corpus.NonceStore (bbolt ErrDatabaseNotOpen), avoiding a mock"

key-files:
  created:
    - internal/corpus/blast_radius_test.go
    - internal/aggregate/blast_radius_test.go
    - cmd/beekeeper/blast_radius_test.go
  modified: []

key-decisions:
  - "Scoped the no-quarantine-import and no-committed-key-literal gates to exclude their own test file (blast_radius_test.go) from the scan, since the gate's comparison constants necessarily contain the forbidden substrings; used strings.Join to build the markers as extra self-reference discipline (same trick as SCHEMA-04's purgeClassVerbs)"
  - "Built a new blastRadiusCounters type in cmd/beekeeper/blast_radius_test.go (distinct from fleet_actuate_test.go's fleetTestCounters) that also counts CrossReferenceFn invocations, since the plan's must_haves wording requires proving zero SCAN calls, not just zero overlay/quarantine/watcharm calls"
  - "Simulated a nonce-store error by opening a real bbolt-backed corpus.NonceStore and immediately Close()-ing it before use, rather than a mock/fake — SeenThenAdd's subsequent db.Update call deterministically returns bbolt.ErrDatabaseNotOpen"
  - "TestAggregatorMuxHasNoDestructiveEndpoint scans server.go directly (not the whole package) to mirror the exact TestFleetActuateSourceHasNoPurgeReference precedent's scope"

patterns-established:
  - "Any future standing grep/import-scan gate that must assert the absence of a literal it also needs to embed as a comparison target must exclude its own source file from the scan and/or split the literal via strings.Join"

requirements-completed: [SDEF-03, SDEF-06]

# Metrics
duration: 25min
completed: 2026-07-08
status: complete
---

# Phase 36 Plan 05: auto_purge Triple-Reject Adversarial Tests + Standing Blast-Radius Gates Summary

**Three new default-suite `blast_radius_test.go` files proving `auto_purge` is rejected independently at sender/aggregator/receiver with zero state mutation, plus standing source/import/key gates and a five-guard audit-summary comment enumerating PROJECT.md §8's blast-radius invariants.**

## Performance

- **Duration:** ~25 min
- **Started:** 2026-07-08T10:33:00+02:00 (approx, first verification run)
- **Completed:** 2026-07-08T10:44:58+02:00
- **Tasks:** 3
- **Files modified:** 3 (all new)

## Accomplishments

- SDEF-03: the destructive `auto_purge` action_hint is proven unrepresentable/unacceptable independently at the sender (emitter/type layer), aggregator ingest (string-equality), and receiver (string-equality), each with an explicit adversarial test asserting zero state mutation (no envelope Signing block populated, no fleet corroboration or nonce-set write, no overlay/quarantine/IPC/scan call).
- SDEF-06: standing (default-suite, no build tag) gates now assert — on every `go test ./...` run, not just release gates — that the aggregator HTTP mux registers no destructive endpoint, `internal/aggregate` imports no `internal/quarantine` package, and no PEM private-key literal is committed anywhere in `internal/aggregate`.
- A new fail-closed adversarial test proves a receive-side nonce-store error (and a nil `NonceStore`) both reject with zero overlay/quarantine/IPC/scan side effects.
- A single audit-summary comment block in `cmd/beekeeper/blast_radius_test.go` enumerates all five PRD §8 guards with their concrete enforcement/citation site, making the blast-radius audit legible and grep-locatable rather than one-time prose.
- All new tests cite the pre-existing generic coverage they complement (`TestBuildPushEnvelopeRejectsPurge`, `TestActionHintTypeSafety`, `TestHandlePushRejectsWrongActionHint`, `TestReceiveAndActuateRejectsBadActionHint`, `TestEnrollmentKeyPathDistinct`, `TestPushUsesEnrollmentKeyNotCorpusSigningKey`, `TestFleetActuateSourceHasNoPurgeReference`) instead of duplicating them.

## Task Commits

Each task was committed atomically:

1. **Task 1: SDEF-03 explicit destructive-hint adversarial cases at all three tiers** - `ef1cdd9` (test)
2. **Task 2: SDEF-06 standing source/import/key gates (aggregator side)** - `8a014ae` (test)
3. **Task 3: SDEF-06 fail-closed guard + five-guard audit summary (receiver side)** - `1816fac` (test)

_Note: each task's file(s) were written incrementally (Task 1 created minimal new-file content in all three files; Task 2/3 appended additional test functions to the aggregate/cmd files already created in Task 1) so each commit reflects exactly the task's own diff._

## Files Created/Modified

- `internal/corpus/blast_radius_test.go` - `TestPushEnvelopeRejectsDestructiveHint` (sender/emitter rejects auto_purge, zero Signing block) + `TestActionHintTypeIsWatchAndBlockOnly` (standing gate: exactly one `ActionHint` constant exists in non-test source; no non-test file performs a runtime `ActionHint(...)` conversion outside `action_hint.go`)
- `internal/aggregate/blast_radius_test.go` - `TestHandlePushRejectsDestructiveHintLiteral` (aggregator ingest rejects auto_purge, zero fleet + zero seenNonces mutation) + `TestAggregatorMuxHasNoDestructiveEndpoint` (SC-4 check 1: no destructive route/literal in server.go) + `TestAggregateHasNoQuarantineImport` (no file in the package imports `internal/quarantine`) + `TestOrgSigningKeyNotCommitted` (no PEM private-key literal committed; server.go still loads the org key via `LoadOrCreateSigningKey`)
- `cmd/beekeeper/blast_radius_test.go` - `TestReceiveAndActuateRejectsDestructiveHintLiteral` (receiver rejects auto_purge, zero overlay/quarantine/watcharm/scan calls) + `TestReceiveActuateFailsClosedOnNonceStoreError` (nil NonceStore and a closed/erroring NonceStore both fail closed with zero side effects) + the five-guard audit-summary comment block

## Decisions Made

- Excluded each gate's own test file from its scan loop (and built comparison markers via `strings.Join`) to avoid a gate false-positiving on the literal strings it necessarily embeds as its own comparison target — the same discipline `internal/corpus/emitter.go`'s `purgeClassVerbs` map already uses for the SCHEMA-04 tripwire on `auto_purge`. Verified this discipline is load-bearing: an earlier draft without it caused `TestAggregateHasNoQuarantineImport` and `TestOrgSigningKeyNotCommitted` to fail against their own source, confirming the assertions are real (not tautological) and would catch a genuine violation.
- Added a distinct `blastRadiusCounters` type in `cmd/beekeeper/blast_radius_test.go` rather than reusing `fleet_actuate_test.go`'s `fleetTestCounters`, because the existing type does not count `CrossReferenceFn` invocations (only the configured hits/err it returns) — the plan's must_haves wording explicitly requires proving zero scan calls, a strictly broader assertion than the existing coverage provides.
- Simulated the nonce-store error deterministically by opening a real `*corpus.NonceStore` and calling `Close()` before use (forcing `bbolt.ErrDatabaseNotOpen` on the next `Update`), rather than introducing a fake/mock NonceStore interface.

## Deviations from Plan

None - plan executed exactly as written. All three artifacts (`internal/corpus/blast_radius_test.go`, `internal/aggregate/blast_radius_test.go`, `cmd/beekeeper/blast_radius_test.go`) and all eight named test functions from the plan's `must_haves.artifacts` were delivered with the exact required symbol names.

## Issues Encountered

- First draft of `TestAggregateHasNoQuarantineImport` and `TestOrgSigningKeyNotCommitted` scanned every `*.go` file in `internal/aggregate/` including the gate's own `blast_radius_test.go`, which necessarily contains the literal forbidden import path and PEM markers as comparison targets — this caused both gates to fail against themselves on first run. Fixed by excluding the gate's own filename from the scan and building the comparison markers via `strings.Join` (mirroring the existing SCHEMA-04 `purgeClassVerbs` self-reference-avoidance pattern in `internal/corpus/emitter.go`). Re-verified all three verification commands pass after the fix.

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness

- SDEF-03 and SDEF-06 are now standing, executable CI gates (default `go test ./...` suite, no build tag) rather than one-time prose — a future regression that adds a purge endpoint, conflates the enrollment/corpus keys, drops a fail-closed guard, or reintroduces a destructive `ActionHint` constant will fail CI immediately.
- `go build ./...`, `go vet ./...`, and `go test ./internal/aggregate/... ./internal/corpus/... ./cmd/beekeeper/... -count=1` are all green.
- Ready for the remaining phase 36 work (THREAT-MODEL §15 rewrite / SDEF-05, and any outstanding two-machine E2E follow-up).

---
*Phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast-*
*Completed: 2026-07-08*

## Self-Check: PASSED

- FOUND: internal/corpus/blast_radius_test.go
- FOUND: internal/aggregate/blast_radius_test.go
- FOUND: cmd/beekeeper/blast_radius_test.go
- FOUND: .planning/phases/36-end-to-end-two-machine-containment-proof-threat-model-blast-/36-05-SUMMARY.md
- FOUND commit ef1cdd9
- FOUND commit 8a014ae
- FOUND commit 1816fac
