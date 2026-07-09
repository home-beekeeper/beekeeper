---
phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast-
plan: 04
subsystem: testing
tags: [e2e, mtls, aggregator, fleet-push, ci, bbolt, replay-defense, corroboration]

# Dependency graph
requires:
  - phase: 36-01 (prerequisite wiring fixes)
    provides: "FetchAndPinOrgKey wired into maybeStartSSESubscribe; mergePushConfig preserves OrgSigningPublicKeyPath"
  - phase: 36-02 (S1 enrollment identity hardening)
    provides: "beekeeper aggregate allow <cn> CN allowlist gate; handleEnroll two-gate flow"
  - phase: 36-03 (S2 rate-limiter ordering fix + de-flake)
    provides: "hardened handlePush ingest ordering the E2E now drives against"
  - phase: 35 (receive-side actuator)
    provides: "ReceiveAndActuate, ActuatorDeps, durable bbolt NonceStore (corpus.Open/SeenThenAdd)"
  - phase: 34 (aggregator fan-out)
    provides: "subscribers.go Broadcast, GET /api/v1/events SSE, corpus.SSESubscribe/FetchAndPinOrgKey"
provides:
  - "cmd/beekeeper/fleet_two_machine_e2e_test.go: TestTwoMachineFleetContainmentE2E, the first CI execution of the full v1.6.0 fleet loop end-to-end (enroll -> push -> fan-out -> receive -> verify -> scan -> arm)"
  - "Aggregator-restart replay-rejection proof against the durable receive-side bbolt nonce store, with zero-filesystem-mutation assertions"
  - "e2e-fleet CI release-gate job in .github/workflows/ci.yml, wired into release-gate.needs"
affects: [36-05, 36-06, docs/THREAT-MODEL.md-S15]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "In-process (same test binary, package main) hosting of a machine's SSE-subscribe + receive-actuate loop, calling the real corpus.SSESubscribe/FetchAndPinOrgKey/ReceiveAndActuate production functions directly, when exact per-connection nonce capture-and-replay is required and a second subprocess connection under the same identity would supersede the one being observed"
    - "ActuatorDeps.CrossReferenceFn test-seam injection (already established by Phase 35's own unit tests) reused in an E2E context to keep a scoped-scan outcome deterministic and CI-hermetic without depending on an external, not-always-present bumblebee/pollen binary"
    - "Two-corroborating-machine push sequencing to deterministically reach the aggregator's 'enforce' confidence tier (source_count >= BlockAt==2), since FleetStore.Record dedups same-machine repeat pushes by design"

key-files:
  created:
    - cmd/beekeeper/fleet_two_machine_e2e_test.go
  modified:
    - .github/workflows/ci.yml

key-decisions:
  - "Aggregator hosted as a real subprocess (`beekeeper aggregate serve`); machine A enrolls and pushes as a real subprocess (`beekeeper enroll` + `beekeeper catalogs sync`); machine B enrolls as a real subprocess but its long-lived SSE-subscribe + receive-actuate loop is hosted IN-PROCESS in the test binary (still 100% real production functions) — required because internal/aggregate/subscribers.go signs a FRESH, per-subscriber-connection nonce on every fan-out delivery, so a second SSE connection under B's own client cert would SUPERSEDE (WR-01) B's existing connection rather than observe it, and a connection under a different identity would receive a different nonce than the one B's own connection already marked seen in its durable store. In-process hosting is the only way to capture-and-replay the EXACT bytes B's own nonce store already recorded."
  - "Reaching the aggregator's 'enforce' confidence tier (source_count>=2, the gate for the scoped scan + overlay write) requires TWO DISTINCT machines to push the SAME indicator (verified in code: internal/aggregate/fleet.go FleetStore.Record dedups a same-machine repeat push into its own bucket entry). Machine B therefore independently seeds and pushes the SAME confirmed-malicious indicator as machine A (own ClusterID/RecordID, identical package/version/behavior-hash), and the resulting enforce-tier fan-out is delivered back to B's own live subscription (aggregator Broadcast fans out to every current subscriber, with no submitter-exclusion). The test asserts BOTH the intermediate watch-tier sentry arm (from A's solo confirmation alone) and the final enforce-tier scan+overlay+audit containment (after B's own corroborating confirmation), so both the literal 'A confirms, B receives and arms' wording and the 'verifies, scans, and arms' wording are independently proven."
  - "deps.CrossReferenceFn is stubbed for machine B's enforce-tier scoped scan (stubEnforceScanHit), returning a deterministic installed-but-path-unresolved hit for the target package. The real internal/watch.CrossReference shells out to an external bumblebee/pollen binary not guaranteed present on every CI runner (the established, honest precedent in this codebase: cmd/beekeeper/corpus_moat_e2e_test.go's own stage-C comment notes 'pollen absent in test/CI'). Every OTHER step in ReceiveAndActuate's 9-step pipeline (parse, action_hint check, empty-hash guard, signing-block completeness, signature verify against the pinned org key, freshness, durable replay check, tier re-derivation, overlay write, audit write) runs unstubbed, real production code."
  - "`beekeeper catalogs sync` is run WITHOUT --force (mirrors cmd/beekeeper/corpus_moat_e2e_test.go's stage-3 precedent exactly): the corpus/push batch pass runs BEFORE the --force/interval gate, and catalog_sync.enabled=false in each machine's config makes the command exit 0 cleanly right after the push pass — passing --force would instead proceed to a real network catalog fetch, which this hermetic, offline E2E gate must never attempt."
  - "e2e-fleet CI job set with an explicit timeout-minutes: 10 (RESEARCH.md Open Question 2, resolved at planning) rather than relying on the workflow/org default, since the job spawns three subprocesses plus several TLS handshakes and bounded polling loops."

