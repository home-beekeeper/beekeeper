---
phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast-
plan: 03
subsystem: aggregate
tags: [dos, rate-limit, ordering, de-flake, x-time-rate, ci-stability]

# Dependency graph
requires:
  - phase: 33-05 (aggregator ingest pipeline, machineRateLimiter, seenNonces)
    provides: "internal/aggregate handlePush pipeline, rate.Limiter-backed machineRateLimiter"
provides:
  - "machineRateLimiter.AllowAt(machineID, now) — deterministic, wall-clock-free rate-limit seam using rate.Limiter.AllowN"
  - "Reordered handlePush pipeline: rateLimiter.Allow(cn) runs immediately after CN derivation, before enrolled/revoked check, signature verify, freshness, and nonce insert"
  - "TestHandlePushRateLimitPrecedesVerify — deterministic 429-before-401 ordering proof via a pre-exhausted future-pinned bucket"
  - "De-flaked TestHandlePushRateLimit429 (burst+40 tight loop) and TestWatchFirstRunEmptyState (2s -> 15s timeout)"
affects: [36-04, 36-05, 36-06, docs/THREAT-MODEL.md-S15]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Deterministic clock seam via an existing library's time-parameterized method (rate.Limiter.AllowN), not a new fake-clock dependency"
    - "Pinning a rate.Limiter's internal 'last' to a future instant to deterministically freeze a bucket at zero regardless of real wall-clock progress during the test (rate.Limiter.advance's t.Before(last) clamp)"

key-files:
  created: []
  modified:
    - internal/aggregate/ratelimit.go
    - internal/aggregate/ratelimit_test.go
    - internal/aggregate/push_handler.go
    - internal/aggregate/push_handler_test.go
    - internal/catalog/watch_test.go

key-decisions:
  - "AllowAt mirrors Allow exactly (same lazy-create/lookup path, same per-CN map) except the final call is l.AllowN(now, 1) instead of l.Allow() — production handlePush continues calling Allow (wall clock) unchanged; AllowAt is test-only per D-06."
  - "Rate limit moved to right after cn := leaf.Subject.CommonName, i.e. BEFORE the enrolled/revoked check too (not just before verify/nonce-insert) — matches 36-RESEARCH.md's exact recommended new order and CONTEXT.md's accepted tradeoff (a revoked-but-cert-holding machine consumes a rate-limit token before being told it's revoked; bounded because the limiter's key space is already bounded to the enrolled-machine set, T-33-12)."
  - "TestHandlePushRateLimitPrecedesVerify proves ordering deterministically by pre-draining the bucket via AllowAt pinned to a far-future instant (now + 24h) rather than by racing real time -- rate.Limiter.advance clamps its internal 'last' to min(last, t), so a subsequent real-clock Allow(cn) call always observes zero elapsed/zero refill until real time actually reaches that future instant."
  - "TestHandlePushRateLimit429 stays a looser HTTP-level integration check (burst+40 requests in a tight loop) rather than being rewritten to use AllowAt directly -- the strict, wall-clock-free burst-boundary proof lives in TestMachineRateLimiterAllowAtDeterministic; this avoids injecting a test-only clock override into the full handler stack, per 36-RESEARCH.md Pitfall 4's guidance that the two are complementary, not either/or."
  - "TestWatchFirstRunEmptyState timeout widened 2s -> 15s (RESEARCH option 1, minimal fix) rather than adding an injectable tick-trigger channel to WatchConfig (RESEARCH option 2, judged disproportionate scope for this plan and untouched by the rest of this phase's diff)."

requirements-completed: [SDEF-04, SDEF-06]

# Metrics
duration: 25min
completed: 2026-07-08
status: complete
---

# Phase 36 Plan 03: S2 Rate-Limiter Ordering DoS Fix + De-flake Summary

**Moved the per-machine rate limit to fire immediately after mTLS CN derivation (before verify/nonce-insert), closing the CPU/memory amplification DoS window, and de-flaked the two audit-named wall-clock-coupled tests via a deterministic `AllowAt` seam and a widened watch timeout.**

