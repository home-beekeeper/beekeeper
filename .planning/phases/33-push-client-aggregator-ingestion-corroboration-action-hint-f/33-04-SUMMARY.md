---
phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f
plan: 04
subsystem: aggregator
tags: [go, rate-limit, token-bucket, x-time, per-machine]

# Dependency graph
requires:
  - phase: 32-key-infrastructure-aggregator-scaffold-enrollment-tls-gate
    provides: "internal/aggregate package scaffold and mTLS enrollment (machine CommonName as the rate-limit key)"
provides:
  - "golang.org/x/time direct dependency (go.mod/go.sum)"
  - "machineRateLimiter, newMachineRateLimiter, Allow in internal/aggregate/ratelimit.go"
  - "defaultPushRate (rate.Limit(1)) / defaultPushBurst (5) constants (O-2, locked)"
affects: [33-05, 34]

# Tech tracking
tech-stack:
  added: ["golang.org/x/time v0.15.0 (rate.Limiter token bucket)"]
  patterns:
    - "Lazily-populated map[string]*rate.Limiter guarded by a short-held mutex; Allow releases the lock before calling l.Allow() so unrelated machines never serialize behind one global lock"
    - "Rate-limit key space bounded by the enrolled-machine set (mTLS + requireClientCert gate runs before this code) -- documented inline as the reason no eviction policy is needed this phase (T-33-12, accept)"

key-files:
  created:
    - internal/aggregate/ratelimit.go
    - internal/aggregate/ratelimit_test.go
  modified:
    - go.mod
    - go.sum

key-decisions:
  - "golang.org/x/time is the only new dependency added this phase; go.etcd.io/bbolt confirmed absent (Phase 35 scope) at every commit in this plan"
  - "defaultPushRate=rate.Limit(1), defaultPushBurst=5 (O-2, locked) -- 1 request/sec sustained, burst 5, per enrolled machine"
  - "Keyed by mTLS-verified CommonName, not IP -- an operator behind NAT/VPN is not lumped into one shared bucket"
  - "go get was run before go mod tidy could see any importer of golang.org/x/time/rate, so the dependency landed as // indirect after Task 1; Task 2's go mod tidy (run after ratelimit.go added the real import) promoted it to a direct require with no go.sum churn beyond removing the indirect comment -- documented as a deviation below"

patterns-established:
  - "machineRateLimiter mirrors FleetStore's mutex-guarded lazy-map style (established in 33-03) applied to *rate.Limiter instead of policy.CatalogMatch buckets"

requirements-completed: [AGG-04, AGG-07]

# Metrics
duration: 7min
completed: 2026-07-06
status: complete
---

# Phase 33 Plan 04: Per-Machine Rate Limiter Summary

**Per-machine token-bucket rate limiter (golang.org/x/time/rate, 1 req/sec, burst 5) keyed by mTLS-verified CommonName, with one machine's exhaustion proven never to affect another's (SC-5).**

## Performance

- **Duration:** 7 min
- **Started:** 2026-07-06T17:33:37Z
- **Completed:** 2026-07-06T17:39:49Z
- **Tasks:** 3 completed
- **Files modified:** 4 (2 created, 2 modified)

## Accomplishments
- `golang.org/x/time v0.15.0` added as the single sanctioned new dependency for Phase 33; `go.etcd.io/bbolt` confirmed absent in every commit
- `internal/aggregate/ratelimit.go`: `machineRateLimiter`, `newMachineRateLimiter`, `Allow` -- a lazily-populated `map[string]*rate.Limiter` guarded by a short-held mutex, with `defaultPushRate = rate.Limit(1)` / `defaultPushBurst = 5` (O-2, locked)
- `internal/aggregate/ratelimit_test.go`: 4 tests -- burst-then-deny, per-machine isolation (SC-5), concurrent-Allow across 50 distinct machine IDs, and a defaults-pin test
- All must-have truths verified: burst 5 then deny on the 6th rapid call; `m2`'s bucket is unaffected by `m1`'s exhaustion; rate/burst constants match O-2 exactly

## Task Commits

Each task was committed atomically:

1. **Task 1: Add golang.org/x/time dependency** - `47d3acc` (chore)
2. **Task 3 content (RED): failing test for machineRateLimiter** - `40d251b` (test)
3. **Task 2 content (GREEN): implement machineRateLimiter** - `285c14f` (feat) -- also finalizes go.mod (promotes `golang.org/x/time` from indirect to direct via `go mod tidy` once the real import exists)

**Plan metadata:** (pending -- see final commit below)

## Files Created/Modified
- `internal/aggregate/ratelimit.go` - `machineRateLimiter` struct (mutex + `map[string]*rate.Limiter`), `newMachineRateLimiter`, `Allow`, `defaultPushRate`/`defaultPushBurst` constants
- `internal/aggregate/ratelimit_test.go` - `TestRateLimiterBurstThenDeny`, `TestRateLimiterPerMachineIsolation`, `TestRateLimiterConcurrent`, `TestRateLimiterDefaults` (reuses `machineIDForIndex` from `fleet_test.go`)
- `go.mod` - `golang.org/x/time v0.15.0` added as a direct require
- `go.sum` - checksums for `golang.org/x/time` and its transitive closure

