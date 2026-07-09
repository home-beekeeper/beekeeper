---
phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast
plan: 01
subsystem: infra
tags: [config, corpus, aggregator, mtls, sse, fleet-push, tdd]

# Dependency graph
requires:
  - phase: 34-aggregator-fan-out-outbound-sse-and-signed-state-snapshot
    provides: corpus.FetchAndPinOrgKey (previously uncalled) and the PushClientConfig.OrgSigningPublicKeyPath field
  - phase: 35-receive-side-actuator-durable-replay-verify
    provides: ReceiveAndActuate's fail-closed VerifyEnvelopeSignature step that requires a pinned org key
provides:
  - "mergePushConfig preserves PushConfig.OrgSigningPublicKeyPath through a layered (system+user) config merge"
  - "fetchAndPinOrgKeyFn seam wired into maybeStartSSESubscribe, pinning the org key once per daemon start (fail-soft)"
  - "Two regression tests locking both fixes as the FRB-05 missing-merge precedent class"
affects: [36-02, 36-03, 36-04, 36-05, 36-06]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "src-wins-if-nonzero field clause idiom (mergePushConfig sibling fields)"
    - "package-level seam var (fetchAndPinOrgKeyFn mirrors sseSubscribeFn) for cmd-level test stubbing"
    - "fail-soft-but-fail-closed-on-verify: log-and-continue on setup error, rely on the downstream verify step to reject unverifiable state"

key-files:
  created: []
  modified:
    - internal/config/layered.go
    - internal/config/config_test.go
    - cmd/beekeeper/main.go
    - cmd/beekeeper/main_test.go

key-decisions:
  - "Wired FetchAndPinOrgKey in maybeStartSSESubscribe (not corpus.Enroll) per RESEARCH's recommendation — the function's existing doc comment already anticipated this exact wiring point as a sibling of the nonce-store open"
  - "Placed the fetchAndPinOrgKeyFn call immediately after pushCfg is fully resolved and before the nonce-store open / pinned-key read, so the just-pinned key file is available for the subsequent read"
  - "Used System+User layers (not User+Project) for the layered-merge regression test, since Push is a TRUSTED-ONLY block (T-32-10) and the project layer's mergeUntrusted path fully ignores Push"

patterns-established:
  - "Any future PushConfig field must add both a JSON round-trip test AND a mergePushConfig regression test — the FRB-05/T-36-CFG bug class (field present in the struct/JSON but silently dropped by a merge function) recurs across phases"

requirements-completed: [SDEF-04]

# Metrics
duration: 45min
completed: 2026-07-08
status: complete
---

# Phase 36 Plan 01: Prerequisite Wiring Fixes Summary

**Fixed two silent-drop bugs blocking SDEF-04's E2E containment loop: `mergePushConfig` now preserves `OrgSigningPublicKeyPath` through a layered config merge, and `corpus.FetchAndPinOrgKey` gained its first production caller via a new `fetchAndPinOrgKeyFn` seam in `maybeStartSSESubscribe`.**

## Performance

- **Duration:** 45 min
- **Started:** 2026-07-08T05:38:00Z (approx.)
- **Completed:** 2026-07-08T06:23:09Z
- **Tasks:** 2 completed (each as a TDD RED→GREEN pair)
- **Files modified:** 4

## Accomplishments
- `mergePushConfig` (internal/config/layered.go) now copies `OrgSigningPublicKeyPath` when the source layer sets it non-empty — closing the same bug class as the v1.4.0 FRB-05 missing-merge, and locked by a new three-subtest regression test that exercises the direct function call, src-wins override, and a real two-trusted-layer `LoadLayered` merge.
- `corpus.FetchAndPinOrgKey` — previously dead code with zero production callers — is now wired into `maybeStartSSESubscribe` (cmd/beekeeper/main.go) via a new `fetchAndPinOrgKeyFn` package-level seam, called once per daemon start with the fully-resolved `pushCfg`, before the SSE subscribe goroutine launches. A fetch error is fail-soft (logged to stderr, subscribe still proceeds); `ReceiveAndActuate`'s own fail-closed verify step still rejects envelopes when the key is absent.
- Both fixes are the two "mandatory, not optional" prerequisites named in 36-CONTEXT.md for the SDEF-04 two-machine E2E containment proof to actuate anything.

## Task Commits

Each task was executed as a TDD RED→GREEN pair, committed atomically:

1. **Task 1: Preserve OrgSigningPublicKeyPath through mergePushConfig**
   - `d7dc538` (test) — `TestMergePushConfigPreservesOrgSigningPublicKeyPath` (RED — confirmed failing on the "src-wins override" and "two trusted-layer LoadLayered merge" subtests before the fix)
   - `36ba0ba` (feat) — added the `if src.OrgSigningPublicKeyPath != "" { dst.OrgSigningPublicKeyPath = src.OrgSigningPublicKeyPath }` clause immediately after the `OrgCACertPath` clause (GREEN)
