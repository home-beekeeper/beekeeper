---
phase: 36
slug: end-to-end-two-machine-containment-proof-threat-model-blast-radius-audit
status: approved
nyquist_compliant: true
wave_0_complete: true
created: 2026-07-08
---

# Phase 36 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | Go `go test` (Go 1.25.11 toolchain) |
| **Config file** | none — standard `go test`; E2E behind `//go:build e2e` + `beekeeperhomeoverride` |
| **Quick run command** | `go test ./internal/aggregate/... ./internal/corpus/... ./internal/config/...` |
| **Full suite command** | `go test ./... && go vet ./...` |
| **E2E gate command** | `go test -tags 'e2e beekeeperhomeoverride' -run TestTwoMachineContainment ./cmd/beekeeper/` |
| **Estimated runtime** | ~90s quick / ~5-8 min full+e2e |

---

## Sampling Rate

- **After every task commit:** Run the quick command for the touched package(s).
- **After every plan wave:** Run the full suite command.
- **Before `/gsd-verify-work`:** Full suite + the E2E gate must be green; `govulncheck ./...` clean; coverage floors (aggregate 80 / corpus 88) held.
- **Max feedback latency:** ~90 seconds (quick); the two-machine E2E and `-race` matrix run in CI (no cgo on the Windows dev box).

---

## Per-Task Verification Map

> The planner fills concrete task IDs + threat refs via each PLAN.md's `must_haves` and `<verify>` blocks. The load-bearing validation surfaces this phase are:

| Surface | Requirement | Threat Ref | Secure Behavior | Test Type | Automated Command |
|---------|-------------|------------|-----------------|-----------|-------------------|
| S1 enrollment identity fix | SDEF-06 | T-36-S1 | A second enroll of an active CN is rejected; one token cannot mint N corroborating identities | integration (mTLS httptest) | `go test -run 'TestEnroll.*Sybil\|TestEnroll.*ActiveCN' ./internal/aggregate/` |
| S2 rate-limit reorder | SDEF-06 | T-36-S2 | Rate limit sheds BEFORE verify/nonce-insert; flood cannot grow the nonce map | unit + integration | `go test -run 'TestHandlePushRateLimit' ./internal/aggregate/` |
| auto_purge triple-reject | SDEF-03 | T-36-AP | Non-`watch_and_block` rejected independently at sender/aggregator/receiver; zero state change | adversarial unit | `go test -run 'TestActionHint\|TestNoPurge\|TestNoAutoPurgeEndpoint' ./internal/aggregate/ ./cmd/beekeeper/` |
| Two-machine E2E containment | SDEF-04 | T-36-E2E | A confirms→push→B receives/verifies/scans/arms within seconds; restart→replay rejected | e2e (subprocess) | `go test -tags 'e2e beekeeperhomeoverride' -run TestTwoMachineContainment ./cmd/beekeeper/` |
| FetchAndPinOrgKey wired | SDEF-04 | T-36-WIRE | Org key is pinned during enroll/subscribe so ReceiveAndActuate can actuate | integration | `go test -run 'TestEnroll.*PinsOrgKey\|TestMaybeStartSSE' ./cmd/beekeeper/ ./internal/corpus/` |
| mergePushConfig org-key path | SDEF-04 | T-36-MERGE | OrgSigningPublicKeyPath survives the layered merge | unit | `go test -run 'TestMergePushConfig' ./internal/config/` |
| Blast-radius grep gates | SDEF-06 | T-36-BR | No `auto_purge` HTTP route; corpus-signing.key ≠ enrollment key; org key runtime-loaded, never committed | source-grep unit | `go test -run 'TestBlastRadius\|TestNoAutoPurgeEndpoint' ./internal/aggregate/` |
| De-flake clock injection | (fold) | — | Rate-limit + watch-first-run tests deterministic under load | unit | `go test -count=20 -run 'TestHandlePushRateLimit429\|TestWatchFirstRunEmptyState' ./...` |

*Status: ⬜ pending · ✅ green · ❌ red · ⚠️ flaky*

---

## Wave 0 Requirements

Existing infrastructure covers all phase requirements — Go `go test` is established; the real-binary E2E harness (`corpus_moat_e2e_test.go`, `newTestCerts`/`startAggServer`) and the source-grep gate pattern (`TestFleetActuateSourceHasNoPurgeReference`) are directly extensible. No new framework install. `go.etcd.io/bbolt` (durable nonce store) and `golang.org/x/time/rate` (clock seam via `AllowN`) are already pinned — zero new dependencies.

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual | Test Instructions |
|----------|-------------|------------|-------------------|
| THREAT-MODEL §15 honesty + §11 refresh | SDEF-05 | Prose accuracy/tone is not machine-checkable | Maintainer reads the new "Fleet Push Containment" section: confirms the three trust boundaries, honest time-to-containment framing (opted-in fleet only, not broader/more authoritative than OSV), residual-risk list, and that §11 reflects v1.5.0. |

*All other phase behaviors have automated verification.*

---

## Validation Sign-Off

- [x] All tasks have `<automated>` verify or Wave 0 dependencies
- [x] Sampling continuity: no 3 consecutive tasks without automated verify
- [x] Wave 0 covers all MISSING references (none — existing infra suffices)
- [x] No watch-mode flags
- [x] Feedback latency < 90s
- [x] `nyquist_compliant: true` set in frontmatter

**Approval:** approved 2026-07-08 (plan-checker VERIFICATION PASSED; every task carries a concrete `<automated>` command, no watch-mode flags, Wave-0 gaps addressed by the 6 plans)
