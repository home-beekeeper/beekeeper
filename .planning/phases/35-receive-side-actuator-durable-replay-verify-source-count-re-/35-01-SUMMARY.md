---
phase: 35-receive-side-actuator-durable-replay-verify-source-count-re-
plan: 01
subsystem: security
tags: [bbolt, replay-defense, nonce-store, go-modules, durability, corpus]

# Dependency graph
requires:
  - phase: 34-aggregator-fan-out-outbound-sse-org-re-sign-bounded-pool-state-snapshot
    provides: "SSE client (corpus.SSESubscribe), org-key pinning, and the onEvent stub (T-34-16) that plan 35-02+ will wire this store into"
provides:
  - "Pinned go.etcd.io/bbolt v1.5.0 direct dependency (CGO-free)"
  - "internal/corpus.NonceStore: durable, restart-surviving nonce replay defense (Open/SeenThenAdd/Close)"
  - "Restart-survival + fail-closed unit test coverage proving SC-1's durability property"
affects: [35-receive-side-actuator (later plans wiring ReceiveAndActuate), 36-end-to-end-two-machine-containment-proof]

# Tech tracking
tech-stack:
  added: ["go.etcd.io/bbolt v1.5.0"]
  patterns:
    - "Atomic check-prune-add inside a single bbolt db.Update transaction, mirroring internal/aggregate/ingest_guards.go's in-memory seenNonceSet cutoff math exactly, but durable across process restart"
    - "bbolt.Open with a bounded Options.Timeout (2s) to fail fast on lock contention rather than hang — preserves fail-closed semantics"
    - "0600 perms + platform.SetOwnerOnly hardening on the bbolt file, matching every other StateDir artifact's owner-only convention"

key-files:
  created:
    - internal/corpus/nonce_store.go
    - internal/corpus/nonce_store_test.go
  modified:
    - go.mod
    - go.sum

key-decisions:
  - "go.etcd.io/bbolt v1.5.0 added as the sole new dependency (pure-Go, no-CGO, already VERIFIED in 35-RESEARCH.md against the Go module proxy) — go mod tidy produced exactly the expected deltas (bbolt direct require, golang.org/x/sys v0.44.0->v0.45.0, github.com/spf13/pflag v1.0.9->v1.0.10 transitive bump); no unexpected transitive module entered the build graph"
  - "Package-level function Open(path string) (*NonceStore, error) in internal/corpus, mirroring the file's role as a standalone durable store constructor (no collision with existing corpus symbols)"
  - "The replay branch inside SeenThenAdd returns before any Put/Delete on the bucket — mutation-free replay path, satisfying the plan's prohibition against a replayed nonce triggering a write"

patterns-established:
  - "Durable KV-backed replay defense: bbolt Update transaction as the atomicity boundary for check-prune-add, replacing a mutex-guarded in-memory map for state that must survive a restart"

requirements-completed: [PUSH-05]

# Metrics
duration: 15min
completed: 2026-07-07
status: complete
---

# Phase 35 Plan 01: Durable bbolt Nonce Store Summary

**Pinned go.etcd.io/bbolt v1.5.0 and implemented a durable, restart-surviving NonceStore (Open/SeenThenAdd/Close) that supersedes the aggregator's in-memory-only seenNonceSet, closing the storage half of PUSH-05's replay defense.**

## Performance

- **Duration:** ~15 min
- **Completed:** 2026-07-07
- **Tasks:** 3
- **Files modified:** 4 (2 created, 2 modified)

## Accomplishments

- Added and pinned `go.etcd.io/bbolt v1.5.0` as a direct dependency; confirmed via `go list -deps` that none of bbolt's own tool-deps (cobra/testify/gofail) entered the actual build graph
- Implemented `internal/corpus/nonce_store.go`: a `NonceStore` wrapping `*bbolt.DB` with `Open` (bounded 2s Timeout + 0600 perms + owner-only hardening) and `SeenThenAdd` (single atomic `db.Update` transaction: check → mutation-free replay return, or prune-stale-then-add)
- Proved SC-1's durability property with `TestNonceStoreSurvivesRestart`: a nonce recorded before `Close()` is still rejected as a replay after reopening the same file path
- Proved fail-fast lock contention with `TestNonceStoreOpenContentionFailsFast`: a second `Open()` on a path already held by a live handle returns within the bounded Timeout budget rather than hanging