## Performance

- **Duration:** ~25 min
- **Completed:** 2026-07-08
- **Tasks:** 3 (all `type="auto"`, tasks 1-2 `tdd="true"`)
- **Files modified:** 5 (0 created, 5 modified)

## Accomplishments

- Closed S2 (T-36-S2, DoS): `handlePush` now applies `rateLimiter.Allow(cn)` immediately after `cn := leaf.Subject.CommonName` is derived from the mTLS-verified client cert — before the enrolled/revoked check, `VerifyEnvelopeSignature`, `envelopeFresh`, and the `seenNonces` replay insert. A machine flooding validly-signed, unique-nonce envelopes is now throttled before it pays the Ed25519-verify CPU cost or grows the in-memory `seenNonces` map. Per-CN key space and the locked burst/rps constants (1 rps, burst 5) are unchanged.
- Added `machineRateLimiter.AllowAt(machineID, now time.Time) bool` — the deterministic, wall-clock-free sibling of `Allow`, built entirely on the already-exported (and already-pinned) `golang.org/x/time/rate.Limiter.AllowN`. Zero new dependencies. Production code continues to call `Allow`; `AllowAt` is test-only.
- Proved the S2 ordering deterministically with `TestHandlePushRateLimitPrecedesVerify`: pre-drains the target CN's bucket via `AllowAt` pinned to a far-future instant (so `rate.Limiter.advance`'s `t.Before(last)` clamp keeps the bucket deterministically exhausted at real-clock time regardless of test-machine speed), then sends a request with an intentionally invalid signature and asserts 429 (not 401) with zero `seenNonces` growth.
- De-flaked both audit-named tests (D-06): `TestHandlePushRateLimit429` now floods `defaultPushBurst+40` requests in a tight loop (avoiding a single 429 would require ~40s of elapsed wall time between requests over a live localhost mTLS connection — not plausible even under heavy CI contention); `TestWatchFirstRunEmptyState`'s first-`onDelta` timeout widened from 2s to 15s (test-only, production ticker untouched).
- Added the strict, wall-clock-free unit-level de-flake proof: `TestMachineRateLimiterAllowAtDeterministic` (exact burst-boundary from explicit `time.Time` values), `TestMachineRateLimiterPerCNIsolation` (AllowAt shares the per-CN isolation contract), and `TestMachineRateLimiterAllowAndAllowAtShareBucket` (Allow and AllowAt operate on one shared bucket per CN).

## Task Commits

Each task was committed atomically:

1. **Task 1: AllowAt deterministic rate-limit seam + unit test** — `c2bf4f8` (feat)
2. **Task 2: Reorder handlePush rate-limit before verify + ordering proof** — `133d4db` (fix)
3. **Task 3: De-flake TestHandlePushRateLimit429 + widen TestWatchFirstRunEmptyState** — `a416e0b` (test)

_All three tasks were `tdd="true"`-eligible (1-2) / plain `auto` (3) per the plan; each was executed as a single behavior-plus-test commit rather than separate RED/GREEN commits, since the plan's `<behavior>` and `<action>` blocks specified the implementation and its test together as one atomic change per task, and no test failed unexpectedly at any point requiring a separate RED capture._

## Files Created/Modified

