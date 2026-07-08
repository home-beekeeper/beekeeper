---
phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast-
plan: 08
subsystem: security
tags: [tls, x509, enrollment, mtls, aggregate, allowlist, threat-model]

# Dependency graph
requires:
  - phase: 36-02
    provides: S1 two-gate enrollment (bearer token + CN allowlist), Store.AddIfAbsentOrRevoked
  - phase: 36-06
    provides: pre-Phase-36 audit findings (S1, S2) and their fixes
  - phase: 36-07
    provides: buildTLSConfig presenting [servingLeaf, CA] so CA-fingerprint enrollment works against distinct-cert deployments
provides:
  - Leaf-chain-validating VerifyPeerCertificate (closes T-36-MITM enrollment MITM bypass)
  - Allowlist.Reload/Remove (hot-reload + revoke-removes-CN, closes un-revoke vector)
  - Shared writeOwnerOnlyBytes helper for Store/Allowlist persistence
  - Corrected THREAT-MODEL.md §15 (trust boundary #3 leaf-chain description, revocation paragraph, findings table, residuals)
affects: [36-audit-milestone, any future phase touching internal/corpus/enroll_flow.go or internal/aggregate/allowlist.go]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Enrollment fingerprint pin authenticates by requiring the leaf (rawCerts[0]) to x509.Verify() against a roots pool containing only the fingerprint-matched cert — fingerprint-match-anywhere-in-chain is not a MITM defense on its own."
    - "Allowlist hot-reload uses full-replace semantics (unlike Store.ReloadRevocations' union-only monotonic reload) because allowlist membership must be able to shrink on revoke, not just grow."
    - "Shared writeOwnerOnlyBytes(path, data) helper for owner-only (0600) JSON persistence, used by both Store.Save and Allowlist.Save."

key-files:
  created:
    - internal/aggregate/allowlist_test.go
    - internal/aggregate/ratelimit_export_test.go
  modified:
    - internal/corpus/enroll_flow.go
    - internal/corpus/enroll_flow_test.go
    - internal/aggregate/allowlist.go
    - internal/aggregate/server.go
    - internal/aggregate/store.go
    - internal/aggregate/ratelimit.go
    - cmd/beekeeper/aggregate.go
    - docs/THREAT-MODEL.md

key-decisions:
  - "Leaf-chain verification uses KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny} and no DNSName — this is a fingerprint pin, not a hostname/EKU policy check."
  - "Allowlist.Reload is a full replace (file is source of truth) rather than union-only, unlike Store.ReloadRevocations, because CN removal (revoke) must actually shrink the in-memory set."
  - "Reload never widens access: missing file narrows to deny-all (fail-closed-safe); unreadable/malformed file returns an error and leaves the in-memory set completely unchanged."
  - "aggregate revoke removes the CN from the allowlist as a second effect after the store revocation succeeds; Store.Revoke itself is untouched, preserving the existing store-level 'revoked CN can re-enroll' unit test."
  - "The errors.Is(errActiveEnrollmentExists) fix (plan task 3, LOW) was folded into the task 2 commit since it touched the same handleEnroll error branch in server.go."

requirements-completed: [SDEF-05, SDEF-06]

# Metrics
duration: ~55min
completed: 2026-07-08
status: complete
---

# Phase 36 Plan 08: Close the enrollment-trust-anchor findings from the Phase 36 review

**Enrollment fingerprint pin now requires the presented leaf to cryptographically chain to the pinned CA (closing a MITM bypass), and `aggregate revoke` withdraws allowlist authorization with hot-reload so a revoked machine cannot silently re-enroll.**

## Performance

- **Duration:** ~55 min
- **Tasks:** 4/4 completed
- **Files modified:** 8 (2 new test files, 6 modified)

## Accomplishments

- **NEW-1 (HIGH) closed:** `buildEnrollmentTLSConfig`'s `VerifyPeerCertificate` now requires the leaf (`rawCerts[0]`) to `x509.Certificate.Verify()` against a roots pool containing only the fingerprint-matched CA, not merely that some presented cert matches the pinned fingerprint. A `[foreign-leaf, real-CA]` handshake is rejected; a negative test proves it and fails if the fix is reverted. Self-signed single-cert and distinct CA/serving-cert enrollment both still pass.
- **NEW-2 + CQ-1 (MEDIUM) closed:** `Allowlist.Reload()` (full-replace semantics) and `Allowlist.Remove()` were added; the server's existing 5-second revocation-reload ticker now also reloads the allowlist; `aggregate revoke` removes the revoked CN from the allowlist. A revoked, still-token-holding machine can no longer re-enroll and un-revoke itself on a running daemon.
- **LOWs closed:** malformed-file `LoadAllowlist`/`Reload` tests; `writeOwnerOnlyBytes` helper deduplicates the owner-only write dance shared by `Store.Save` and `Allowlist.Save`; the "atomically rewritten" doc overstatement was corrected; `server.go`'s `errActiveEnrollmentExists` comparison now uses `errors.Is`; the test-only `AllowAt` was moved out of the production `ratelimit.go` into `ratelimit_export_test.go`.
- **THREAT-MODEL.md §15 corrected:** trust boundary #3 now describes leaf-chain validation (not "matches any cert in the chain"); trust boundary #1's revocation paragraph names the allowlist-removal fix; the findings table gains NEW-1/NEW-2/CQ-1 rows; residuals gain an explicit "shared enrollment token is not auto-rotated on revoke" entry.

## Task Commits

1. **Task 1: NEW-1 leaf-chain fingerprint validation** - `c2f250f` (fix)
2. **Task 2: NEW-2 + CQ-1 allowlist hot-reload + revoke removes CN** - `f3972f4` (fix) — also folded in the task-3 `errors.Is` LOW since it touched the same code
3. **Task 3: LOWs — shared owner-only write helper, AllowAt relocation** - `7c5a1a7` (refactor)
4. **Task 4: THREAT-MODEL §15 corrections** - `e0a2021` (docs)

_Note: the malformed-file `LoadAllowlist` test and the "atomically rewritten" doc fix (both nominally task-3 LOWs) were written directly into `allowlist.go`/`allowlist_test.go` as part of task 2's commit, since both files were already being edited there for Reload/Remove — see Deviations below._

## Files Created/Modified

- `internal/corpus/enroll_flow.go` - `VerifyPeerCertificate` rewritten to require leaf-chains-to-pinned-CA
- `internal/corpus/enroll_flow_test.go` - new `TestVerifyPeerCertificateRejectsForeignLeafWithRealCA` negative test
- `internal/aggregate/allowlist.go` - `Reload()`, `Remove()`, doc fix, `Save()` routed through `writeOwnerOnlyBytes`
- `internal/aggregate/allowlist_test.go` - new: malformed/missing-file tests, Reload replace-semantics test, never-widens-access test, revoke->allowlist-remove->Reload->403 integration test
- `internal/aggregate/server.go` - allowlist `Reload()` wired into the existing revocation-reload ticker; `errors.Is` fix
- `internal/aggregate/store.go` - `writeOwnerOnlyBytes` shared helper; `Store.Save` routed through it
- `internal/aggregate/ratelimit.go` - `AllowAt` removed (moved out)
- `internal/aggregate/ratelimit_export_test.go` - new: `AllowAt` (test-only, same package)
- `cmd/beekeeper/aggregate.go` - `aggregate revoke` now also removes the CN from the allowlist; `aggregate allow`'s success message corrected
- `docs/THREAT-MODEL.md` - §15 corrections (trust boundaries #1 and #3, findings table, residuals, top metadata line)

## Decisions Made

- Leaf verification uses `x509.VerifyOptions{Roots: <matched-CA-only pool>, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}` with no `DNSName` — deliberately EKU-agnostic and hostname-agnostic, since this is a fingerprint pin, not a TLS server-identity check.
- `Allowlist.Reload()` uses full-replace semantics (in contrast to `Store.ReloadRevocations`'s union-only monotonic reload), because allowlist membership must be able to shrink when a CN is removed by `aggregate revoke`. A missing file narrows to deny-all (safe, matches `LoadAllowlist`); an unreadable/malformed file returns an error and leaves the in-memory set completely untouched (never widens, never spuriously narrows).
- `aggregate revoke`'s allowlist removal is a second, separate effect after the store revocation succeeds — `Store.Revoke` itself was deliberately left untouched, so the existing `TestEnrollAllowsReenrollRevokedCN` test (which calls `Store.Revoke` directly, simulating "revocation is not a permanent identity ban at the store layer") still passes unchanged.
- The `errors.Is(err, errActiveEnrollmentExists)` LOW fix was folded into task 2's commit rather than task 3's, since it touched the exact same `handleEnroll` error branch already being edited for the allowlist wiring — avoided a second near-empty diff on the same lines.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] `time` import became unused in ratelimit.go after moving AllowAt**
- **Found during:** Task 3 (moving `AllowAt` to `ratelimit_export_test.go`)
- **Issue:** Removing `AllowAt` from `ratelimit.go` left the `time` import unused, breaking the build.
- **Fix:** Removed the now-unused `time` import from `ratelimit.go`; added `time` and `golang.org/x/time/rate` imports to the new `ratelimit_export_test.go` where `AllowAt` now lives.
- **Files modified:** internal/aggregate/ratelimit.go, internal/aggregate/ratelimit_export_test.go
- **Verification:** `go build ./...` clean
- **Committed in:** `7c5a1a7` (Task 3 commit)

**2. [Rule 3 - Blocking] `path/filepath` and `internal/platform` imports became unused in allowlist.go after routing Save through the shared helper**
- **Found during:** Task 3 (extracting `writeOwnerOnlyBytes`)
- **Issue:** `Allowlist.Save` no longer called `os.MkdirAll`/`platform.SetOwnerOnly` directly, leaving two imports unused.
- **Fix:** Removed the two unused imports from `allowlist.go` (kept `os`, still used by `LoadAllowlist`/`Reload`).
- **Files modified:** internal/aggregate/allowlist.go
- **Verification:** `go build ./...` clean
- **Committed in:** `7c5a1a7` (Task 3 commit)

---

**Total deviations:** 2 auto-fixed (both Rule 3, blocking import errors from the refactor)
**Impact on plan:** No scope creep — both were mechanical consequences of the planned refactor, caught and fixed immediately by the build.

## Issues Encountered

None. All four tasks implemented as specified in the plan; the `go build`/`go vet`/test loop caught the two import-cleanup issues above immediately, and all pre-existing tests (including the 36-04 two-machine E2E, run under `e2e beekeeperhomeoverride` build tags) stayed green throughout.

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness

All Phase 36 review findings (S1, S2, T-36-FP from the original audit; NEW-1, NEW-2, CQ-1, and the LOWs from the follow-up three-review pass) are now closed and documented honestly in `docs/THREAT-MODEL.md` §15. `go build ./...`, `go vet ./...`, and the full `internal/corpus`, `internal/aggregate`, `internal/config`, `cmd/beekeeper` test suites are green, coverage floors held (aggregate 82.9% ≥80, corpus 88.3% ≥88), the `InsecureSkipVerify: true` grep count is unchanged at 2 (both pre-existing, intentional sites), and the two-machine E2E still passes end-to-end against the stricter leaf-chain check. No outstanding blockers for closing out Phase 36.

---
*Phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast-*
*Completed: 2026-07-08*

## Self-Check: PASSED

All 9 modified/created files verified present on disk; all 4 task commits
(`c2f250f`, `f3972f4`, `7c5a1a7`, `e0a2021`) plus the plan-metadata commit
(`6675761`) verified present in git history.
