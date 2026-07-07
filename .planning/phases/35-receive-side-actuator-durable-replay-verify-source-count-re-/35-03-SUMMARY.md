---
phase: 35-receive-side-actuator-durable-replay-verify-source-count-re-
plan: 03
subsystem: policy
tags: [corroboration, source-count, confidence-tier, purity, ACT-05]

# Dependency graph
requires:
  - phase: 33-push-client-aggregator-ingestion-corroboration
    provides: "CorroborateOutcome + CorroborationThresholds (the count>=BlockAt tier rule this plan extracts)"
provides:
  - "policy.ConfidenceTierFromCount: single pure source of truth for the count>=BlockAt tier rule, reusable by the receive-side actuator"
  - "Boundary + delegation-parity tests proving the receiver re-derives the tier independently (ACT-05 pure half)"
affects: [35-07 ReceiveAndActuate (calls ConfidenceTierFromCount on env.SourceCount), 36-end-to-end-two-machine-containment-proof]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Pure-function extraction: hoist an inline decision rule into an exported pure function so two callers (CorroborateOutcome + the fleet-push actuator) share one canonical threshold, keeping internal/policy free of I/O and new imports"

key-files:
  created: []
  modified:
    - internal/policy/corroboration.go
    - internal/policy/corroboration_test.go

key-decisions:
  - "ConfidenceTierFromCount(count int, t CorroborationThresholds) string returns \"enforce\" when count >= t.BlockAt and \"watch\" otherwise; CorroborateOutcome delegates to it with no residual inline if-block"
  - "Zero new imports added — internal/policy stays fmt+sort only; go list -deps confirms no bbolt / internal/corpus / internal/aggregate leaked into the policy build graph (hard CLAUDE.md purity constraint)"
  - "The aggregator-asserted confidence_tier is authenticated but NOT authoritative — the receiver (plan 35-07) recomputes the tier from env.SourceCount via this function (T-35-31 mitigation)"

patterns-established:
  - "Threshold single-source-of-truth: the count>=BlockAt magic lives only in ConfidenceTierFromCount + DefaultCorroborationThresholds, never re-hardcoded at a call site"

requirements-completed: [ACT-05]

# Metrics
duration: recovered
completed: 2026-07-07
status: complete
---

# Phase 35 Plan 03: Pure ConfidenceTierFromCount Extraction Summary

**Extracted the `count >= BlockAt ? "enforce" : "watch"` rule out of `CorroborateOutcome` into an exported pure `policy.ConfidenceTierFromCount`, giving the Phase 35 receiver one canonical way to re-derive the enforcement tier from `env.SourceCount` — never trusting the aggregator's asserted `confidence_tier` (the pure half of ACT-05).**

## Performance

- **Duration:** recovered close-out (executor process died mid-plan after committing Task 1; orchestrator finished Task 2 commit + tracking)
- **Completed:** 2026-07-07
- **Tasks:** 2

## Accomplishments

- Added exported `func ConfidenceTierFromCount(count int, t CorroborationThresholds) string` returning `"enforce"` when `count >= t.BlockAt`, else `"watch"`; refactored `CorroborateOutcome` to delegate (no residual inline tier if-block)
- Zero new imports — `internal/policy` remains `fmt`+`sort`; `go list -deps ./internal/policy/` shows no `go.etcd.io/bbolt`, `internal/corpus`, or `internal/aggregate` (purity preserved)
- `TestConfidenceTierFromCount` asserts the watch/enforce boundary at count 0/1 (watch) and 2 (enforce) with defaults, plus a custom `BlockAt=5` case proving the boundary follows `t.BlockAt` (4→watch, 5→enforce)
- A delegation-parity test asserts `CorroborateOutcome(...).ConfidenceTier == ConfidenceTierFromCount(SourceCount, thresholds)` for the same count, proving the refactor did not change behavior

## Task Commits

1. **Task 1: Extract ConfidenceTierFromCount and delegate from CorroborateOutcome** - `98dc624` (feat)
2. **Task 2: Boundary tests + purity guard** - recovered commit (test), see below

## Files Modified

- `internal/policy/corroboration.go` - added pure `ConfidenceTierFromCount`; `CorroborateOutcome` delegates
- `internal/policy/corroboration_test.go` - `TestConfidenceTierFromCount` boundary tests + delegation-parity regression test

## Deviations from Plan

- **Recovery close-out:** the executor subagent committed Task 1 (`98dc624`) but its Claude Code process exited before committing Task 2's tests or writing this SUMMARY. The orchestrator verified the code (build/vet/policy tests green, purity intact), then committed the already-written test file and completed tracking. No code was re-generated — the surviving work was validated and closed out, matching the safe-resume "close out manually" recovery path.

## Issues Encountered

None with this plan's code. Policy package: `go vet ./internal/policy/...` clean, `go test ./internal/policy/... -run 'Corroborat|ConfidenceTier' -count=1` PASS.

## Next Phase Readiness

- `policy.ConfidenceTierFromCount` is ready for plan 35-07's `ReceiveAndActuate` to call on `env.SourceCount`, completing ACT-05's "never trust the asserted confidence_tier" contract.

## Self-Check: PASSED

- FOUND: internal/policy/corroboration.go:func ConfidenceTierFromCount
- FOUND: internal/policy/corroboration_test.go:TestConfidenceTierFromCount
- FOUND: 98dc624 (git log — Task 1 extraction)

---
*Phase: 35-receive-side-actuator-durable-replay-verify-source-count-re-*
*Completed: 2026-07-07 (recovered)*
