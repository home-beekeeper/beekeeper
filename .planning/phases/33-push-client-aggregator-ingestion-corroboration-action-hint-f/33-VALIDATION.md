---
phase: 33
slug: push-client-aggregator-ingestion-corroboration-action-hint-fuzz-gate
status: planned
nyquist_compliant: true
wave_0_complete: true
created: 2026-07-06
---

# Phase 33 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution. Derived from the `## Validation Architecture` section of 33-RESEARCH.md; the per-task map is completed by the planner/executor.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | go test (Go 1.25+) |
| **Config file** | none — stdlib testing + existing fixtures |
| **Quick run command** | `go test ./internal/aggregate/... ./internal/corpus/... ./internal/policy/...` |
| **Full suite command** | `go build ./... && go vet ./... && go test ./...` |
| **Fuzz gate (SDEF-02)** | `go test -run=^$ -fuzz=Fuzz<InboundPushParser> -fuzztime=<CI budget> ./internal/aggregate/...` wired into ci.yml release gate |
| **Estimated runtime** | ~10–20 seconds (unit); fuzz per CI budget |

---

## Sampling Rate

- **After every task commit:** Run the quick command for the touched package(s)
- **After every plan wave:** Run the full suite command
- **Before `/gsd-verify-work`:** Full suite green + fuzz target green
- **Max feedback latency:** ~20 seconds (unit)

---

## Per-Task Verification Map

> Filled by the planner (one row per task) and kept current during execution. Requirements: PUSH-02, PUSH-03, AGG-03, AGG-04, AGG-07, SDEF-02.

| Task ID | Plan | Wave | Requirement | Threat Ref | Secure Behavior | Test Type | Automated Command | File Exists | Status |
|---------|------|------|-------------|------------|-----------------|-----------|-------------------|-------------|--------|
| 33-01-01 | 01 | 1 | PUSH-03 | T-33-01/02/03 | mTLS push config never skips verify; Issuer from cert CN; enrollment-key signing | unit | `go test ./internal/corpus/ -run 'TestPushTLSConfigNeverSkipsVerify\|TestMustReadCertCommonName\|TestBuildPushTLSConfigRejectsBadKeySize'` | ❌ this plan | ⬜ pending |
| 33-01-02 | 01 | 1 | PUSH-02, PUSH-03 | T-33-02/04 | no-op on empty URL; fail-open swallows all errors; all 4 signing fields populated | unit | `go test ./internal/corpus/ -run 'TestPushNewlyConfirmed*\|TestPushEnvelopeSigningBlockComplete\|TestPushUsesEnrollmentKeyNotCorpusSigningKey'` | ❌ this plan | ⬜ pending |
| 33-02-01 | 02 | 1 | SDEF-02 | T-33-05 | bounded decode, never panics, rejects oversized/over-count | unit | `go test ./internal/aggregate/ -run TestParsePushEnvelope` | ❌ this plan | ⬜ pending |
| 33-02-02 | 02 | 1 | SDEF-02 | T-33-06/07 | fuzz target no-panic on adversarial seed corpus (incl. action_hint smuggling) | fuzz | `go test -tags fuzz -run FuzzParsePushEnvelope ./internal/aggregate/` | ❌ this plan | ⬜ pending |
| 33-02-03 | 02 | 1 | SDEF-02 | T-33-07 | fuzz-push wired as blocking release gate | ci | `grep -q 'FuzzParsePushEnvelope' .github/workflows/ci.yml && grep -q 'fuzz-push,' .github/workflows/ci.yml` | ❌ this plan | ⬜ pending |
| 33-03-01 | 03 | 1 | AGG-04 | T-33-08/10 | O-1 behavior-hash indicator key; Record via pure CorroborateOutcome | unit | `go test ./internal/aggregate/ -run 'TestIndicatorKey\|TestFleetStoreRecord'` | ❌ this plan | ⬜ pending |
| 33-03-02 | 03 | 1 | AGG-04 | T-33-08/09 | 2 machines→source_count 2; same-machine dedup; behavior divergence no-corroborate | unit | `go test ./internal/aggregate/ -run TestFleetStore -race` | ❌ this plan | ⬜ pending |
| 33-04-01 | 04 | 1 | AGG-04 | T-33-SC | golang.org/x/time added; bbolt absent | build | `grep -q 'golang.org/x/time' go.mod && ! grep -q 'bbolt' go.mod && go build ./...` | ❌ this plan | ⬜ pending |
| 33-04-02 | 04 | 1 | AGG-04, AGG-07 | T-33-11/12 | 1/s burst 5 per machine; lazy limiter map | unit | `go test ./internal/aggregate/ -run TestRateLimiter` | ❌ this plan | ⬜ pending |
| 33-04-03 | 04 | 1 | AGG-07 | T-33-11 | burst-then-429; per-machine isolation (SC-5) | unit | `go test ./internal/aggregate/ -run TestRateLimiter -race` | ❌ this plan | ⬜ pending |
| 33-05-01 | 05 | 2 | AGG-03 | T-33-13/17 | signingBlockComplete before verify; freshness const (O-5); seen-nonce set (O-4) | unit | `go test ./internal/aggregate/ -run 'TestSigningBlockComplete\|TestEnvelopeFresh\|TestSeenNonce'` | ❌ this plan | ⬜ pending |
| 33-05-02 | 05 | 2 | AGG-03, AGG-07, AGG-04 | T-33-13..19 | ordered validate→verify(O-3)→freshness→replay→rate-limit→corroborate; /api/v1/push route | build | `go build ./internal/aggregate/... && go vet ./internal/aggregate/...` | ❌ this plan | ⬜ pending |
| 33-05-03 | 05 | 2 | AGG-03, AGG-07, AGG-04, SDEF-02 | T-33-13..19 | every reject path mutates zero state; 2-machine corroboration + 429 over mTLS | integration | `go test ./internal/aggregate/ -run TestHandlePush` | ❌ this plan | ⬜ pending |
| 33-06-01 | 06 | 2 | PUSH-03 | T-33-22/23 | pushed-clusters sidecar (O-8): load/mark/prune, owner-only, outside frozen schema | unit | `go test ./internal/corpus/ -run TestPushedClusters` | ❌ this plan | ⬜ pending |
| 33-06-02 | 06 | 2 | PUSH-02, PUSH-03 | T-33-20/21 | off-hot-path wiring; fail-open never returns err; no-op when unset | build | `go build ./cmd/... && go vet ./cmd/beekeeper/... && grep -q 'PushNewlyConfirmed' cmd/beekeeper/catalogs_daemon.go` | ❌ this plan | ⬜ pending |
| 33-06-03 | 06 | 2 | PUSH-02 | T-33-20/21 | exactly one push across two sync runs (idempotent); zero pushes when unset | unit | `go test ./internal/corpus/ -run 'TestPushedClusters\|TestPushNewlyConfirmedIdempotentAcrossSyncRuns\|TestPushPassNoOp'` | ❌ this plan | ⬜ pending |