## Decisions Made
- **Task ordering swapped from the plan's literal 2-then-3 numbering to a canonical TDD RED-then-GREEN commit order** (test commit before feat commit), matching the precedent already established in 33-01/33-02 in this same phase. The plan's Task 2 (`tdd="true"`, implementation) and Task 3 (`tdd="true"`, the same three behaviors as a dedicated test file) describe a single RED/GREEN cycle split across two file-scoped tasks; writing the test file first and confirming it failed to compile (`undefined: newMachineRateLimiter` etc.) before writing the implementation is the more faithful TDD execution and required no plan deviation in substance -- both files, and their exact behaviors, were delivered as specified.
- **Deferred `go mod tidy` from the Task 1 commit to the Task 2 commit** (Rule 3 - auto-fix blocking issue). Task 1's literal instruction was `go get` then `go mod tidy`, but running `go mod tidy` before any code imports `golang.org/x/time/rate` strips the require entirely (nothing in the module imports it yet), which would have made Task 1's own `grep -q 'golang.org/x/time' go.mod` verify step fail. Fix: Task 1's commit runs `go get` only (leaves the dependency as `// indirect`, which still satisfies the grep and the build); Task 2's commit runs `go mod tidy` after `ratelimit.go` adds the real import, which cleanly promotes the require to direct with zero go.sum surprises. Both `grep` checks (`x/time` present, `bbolt` absent) held true at every intermediate commit.
- Reused the existing `machineIDForIndex` helper from `fleet_test.go` (same package) instead of duplicating it in `ratelimit_test.go`, avoiding a `redeclared in this block` compile error and keeping one deterministic-ID helper per package.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking issue] `go mod tidy` immediately after `go get` strips an unimported dependency**
- **Found during:** Task 1
- **Issue:** Running `go get golang.org/x/time@latest && go mod tidy` as literally written removes the `golang.org/x/time` require entirely, because no package in the module imports `golang.org/x/time/rate` yet at that point in the plan's task order -- `go mod tidy` prunes any require not needed by the build graph. This made the plan's own Task 1 verify command (`grep -q 'golang.org/x/time' go.mod`) fail.
- **Fix:** Ran `go get golang.org/x/time@v0.15.0` for Task 1 without an immediate `go mod tidy` (dependency lands as `// indirect`, satisfying the grep and `go build ./...`). Deferred `go mod tidy` to the Task 2 commit, after `ratelimit.go` added the real `golang.org/x/time/rate` import -- `go mod tidy` then promoted the require to direct (no `// indirect` comment) with a clean, minimal go.sum diff.
- **Files modified:** go.mod (both commits), go.sum (Task 1 commit only)
- **Commits:** `47d3acc` (Task 1, go get only), `285c14f` (Task 2, go mod tidy finalizes it)

Or: no other deviations -- all three tasks' must-have truths, artifacts, and verification commands were satisfied.

## Issues Encountered

- `go test -race` requires CGO, and this Windows dev machine has no C compiler (`gcc`/`clang` not found, `CGO_ENABLED=0` by default) -- the same documented constraint noted in 33-03-SUMMARY.md. Ran the full `TestRateLimiter*` suite without `-race` locally (all 4 tests pass, including `TestRateLimiterConcurrent` across 50 goroutines); CI's `ci.yml` `go test -v -race ./...` step on `ubuntu-latest` will independently confirm race-freedom. The implementation is race-safe by construction: all map reads/writes to `limiters` happen strictly inside `mu.Lock()`/`Unlock()`, and `*rate.Limiter.Allow()` (called after the lock is released) is documented by `golang.org/x/time/rate` as safe for concurrent use.

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness
- `machineRateLimiter.Allow(machineID)` is ready to be wired into the aggregator's push-ingestion HTTP handler (plan 33-05 in this phase), which will call it (keyed by the TLS-verified client cert `CommonName`) and return HTTP 429 on `false`.
- The in-memory-only, no-eviction design (T-33-12, accept) depends on the ingestion handler continuing to gate every request behind mTLS + `requireClientCert` *before* reaching `Allow` -- plan 33-05 must preserve that ordering or the accepted-risk disposition no longer holds.
- CI will independently confirm the `-race` guarantee on the next push (Windows dev box cannot run `-race` locally).

---
*Phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f*
*Completed: 2026-07-06*

## Self-Check: PASSED

- FOUND: internal/aggregate/ratelimit.go
- FOUND: internal/aggregate/ratelimit_test.go
- FOUND: go.mod
- FOUND: go.sum
- FOUND: 47d3acc
- FOUND: 40d251b
- FOUND: 285c14f
