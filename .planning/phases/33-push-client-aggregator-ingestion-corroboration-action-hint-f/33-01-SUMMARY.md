---
phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f
plan: 01
subsystem: corpus
tags: [ed25519, mtls, crypto/tls, crypto/x509, push-envelope, fail-open]

# Dependency graph
requires:
  - phase: 32-key-infrastructure-aggregator-scaffold-enrollment-tls-gate
    provides: SignEnvelope/VerifyEnvelopeSignature (nonce+issued_at signed bytes), LoadOrCreateEnrollmentKey, enroll_flow.go mTLS patterns, aggregate/server.go raw-64-byte->PKCS8 conversion
provides:
  - "PushClientConfig: machine-side push config (AggregatorURL, EnrollmentKeyPath, EnrollmentCertPath, OrgCACertPath)"
  - "buildPushTLSConfig: verifying mTLS config (InsecureSkipVerify false, TLS 1.3 min, pinned RootCAs) — the post-enrollment successor to enroll_flow.go's fingerprint-pinned config"
  - "mustReadCertCommonName: reads the enrollment cert's Subject.CommonName; empty string on any error, never panics"
  - "postPushEnvelope: marshals + POSTs a signed PushEnvelope to {AggregatorURL}/api/v1/push over mTLS"
  - "PushNewlyConfirmed: the PUSH-02/PUSH-03 entry point — fail-open, no-op on empty AggregatorURL, signs with the enrollment key, populates the full signing block"
affects: [33-02, 33-03, 33-04, 33-05, 33-06]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Test seam via package-level function var (postPushEnvelopeFn) to intercept outbound calls in unit tests without a live aggregator"
    - "Raw 64-byte Ed25519 key -> PKCS8 PEM -> tls.X509KeyPair conversion reused verbatim from aggregate/server.go loadTLSConfig (Don't-Hand-Roll)"
    - "Fail-open telemetry: every error path funnels through a single best-effort logger (logPushFailure) so PushNewlyConfirmed always returns nil in production"

key-files:
  created:
    - internal/corpus/push_client.go
    - internal/corpus/push_client_test.go
  modified: []

key-decisions:
  - "buildPushTLSConfig never sets InsecureSkipVerify=true — deliberately distinct from enroll_flow.go's buildEnrollmentTLSConfig, which is scoped only to the pre-enrollment handshake (T-33-01)"
  - "SigningBlock.Issuer is set AFTER SignEnvelope returns, not before — Issuer is not part of canonicalSigningInput's signed bytes (verified in signer.go), so post-sign assignment is safe and keeps Issuer sourced from the cert CommonName, never os.Hostname() (T-33-03)"
  - "postPushEnvelopeFn is a package-level var seam so PushNewlyConfirmed's signing/gating logic can be tested (call counts, envelope inspection) without a live TLS aggregator"

patterns-established:
  - "Push client fail-open contract: every exit path except the initial gate checks funnels errors through logPushFailure and returns nil — no error return from PushNewlyConfirmed ever reaches a caller in production"

requirements-completed: [PUSH-02, PUSH-03]

# Metrics
duration: ~20min
completed: 2026-07-06
status: complete
---

# Phase 33 Plan 01: Push Client (mTLS + Enrollment-Key Signing) Summary

**Machine-side push client (`internal/corpus/push_client.go`) that signs confirmed-malicious envelopes with the per-machine enrollment key and POSTs them mTLS to the org aggregator, fail-open by contract.**

## Performance

- **Duration:** ~20 min
- **Completed:** 2026-07-06
- **Tasks:** 2/2
- **Files modified:** 2 (both created)

## Accomplishments

- `buildPushTLSConfig` builds a verifying (InsecureSkipVerify=false) TLS 1.3 mTLS config with pinned `RootCAs`, reusing the exact raw-64-byte-Ed25519 -> PKCS8 conversion already established in `aggregate/server.go`.
- `mustReadCertCommonName` is the sole sanctioned source of the push envelope's `Issuer` field — reads the already-issued enrollment cert's `CommonName`, never recomputes identity from `os.Hostname()`.
- `PushNewlyConfirmed` implements the full PUSH-02 fail-open contract (no-op on empty `AggregatorURL`, every marshal/transport/HTTP-status error swallowed) and the PUSH-03 signing contract (all four `SigningBlock` fields populated, signed with the enrollment key, never `corpus-signing.key`).
- Full unit coverage: 8 tests across both tasks, all green; a behavioral test (`TestPushUsesEnrollmentKeyNotCorpusSigningKey`) proves key selection by verifying the transmitted signature against the enrollment public key and disproving it against a different key's signature — no source-grep assertions.

