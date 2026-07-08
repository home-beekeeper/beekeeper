---
phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast-
plan: 02
subsystem: aggregate
tags: [mtls, enrollment, sybil, identity-takeover, ed25519, csr, security-hardening]

# Dependency graph
requires:
  - phase: 32-36 (aggregator PKI/mTLS enrollment)
    provides: "internal/aggregate Store, SignCSR, handleEnroll, EnrolledMachine registry"
provides:
  - "Owner-only persisted CN allowlist (internal/aggregate/allowlist.go) as a second, fine-grained enrollment gate"
  - "beekeeper aggregate allow <machine-cn> CLI subcommand; aggregate serve always loads the allowlist"
  - "Store.AddIfAbsentOrRevoked — rejects re-enrollment of an already-active (non-revoked) CommonName"
  - "handleEnroll two-gate flow: bearer token (coarse) + CN allowlist (fine), gated on csr.Subject.CommonName, never req.MachineID"
  - "S1 adversarial test suite proving reject-with-zero-state-mutation (Sybil + identity-takeover closed)"
affects: [36-03, 36-04, 36-05, docs/THREAT-MODEL.md-S15]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Owner-only persisted store (RWMutex map + atomic 0o600 Save + platform.SetOwnerOnly), mirrored 1:1 from Store onto the new Allowlist type"
    - "Two-gate HTTP auth: coarse shared-secret gate + fine per-identity allowlist gate, composed rather than replacing each other"
    - "Identity derived exclusively from the cryptographically-bound field (csr.Subject.CommonName), never a client-supplied body field"

key-files:
  created:
    - internal/aggregate/allowlist.go
    - internal/aggregate/enroll_security_test.go
  modified:
    - internal/aggregate/config.go
    - internal/aggregate/store.go
    - internal/aggregate/server.go
    - internal/aggregate/server_test.go
    - cmd/beekeeper/aggregate.go
    - cmd/beekeeper/aggregate_test.go

key-decisions:
  - "S1 fix mechanism: Option B (operator CN allowlist) per 36-RESEARCH.md recommendation — reuses Store's exact persistence pattern, composes as a second independent gate alongside the existing shared bearer token rather than replacing it."
  - "Identity for both the allowlist gate and the stored EnrolledMachine record is derived solely from csr.Subject.CommonName; the request-body machine_id override for identity that matters was dropped (T-36-S1c)."
  - "AddIfAbsentOrRevoked ships as a new Store method (not a modification of Add); Add is retained for internal callers (e.g. ReloadRevocations bookkeeping) that intentionally supersede a record."
  - "aggregate serve unconditionally resolves AllowlistPath under the aggregator state dir (StateDir-relative, no config-layer override field added) so production enrollment is gated by default (empty allowlist = deny, fail-closed). Unit-test harnesses that construct *server directly leave allowlist nil, intentionally skipping the gate."

patterns-established:
  - "Second-gate composition pattern for future identity-sensitive endpoints: a coarse shared-secret check plus a fine per-identity allowlist/lookup check, both independently sufficient to deny."

requirements-completed: [SDEF-04, SDEF-06]

# Metrics
duration: 20min
completed: 2026-07-08
status: complete
---

# Phase 36 Plan 02: S1 Enrollment Identity Hardening (Sybil + Identity-Takeover) Summary

**Per-CN operator allowlist + active-CN re-enroll reject close both Sybil self-corroboration and identity-takeover in aggregator enrollment, gated on the cert-bound CSR CommonName.**

## Performance

- **Duration:** ~20 min
- **Started:** 2026-07-08T06:30:00Z (approx.)
- **Completed:** 2026-07-08T06:39:10Z
- **Tasks:** 3 (Task 2 followed RED → GREEN TDD)
- **Files modified:** 8 (2 created, 6 modified)

## Accomplishments

- Closed the Sybil self-corroboration hole: `handleEnroll` now requires BOTH the shared org bearer token (coarse: "has org access") AND membership in an operator-managed CN allowlist (fine: "is this specific machine") before signing any CSR. An empty/unpopulated allowlist denies every enrollment by default (fail-closed).
- Closed the identity-takeover hole: `Store.AddIfAbsentOrRevoked` rejects (409) re-enrollment of an already-active (non-revoked) CommonName, leaving the existing record byte-for-byte untouched — no silent un-revoke, no overwrite. A revoked CN may still re-enroll.
- Closed the body-field bypass: both the allowlist gate and the stored identity derive exclusively from `csr.Subject.CommonName` (the cryptographically-bound value); the previous body `machine_id` override for identity was dropped.
- Shipped the operator workflow: `beekeeper aggregate allow <machine-cn>` persists a CN to an owner-only (0600) JSON allowlist mirroring `Store`'s exact atomic-write pattern; `aggregate serve` always resolves and loads it.
- Proved the fix with an adversarial test suite (`enroll_security_test.go`) asserting reject-with-zero-state-mutation on every rejection path, plus direct `Store.AddIfAbsentOrRevoked` coverage across absent/active/revoked branches.

## Task Commits

Each task was committed atomically:

1. **Task 1: Persisted CN allowlist + `aggregate allow` CLI + AllowlistPath config** - `9b92831` (feat)
2. **Task 2: handleEnroll two-gate + Store.AddIfAbsentOrRevoked** - `c9c90dc` (test, RED) → `4333b3f` (feat, GREEN) — no refactor commit needed, implementation was clean on first pass
3. **Task 3: S1 adversarial test suite (Sybil + identity-takeover)** - `5a1396b` (test)

