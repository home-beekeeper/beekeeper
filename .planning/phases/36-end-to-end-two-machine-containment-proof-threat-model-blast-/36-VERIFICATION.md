---
phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast-
verified: 2026-07-08T09:31:39Z
status: passed
score: 4/4 must-haves verified
behavior_unverified: 0
overrides_applied: 0
---

# Phase 36: End-to-End Two-Machine Containment Proof + THREAT-MODEL + Blast-Radius Audit Verification Report

**Phase Goal:** A two-machine containment proof passes end-to-end in CI, `docs/THREAT-MODEL.md` is updated with honest time-to-containment framing, and a blast-radius audit confirms all five PRD §8 guards hold simultaneously — this phase is the release gate before any public announcement.
**Verified:** 2026-07-08T09:31:39Z
**Status:** passed
**Re-verification:** No — initial verification

## Goal Achievement

### Observable Truths (Roadmap Success Criteria)

| # | Truth | Status | Evidence |
|---|-------|--------|----------|
| SC-1 | Machine A confirms → pushes → Machine B receives/verifies/scans/arms within seconds; aggregator-restart replay-rejection test in the same CI gate | ✓ VERIFIED | `cmd/beekeeper/fleet_two_machine_e2e_test.go`: `TestTwoMachineFleetContainmentE2E` exists (`//go:build e2e`). Ran it directly (not the full suite): **PASS (47.82s)**, all 3 subtests green (`A_confirms_B_receives_and_arms_watch_tier`, `B_verifies_scans_and_arms_enforce_tier_containment`, `AggregatorRestart_ReplayRejectedByDurableNonceStore`). CI wiring confirmed: `.github/workflows/ci.yml` has an `e2e-fleet` job (line 259) running `go test -tags e2e -run TestTwoMachineFleetContainmentE2E ./cmd/beekeeper/...`, and `release-gate`'s `needs:` list (line 369) includes `e2e-fleet` alongside `e2e`. Replay-rejection stage restarts a real aggregator subprocess, reopens machine B's bbolt nonce store from the same file, and asserts byte-for-byte unchanged audit log + overlay file (not just "no error") plus a direct `NonceStore.SeenThenAdd` `replay=true` proof. |
| SC-2 | `auto_purge`/destructive `action_hint` rejected independently at sender, aggregator, receiver; compile-time guard + both runtime string-equality checks each proven by adversarial tests | ✓ VERIFIED | Three standing (no build tag) test files: `internal/corpus/blast_radius_test.go` (`TestPushEnvelopeRejectsDestructiveHint`, `TestActionHintTypeIsWatchAndBlockOnly`), `internal/aggregate/blast_radius_test.go` (`TestHandlePushRejectsDestructiveHintLiteral`), `cmd/beekeeper/blast_radius_test.go` (`TestReceiveAndActuateRejectsDestructiveHintLiteral`). Ran all named tests directly: **all PASS**. Each asserts zero state mutation (fleet corroboration, `seenNonces`, overlay/quarantine/IPC/scan calls). `push_handler.go` and `fleet_actuate.go` both do exact `!= corpus.ActionHintWatchAndBlock` string-equality checks; `internal/corpus/action_hint.go` is the sole typed-const definition site (verified by `TestActionHintTypeIsWatchAndBlockOnly`, a standing source-grep gate). |
| SC-3 | `docs/THREAT-MODEL.md` §"Fleet Push Containment" names honest time-to-containment scope + first-slice residual risks | ✓ VERIFIED | `docs/THREAT-MODEL.md` §15 "Fleet Push Containment (v1.6.0)" (line 1529) exists: 7-route surface table, 3 named trust boundaries, an explicit "Honest time-to-containment framing" subsection stating fleet push is "faster containment... within an opted-in fleet only" and "explicitly not a broader or more authoritative catalog than OSV, Socket, or Bumblebee," a "Findings fixed this phase" table (S1/S2/T-36-FP all marked CLOSED), and a "Residual risks" list naming overlay-entry signing deferral (warn-tier), no CRL/OCSP, in-memory ingest-side replay set, and the org-key single-point-of-trust. §1 gained 4 new attack-surface rows; §8 gained a new destructive-action subsection; §11 was refreshed from v1.1.0 to v1.5.0 framing. |
| SC-4 | Blast-radius audit: no `auto_purge` endpoint in aggregator mux; `corpus-signing.key` ≠ enrollment key; org key runtime-loaded from self-protected StateDir, never committed; five §8 guards hold simultaneously | ✓ VERIFIED | `TestAggregatorMuxHasNoDestructiveEndpoint` (aggregator/blast_radius_test.go), `TestAggregateHasNoQuarantineImport`, `TestOrgSigningKeyNotCommitted` — all standing, no build tag — **PASS**. Three-key separation: `TestEnrollmentKeyPathDistinct` + `TestPushUsesEnrollmentKeyNotCorpusSigningKey` (internal/corpus) — **PASS**. Org key loaded via `corpus.LoadOrCreateSigningKey(cfg.OrgSigningKeyPath)` (server.go:241), config-driven under StateDir, no committed PEM (grep-gated). Five-guard audit-summary comment block in `cmd/beekeeper/blast_radius_test.go` enumerates each guard's enforcement/citation site (grep-locatable, not one-time prose). |