## Task Commits

Each task was committed atomically:

1. **Task 1: Add and pin the go.etcd.io/bbolt dependency** - `2ab84bd` (chore)
2. **Task 2: Implement the durable bbolt NonceStore** - `062ec8c` (feat)
3. **Task 3: Restart-survival and fail-closed tests** - `1d59075` (test)

**Plan metadata:** (this commit, docs: complete plan)

## Files Created/Modified

- `internal/corpus/nonce_store.go` - `NonceStore` (Open/SeenThenAdd/Close), atomic bbolt-backed check-prune-add replay defense
- `internal/corpus/nonce_store_test.go` - restart-survival, in-process replay, prune, and open-contention tests
- `go.mod` - new direct `go.etcd.io/bbolt v1.5.0` require; `golang.org/x/sys` bumped v0.44.0→v0.45.0
- `go.sum` - bbolt module + go.mod hashes committed

## Decisions Made

- Confirmed the `go mod tidy` diff matched RESEARCH.md's prediction exactly (one new direct require + one transitive `golang.org/x/sys` bump), plus a `github.com/spf13/pflag` v1.0.9→v1.0.10 transitive version resolution bump (not a new module) — no unexpected additions, no legitimacy checkpoint needed since bbolt was already VERIFIED in 35-RESEARCH.md against the authoritative Go module proxy.
- `NonceStore.Open` deliberately fails closed on hardening failure too: if `platform.SetOwnerOnly` errors after a successful `bbolt.Open`, the DB handle is closed and the error propagated rather than returning a store with weaker-than-intended file permissions.

## Deviations from Plan

None - plan executed exactly as written.

## Issues Encountered

None specific to this plan's changes. One pre-existing, already-documented flaky test (`TestBenchmarkRunCheckGate` in `internal/check`, a p99 latency gate previously flagged in STATE.md as "load-flaky... confirmed passing isolated") failed only under full parallel `go test ./...` load and passed cleanly when run in isolation (`go test ./internal/check/ -run TestBenchmarkRunCheckGate` → PASS) and on a subsequent full clean re-run of `go test ./...` (all packages green). `internal/check` does not import `internal/corpus/nonce_store.go` (nothing in the codebase calls `NonceStore` yet — that wiring is future work for plan 35-0x's `ReceiveAndActuate`), so this is unrelated to this plan's changes and out of scope per the deviation-rules scope boundary.

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness

- `internal/corpus.NonceStore` is ready to be wired into the receive-side actuator (`ReceiveAndActuate`, planned for a later 35-0x plan) as the durable replay-check step in the verify pipeline (`cmd/beekeeper/main.go`'s `onEvent` stub, T-34-16).
- `internal/corpus` still imports `internal/policy` (pre-existing, from `adjudicator.go`/`emitter.go` prior to this phase) but gained no new import of `internal/aggregate` or `internal/policy` from this plan's new file — `go list -deps ./internal/corpus/` confirms zero `internal/aggregate` dependency.
- Verification commands all green: `go mod verify`, `go build -mod=readonly ./...`, `go test ./internal/corpus/ -run 'TestNonceStore' -count=1`, `go vet ./internal/corpus/`, `CGO_ENABLED=0 go build ./...`.

## Self-Check: PASSED

- FOUND: internal/corpus/nonce_store.go
- FOUND: internal/corpus/nonce_store_test.go
- FOUND: 2ab84bd (go log --oneline --all)
- FOUND: 062ec8c (go log --oneline --all)
- FOUND: 1d59075 (go log --oneline --all)

---
*Phase: 35-receive-side-actuator-durable-replay-verify-source-count-re-*
*Completed: 2026-07-07*