2. **Task 2: Wire FetchAndPinOrgKey into maybeStartSSESubscribe (fail-soft)**
   - `ac5fa8d` (test) — `TestMaybeStartSSESubscribePinsOrgKey` (RED — confirmed failing to compile, `fetchAndPinOrgKeyFn` undefined, before the fix)
   - `0a4f720` (feat) — added the `fetchAndPinOrgKeyFn` seam var and wired the call into `maybeStartSSESubscribe`, plus an updated doc comment (GREEN)

_No separate plan-metadata commit was created for this SUMMARY per the sequential-executor instructions in this run; the orchestrator handles STATE.md/ROADMAP.md updates post-wave._

## Files Created/Modified
- `internal/config/layered.go` — `mergePushConfig` gains the `OrgSigningPublicKeyPath` field clause (1 line + guard)
- `internal/config/config_test.go` — new `TestMergePushConfigPreservesOrgSigningPublicKeyPath` (3 subtests: direct call, src-wins override, two-trusted-layer `LoadLayered` round-trip)
- `cmd/beekeeper/main.go` — new `fetchAndPinOrgKeyFn` seam var; new call site inside `maybeStartSSESubscribe`; updated function doc comment to describe the new one-time org-key pin alongside the existing nonce-store open
- `cmd/beekeeper/main_test.go` — new `TestMaybeStartSSESubscribePinsOrgKey` (3 subtests: seam-ordering + resolved-cfg assertion, fail-soft-on-error, nil-Push no-op)

## Decisions Made
- **Wiring point (Claude's discretion per CONTEXT.md):** chose `maybeStartSSESubscribe` over `corpus.Enroll`, per RESEARCH's recommendation — the function's pre-existing doc comment already documented this exact "fail-soft-but-fail-closed-on-verify" philosophy as the intended home for org-key pinning, and re-fetching on every daemon start is self-healing if the first enroll-time state was stale or the key rotated.
- **Test layer choice for the merge regression test:** the plan's `<action>` didn't specify which two layers to use; discovered during implementation that `Push` is fully ignored by `mergeUntrusted` (the project/env layer never touches it — see `TestPushConfigUntrustedLayerIgnored`), so a User+Project pairing would not actually exercise the merge path. Used System+User (both go through the trusted `merge()` function) instead, matching the precedent in `TestTMD01_UserFailModeRelaxationHonored`.
- **Call-site placement:** placed `fetchAndPinOrgKeyFn(ctx, pushCfg)` immediately after `pushCfg` is fully resolved and before the nonce-store open block, so the just-pinned key file is available by the time the existing `os.ReadFile(pushCfg.OrgSigningPublicKeyPath)` read runs a few lines later.

## Deviations from Plan

None - plan executed exactly as written. Both tasks followed the plan's specified `<action>` and `<behavior>` sections precisely; the two implementation notes above (test-layer choice, call-site placement) were within the plan's explicit discretion/ambiguity, not corrections to the plan.

## Issues Encountered
- Initial draft of the merge regression test's third subtest used `ProjectPath` as the upper trusted layer, which does not compile-fail but silently doesn't exercise the fix (mergeUntrusted ignores Push entirely). Caught before committing RED by reading `mergeUntrusted`'s actual body and the existing `TestPushConfigUntrustedLayerIgnored` precedent test; corrected to use `SystemPath`+`UserPath` (both trusted layers) before the RED commit, so no wasted commit occurred.

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness
- Both mandatory SDEF-04 prerequisites now land: a layered config merge preserves the pinned org-signing public key path, and the receiving daemon actually pins the org key at subscribe time. Plan 36-02 (or whichever plan builds the two-machine E2E harness) can now rely on `ReceiveAndActuate` having a real key to verify against once a machine enrolls and the aggregator fans out.
- `go build ./...` and `go vet ./...` are clean repo-wide; `go test ./internal/config/... ./cmd/beekeeper/... ./internal/corpus/...` all green.
- No blockers identified for downstream 36-0x plans (S1/S2 security fixes, the E2E harness itself, THREAT-MODEL rewrite, blast-radius audit).

---
*Phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast*
*Completed: 2026-07-08*

## Self-Check: PASSED

All claimed commit hashes (`d7dc538`, `36ba0ba`, `ac5fa8d`, `0a4f720`) and modified/created file paths (`internal/config/layered.go`, `internal/config/config_test.go`, `cmd/beekeeper/main.go`, `cmd/beekeeper/main_test.go`, this SUMMARY.md) verified present in git log and on disk.