_TDD gate sequence for Task 2 verified in git log: `test(...)` commit c9c90dc precedes `feat(...)` commit 4333b3f._

## Files Created/Modified

- `internal/aggregate/allowlist.go` - New `Allowlist` type: owner-only JSON-persisted CN set (`LoadAllowlist`, `Allowed`, `Add`, `Save`), mirrors `Store`'s atomic-write pattern exactly
- `internal/aggregate/config.go` - Added `Config.AllowlistPath string` field
- `internal/aggregate/store.go` - Added `Store.AddIfAbsentOrRevoked` + sentinel `errActiveEnrollmentExists`; `Add` retained unchanged for internal callers
- `internal/aggregate/server.go` - Added `server.allowlist *Allowlist` field, loaded in `Start` from `cfg.AllowlistPath`; `handleEnroll` two-gate logic (allowlist check before `SignCSR`; store write via `AddIfAbsentOrRevoked` with 409 mapping; identity derived solely from `csr.Subject.CommonName`)
- `internal/aggregate/server_test.go` - Task 2 RED/GREEN tests: `TestServerHandleEnrollAllowlistGate`, `TestServerHandleEnrollRejectsActiveCNReenroll`, `TestServerHandleEnrollAllowsRevokedCNReenroll`, `TestStoreAddIfAbsentOrRevokedBranches`
- `internal/aggregate/enroll_security_test.go` - New dedicated adversarial suite: `TestEnrollRejectsNonAllowlistedCN`, `TestEnrollAllowsAllowlistedCN`, `TestEnrollRejectsReenrollActiveCN`, `TestEnrollAllowsReenrollRevokedCN`, `TestEnrollGatesOnCSRCommonNameNotBodyMachineID`, `TestAddIfAbsentOrRevoked`
- `cmd/beekeeper/aggregate.go` - New `newAggregateAllowCmd` (`aggregate allow <machine-cn>`); `serve` command now always resolves `AllowlistPath` under the aggregator state dir
- `cmd/beekeeper/aggregate_test.go` - `TestAggregateAllow`: drives the CLI end-to-end via `BEEKEEPER_HOME`, asserts persistence + idempotency

## Decisions Made

- **S1 fix mechanism: Option B (CN allowlist), per 36-RESEARCH.md's recommendation.** Smaller diff than a per-machine single-use secret subsystem, reuses `Store`'s proven persistence pattern, and composes as an independent second gate rather than replacing the existing shared token — defense in depth.
- **AllowlistPath has no `internal/config.AggregateConfig` layer field.** The plan's `files_modified` list scoped this plan to `internal/aggregate/config.go` only; `aggregate serve` resolves `AllowlistPath` directly under `<StateDir>/aggregate/allowlist.json`, mirroring how other aggregate paths fall back to StateDir defaults. No config-layer override exists yet for this path — a future plan could add one if operators need to relocate it, but the fail-closed default (StateDir-resolved, self-protected by the existing StateDir guard) satisfies this plan's must-haves without it.
- **Task 2's RED-phase tests use distinct names from Task 3's officially-named adversarial suite** (e.g. `TestServerHandleEnrollAllowlistGate` vs. `TestEnrollRejectsNonAllowlistedCN`) to avoid a same-package function-name collision while still following the TDD RED→GREEN discipline the plan mandates for Task 2. Task 3's suite is the authoritative, plan-named artifact; Task 2's tests remain as narrower handler/store-level regression coverage.

## Deviations from Plan

None - plan executed as written (with the AllowlistPath resolution scoped to `cmd/beekeeper/aggregate.go` directly, as the plan's own file list already implied by omitting any `internal/config` file).

## Issues Encountered

None.

## User Setup Required

None - no external service configuration required. Operators using this in production must run `beekeeper aggregate allow <machine-cn>` once per machine before that machine can enroll (documented in the CLI's own `--help` output and the command's Long description).

## Next Phase Readiness

- S1 (enrollment identity / Sybil + identity-takeover) is fully remediated per D-01: both the Sybil self-corroboration primitive and the identity-takeover primitive are closed, proven by adversarial tests, without breaking the fingerprint-pin enroll UX or the three-key separation (no reference to corpus-signing or org-signing key paths anywhere in the enrollment gate).
- `internal/aggregate/server.go` contains zero `purge`/`auto_purge`/`quarantine` tokens — pre-satisfies the SDEF-06 grep gate in plan 36-05.
- `internal/policy` untouched — stays pure per CLAUDE.md.
- The two-machine E2E harness (SDEF-04, likely 36-03/36-04) can now write its enroll helper ONCE against this hardened shape (per 36-RESEARCH.md Pitfall 1): it must call `beekeeper aggregate allow <machine-cn>` before `beekeeper enroll` for each hermetic machine root.
- S2 (rate-limiter ordering DoS) remains open — out of scope for this plan, expected in a sibling 36-0x plan per D-01.

---
*Phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast-*
*Completed: 2026-07-08*

## Self-Check: PASSED

All 9 claimed files verified present on disk; all 4 claimed commit hashes (9b92831, c9c90dc, 4333b3f, 5a1396b) verified present in git log.