*Status: ⬜ pending · ✅ green · ❌ red · ⚠️ flaky*

---

## Wave 0 Requirements

Each plan creates its own test file alongside the code it produces (tests-first via `tdd="true"` behavior blocks), so there is no separate Wave 0 plan — the two flagged gaps are satisfied inside the plans that need them:

- [x] Inbound-push-parser fuzz target (SDEF-02) → created in plan 33-02 (`FuzzParsePushEnvelope`, `internal/aggregate/push_parser_fuzz_test.go`), wired to `ci.yml` release gate.
- [x] Two-machine corroboration fixture (source_count increment across distinct machine identities) → unit fixture in plan 33-03 (`TestFleetStoreCorroborationTwoMachines`) + mTLS httptest integration in plan 33-05 (`TestHandlePushCorroborationTwoMachines`).

*Existing Go test infrastructure otherwise covers this phase (stdlib testing + native fuzzing + httptest mTLS).*

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual | Test Instructions |
|----------|-------------|------------|-------------------|
| Full two-machine live push→corroborate→429 over real mTLS | AGG-03/04 | Real network + two enrolled identities | Deferred to Phase 36 E2E; Phase 33 proves it via httptest + in-process mTLS |

*Automated coverage is the norm; the full two-machine live proof is intentionally Phase 36.*

---

## Validation Sign-Off

- [x] All tasks have `<automated>` verify (each task creates its own test in the same plan; no MISSING references remain)
- [x] Sampling continuity: no 3 consecutive tasks without automated verify
- [x] Wave 0 covers all MISSING references (fuzz target created in 33-02; two-machine fixture in 33-03/33-05)
- [x] No watch-mode flags
- [x] Feedback latency < 20s (targeted `-run` commands per package)
- [x] `nyquist_compliant: true` set in frontmatter

**Approval:** planner-approved 2026-07-06 (pending plan-checker)
