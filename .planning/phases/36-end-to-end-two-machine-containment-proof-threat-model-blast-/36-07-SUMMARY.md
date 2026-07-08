---
phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast-
plan: 07
subsystem: aggregate
tags: [mtls, enrollment, tls-chain, fingerprint-pin, gap-closure, e2e, threat-model]

# Dependency graph
requires:
  - phase: 36-04
    provides: "The two-machine E2E that first drove the real, distinct-CA-and-serving-cert enrollment path and surfaced the release-blocker this plan fixes; the SUMMARY's 'Threat Flags' documenting the serving-leaf-fingerprint workaround this plan removes"
  - phase: 36-06
    provides: "docs/THREAT-MODEL.md section 15 'Fleet Push Containment' structure this plan corrects (trust boundary #3, Findings-fixed table)"
provides:
  - "internal/aggregate/server.go buildTLSConfig presents [servingLeaf, CA] in every TLS handshake, not just the serving leaf"
  - "internal/aggregate/server_chain_test.go distinct-cert regression suite: config-shape assertion (chain length 2, CA fingerprint match) + handshake-level proof via the real corpus.Enroll client (succeeds with the correct CA fingerprint, rejected with a wrong one), plus a fail-closed test for a CA PEM with no CERTIFICATE block"
  - "cmd/beekeeper/fleet_two_machine_e2e_test.go drives the real, shipped CA-fingerprint enrollment path end to end (single fingerprint value for both the TLS pin and the typed confirmation) — no serving-leaf workaround"
  - "docs/THREAT-MODEL.md section 15 trust boundary #3 accurately describes the leaf+CA chain presentation and credits T-36-FP as a closed finding"
affects: [v1.6.0-release-gate, fleet-push-enrollment, threat-model-accuracy]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Fail-closed chain construction: buildTLSConfig returns an error (never silently omits the CA) if the CA cert PEM has no CERTIFICATE block, mirroring the existing fail-closed convention on the ClientCAs pool build a few lines below it"
    - "Handshake-level regression testing via the real client path: rather than re-implementing the unexported corpus.buildEnrollmentTLSConfig logic inside internal/aggregate's test package, the regression test drives the exported corpus.Enroll end-to-end against a listener built from the real buildTLSConfig — proving the actual shipped client and server code paths interoperate, not a test-only approximation of either"

key-files:
  created:
    - internal/aggregate/server_chain_test.go
  modified:
    - internal/aggregate/server.go
    - cmd/beekeeper/fleet_two_machine_e2e_test.go
    - docs/THREAT-MODEL.md

key-decisions:
  - "The regression test package (internal/aggregate) imports internal/corpus and calls the exported corpus.Enroll function rather than duplicating buildEnrollmentTLSConfig's fingerprint-matching logic inline — this exercises the real production client code, not a copy that could silently drift from it"
  - "The E2E's two separate fingerprint values (servingCertFingerprint for the TLS pin, realCACertFingerprint for the typed confirmation) collapsed into one caFingerprint variable used for both --ca-fingerprint and the piped stdin confirmation, matching exactly what a real operator running 'beekeeper enroll' off aggregate init's single advertised value would do"
  - "THREAT-MODEL §15 gets a new T-36-FP row in the 'Findings fixed this phase' table (parallel to S1/S2) rather than only prose in trust boundary #3 — for consistency with the document's honesty convention of naming every fixed gap in the same structured place, even though T-36-FP was caught by the E2E rather than the pre-phase36 audit"

patterns-established:
  - "When a plan's <threat_model> block names a specific new threat ID (T-36-FP here), thread that same ID through the THREAT-MODEL.md prose AND the structured findings table so future audits can grep one identifier across both the code-level threat_model annotation and the doc"

requirements-completed: [SDEF-04, SDEF-05]

# Metrics
duration: 55min
completed: 2026-07-08
status: complete
---

# Phase 36 Plan 07: Fix Enrollment Fingerprint-Pin (Aggregator CA-Chain Presentation) Summary

**Fixed a release-blocker the two-machine E2E surfaced: `buildTLSConfig` now presents `[serving-leaf, CA]` in every aggregator TLS handshake (was leaf-only), so the operator-confirmed CA fingerprint enrollment client actually validates against a real, distinct-cert deployment instead of always failing.**

## Performance

- **Duration:** ~55 min
- **Tasks:** 3 completed
- **Files modified:** 3 modified, 1 created

## Accomplishments

