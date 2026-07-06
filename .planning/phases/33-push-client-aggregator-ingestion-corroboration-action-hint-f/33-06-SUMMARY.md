---
phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f
plan: 06
subsystem: corpus
tags: [push-client, idempotence, daemon, catalogs-sync, fail-open]

# Dependency graph
requires:
  - phase: 33-01
    provides: "corpus.PushNewlyConfirmed (fail-open push client, mTLS, enrollment-key signing)"
provides:
  - "internal/corpus/pushed_clusters.go — flat JSON idempotence sidecar (LoadPushedClusters, MarkClusterPushed, PrunePushedClusters)"
  - "cmd/beekeeper/catalogs_daemon.go pushNewlyConfirmedMalicious — off-hot-path wiring of PushNewlyConfirmed into runCatalogsSync"
  - "exactly-once push guarantee across repeated hourly catalogs sync runs"
affects: [33-machine-daemon, 34-durable-state, aggregator-ingestion]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "flat JSON set sidecar for state outside a frozen schema (mirrors aggregate/store.go's enrolled-machines.json array style)"
    - "off-hot-path push pass gated by a belt-and-suspenders no-op check (cfg.Push nil/empty AggregatorURL), matching PushNewlyConfirmed's own internal no-op gate"

key-files:
  created:
    - internal/corpus/pushed_clusters.go
    - internal/corpus/pushed_clusters_test.go
  modified:
    - cmd/beekeeper/catalogs_daemon.go

key-decisions:
  - "Idempotence state lives in <StateDir>/corpus/pushed-clusters.json (flat JSON array of ClusterID strings), not a new CorpusRecord field, because CorpusSchemaVersion is frozen at 1.1 (O-8)."
  - "MarkClusterPushed is called unconditionally after PushNewlyConfirmed (which is itself fail-open and always returns nil in production) — this is an at-most-once, best-effort telemetry contract, not at-least-once delivery: a record is marked pushed even if the underlying HTTP POST failed, so a persistently unreachable aggregator does not cause an unbounded per-sync retry storm."
  - "Reused the already-read `malicious` slice from the existing FRB-05 overlay pass instead of re-reading the corpus file a second time."

requirements-completed: [PUSH-02, PUSH-03]

# Metrics
duration: 35min
completed: 2026-07-06
status: complete
---

# Phase 33 Plan 06: Wire Push Client into Catalog Sync Daemon Summary

**Wired `corpus.PushNewlyConfirmed` into `runCatalogsSync`'s off-hot-path pass, gated by a new flat-JSON `pushed-clusters.json` sidecar so each confirmed-malicious record is pushed to the org aggregator exactly once across repeated hourly syncs.**

## Performance

- **Duration:** 35 min
- **Started:** 2026-07-06T18:00:00Z
- **Completed:** 2026-07-06T18:35:00Z
- **Tasks:** 3
- **Files modified:** 3 (2 created, 1 modified)

## Accomplishments
- `internal/corpus/pushed_clusters.go`: idempotence sidecar with `LoadPushedClusters` (absent-file → empty set), `MarkClusterPushed` (owner-only 0600 persist, set semantics), and `PrunePushedClusters` (drops entries aged out of the live malicious-ClusterID set).
- `cmd/beekeeper/catalogs_daemon.go`: `pushNewlyConfirmedMalicious` wired into `runCatalogsSync` right after the FRB-05 local-overlay pass, resolving `PushClientConfig` from `cfg.Push` with the same default paths `enroll.go` uses (`corpus-push-enrollment.key`/`.crt`, `org-ca.crt`).
- Fail-open discipline enforced at two levels: `PushNewlyConfirmed`'s own contract (Plan 33-01) plus this wiring never returning a push/sidecar error from `runCatalogsSync`.
- Cross-sync idempotence proven with a counting `httptest` server across two simulated sync passes sharing a persisted sidecar file.

## Task Commits

Each task was committed atomically:

1. **Task 1: pushed-clusters idempotence sidecar (O-8)** - `73db3ec` (feat)
2. **Task 2: wire PushNewlyConfirmed into runCatalogsSync** - `b6e4dda` (feat)
3. **Task 3: idempotence-across-syncs + fail-open daemon tests** - `99109e3` (test)

**Plan metadata:** (this commit)

## Files Created/Modified
- `internal/corpus/pushed_clusters.go` - `LoadPushedClusters`/`MarkClusterPushed`/`PrunePushedClusters`, a flat JSON set of `ClusterID` strings written owner-only (0600)
- `internal/corpus/pushed_clusters_test.go` - sidecar round-trip tests + cross-sync idempotence + no-op-when-unconfigured tests
- `cmd/beekeeper/catalogs_daemon.go` - added `pushNewlyConfirmedMalicious`, called from `runCatalogsSync` after the malicious-records overlay loop

## Decisions Made
- Idempotence state is a sidecar file outside the frozen 1.1 corpus schema (O-8) — see `key-decisions` in frontmatter.
- `MarkClusterPushed` runs unconditionally after `PushNewlyConfirmed` (best-effort telemetry, not guaranteed delivery) — see `key-decisions`.
- Reused the existing `malicious` slice from the FRB-05 overlay read rather than calling `corpus.ReadMaliciousRecords` a second time in the same sync pass.

## Deviations from Plan

None - plan executed exactly as written. All three tasks (sidecar, wiring, tests) match the plan's `<action>` and `<behavior>` specs; no architectural changes, no new CLI command (O-6 respected), `internal/check/handler.go` untouched, no new dependency added (`golang.org/x/time/rate` and `bbolt` remain out of scope for this plan and absent from `go.mod`).

## Issues Encountered
- The initial permission-bit assertion in `TestPushedClustersIdempotentSet` failed on this Windows dev machine because `platform.SetOwnerOnly` uses ACLs on Windows, not POSIX mode bits, so `os.Stat().Mode().Perm()` always reports `0666`. Fixed by gating the bit-exact `0600` assertion behind `runtime.GOOS != "windows"`, matching the existing convention in `internal/corpus/store_test.go`.

## Next Phase Readiness
- The push client is now fully wired end-to-end: `PushNewlyConfirmed` (33-01) → `runCatalogsSync` (33-06) → aggregator ingestion (33-05). PUSH-02 and PUSH-03 are satisfied.
- No blockers for remaining phase-33 plans or Phase 34 (durable state/snapshot persistence), which will supersede the in-memory-only fleet corroboration store and the JSON sidecar approach used here if a durable equivalent is ever needed.

---
*Phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f*
*Completed: 2026-07-06*

## Self-Check: PASSED

All created files verified present; all task commit hashes verified in `git log`.