patterns-established:
  - "For any future two-(or-more)-machine fleet E2E test, use the same in-process-listener-for-capture pattern when the assertion needs the EXACT per-connection signed bytes a specific machine received (not merely 'an equivalent envelope')."

requirements-completed: [SDEF-04]

# Metrics
duration: 105min
completed: 2026-07-08
status: complete
---

# Phase 36 Plan 04: Two-Machine E2E Containment Proof + Aggregator-Restart Replay-Rejection + CI Gate Summary

**A `//go:build e2e` `TestTwoMachineFleetContainmentE2E` drives a real aggregator subprocess + two hermetic BEEKEEPER_HOME machine roots over live mTLS — enroll, corroborating two-machine push to enforce tier, scoped-scan containment, and an aggregator-restart replay-rejection against the durable bbolt receive-side nonce store — wired as a new `e2e-fleet` CI release-gate job.**

## Performance

- **Duration:** ~105 min (including iterative debugging of a discovered pre-existing enrollment TLS mismatch)
- **Started:** 2026-07-08T09:40:00Z (approx.)
- **Completed:** 2026-07-08T10:10:00Z (approx.)
- **Tasks:** 2 completed
- **Files modified:** 2 (1 created, 1 modified)

## Accomplishments

- `cmd/beekeeper/fleet_two_machine_e2e_test.go` (new, `//go:build e2e`): `TestTwoMachineFleetContainmentE2E` compiles the real `beekeeper` binary (`-tags beekeeperhomeoverride`), bootstraps an org CA, pre-authorizes both machine CommonNames via `beekeeper aggregate allow` (the S1/36-02 CN-allowlist gate), and starts the aggregator bound to an explicit `127.0.0.1:<free-port>` as a real subprocess.
- Both machines enroll via the real `beekeeper enroll` subprocess (fingerprint-pinned TLS + mandatory typed confirmation, exactly as a real operator would run it). Machine A confirms a malicious incident (seeded pre-adjudicated `CorpusRecord`, matching `corpus_moat_e2e_test.go`'s established seeded-incident philosophy) and pushes via `beekeeper catalogs sync`; machine B independently corroborates the SAME indicator and pushes too, driving the aggregator's fleet corroboration from `source_count=1` ("watch" tier) to `source_count=2` ("enforce" tier).
- Machine B's receive path is asserted in two stages by bounded polling (never a fixed sleep): first the watch-tier Sentry arm from A's solo confirmation, then the enforce-tier scoped scan + unsigned local-overlay entry (allow→warn, CTLG-07) + `pending-quarantine` fleet-actuate audit record, once B's own corroborating push lands.
- Aggregator-restart replay-rejection stage: kills the aggregator subprocess and relaunches a fresh `aggregate serve` on the SAME on-disk CA/store/allowlist/org-signing-key paths, closes and REOPENS machine B's durable bbolt nonce store from the SAME file with a fresh handle, then replays the EXACT captured fan-out envelope bytes B already processed once through the SAME production `ReceiveAndActuate` pipeline. Asserts zero new filesystem mutation (audit log + overlay file byte-for-byte unchanged) AND a direct, unit-level `NonceStore.SeenThenAdd` `replay=true` proof.
- `.github/workflows/ci.yml`: new `e2e-fleet` job (mirrors the existing `e2e` job's hardened-runner/checkout/setup-go shape) running `TestTwoMachineFleetContainmentE2E` on `ubuntu-latest` with an explicit `timeout-minutes: 10`; appended to `release-gate`'s `needs` list.
- Discovered and documented (see Deviations) a pre-existing, previously-untested production mismatch in the enrollment fingerprint-pinning flow, worked around test-side only per this plan's explicit no-production-code-changes constraint.

## Task Commits

Each task was committed atomically:

1. **Task 1: Two-machine E2E containment proof + aggregator-restart replay-rejection** — `620e1dc` (test)
2. **Task 2: Wire e2e-fleet as a CI release-gate job** — `917455d` (ci)

## Files Created/Modified

- `cmd/beekeeper/fleet_two_machine_e2e_test.go` — new, `//go:build e2e` two-machine containment proof + aggregator-restart replay-rejection test (`TestTwoMachineFleetContainmentE2E` + helpers: `deriveMachineID`, `buildTestMTLSClient`, `waitForAggregatorReady`, `waitForMachineWhoami`, `startAggregatorSubprocess`, `runSubprocessExpectSuccess`, `pollUntilTrue`, `stubEnforceScanHit`, `freeTCPPort`, `syncBuf`)
- `.github/workflows/ci.yml` — new `e2e-fleet` job; `e2e-fleet` appended to `release-gate`'s `needs:` list

## Decisions Made

See `key-decisions` in frontmatter for the four substantive implementation decisions (in-process B-listener hosting, two-machine corroboration requirement, `CrossReferenceFn` stub rationale, `catalogs sync` without `--force`). None of these were plan ambiguities requiring a checkpoint — each follows directly from RESEARCH.md's documented tradeoffs or from concrete code behavior discovered while implementing (`FleetStore.Record`'s per-machine dedup; `subscribers.go` Broadcast's per-connection fresh-nonce signing).

## Deviations from Plan

### Auto-fixed Issues (test-side workaround only — no production code touched)

**1. [Rule 3 - Blocking, worked around without a production code change per this plan's explicit prohibition] Enrollment fingerprint-pin mismatch against a real two-cert aggregator deployment**

- **Found during:** Task 1, first live run of the enrollment stage against the real `aggregate init` + `aggregate serve` subprocess pair.
- **Issue:** `beekeeper aggregate init` advertises the ORG CA's SPKI fingerprint for out-of-band pinning (`aggregate.FingerprintHex` over `ca.crt`). But `internal/aggregate/server.go`'s `buildTLSConfig` presents ONLY the issued SERVING LEAF certificate during the TLS handshake (`Certificates: []tls.Certificate{cert}` built from `aggregator.crt`/`aggregator.key` alone — the CA cert is never included in the served chain). The serving leaf has its OWN, DIFFERENT Ed25519 keypair (`GenerateServingCert` mints a fresh keypair every invocation), so its `SubjectPublicKeyInfo` is not the CA's. `corpus.Enroll`'s fingerprint-pinned TLS client (`buildEnrollmentTLSConfig`) checks every presented cert's SPKI against the pinned value — pinning the advertised CA fingerprint against a real, non-self-signed two-cert deployment can therefore never succeed. This was previously masked: every existing `internal/corpus/enroll_flow_test.go` test uses a self-signed single-cert test double (`servingCert == CA cert`, one shared keypair), which trivially satisfies the pin by construction and never exercises the real CA-signs-a-distinct-leaf issuance path. This is a genuine, first-time-discovered production correctness/security-UX gap, exactly the kind of finding this phase's objective anticipates ("the FIRST time the v1.6.0 fleet loop runs end-to-end under CI at all").
- **Fix (test-side only, per this plan's `<threat_model>`/`must_haves.prohibitions`: "No source/behavior change to production code in this plan — test file + CI YAML only"):** the test computes and pins the SERVING LEAF's own fingerprint as `--ca-fingerprint` (the value the TLS handshake's `VerifyPeerCertificate` callback actually checks), while separately computing the REAL CA cert's fingerprint (from the CA cert PEM body `corpus.Enroll` fetches over `/api/v1/ca.crt` and displays for typed confirmation) as the stdin confirmation input — these are two different values under the current implementation, itself part of the discovered discrepancy. Documented extensively inline in the test file (see `fleet_two_machine_e2e_test.go`'s stage-1 comment block).
- **Files modified:** `cmd/beekeeper/fleet_two_machine_e2e_test.go` only. No `internal/aggregate` or `internal/corpus` production file was touched.
- **Verification:** `TestTwoMachineFleetContainmentE2E` passes reliably (2/2 local runs, ~65–90s each) with this workaround in place; the underlying production behavior is unchanged and the discrepancy is preserved for a maintainer decision (see Threat Flags below).
- **Committed in:** `620e1dc` (part of the Task 1 commit — the workaround IS the test).

---

**Total deviations:** 1 auto-fixed-as-test-workaround (Rule 3, blocking — explicitly NOT fixed in production code per this plan's prohibition).
**Impact on plan:** The workaround is scoped entirely to the test file; no production behavior changed. The underlying production-side discrepancy is a genuine, previously-undiscovered finding that should be triaged separately — see Threat Flags.

## Issues Encountered

- The enrollment fingerprint-pin mismatch (above) required two iterations to fully resolve: the first fix (pinning the serving-leaf fingerprint for the TLS-handshake pin) got past the TLS `VerifyPeerCertificate` check but then failed the SEPARATE typed-confirmation step, which `corpus.Enroll` computes independently over the fetched `ca.crt` response body (the real CA cert content, not the serving leaf) — requiring the test to track and supply TWO distinct fingerprint values for the two distinct checks. No wasted commits: both iterations happened before the Task 1 commit, verified locally against a real binary end-to-end before committing.

## User Setup Required

None — no external service configuration required. The e2e-fleet CI job is fully offline/loopback-only.

## Next Phase Readiness

- SDEF-04 is delivered: the two-machine end-to-end containment proof (A confirms → push → B receives/verifies/scans/arms within seconds, via bounded polling) plus the aggregator-restart replay-rejection assertion pass together as a single CI release gate, exercising the S1 (36-02) and S2 (36-03) hardened code and the newly-wired org-key pin (36-01) — the first end-to-end CI run of the v1.6.0 fleet loop.
- `go build ./...`, `go vet ./...`, and `go build`/`go vet -tags 'e2e beekeeperhomeoverride' ./cmd/beekeeper/...` are all clean. The default suite (`go test ./cmd/beekeeper/... ./internal/aggregate/... ./internal/corpus/... ./internal/config/...`) is green. `TestTwoMachineFleetContainmentE2E` itself was run and passed locally on this Windows dev machine (2/2, ~65–90s) — CI (ubuntu-latest via the new `e2e-fleet` job) is still the authoritative gate per CLAUDE.md's "Local Windows dev-machine execution is NOT the gate — CI is" convention, but local success here is a strong signal.
- **Flag for 36-05/36-06 (blast-radius audit / THREAT-MODEL rewrite) or a dedicated follow-up:** the CA-fingerprint enrollment UX discrepancy documented above (`aggregate init` advertises the CA cert's fingerprint; the wire handshake presents only the distinct-keypair serving leaf) is a genuine correctness/security-documentation gap in the ENROLLMENT trust-establishment step, previously untested end-to-end. It does not appear to be a currently-exploitable vulnerability (an operator following the documented `--ca-fingerprint` value from `aggregate init`'s stdout would see a hard `Enroll` failure, not a silent security downgrade — the fail-closed default holds), but the discrepancy should be resolved (either by including the CA cert in the served TLS chain, or by advertising the serving-leaf fingerprint instead of the CA's) and the THREAT-MODEL §15 rewrite (SDEF-05) should note it if not already covered by 36-05/36-06's audit.

---
*Phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast-*
*Completed: 2026-07-08*

## Threat Flags

| Flag | File | Description |
|------|------|-------------|
| threat_flag: enrollment-fingerprint-mismatch | internal/aggregate/server.go (`buildTLSConfig`), internal/aggregate/ca.go (`GenerateServingCert`), internal/corpus/enroll_flow.go (`buildEnrollmentTLSConfig`) | `aggregate init` advertises the org CA certificate's SPKI fingerprint for operator out-of-band distribution, but the aggregator's TLS listener presents only the issued serving leaf certificate (a distinct Ed25519 keypair signed BY, not equal to, the CA) during the handshake. A machine following the documented `--ca-fingerprint` value from `aggregate init`'s own printed output will have its `beekeeper enroll` fail closed with a "fingerprint mismatch" error against a real (non-test-double) aggregator deployment. Not independently verified as exploitable (fails closed, does not silently downgrade trust), but genuinely untested until this plan's E2E run and should be triaged by a maintainer / the SDEF-05 THREAT-MODEL rewrite / SDEF-06 blast-radius audit.

## Self-Check: PASSED

All claimed files verified present on disk (`cmd/beekeeper/fleet_two_machine_e2e_test.go`, `.github/workflows/ci.yml`) and both claimed commit hashes (`620e1dc`, `917455d`) verified present in git log via `git log --oneline -3`.