## Task Commits

Each task followed the RED -> GREEN TDD cycle with its own paired commits:

1. **Task 1: PushClientConfig + mTLS transport helpers**
   - `966bf8c` test(33-01): add failing tests for push TLS config helpers (RED)
   - `ec1e81b` feat(33-01): implement push TLS config helpers (GREEN)
2. **Task 2: PushNewlyConfirmed — no-op gate, enrollment-key signing, fail-open**
   - `66e2888` test(33-01): add failing tests for PushNewlyConfirmed (RED)
   - `fe4b2dc` feat(33-01): implement PushNewlyConfirmed with fail-open contract (GREEN)

## Files Created/Modified

- `internal/corpus/push_client.go` (249 lines) - `PushClientConfig`, `buildPushTLSConfig`, `mustReadCertCommonName`, `postPushEnvelope`, `postPushEnvelopeFn` seam, `PushNewlyConfirmed`, `logPushFailure`
- `internal/corpus/push_client_test.go` (317 lines) - `newTestPushClientConfig` test helper + 8 tests covering both tasks

## Decisions Made

- Reused `enroll_flow_test.go`'s `generateTestCert` helper (self-signed Ed25519 cert with configurable `CommonName`) rather than inventing a new cert-generation helper — keeps the test surface consistent with Phase 32's established patterns.
- Chose a package-level function-var seam (`postPushEnvelopeFn`) over an interface or dependency-injection param, per the plan's explicit suggestion, to keep `PushNewlyConfirmed`'s signature simple (`ctx, cfg, rec`) while still allowing tests to intercept the outbound call.
- `pushHTTPTimeout` (10s) added as a package constant bounding the outbound push HTTP client — not specified verbatim in the plan's `<action>` text but required so a hung aggregator connection cannot stall `runCatalogsSync` indefinitely (Rule 2 — missing critical functionality for a fail-open telemetry path that must never block the hot path).

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 2 - Missing Critical] Added an HTTP client timeout (`pushHTTPTimeout = 10s`) to the outbound push client**
- **Found during:** Task 1 (`postPushEnvelope` implementation)
- **Issue:** The plan's action text describes building an `*http.Client` with `Transport.TLSClientConfig` set but does not mention a timeout. Without one, a hanging/slow-draining aggregator connection could block indefinitely — for a fail-open telemetry path whose entire purpose is to never affect `beekeeper check`/`runCatalogsSync`, an unbounded call is a correctness gap.
- **Fix:** Added `const pushHTTPTimeout = 10 * time.Second` and set it on the `http.Client` constructed in `postPushEnvelope`.
- **Files modified:** `internal/corpus/push_client.go`
- **Verification:** `TestPushNewlyConfirmedFailOpen` (unreachable `127.0.0.1:1`) returns promptly (well under the timeout, since the connection is actively refused) and still proves the fail-open contract; full `internal/corpus` suite green.
- **Committed in:** `ec1e81b` (Task 1 commit)

---

**Total deviations:** 1 auto-fixed (1 missing critical)
**Impact on plan:** The timeout is additive safety for the fail-open contract already required by PUSH-02; no scope creep, no architectural change.

## Issues Encountered

None.

## User Setup Required

None - no external service configuration required. This plan delivers a library function with zero existing callers; the daemon hook wiring (which would require operator-facing `AggregatorURL`/cert-path configuration) is deferred to plan 33-06 per the plan's explicit scope boundary.

## Next Phase Readiness

- `PushNewlyConfirmed`, `PushClientConfig`, and the signing/TLS helpers are ready to be wired into `cmd/beekeeper/catalogs_daemon.go`'s `runCatalogsSync` in plan 33-06.
- The aggregator-side ingestion route (plan 33-02+) can now be built against a known-good client-side envelope shape: all four `SigningBlock` fields populated, `Issuer` sourced from the enrollment cert `CommonName`.
- No blockers. Zero new dependencies introduced (`golang.org/x/time/rate` remains deferred to plan 33-04 per 33-CONTEXT).

---
*Phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f*
*Completed: 2026-07-06*

## Self-Check: PASSED

- FOUND: internal/corpus/push_client.go
- FOUND: internal/corpus/push_client_test.go
- FOUND: .planning/phases/33-push-client-aggregator-ingestion-corroboration-action-hint-f/33-01-SUMMARY.md
- FOUND commits: 966bf8c, ec1e81b, 66e2888, fe4b2dc, 751a2d0