**Score:** 4/4 truths verified (0 present, behavior-unverified)

### D-01 Fork Outcome (S1 + S2 + E2E-surfaced T-36-FP)

| Item | Status | Evidence |
|------|--------|----------|
| S1 — CN allowlist two-gate + `AddIfAbsentOrRevoked`, 409 on active-CN re-enroll | ✓ VERIFIED | `internal/aggregate/allowlist.go` (new type), `server.go` `handleEnroll` gates on `csr.Subject.CommonName` against `s.allowlist` (403 if not allowlisted) before calling `AddIfAbsentOrRevoked` (`store.go:153`, returns `errActiveEnrollmentExists` → 409, zero state mutation). Adversarial suite `internal/aggregate/enroll_security_test.go`. Ran `TestEnrollRejectsNonAllowlistedCN`, `TestEnrollRejectsReenrollActiveCN`: **PASS**. |
| S2 — rate-limit before verify/nonce-insert | ✓ VERIFIED | `push_handler.go`: `rateLimiter.Allow(cn)` runs immediately after `cn := leaf.Subject.CommonName` (line ~104), before the enrolled/revoked check, `VerifyEnvelopeSignature`, and `seenNonces.SeenThenAdd`. `AllowAt(machineID, now)` deterministic seam added to `ratelimit.go`. Ran `TestHandlePushRateLimitPrecedesVerify`, `TestMachineRateLimiterAllowAtDeterministic`: **PASS** (429-before-401 ordering proven deterministically, not by a real-time race). |
| T-36-FP — `buildTLSConfig` presents `[leaf, CA]` + distinct-cert regression test | ✓ VERIFIED | `internal/aggregate/server.go` `buildTLSConfig` (line 155) appends the CA's DER to `cert.Certificate`, fails closed if the CA PEM has no `CERTIFICATE` block. New `internal/aggregate/server_chain_test.go`. Ran `TestBuildTLSConfigPresentsCAInChain`, `TestBuildTLSConfigNoCACertBlockFailsClosed`, `TestCAFingerprintEnrollmentSucceedsAgainstDistinctCertChain`, `TestCAFingerprintEnrollmentWrongFingerprintRejected`: **all PASS**. This was a genuine release-blocker discovered by the E2E itself (36-04), test-side-workaround-only in 36-04, then production-fixed in 36-07 — the E2E now drives the real single CA-fingerprint enrollment path with no workaround (confirmed: `fleet_two_machine_e2e_test.go` no longer computes a separate serving-leaf fingerprint). |

### Required Artifacts

