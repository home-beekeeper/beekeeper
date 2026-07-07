---
phase: 34-aggregator-fan-out-outbound-sse-org-re-sign-bounded-pool-sta
plan: 03
subsystem: api
tags: [go, sse, ed25519, fan-out, aggregator, http]

# Dependency graph
requires:
  - phase: 34-01
    provides: corpus.SignEnvelopeWithIssuer, internal/aggregate/signer.go (signFanoutEnvelope), server org signing key + /api/v1/org-key
  - phase: 34-02
    provides: subscriberRegistry (Register/Deregister/Broadcast/ReplayFrom), fanoutPool, count-bounded replay ring
provides:
  - FleetStore.Snapshot() — current-state per-indicator corroboration view
  - GET /api/v1/events — outbound SSE fan-out stream (Last-Event-ID replay/resync)
  - GET /api/v1/state — signed whole-fleet snapshot
  - server.subscribers wiring in Start(); handlePush -> Broadcast trigger
affects: [34-04 (machine SSE client consumes GET /api/v1/events), 35 (receive-side actuator consumes these endpoints)]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "http.NewResponseController(w).Flush() immediately after WriteHeader so a live (non-replay) SSE handshake completes without waiting for the first event"
    - "Fail-closed Last-Event-ID parsing: bound header length before ParseUint; any failure treated as first-connect (no replay)"
    - "Signed whole-body detached signature (ed25519.Sign over json.Marshal(entries)) for /api/v1/state — distinct from the per-recipient PushEnvelope.SigningBlock used on fan-out"
    - "Indicator identity (package/version/behavior-hash) recovered from the FleetStore bucket key via prefix-trim rather than adding a redundant field to policy.CatalogMatch"

key-files:
  created:
    - internal/aggregate/events_handler.go
    - internal/aggregate/events_handler_test.go
    - internal/aggregate/state_handler.go
    - internal/aggregate/state_handler_test.go
  modified:
    - internal/aggregate/fleet.go
    - internal/aggregate/fleet_test.go
    - internal/aggregate/server.go
    - internal/aggregate/push_handler.go
    - internal/aggregate/push_handler_test.go

key-decisions:
  - "server.subscribers field was added to the server struct during Task 2 (events_handler.go's compilation requires it), not deferred to Task 3 as the plan's per-task <files> lists implied — the whole aggregate package compiles as one unit, so the field had to exist before handleEvents could reference it. Task 3 completed the wiring (Start() construction, route registration, push_handler broadcast trigger) as originally scoped."
  - "TestSSEFanoutReconnectGapFree serializes each Broadcast-then-read pair for the LIVE portion, rather than firing all 3 broadcasts back-to-back: Broadcast's per-subscriber dispatch is intentionally concurrent (one goroutine per subscriber per call, racing on signing time), so multiple in-flight broadcasts to the SAME live subscriber do not have a deterministic delivery order by design. The test's actual assertion (gap-free Last-Event-ID replay) is unaffected — ReplayFrom reads the ring in strict append order with no concurrent dispatch involved."
  - "handleState signs the whole marshalled snapshot body once via a plain ed25519.Sign(orgPriv, body) detached signature — deliberately NOT routed through corpus.SignEnvelopeWithIssuer/canonicalSigningInput, since the state snapshot is not a PushEnvelope and has no nonce/issuer/action_hint fields to carry (matches 34-RESEARCH.md's state_handler.go design note)."

requirements-completed: [AGG-05, AGG-06]

# Metrics
duration: ~80min
completed: 2026-07-07
status: complete
---

# Phase 34 Plan 03: Fan-out Server Surface — SSE Events, Signed State Snapshot, Push→Broadcast Wiring Summary

**Wires the aggregator's outbound fan-out surface end-to-end: `FleetStore.Snapshot()` (current-state per-indicator view), `GET /api/v1/events` (SSE, Last-Event-ID replay/resync, mTLS + revocation gated), `GET /api/v1/state` (signed whole-fleet snapshot), and `handlePush`'s fire-and-forget broadcast trigger — making AGG-05 (SSE delivery + reconnect) and AGG-06 (offline catch-up) observable end-to-end for the first time.**

## Performance

- **Duration:** ~80 min
- **Started:** 2026-07-07 (~08:57 local)
- **Completed:** 2026-07-07 (~10:18 local)
- **Tasks:** 3/3
- **Files modified:** 9 (4 new, 5 modified)

## Accomplishments

