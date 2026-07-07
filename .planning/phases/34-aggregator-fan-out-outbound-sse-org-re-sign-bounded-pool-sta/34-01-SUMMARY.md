---
phase: 34-aggregator-fan-out-outbound-sse-org-re-sign-bounded-pool-sta
plan: 01
subsystem: api
tags: [ed25519, mtls, aggregator, org-signing, corpus]

# Dependency graph
requires:
  - phase: 32-key-infra-aggregator-enrollment-tls
    provides: mTLS aggregator server (server.go, Store, requireClientCert, LoadOrCreateSigningKey)
  - phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f
    provides: handlePush ingestion pipeline, FleetStore corroboration, seenNonceSet
provides:
  - "corpus.SignEnvelopeWithIssuer — the single canonical org-aware signed-bytes function"
  - "internal/aggregate/signer.go signFanoutEnvelope — org re-sign wrapper with fresh nonce per call"
  - "aggregate.Config.OrgSigningKeyPath + server.orgSigningKey loaded at Start()"
  - "GET /api/v1/org-key endpoint (mTLS-gated, revocation-checked)"
  - "aggregate serve CLI wiring for OrgSigningKeyPath (config + StateDir default)"
affects: [34-02, 34-03, 34-04, phase-35-receive-side-actuator]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Single canonical signed-bytes function (corpus.SignEnvelopeWithIssuer) shared across local/machine-push/org-resign signing paths"
    - "Issuer is informational metadata, excluded from canonicalSigningInput signed bytes"
    - "Copy-then-replace-pointer signing (never mutate the caller's PushEnvelope.Signing in place)"

key-files:
  created:
    - internal/aggregate/signer.go
    - internal/aggregate/signer_test.go
    - internal/aggregate/org_key_test.go
  modified:
    - internal/corpus/signer.go
    - internal/corpus/signer_test.go
    - internal/aggregate/config.go
    - internal/aggregate/server.go
    - cmd/beekeeper/aggregate.go

key-decisions:
  - "Route prefix /api/v1/org-key (not bare /v1/org-key) per the plan's locked Gap-3 decision, consistent with every existing aggregator route"
  - "GET /api/v1/org-key is mTLS-gated (requireClientCert) and revocation-checked, matching whoami/push's conservative auth posture (Open Question 1 recommendation)"
  - "SignEnvelope(env, keyPath) now delegates to SignEnvelopeWithIssuer(env, priv, \"local\") — zero behavior change, preserves Issuer==\"local\" and exact error-wrapping prefixes were replaced by the new function's own wrapping (see Issues Encountered)"

patterns-established:
  - "Pattern: extend an existing package's canonical crypto function with an issuer parameter, rather than duplicating the signing-input struct in a consuming package"

requirements-completed: [AGG-05]

# Metrics
duration: ~40min
completed: 2026-07-06
status: complete
---

# Phase 34 Plan 01: Org-Signing Foundation Summary

**Extracted `corpus.SignEnvelopeWithIssuer` as the single canonical org-aware Ed25519 signer, wired the aggregator's org signing key into `Start()`, and closed the org-key distribution gap with a new mTLS-gated `GET /api/v1/org-key` endpoint.**

## Performance

- **Duration:** ~40 min
- **Started:** 2026-07-06T23:20:00+02:00 (approx, first commit 23:27:09+02:00)
- **Completed:** 2026-07-06T23:46:00+02:00
- **Tasks:** 3/3
- **Files modified:** 8 (5 modified, 3 created)

## Accomplishments
- `corpus.SignEnvelopeWithIssuer(env, priv, issuer)` is now the single canonical signed-bytes function; `SignEnvelope` delegates to it with issuer `"local"`, preserving exact existing behavior (regression-tested)
- `internal/aggregate/signer.go`'s `signFanoutEnvelope` re-signs a copy of a `PushEnvelope` with the org key and a fresh nonce per call, never mutating the caller's envelope
- The aggregator loads (or generates once) its org Ed25519 signing key at `Start()` via the existing `corpus.LoadOrCreateSigningKey` helper (owner-only 0600, create-if-absent)
- `GET /api/v1/org-key` serves only the hex-encoded public half of the aggregator-loaded key to enrolled, non-revoked machines over mTLS — never a client-supplied value (T-34-02 closed)
- `aggregate serve` resolves `OrgSigningKeyPath` from config or defaults to `<StateDir>/aggregate/org-signing.key`

## Task Commits

Each task was committed atomically:

1. **Task 1: Extract corpus.SignEnvelopeWithIssuer as the single canonical org-aware signer** - `59123ed` (feat)
2. **Task 2: aggregate.Config.OrgSigningKeyPath + internal/aggregate/signer.go org re-sign wrapper** - `99db718` (feat)
3. **Task 3: Load org key in Start(); GET /api/v1/org-key endpoint; CLI wiring** - `d700683` (feat)

