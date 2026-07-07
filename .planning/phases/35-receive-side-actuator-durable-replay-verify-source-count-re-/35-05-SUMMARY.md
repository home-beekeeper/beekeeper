---
phase: 35-receive-side-actuator-durable-replay-verify-source-count-re
plan: 05
subsystem: infra
tags: [go, pollen, bumblebee, corroboration, scan, watch]

# Dependency graph
requires:
  - phase: 35-receive-side-actuator-durable-replay-verify-source-count-re (35-02, 35-03)
    provides: parsed/verified receive-side envelope + ConfidenceTierFromCount, which the actuator (35-06/35-07) will use to derive the scan target for this scoped filter
provides:
  - "TargetEcosystem/TargetPackage/TargetVersion optional filter on watch.CrossRefConfig"
  - "Post-filter skip-non-matching guard in CrossReference's pkgRecords evaluation loop"
  - "TestCrossReferenceScoped proving scoped vs. unscoped behavior with no regression"
affects: [35-06, 35-07, receive-side-actuator]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Scoped scan = post-filter over an already-collected full-inventory pollen stream, never a new scanner subprocess mode (no --package flag exists upstream)"
    - "Case-insensitive ecosystem/package match (strings.EqualFold) consistent with internal/watch/firstresponder.go and handler.go's existing strings.ToLower comparisons"

key-files:
  created:
    - internal/watch/crossref_scoped_test.go
  modified:
    - internal/watch/crossref.go

key-decisions:
  - "Target match is case-insensitive on ecosystem and package name (EqualFold), exact-string on version when TargetVersion is set — mirrors existing normalized-comparison conventions in internal/watch"
  - "Filter guard placed immediately before the policy.Evaluate call inside the existing pkgRecords loop, after full inventory collection — no change to crossRefPollenFn or the pollen/bumblebee CLI invocation"
  - "crossref.go left un-overlay-wired (NewMultiIndex(bbIdx, nil, nil) unchanged) per 35-PATTERNS.md's explicit ACT-06 exclusion, owned by plan 35-06"

requirements-completed: [ACT-01]

# Metrics
duration: 12min
completed: 2026-07-07
status: complete
---

# Phase 35 Plan 05: ACT-01 Scoped Scan Filter Summary

**Optional TargetEcosystem/TargetPackage/TargetVersion filter added to `watch.CrossRefConfig`, implemented as a post-filter over the existing full-inventory pollen evaluation loop — no new scanner subprocess mode, no regression to unscoped callers.**

## Performance

- **Duration:** 12 min
- **Started:** 2026-07-07T14:05:00Z
- **Completed:** 2026-07-07T14:17:57Z
- **Tasks:** 2 completed
- **Files modified:** 2 (1 modified, 1 created)

## Accomplishments
- `CrossRefConfig` gained three optional fields (`TargetEcosystem`, `TargetPackage`, `TargetVersion`) that scope `CrossReference`'s per-record evaluation to a single named package/version
- The evaluation loop now skips any `pkgRecords` entry that doesn't match a non-empty target filter, immediately before the existing `policy.Evaluate` call — the full inventory is still collected first exactly as before (no `--package` flag, no new scanner invocation)
- `TestCrossReferenceScoped` proves: (1) a scoped run over a synthetic multi-ecosystem, multi-package inventory returns only the targeted package's hit, (2) matching is case-insensitive on ecosystem/package, (3) a mismatched `TargetVersion` correctly excludes the record, and (4) an unscoped run (empty target fields) over the identical inventory returns the full hit set unchanged

## Task Commits

Each task was committed atomically:

1. **Task 1: Add the target filter to CrossRefConfig and the evaluation loop** - `c1cc113` (feat)
2. **Task 2: Scoped-vs-unscoped tests over an injected inventory** - `b97cae9` (test)

**Plan metadata:** (this commit, docs: complete plan)

## Files Created/Modified
- `internal/watch/crossref.go` - Added `TargetEcosystem`/`TargetPackage`/`TargetVersion` fields to `CrossRefConfig` and a skip-non-matching guard in the `pkgRecords` evaluation loop (case-insensitive ecosystem/package match, exact version match)
- `internal/watch/crossref_scoped_test.go` - `TestCrossReferenceScoped` with four subtests: scoped hit, case-insensitive scoped hit, version-mismatch exclusion, and unscoped full-inventory regression check

## Decisions Made
- Match semantics: case-insensitive `strings.EqualFold` on ecosystem and package name (matching the existing `strings.ToLower` convention in `firstresponder.go`/`handler.go`), exact string match on version. This keeps the filter forgiving of ecosystem/package casing drift between the signed push envelope and the pollen record's `normalized_name`/`ecosystem` fields, while treating version as a precise identifier.
- Filter is entirely internal to the evaluation loop — `crossRefPollenFn` and the external `pollen`/`bumblebee` binary invocation are untouched, per 35-RESEARCH.md Pitfall 5 and the plan's explicit prohibition on a `--package` flag.

## Deviations from Plan

None - plan executed exactly as written.

## Issues Encountered
None.

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness
- The scan half of ACT-01 is complete and tested. Plan 35-06/35-07 (the receive-side actuator orchestration, `ReceiveAndActuate`) can now call `CrossReference` with a populated `CrossRefConfig.TargetEcosystem/TargetPackage/TargetVersion` derived from a verified push envelope to run the scoped scan step of the pipeline.
- `internal/watch/crossref.go` remains plain `NewMultiIndex(bbIdx, nil, nil)` (not overlay-wired) — this exclusion is intentional and owned by plan 35-06; verified via `grep -n "NewMultiIndex(" internal/watch/crossref.go`.
- No blockers.

---
*Phase: 35-receive-side-actuator-durable-replay-verify-source-count-re-*
*Completed: 2026-07-07*

## Self-Check: PASSED

- FOUND: internal/watch/crossref.go
- FOUND: internal/watch/crossref_scoped_test.go
- FOUND: c1cc113 (Task 1 commit)
- FOUND: b97cae9 (Task 2 commit)