| Artifact | Expected | Status | Details |
|----------|----------|--------|---------|
| `internal/config/layered.go` | `mergePushConfig` preserves `OrgSigningPublicKeyPath` | ✓ VERIFIED | Field clause present (line 1049); `TestMergePushConfigPreservesOrgSigningPublicKeyPath` (3 subtests) — ran, PASS |
| `cmd/beekeeper/main.go` | `fetchAndPinOrgKeyFn` wired into `maybeStartSSESubscribe` | ✓ VERIFIED | Seam var + call site present (lines 117, 190); `TestMaybeStartSSESubscribePinsOrgKey` — ran, PASS |
| `internal/aggregate/allowlist.go` | Owner-only persisted CN allowlist | ✓ VERIFIED | New file, mirrors `Store`'s atomic-write pattern |
| `internal/aggregate/store.go` | `AddIfAbsentOrRevoked` | ✓ VERIFIED | Present, rejects active-CN re-enroll |
| `internal/aggregate/ratelimit.go` | `AllowAt(machineID, now)` | ✓ VERIFIED | Present, wall-clock-free |
| `internal/aggregate/push_handler.go` | Rate-limit reordered before verify | ✓ VERIFIED | Confirmed at line ~104, doc comment matches code order |
| `cmd/beekeeper/fleet_two_machine_e2e_test.go` | `TestTwoMachineFleetContainmentE2E` | ✓ VERIFIED | Exists, `//go:build e2e`, ran directly — PASS |
| `.github/workflows/ci.yml` | `e2e-fleet` job in `release-gate.needs` | ✓ VERIFIED | Confirmed lines 259, 369 |
| `internal/corpus/blast_radius_test.go` | SDEF-03 sender-tier adversarial tests | ✓ VERIFIED | Ran named tests — PASS |
| `internal/aggregate/blast_radius_test.go` | SDEF-03/06 aggregator-tier tests | ✓ VERIFIED | Ran named tests — PASS |
| `cmd/beekeeper/blast_radius_test.go` | SDEF-03/06 receiver-tier tests + 5-guard summary | ✓ VERIFIED | Ran named tests — PASS |
| `internal/aggregate/server_chain_test.go` | Distinct-cert TLS chain regression suite | ✓ VERIFIED | Ran named tests — PASS |
| `docs/THREAT-MODEL.md` | §15 Fleet Push Containment | ✓ VERIFIED | Read in full — matches SC-3 |

### Key Link Verification

| From | To | Via | Status | Details |
|------|----|----|--------|---------|
| `.github/workflows/ci.yml` `e2e-fleet` | `cmd/beekeeper/fleet_two_machine_e2e_test.go` | `go test -tags e2e -run TestTwoMachineFleetContainmentE2E` | WIRED | Confirmed in workflow file; test itself internally builds the subprocess binary with `-tags beekeeperhomeoverride` |
| `release-gate` job | `e2e-fleet` job | `needs:` list | WIRED | `needs: [fuzz, ..., e2e, e2e-fleet]` (line 369) |
| `maybeStartSSESubscribe` | `corpus.FetchAndPinOrgKey` | `fetchAndPinOrgKeyFn` seam, called before nonce-store open | WIRED | Confirmed call site + ordering |
| `handleEnroll` | `Allowlist.Allowed` | CN-gate check before `SignCSR`/`AddIfAbsentOrRevoked` | WIRED | Confirmed order in server.go |

### Behavioral Spot-Checks / Direct Test Execution

| Behavior | Command | Result | Status |
|----------|---------|--------|--------|
| Two-machine E2E containment + replay-rejection | `go test -tags e2e -run TestTwoMachineFleetContainmentE2E ./cmd/beekeeper/... -count=1 -v` | PASS (47.82s), 3/3 subtests green | ✓ PASS |
| S1 adversarial (allowlist gate, active-CN reject) | named tests, `internal/aggregate` | PASS | ✓ PASS |
| S2 ordering proof (429-before-401, deterministic) | named tests, `internal/aggregate` | PASS | ✓ PASS |
| T-36-FP TLS chain fix (config-shape + handshake-level) | named tests, `internal/aggregate` | PASS | ✓ PASS |
| SDEF-03 triple-reject (sender/aggregator/receiver) | named tests across 3 packages | PASS | ✓ PASS |
| SDEF-06 standing gates (mux/import/key) | named tests, `internal/aggregate` | PASS | ✓ PASS |
| Config-merge + org-key-pin regression (36-01) | named tests, `internal/config` + `cmd/beekeeper` | PASS | ✓ PASS |
| `go build ./...` | — | clean | ✓ PASS |
| `go vet ./...` | — | clean | ✓ PASS |
| `govulncheck ./...` | — | "No vulnerabilities found" | ✓ PASS |
| Full test suite (`go test ./... -count=1`) | ran once | all packages `ok` | ✓ PASS |
| Coverage floor `internal/aggregate` | `go test ./internal/aggregate/... -cover` | 81.8% (≥80 floor) | ✓ PASS |
| Coverage floor `internal/corpus` | `go test ./internal/corpus/... -cover` | 88.3% (≥88 floor) | ✓ PASS |

### Requirements Coverage