- `buildTLSConfig` (`internal/aggregate/server.go`) now appends the org CA's DER to the presented `tls.Certificate.Certificate` chain, fail-closed if the CA PEM has no `CERTIFICATE` block — no change to `ClientAuth`, `ClientCAs`, `MinVersion`, or `InsecureSkipVerify` (still never set on the server side).
- New `internal/aggregate/server_chain_test.go` proves the fix at two levels using DISTINCT CA + serving certs (`newTestCerts`, never the self-signed single-cert double that masked the bug): a config-shape assertion (chain length 2, second entry's SPKI fingerprint == the CA fingerprint `aggregate init` advertises) and a handshake-level proof that a real `corpus.Enroll` client pinned to the CA fingerprint completes enrollment end to end, while a wrong fingerprint is rejected with no cert files written.
- `cmd/beekeeper/fleet_two_machine_e2e_test.go` no longer computes or pins a separate serving-leaf fingerprint; both machines now enroll with the single CA fingerprint `aggregate init` advertises, exactly matching the real operator UX. The aggregator-restart replay-rejection assertion (`AggregatorRestart_ReplayRejectedByDurableNonceStore`) is unchanged and still passes.
- `docs/THREAT-MODEL.md` §15 trust boundary #3 ("Enrollment CA fingerprint-pin TOFU") now states the actual chain-presentation mechanism and credits the gap as T-36-FP, closed this phase, in both the prose and the "Findings fixed this phase" table alongside S1/S2.

## Task Commits

Each task was committed atomically:

1. **Task 1: Present the org CA in the aggregator serving chain + distinct-cert regression test** - `52358de` (fix)
2. **Task 2: Drive the real CA-fingerprint enrollment path in the two-machine E2E** - `f475b82` (test)
3. **Task 3: Correct THREAT-MODEL §15 to reflect the CA-chain presentation** - `9d6638e` (docs)

_No plan-metadata commit — the orchestrator owns STATE.md/ROADMAP.md updates for this run; this SUMMARY.md is committed separately by the orchestrator's post-wave flow, not by this executor._

## Files Created/Modified

- `internal/aggregate/server.go` - `buildTLSConfig` appends the CA's DER to the presented chain; fails closed on a missing `CERTIFICATE` block
- `internal/aggregate/server_chain_test.go` (new) - distinct-cert config-shape test, fail-closed test, handshake-level success/failure tests via the real `corpus.Enroll` client
- `cmd/beekeeper/fleet_two_machine_e2e_test.go` - replaced the serving-leaf-fingerprint workaround with the real single-CA-fingerprint enrollment path for both machines
- `docs/THREAT-MODEL.md` - §15 trust boundary #3 corrected; new T-36-FP row in "Findings fixed this phase"; header remediation-date line and intro paragraph updated to name the third fix

## Decisions Made

- Used the real, exported `corpus.Enroll` in the new regression test instead of reimplementing `buildEnrollmentTLSConfig`'s matching logic locally, so the test exercises the actual production client path and cannot silently drift from it.
- Collapsed the E2E's two divergent fingerprint values into one `caFingerprint`, matching the real single-value operator workflow now that the underlying bug is fixed.
- Added a T-36-FP row to THREAT-MODEL's structured findings table (not just prose) for consistency with the document's existing S1/S2 honesty convention, even though this finding came from the E2E rather than the pre-phase36 audit.

## Deviations from Plan

None - plan executed exactly as written. All three tasks matched their `<action>` and `<acceptance_criteria>` blocks; no Rule 1-4 deviations were needed.

## Verification Results

- `go build ./...` - clean
- `go vet ./...` - clean
- `go test ./internal/aggregate/... -count=1` - PASS, including the 4 new regression tests (`TestBuildTLSConfigPresentsCAInChain`, `TestBuildTLSConfigNoCACertBlockFailsClosed`, `TestCAFingerprintEnrollmentSucceedsAgainstDistinctCertChain`, `TestCAFingerprintEnrollmentWrongFingerprintRejected`)
- `go build -tags 'e2e beekeeperhomeoverride' ./cmd/beekeeper/...` + `go vet` (same tags) - clean
- `go test -tags 'e2e beekeeperhomeoverride' -run TestTwoMachineFleetContainmentE2E ./cmd/beekeeper/ -count=1` - PASS (44.16s), driving the real CA-fingerprint path for both machines; `AggregatorRestart_ReplayRejectedByDurableNonceStore` subtest still passes
- `go test ./internal/aggregate/... ./internal/corpus/... ./cmd/beekeeper/... -count=1` (full, non-e2e) - all green, including `blast_radius_test.go` gates in all three packages
- `grep -rn "InsecureSkipVerify: true" internal/ cmd/` - exactly two sites, both pre-existing (`internal/corpus/enroll_flow.go` paired with `VerifyPeerCertificate`; `cmd/beekeeper/fleet_two_machine_e2e_test.go`'s readiness-probe client). No new site introduced.

## Known Stubs

None - no stubs introduced.

## Threat Flags

None - this plan closes a threat (T-36-FP) rather than introducing new surface; no files created/modified introduce network endpoints, auth paths, file-access patterns, or schema changes outside what the plan's `<threat_model>` block already scoped.

## Self-Check: PASSED

- FOUND: `internal/aggregate/server.go` (modified, buildTLSConfig fix present)
- FOUND: `internal/aggregate/server_chain_test.go` (created)
- FOUND: `cmd/beekeeper/fleet_two_machine_e2e_test.go` (modified)
- FOUND: `docs/THREAT-MODEL.md` (modified)
- FOUND: commit `52358de` (fix(36-07): present [serving-leaf, CA] chain in aggregator TLS listener)
- FOUND: commit `f475b82` (test(36-07): drive the real CA-fingerprint enrollment path in the E2E)
- FOUND: commit `9d6638e` (docs(36-07): correct THREAT-MODEL §15 for the CA-chain presentation fix)
