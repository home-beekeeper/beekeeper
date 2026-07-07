---
phase: 34-aggregator-fan-out-outbound-sse-org-re-sign-bounded-pool-sta
plan: 02
subsystem: api
tags: [go, concurrency, semaphore, sse, ed25519, fan-out, aggregator]

# Dependency graph
requires:
  - phase: 34-01
    provides: corpus.SignEnvelopeWithIssuer, internal/aggregate/signer.go (signFanoutEnvelope), server org signing key + /api/v1/org-key
provides:
  - subscriberRegistry (Register/Deregister/Broadcast/ReplayFrom)
  - fanoutPool bounded-concurrency semaphore (maxFanoutConcurrency=50)
  - count-bounded Last-Event-ID replay ring (fanoutRingCapacity=500)
affects: [34-03 (HTTP handlers: GET /api/v1/events, GET /api/v1/state), 34-04 (machine SSE client)]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Semaphore-channel bounded worker pool (chan struct{} cap 50) with select/time.After skip-and-timeout, stdlib only"
    - "Snapshot-subscriber-list-under-lock, release, then dispatch — registry mutex never held during signing or channel I/O"
    - "Count-bounded circular buffer via copy-based trim (not re-slice) to release evicted entries' backing memory"
    - "Per-dispatch revocation re-check (deviation from connect-time-only auth pattern) for long-lived subscriptions"

key-files:
  created:
    - internal/aggregate/subscribers.go
    - internal/aggregate/subscribers_test.go
  modified: []

key-decisions:
  - "Broadcast spawns one goroutine per snapshotted subscriber, each calling fanoutPool.dispatch — this makes Broadcast itself fire-and-forget/non-blocking, while the pool's semaphore (not Broadcast's call site) enforces the 50-concurrent-delivery bound"
  - "Ring eviction copies the retained tail into a freshly-allocated exactly-sized slice (not append-then-reslice) so evicted entries' envelope memory is actually released, not merely inaccessible via slicing"
  - "ReplayFrom(0) on an empty ring returns inRing=true with no events (nothing has ever been broadcast — not a resync condition); ReplayFrom(0) on a non-empty ring falls through to the general oldest-retained-seq comparison (id 0 < any real seq >= 1), which is unreachable via the real SSE handler flow since Last-Event-ID is only sent by clients who already have a real event id"

requirements-completed: [AGG-05]

# Metrics
duration: 13min
completed: 2026-07-07
status: complete
---

# Phase 34 Plan 02: Fan-out Subscriber Registry, Bounded Pool, Replay Ring Summary

**Aggregator subscriber registry with a 50-slot semaphore-bounded fan-out pool, a 500-event count-bounded Last-Event-ID replay ring, and a Broadcast path that re-signs each recipient's envelope with a fresh nonce while never holding the registry mutex during signing or delivery.**

## Performance

- **Duration:** ~13 min
- **Started:** 2026-07-07T06:05:35Z
- **Completed:** 2026-07-07T06:18:06Z
- **Tasks:** 2/2
- **Files modified:** 2 (both new)

## Accomplishments
- `subscriberRegistry` with lazy mutex-guarded `Register`/`Deregister` (mirrors `machineRateLimiter`'s lock discipline) and a count-bounded ring buffer with hard-eviction (`appendRing`) plus `ReplayFrom` (gap-free tail or aged-out resync signal)
- `fanoutPool`: a `chan struct{}` semaphore capped at `maxFanoutConcurrency=50`; `dispatch` runs `deliver` on slot acquisition or logs a skip-and-timeout after `fanoutSkipTimeout=200ms` without ever running `deliver`
- `Broadcast(env, outcome)`: overwrites `ConfidenceTier`/`SourceCount` from the aggregator's own recomputed `policy.CorroborationOutcome` (never the submitter's claimed values), appends the unsigned template to the ring under the lock, releases the lock, then dispatches one goroutine per snapshotted subscriber through the bounded pool — each dispatch re-checks `isRevoked`, signs a fresh-nonce copy via `signFanoutEnvelope`, and sends non-blocking (full channel = skip-and-log)

## Task Commits

Each task was committed atomically:

1. **Task 1: Registry data structures, consts, fanoutPool semaphore, ring buffer** - `618034b` (feat)
2. **Task 2: Broadcast — snapshot-under-lock, per-subscriber fresh-nonce sign, bounded non-blocking dispatch, per-dispatch revocation re-check** - `a10fed2` (feat)

_No TDD RED/GREEN split was used here — tests and implementation were written and verified together per task, matching this plan's `tdd="true"` intent of "test-verified per task," and both tasks' `<verify>` commands passed before commit._