**Plan metadata:** (this commit, following SUMMARY.md write)

## Files Created/Modified
- `internal/corpus/signer.go` - Added exported `SignEnvelopeWithIssuer`; `SignEnvelope` now delegates to it with issuer `"local"`
- `internal/corpus/signer_test.go` - Added `TestSignEnvelopeWithIssuer` (org issuer verifies, fresh nonce per call, issuer excluded from signed bytes) and `TestSignEnvelopeDelegatesToSignEnvelopeWithIssuer` regression test
- `internal/aggregate/config.go` - Added `Config.OrgSigningKeyPath` field
- `internal/aggregate/signer.go` - New: `orgSignerIssuer` const + `signFanoutEnvelope(env, orgPriv, issuer)` thin wrapper around `corpus.SignEnvelopeWithIssuer`
- `internal/aggregate/signer_test.go` - New: verifies signature/completeness/input-not-mutated, and fresh nonce across two calls
- `internal/aggregate/server.go` - `server.orgSigningKey` field; loaded in `Start()`; new `GET /api/v1/org-key` route + `handleOrgKey` handler (mirrors `handleWhoami`'s revocation-check shape)
- `internal/aggregate/org_key_test.go` - New: dedicated test server (does not mutate `startPushAggServer`); asserts 401 (no cert), 200 with correct hex (enrolled machine), 403 (revoked machine)
- `cmd/beekeeper/aggregate.go` - `aggregate serve` maps `cfg.Aggregate.OrgSigningKeyPath` and defaults to `<StateDir>/aggregate/org-signing.key`

## Decisions Made
- Kept `/api/v1/org-key` route prefix consistent with `/api/v1/ca.crt`, `/api/v1/enroll`, `/api/v1/whoami`, `/api/v1/push` (plan's LOCKED Gap-3 decision)
- Gated `/api/v1/org-key` behind `requireClientCert` + `store.IsRevoked` (conservative default over exposing it publicly like `ca.crt`), matching RESEARCH.md's Open Question 1 recommendation
- Built a dedicated `org_key_test.go` test server rather than mutating the shared `startPushAggServer` helper in `push_handler_test.go`, per the plan's explicit instruction (keeps that helper's existing callers unaffected)

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Bug] Adjusted a doc comment that duplicated the literal route string, defeating the plan's exact grep-count acceptance criterion**
- **Found during:** Task 3 (self-verification against acceptance criteria)
- **Issue:** The `server.orgSigningKey` struct field doc comment initially repeated the literal string `GET /api/v1/org-key`, causing `grep -c 'GET /api/v1/org-key' internal/aggregate/server.go` to return 2 instead of the plan's specified 1
- **Fix:** Reworded the doc comment to reference `handleOrgKey` instead of the literal route string
- **Files modified:** internal/aggregate/server.go
- **Verification:** `grep -c 'GET /api/v1/org-key' internal/aggregate/server.go` now returns exactly 1; route registration and `requireClientCert` wrapping unchanged
- **Committed in:** d700683 (Task 3 commit)

---

**Total deviations:** 1 auto-fixed (1 bug/self-consistency fix)
**Impact on plan:** Cosmetic-only; no behavior change. No scope creep.

## Issues Encountered
- `SignEnvelope`'s error-wrapping prefix changed for the nonce-generation and marshal-input error paths: they now read `corpus: SignEnvelopeWithIssuer: ...` instead of the original `corpus: SignEnvelope: ...`, because those steps moved into the new shared function. The `corpus: SignEnvelope: load signing key: %w` prefix (the only wrapper that remained in `SignEnvelope` itself) is unchanged. No test asserted the exact text of the nonce/marshal error prefixes, so this did not break any test, but it is a minor externally-visible string change for callers that pattern-match on error text from those two specific failure paths (key-load failure, which is the far more common real-world error path, is unaffected).

## User Setup Required

None - no external service configuration required. On first `aggregate serve` run, the org signing key is generated automatically (create-if-absent) at `<StateDir>/aggregate/org-signing.key` with owner-only permissions, mirroring the existing CA/serving-key bootstrap flow.

## Next Phase Readiness
- The org-signing foundation (canonical signer, loaded key, distribution endpoint) is in place for 34-02 (fan-out broadcast/subscriber registry), which will call `signFanoutEnvelope` once per subscriber dispatch with a fresh nonce
- AGG-05 SC-2's key-distribution prerequisite (Gap 1) is closed — a machine can now fetch the org public key it will verify fan-out signatures against
- No blockers identified for subsequent waves in this phase

---
*Phase: 34-aggregator-fan-out-outbound-sse-org-re-sign-bounded-pool-sta*
*Completed: 2026-07-06*

## Self-Check: PASSED

All created/modified files verified present on disk; all 4 commits (59123ed, 99db718, d700683, 4c2b7fa) verified present in git log.