| Requirement | Source Plan | Description | Status | Evidence |
|-------------|-------------|--------------|--------|----------|
| SDEF-03 | 36-05 | auto_purge unrepresentable/unacceptable at all 3 tiers | ✓ SATISFIED (code) | See SC-2 above. **REQUIREMENTS.md checkbox not updated** (still `[ ]`) — see Anti-Patterns/Gaps below. |
| SDEF-04 | 36-01, 36-02, 36-03, 36-04, 36-07 | Two-machine E2E containment + aggregator-restart replay-rejection release gate | ✓ SATISFIED (code) | See SC-1 above. **REQUIREMENTS.md checkbox not updated** (still `[ ]`). |
| SDEF-05 | 36-06 | THREAT-MODEL honest framing + residual risks | ✓ SATISFIED | See SC-3 above. REQUIREMENTS.md correctly marks this `[x]` (commit `f4a002b`). |
| SDEF-06 | 36-05 | Blast-radius audit, 5 guards hold simultaneously | ✓ SATISFIED (code) | See SC-4 above. **REQUIREMENTS.md checkbox not updated** (still `[ ]`). |

### Anti-Patterns Found

| File | Line | Pattern | Severity | Impact |
|------|------|---------|----------|--------|
| `.planning/REQUIREMENTS.md` | 61-64 | SDEF-03, SDEF-04, SDEF-06 checkboxes remain `[ ]` and the summary table (lines 128-131) still lists them "Pending", despite the functional work being complete and verified in code across 6 of the 7 phase-36 plans. Only the 36-06 plan's commit (`f4a002b`) updated REQUIREMENTS.md (for SDEF-05 only). No later plan (36-04, 36-05, 36-07) or phase-completion commit closed the other three checkboxes. | ⚠️ Warning (process/tracking gap, not a functional gap) | Does not block the phase goal — all four roadmap success criteria are independently verified true in the shipped code and passing tests. But it is a real documentation-accuracy defect: a future `/gsd-audit-milestone` or a maintainer reading REQUIREMENTS.md would see 3 of 4 phase-36 requirements as "Pending" and could wrongly conclude the release gate is incomplete, or the milestone-close step could silently carry stale checkboxes forward. Recommend a follow-up commit to check off SDEF-03/04/06 and update the summary table before closing the v1.6.0 milestone. |

No TBD/FIXME/XXX debt markers were found in any of the files this phase modified. No stub patterns (empty handlers, static-empty API returns, hardcoded-empty rendered props) were found — every artifact inspected performs the real production logic it claims to.

### Human Verification Required

None. All four roadmap success criteria and the D-01 fork items are either directly grep/read-verifiable in source or were behaviorally proven by running the actual named tests (including the full two-machine E2E, not just checking that it compiles).

### Gaps Summary

No blocking gaps. All four ROADMAP.md Phase 36 success criteria are independently verified true in the current codebase:

1. The two-machine E2E (`TestTwoMachineFleetContainmentE2E`) exists, passes when run directly, and is wired into the `e2e-fleet` CI release-gate job which is in `release-gate`'s `needs:` list — SDEF-04 delivered, including the aggregator-restart replay-rejection assertion with a byte-for-byte zero-mutation check.
2. `auto_purge`/destructive `action_hint` rejection is proven independently at sender, aggregator, and receiver by adversarial tests that assert zero state mutation — SDEF-03 delivered.
3. `docs/THREAT-MODEL.md` §15 gives an honest, non-overclaiming time-to-containment framing and names the residual risks precisely — SDEF-05 delivered.
4. The blast-radius audit is a set of standing (default-suite, no build tag) executable gates, not one-time prose, covering the no-destructive-endpoint, three-key-separation, and org-key-not-committed checks, plus a grep-locatable five-guard summary — SDEF-06 delivered.

The D-01 fork (fix S1 + S2 now) was honored in full, and a genuine third finding the E2E itself surfaced (T-36-FP, the enrollment CA-fingerprint chain-presentation bug) was also fixed in production code (36-07) rather than left as a test-side workaround — the E2E now drives the real, unworked-around enrollment path.

The only finding is a non-blocking process gap: `.planning/REQUIREMENTS.md`'s checkboxes for SDEF-03, SDEF-04, and SDEF-06 were never flipped to `[x]` despite the underlying work being complete (only SDEF-05's checkbox was updated, in the 36-06 commit). Recommend closing this out with a small follow-up commit before the v1.6.0 milestone is archived, so the requirements tracking file is not a false negative for future audits.

---

_Verified: 2026-07-08T09:31:39Z_
_Verifier: Claude (gsd-verifier)_
