---
phase: 34
slug: aggregator-fan-out-outbound-sse-org-re-sign-bounded-pool-state-snapshot
status: draft
nyquist_compliant: false
wave_0_complete: false
created: 2026-07-06
---

# Phase 34 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | go test |
| **Config file** | none — standard `go test` (existing infrastructure) |
| **Quick run command** | `go test ./internal/aggregate/... ./internal/corpus/...` |
| **Full suite command** | `go build ./... && go test ./...` |
| **Estimated runtime** | ~60 seconds |

---

## Sampling Rate

- **After every task commit:** Run `go test ./internal/aggregate/... ./internal/corpus/...`
- **After every plan wave:** Run `go build ./... && go test ./...`
- **Before `/gsd-verify-work`:** Full suite must be green
- **Max feedback latency:** 60 seconds

---

## Per-Task Verification Map

| Task ID | Plan | Wave | Requirement | Threat Ref | Secure Behavior | Test Type | Automated Command | File Exists | Status |
|---------|------|------|-------------|------------|-----------------|-----------|-------------------|-------------|--------|
| 34-01-01 | 01 | 1 | AGG-05 | T-34-01 / — | {expected secure behavior or "N/A"} | unit | `{command}` | ✅ / ❌ W0 | ⬜ pending |

*Status: ⬜ pending · ✅ green · ❌ red · ⚠️ flaky*

*(Scaffold — the planner and executors fill this map from PLAN.md `<verify>` blocks. Source: `34-RESEARCH.md` § Validation Architecture. Success criteria to cover: SSE reconnect gap-freeness via `Last-Event-ID` [AGG-05 SC-1], org re-signature verification with fresh per-machine nonce [AGG-05 SC-2], bounded-pool saturation skip-and-timeout [PUSH-04 SC-3], `SyncConditional` fallback regression [PUSH-06 SC-4], signed state-snapshot catch-up [AGG-06 SC-5].)*

---

## Wave 0 Requirements

- [ ] Existing `go test` infrastructure covers all phase requirements (no new framework install).
- [ ] `httptest.Server` + `tls`-configured client harness for SSE + mTLS route tests (mirror `push_handler_test.go`).

*If none: "Existing infrastructure covers all phase requirements."*

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual | Test Instructions |
|----------|-------------|------------|-------------------|
| {behavior} | REQ-{XX} | {reason} | {steps} |

*If none: "All phase behaviors have automated verification."*

---

## Validation Sign-Off

- [ ] All tasks have `<automated>` verify or Wave 0 dependencies
- [ ] Sampling continuity: no 3 consecutive tasks without automated verify
- [ ] Wave 0 covers all MISSING references
- [ ] No watch-mode flags
- [ ] Feedback latency < 60s
- [ ] `nyquist_compliant: true` set in frontmatter

**Approval:** pending