## Files Created/Modified
- `internal/aggregate/subscribers.go` - `fanoutEvent`, `fanoutPool` (semaphore-bounded dispatch), `subscriberRegistry` (Register/Deregister/appendRing/ReplayFrom/Broadcast), the four hardcoded consts (`fanoutRingCapacity=500`, `maxFanoutConcurrency=50`, `fanoutSkipTimeout=200ms`, `subscriberChanBuffer=8`)
- `internal/aggregate/subscribers_test.go` - registry register/deregister tests, ring eviction + `ReplayFrom` (in-range, aged-out, empty-ring) tests, `fanoutPool` slot-free and saturated-timeout tests, `Broadcast` outcome-override/fresh-nonce/non-blocking-saturation/revoked-mid-stream tests

## Decisions Made
- Dispatch goroutines are spawned per-subscriber inside `Broadcast` (not inside `fanoutPool.dispatch` itself), so the pool's semaphore is the sole concurrency bound and `Broadcast` returns immediately regardless of pool saturation — proven by `TestFanoutPoolBoundedSaturationDoesNotBlock` asserting `Broadcast`'s own elapsed time stays under 100ms even with a non-draining subscriber present.
- Ring eviction uses `make` + `copy` into an exactly-`fanoutRingCapacity`-sized slice rather than `ring[len(ring)-cap:]` re-slicing, so the backing array of evicted entries is actually released (a genuine hard memory ceiling, not just an inaccessible-but-retained one).

## Deviations from Plan

None - plan executed exactly as written. Both tasks' behavior, action, and acceptance criteria were implemented as specified in 34-02-PLAN.md; no Rule 1-4 auto-fixes were needed on the implementation itself.

### Test-bug fix (not a plan deviation, no code change)

While writing `TestFanoutRevokedMidStream`, the initial test assertion (`case ev := <-ch:`) did not check the channel's `ok` flag. A revoked subscriber's dispatch correctly calls `Deregister`, which **closes** the channel — reading from a closed channel returns an immediate zero-value with `ok=false`, which the test's `select` mistook for "an event was delivered." This was a test-authoring bug, not an implementation bug: the implementation's behavior (skip delivery, deregister, close channel) was already correct on the first run. Fixed by checking `ok` before failing. No production code (`subscribers.go`) was changed as a result — only the test assertion in `subscribers_test.go`, committed as part of Task 2's single commit (no separate commit needed since it landed before the task commit was made).

## Issues Encountered

**`-race` unavailable on this dev machine.** The plan's `<verify>` command for Task 2 specifies `go test ... -race`. This Windows dev machine has no C compiler (`gcc`/`clang` not found), and Go's race detector requires cgo (`CGO_ENABLED=1` + a C toolchain). Per CLAUDE.md ("Windows primary dev machine — Cross-platform (Linux, macOS) validated in CI only"), this is an existing, documented environment constraint, not something introduced by this plan. All specified tests were run and passed without `-race` (`go test ./internal/aggregate/ -run 'TestFanoutBroadcast|TestFanoutFreshNoncePerMachine|TestFanoutPoolBoundedSaturationDoesNotBlock|TestFanoutRevokedMidStream' -count=1`, repeated 3x for flake-checking, all green). The race-detector run itself must be validated in CI (`ci.yml`'s Linux job), which is where this repo's race-sensitive tests are normally gated per the project's testing conventions.

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness
- `internal/aggregate/subscribers.go` exports everything 34-03 needs: `newSubscriberRegistry`, `Register`/`Deregister` (for the `GET /api/v1/events` handler's connect/disconnect lifecycle), `Broadcast` (for `push_handler.go`'s post-`fleet.Record` fan-out trigger), and `ReplayFrom` (for the handler's `Last-Event-ID` replay-or-resync branch).
- Full `internal/aggregate` package test suite is green (`go test ./internal/aggregate/... -count=1`); `go build ./...` and `go vet ./internal/aggregate/...` are clean.
- Blocker/note for 34-03: the actual `-race` verification of this plan's concurrency correctness should be confirmed in CI before the phase gate, since it could not be run locally on this Windows dev machine.

---
*Phase: 34-aggregator-fan-out-outbound-sse-org-re-sign-bounded-pool-sta*
*Completed: 2026-07-07*

## Self-Check: PASSED

- FOUND: internal/aggregate/subscribers.go
- FOUND: internal/aggregate/subscribers_test.go
- FOUND: 618034b
- FOUND: a10fed2
