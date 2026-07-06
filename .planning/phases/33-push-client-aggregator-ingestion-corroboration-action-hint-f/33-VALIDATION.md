---
phase: 33
slug: push-client-aggregator-ingestion-corroboration-action-hint-fuzz-gate
status: draft
nyquist_compliant: false
wave_0_complete: false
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
| 33-01-01 | 01 | 1 | PUSH-02 | T-33-xx | push no-op on empty AggregatorURL; fail-open never touches check exit code | unit | `go test ./internal/corpus/...` | ❌ W0 | ⬜ pending |

*Status: ⬜ pending · ✅ green · ❌ red · ⚠️ flaky*

---

## Wave 0 Requirements

- [ ] Inbound-push-parser fuzz target (SDEF-02) — new `Fuzz...` in `internal/aggregate`
- [ ] Two-machine corroboration fixture (source_count increment across distinct machine identities)

*Refined by the planner once plans exist. Existing Go test infrastructure otherwise covers this phase.*

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual | Test Instructions |
|----------|-------------|------------|-------------------|
| Full two-machine live push→corroborate→429 over real mTLS | AGG-03/04 | Real network + two enrolled identities | Deferred to Phase 36 E2E; Phase 33 proves it via httptest + in-process mTLS |

*Automated coverage is the norm; the full two-machine live proof is intentionally Phase 36.*

---

## Validation Sign-Off

- [ ] All tasks have `<automated>` verify or Wave 0 dependencies
- [ ] Sampling continuity: no 3 consecutive tasks without automated verify
- [ ] Wave 0 covers all MISSING references (fuzz target)
- [ ] No watch-mode flags
- [ ] Feedback latency < 20s
- [ ] `nyquist_compliant: true` set in frontmatter

**Approval:** pending