- `internal/aggregate/ratelimit.go` — Added `AllowAt(machineID string, now time.Time) bool`, mirroring `Allow` exactly except the final call is `l.AllowN(now, 1)`; added the `time` import
- `internal/aggregate/ratelimit_test.go` — Added `TestMachineRateLimiterAllowAtDeterministic`, `TestMachineRateLimiterPerCNIsolation`, `TestMachineRateLimiterAllowAndAllowAtShareBucket`
- `internal/aggregate/push_handler.go` — Moved the `rateLimiter.Allow(cn)` block to immediately after `cn := leaf.Subject.CommonName`; updated the top-of-function pipeline-order doc comment (rate-limit is now step 2, right after CN derivation; enrolled/revoked moved to step 3)
- `internal/aggregate/push_handler_test.go` — Added `seenNonceCount` helper and `TestHandlePushRateLimitPrecedesVerify` (deterministic 429-before-401 ordering proof); de-flaked `TestHandlePushRateLimit429` (burst+40, tight loop, `rateLimitFloodExtra` const)
- `internal/catalog/watch_test.go` — Widened `TestWatchFirstRunEmptyState`'s first-`onDelta` timeout from 2s to 15s with an explanatory comment pointing at D-06

## Decisions Made

- Rate limit was moved ahead of the enrolled/revoked check as well (not merely ahead of verify/nonce-insert), matching 36-RESEARCH.md's exact recommended step order. This is the accepted, bounded tradeoff already named in CONTEXT.md: a revoked-but-cert-holding machine now consumes a rate-limit token before learning it's revoked, but the limiter's key space stays bounded to the enrolled-machine set (T-33-12) — a revoked machine still holds a valid cert, so it's within the intended key space, not an attacker who never enrolled.
- The ordering proof (`TestHandlePushRateLimitPrecedesVerify`) drains the bucket via a future-pinned `AllowAt` call rather than sending real requests to exhaust it — this makes the "429 before 401" assertion itself deterministic (no reliance on real-time burst racing), directly satisfying the plan's "proven deterministically" acceptance criterion.
- `TestHandlePushRateLimit429` was deliberately NOT rewritten to inject `AllowAt`-driven determinism into the full HTTP handler — per 36-RESEARCH.md's Pitfall 4 guidance, the strict determinism lives in the new `TestMachineRateLimiterAllowAtDeterministic` unit test, and the HTTP-level test stays a robust (not strict) integration check that the real `Allow`/wall-clock path still throttles under a real flood.
- `TestWatchFirstRunEmptyState` got the minimal fix (timeout widening) rather than an injectable tick-trigger channel — the fuller seam is out of scope for a "minor fold" plan per CONTEXT.md D-06 and 36-RESEARCH.md's explicit recommendation.

## Deviations from Plan

None — plan executed exactly as written. All four `must_haves.artifacts` (AllowAt in ratelimit.go, TestMachineRateLimiterAllowAtDeterministic, the reordered rateLimiter.Allow position, and the doc-comment update) and both `key_links` (rateLimiter.Allow(cn) immediately after CN derivation; AllowAt driven with monotonic explicit timestamps) are present and verified.

## Issues Encountered

None.

## User Setup Required

None — no external service configuration required; this plan touches only aggregator ingest ordering and internal test determinism.

## Next Phase Readiness

- S2 (rate-limiter ordering DoS) is fully remediated per D-01: the per-machine rate limit fires before signature verify and nonce insertion, closing the CPU/memory amplification DoS window while preserving per-CN isolation (AGG-07 contract intact, burst/rps constants unchanged).
- Both S1 (36-02) and S2 (this plan) are now closed — the blast-radius audit (36-05, SDEF-06) and THREAT-MODEL rewrite (SDEF-05) can cite both fixes as landed, not deferred.
- The two audit-named flaky tests (D-06) are de-flaked and verified deterministic under `-count=20`; the SDEF-04 two-machine E2E release gate (36-04/36-06) cannot be masked or blocked by this flake.
- `internal/policy` untouched — stays pure per CLAUDE.md. No new external dependency — `AllowAt` uses only the already-pinned `golang.org/x/time/rate v0.15.0`.
- `internal/aggregate/push_handler.go`'s doc comment and code are now in sync (verified: the numbered pipeline-order comment matches the actual code order 1:1).

---
*Phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast-*
*Completed: 2026-07-08*

## Self-Check: PASSED

All 5 claimed files verified present on disk; all 3 claimed commit hashes (c2bf4f8, 133d4db, a416e0b) verified present in git log.
