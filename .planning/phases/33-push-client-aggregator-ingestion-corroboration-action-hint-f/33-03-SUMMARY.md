---
phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f
plan: 03
subsystem: aggregator
tags: [go, corroboration, in-memory-store, mutex, policy]

# Dependency graph
requires:
  - phase: 32-key-infrastructure-aggregator-scaffold-enrollment-tls-gate
    provides: "internal/aggregate package scaffold (server.go, ca.go, store.go) and mTLS enrollment"
  - phase: 02 (Phase 2 corroboration engine)
    provides: "internal/policy.CorroborateOutcome pure function and CorroborationThresholds"
provides:
  - "FleetStore, NewFleetStore, indicatorKey, FleetStore.Record in internal/aggregate/fleet.go"
  - "O-1 behavior-hash fleet corroboration key: pkgOrExtID@version:behaviorHash"
  - "Full unit coverage: two-machine increment, same-machine dedup, behavior-hash divergence, empty-hash isolation, concurrency"
affects: [33-05, 34]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "In-memory mutex-guarded map-of-maps (indicator key -> machineID -> policy.CatalogMatch) as the fleet-level dedup/corroboration store"
    - "Zero-change reuse of policy.CatalogMatch.CatalogSource as the distinct-source identifier (machine CommonName), keeping internal/policy pure and single-source-of-truth for corroboration counting"

key-files:
  created:
    - internal/aggregate/fleet.go
    - internal/aggregate/fleet_test.go
  modified: []

key-decisions:
  - "Corroboration key is pkgOrExtID + \"@\" + version + \":\" + behaviorHash (O-1, locked, STRICTER than SC-4's literal package+version wording) -- two machines flagging the same package for unrelated behaviors land in different buckets and do not corroborate"
  - "Dedup is by machineID inside each indicator bucket: a same-machine repeat push overwrites its own map entry rather than adding a distinct source, so a replay cannot inflate source_count"
  - "FleetStore.Record calls the unmodified policy.CorroborateOutcome for every counting/escalation decision -- internal/policy stays pure with zero diff"
  - "In-memory only, no persistence and no bbolt dependency added (explicitly deferred to Phase 34)"

patterns-established:
  - "Fleet-level corroboration reuses the exact same pure policy.CorroborateOutcome the single-machine hook handler uses, avoiding a second corroboration implementation (T-33-10 policy-drift defense)"

requirements-completed: [AGG-04]

# Metrics
duration: 8min
completed: 2026-07-06
status: complete
---

# Phase 33 Plan 03: Fleet Corroboration Store Summary

**In-memory FleetStore keying fleet-wide corroboration on package@version:behavior-hash and delegating all counting to the unmodified pure policy.CorroborateOutcome.**

## Performance

- **Duration:** 8 min
- **Started:** 2026-07-06T17:19:16Z
- **Completed:** 2026-07-06T17:24:48Z
- **Tasks:** 2 completed
- **Files modified:** 2 (both created)

## Accomplishments
- `internal/aggregate/fleet.go`: `FleetStore`, `NewFleetStore`, `indicatorKey`, `FleetStore.Record` -- mutex-guarded in-memory store that accumulates fleet `source_count` exclusively via `policy.CorroborateOutcome`
- O-1 (locked, STRICTER) behavior-hash indicator key implemented exactly as specified: `pkgOrExtID@version:behaviorHash`
- Full unit test suite (7 tests) covering the two-machine increment (AGG-04/SC-4), same-machine dedup (T-33-09), behavior-hash divergence (T-33-08/O-1), empty-hash bucket isolation, and concurrent-Record safety
- `internal/policy` diff is empty -- purity preserved, single corroboration implementation reused

## Task Commits

Each task was committed atomically:

1. **Task 1: FleetStore + O-1 behavior-hash indicator key** - `684f3a1` (feat)
2. **Task 2: corroboration + dedup + behavior-hash divergence tests** - `a2e696b` (test)

**Plan metadata:** (pending -- see final commit below)

## Files Created/Modified
- `internal/aggregate/fleet.go` - `FleetStore` (mutex + map-of-maps), `NewFleetStore`, `indicatorKey` (O-1 key form), `Record` (dedup by machineID, delegates to `policy.CorroborateOutcome`)
- `internal/aggregate/fleet_test.go` - 7 tests: `TestIndicatorKey`, `TestFleetStoreRecord`, `TestFleetStoreCorroborationTwoMachines`, `TestFleetStoreDedupSameMachine`, `TestFleetStoreBehaviorHashDivergenceDoesNotCorroborate`, `TestFleetStoreEmptyBehaviorHashOwnBucket`, `TestFleetStoreConcurrentRecord`

## Decisions Made
- Followed the plan's exact task split: Task 1 built the implementation (`fleet.go`) first and Task 2 added the full test file second, rather than the strict test-first RED/GREEN commit order. This plan's frontmatter is `type: execute` (not `type: tdd`), so the plan-level RED-before-GREEN gate sequence check does not apply; each task's own `tdd="true"` attribute governed in-task verification (build-then-verify for Task 1, full assertion suite for Task 2), and both tasks' `<verify>` commands passed as specified.
- No new fields added to `policy.CatalogMatch` -- `CatalogSource=machineID` is a zero-change reuse of the existing "distinct source identifier" contract, matching the plan's explicit instruction not to modify `internal/policy`.

## Deviations from Plan

None - plan executed exactly as written. All must-haves, threat mitigations (T-33-08, T-33-09, T-33-10), and verification commands from `33-03-PLAN.md` were satisfied without any Rule 1-4 deviations.

## Issues Encountered

- `go test -race` requires CGO, and this Windows dev machine has no C compiler (`gcc`/`clang` not found, `CGO_ENABLED=0` by default) -- consistent with the project's documented constraint ("Windows primary dev machine... No WSL integration tests"). Ran the full test suite without `-race` locally (all 7 tests pass); race verification for `TestFleetStoreConcurrentRecord` will run in CI via `.github/workflows/ci.yml`'s `go test -v -race ./...` step on `ubuntu-latest`. The test itself (concurrent goroutines writing distinct machine IDs into the mutex-guarded map) is written to be race-safe by construction (all map access is inside `f.mu.Lock()`/`Unlock()` in `Record`).

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness
- `FleetStore` is ready to be wired into the aggregator's push-ingestion HTTP handler (plan 33-05 in this phase), which will call `Record` after signature verification, freshness check, and `action_hint` enforcement.
- Persistence (durable fleet-corroboration state across aggregator restarts) remains explicitly out of scope and deferred to Phase 34, per the plan's boundary and O-6/O-7 context notes -- no bbolt dependency was introduced.
- CI will independently confirm the `-race` guarantee on the next push (Windows dev box cannot run `-race` locally).

---
*Phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f*
*Completed: 2026-07-06*

## Self-Check: PASSED

- FOUND: internal/aggregate/fleet.go
- FOUND: internal/aggregate/fleet_test.go
- FOUND: 684f3a1
- FOUND: a2e696b