- `FleetStore.Snapshot()` (`fleet.go`): returns one `SnapshotEntry` per known indicator bucket with `SourceCount`/`ConfidenceTier` recomputed FRESH from `policy.CorroborateOutcome` at call time (never cached); deterministic sort (package, version, behavior-hash) for reproducible signed-snapshot bytes. Indicator identity is recovered by trimming the bucket's own `indicatorKey` prefix rather than adding a new field to `policy.CatalogMatch`.
- `GET /api/v1/events` (`events_handler.go`): mTLS + revocation gated (mirrors `handlePush`/`handleWhoami`); fail-closed `parseLastEventID` (bounds header length, rejects non-numeric); replays ring events gap-free within retention (each re-signed fresh per-recipient before writing, mirroring `Broadcast`'s per-subscriber nonce contract); emits `event: resync` when the requested id has aged out of the count-bounded ring; the subscriber goroutine's only exit is `ctx.Done()` or a closed channel, with `Deregister` run via `defer`.
- `GET /api/v1/state` (`state_handler.go`): returns `s.fleet.Snapshot()` plus a single detached `ed25519.Sign` signature over the marshalled entries (not a per-entry envelope) and an `issued_at` timestamp — the deliberate backstop for a Last-Event-ID that has aged out of the ring, or a machine that was offline entirely.
- `server.go`: `subscribers *subscriberRegistry` field constructed in `Start()` (`newSubscriberRegistry(orgPriv, orgSignerIssuer, store.IsRevoked)`); both new routes registered under `requireClientCert`.
- `push_handler.go`: after `s.fleet.Record(...)`, a nil-guarded `s.subscribers.Broadcast(env, outcome)` fires fan-out — fire-and-forget, never delaying the submitter's HTTP response.

## Task Commits

Each task was committed atomically:

1. **Task 1: FleetStore.Snapshot() — current corroboration outcome per indicator** - `5348024` (feat)
2. **Task 2: GET /api/v1/events SSE handler — replay/resync, register/deregister, ctx.Done exit** - `309b10c` (feat)
3. **Task 3: GET /api/v1/state signed snapshot; register routes + construct subscribers; wire handlePush broadcast** - `072312d` (feat)

_No TDD RED/GREEN split was used — tests and implementation were written and verified together per task (each task's `<verify>` command passed before commit), matching the `tdd="true"` intent of "test-verified per task" already established by 34-01/34-02._

## Files Created/Modified

- `internal/aggregate/fleet.go` — `SnapshotEntry` (json-tagged), `FleetStore.Snapshot()`
- `internal/aggregate/fleet_test.go` — 3 new Snapshot tests (distinct-machine source count, deterministic multi-indicator ordering, current-not-cached recomputation)
- `internal/aggregate/events_handler.go` — `handleEvents`, `parseLastEventID`, `writeSSEFrame`, `maxLastEventIDLen`
- `internal/aggregate/events_handler_test.go` — SSE test harness (`startEventsAggServer`, `openSSE`, `readSSEFrame` SSE-frame scanner), 6 tests (parse fail-closed table test, revoked/no-cert rejection, gap-free reconnect replay, stale-id resync)
- `internal/aggregate/state_handler.go` — `handleState`, `stateResponse`
- `internal/aggregate/state_handler_test.go` — 5 tests (signed snapshot verification, catch-up-beyond-ring-capacity, revoked/no-cert rejection, push→fanout wiring)
- `internal/aggregate/server.go` — `server.subscribers` field; `Start()` constructs it; `GET /api/v1/events` and `GET /api/v1/state` routes registered under `requireClientCert`
- `internal/aggregate/push_handler.go` — nil-guarded `s.subscribers.Broadcast(env, outcome)` fire-and-forget call after `fleet.Record`
- `internal/aggregate/push_handler_test.go` — `startPushAggServer` extended to construct an org signing key + subscriber registry and register the events/state routes

## Decisions Made

- `server.subscribers` was declared on the struct during Task 2 rather than Task 3, since Go compiles the whole package as a unit and `handleEvents` (Task 2) needed the field to exist to compile at all. Task 3 still owns the semantically-scoped work (constructing the real instance in `Start()`, registering routes, wiring the push→broadcast trigger) exactly as planned.
- The reconnect-gap-free test serializes broadcast-then-read pairs for the live-delivery portion instead of firing 3 broadcasts back-to-back, because `Broadcast`'s intentionally-concurrent per-subscriber dispatch (one goroutine per call, signing time varies) does not guarantee delivery order across multiple in-flight calls to the same subscriber — this is by design (fire-and-forget, never blocking on a single subscriber) and does not affect the ring-based replay path, which IS strictly ordered (`ReplayFrom` reads the ring in append order with no concurrent dispatch).
- `handleState`'s signature is a plain whole-body detached `ed25519.Sign`, not routed through `corpus.SignEnvelopeWithIssuer` — the state snapshot has no nonce/issuer/action_hint fields to carry and is not a `PushEnvelope`, matching 34-RESEARCH.md's explicit design note that this is a single signature over the whole array, signed once, not per-entry.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking issue] Response headers not flushed until first SSE frame, causing a live-connect handshake deadlock**
- **Found during:** Task 2, writing `TestSSEFanoutReconnectGapFree`
- **Issue:** Go's `http.Server` buffers response headers until the handler's first `Write` call. The initial `handleEvents` implementation only wrote/flushed on the first replay frame or the first live event — so a first-time connect with nothing to replay never sent response headers until an event arrived. The test's `client.Do(req)` (equivalent to any real SSE subscriber's initial connect) blocked indefinitely waiting for a response that could only be produced by code that ran *after* the connect returned — a deadlock for any subscriber that connects before the first event it will ever receive.
- **Fix:** Added an explicit `w.WriteHeader(http.StatusOK)` followed by `rc.Flush()` immediately after setting SSE headers and before the Last-Event-ID branch, so the handshake completes independently of any event/replay activity.
- **Files modified:** `internal/aggregate/events_handler.go`
- **Commit:** `309b10c` (part of Task 2's single commit — found and fixed before that commit was made)

**2. [Rule 3 - Blocking issue] `server.subscribers` field declared earlier than planned**
- **Found during:** Task 2
- **Issue:** The plan's per-task `<files>` list scoped the `server` struct field addition to Task 3, but `events_handler.go` (Task 2) references `s.subscribers`/`s.subscribers.orgPriv`/`s.subscribers.issuer`, and Go compiles all files in a package together — the field had to exist for Task 2's own test file to compile.
- **Fix:** Declared `subscribers *subscriberRegistry` on the `server` struct during Task 2; Task 3 performed the semantically-scoped work (constructing the real instance, registering routes, wiring the broadcast trigger) as originally planned.
- **Files modified:** `internal/aggregate/server.go`
- **Commit:** `309b10c` (field declaration, Task 2); `072312d` (Start()/route/broadcast wiring, Task 3)

### Test-authoring adjustment (not a plan deviation, no production code change)

While writing `TestSSEFanoutReconnectGapFree`, an initial version fired all 3 `Broadcast` calls back-to-back before reading any frames, which surfaced `subscribers.go`'s (pre-existing, Wave-2-shipped) intentionally-concurrent per-subscriber dispatch: delivery order across multiple in-flight broadcasts to the SAME live subscriber is not guaranteed (each dispatch is its own goroutine, racing on Ed25519 signing time). This is correct, by-design behavior for a fire-and-forget bounded pool (34-RESEARCH.md Pattern 2/3) — not a bug. The test was adjusted to serialize each broadcast-then-read pair for the live-delivery assertion, which isolates the property the test actually needs to prove (gap-free `Last-Event-ID` replay from the ring, which IS strictly ordered). No change was made to `subscribers.go` or any other production file as a result.

## Issues Encountered

**`-race` unavailable on this dev machine.** Same documented constraint as 34-02: this Windows dev machine has no C compiler, and Go's race detector requires cgo. All specified tests ran and passed without `-race` (`go test ./internal/aggregate/... -count=1`, plus the reconnect-gap-free test repeated 5x standalone for flake-checking — all green). The `-race` verification of this plan's concurrency-adjacent paths (the SSE handler's channel select loop, the push→broadcast trigger) should be confirmed in CI's Linux job before the phase gate.

## User Setup Required

None — no external service configuration required.

## Next Phase Readiness

- `internal/aggregate` exports everything 34-04's machine-side SSE client needs: `GET /api/v1/events` (Last-Event-ID reconnect/resync) and `GET /api/v1/state` (signed catch-up snapshot) are both live, mTLS + revocation gated, and exercised end-to-end by this plan's tests (34-04 was already executed in a parallel wave against 34-01's org-key/signer surface, per `.planning/STATE.md`; no further action needed there).
- Full `internal/aggregate` package test suite is green (`go test ./internal/aggregate/... -count=1`, 60+ tests); `go build ./...` and `go vet ./internal/aggregate/...` are clean.
- Blocker/note for the phase gate: the `-race` verification of this plan's and 34-02's concurrency correctness should be confirmed in CI before `/gsd-verify-work` closes Phase 34, since it could not be run locally on this Windows dev machine (no cgo toolchain).

---
*Phase: 34-aggregator-fan-out-outbound-sse-org-re-sign-bounded-pool-sta*
*Completed: 2026-07-07*

## Self-Check: PASSED

- FOUND: internal/aggregate/events_handler.go
- FOUND: internal/aggregate/events_handler_test.go
- FOUND: internal/aggregate/state_handler.go
- FOUND: internal/aggregate/state_handler_test.go
- FOUND: 5348024
- FOUND: 309b10c
- FOUND: 072312d
