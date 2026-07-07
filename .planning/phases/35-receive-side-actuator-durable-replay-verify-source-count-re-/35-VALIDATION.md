---
phase: 35
slug: receive-side-actuator-durable-replay-verify-source-count-re-derivation-receiver-fuzz-overlay-wiring
status: approved
nyquist_compliant: true
wave_0_complete: false
created: 2026-07-07
---

# Phase 35 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | go test (Go 1.25+) |
| **Config file** | none — standard `go test`; fuzz via `-fuzz` |
| **Quick run command** | `go test ./internal/... ./cmd/...` |
| **Full suite command** | `go build ./... && go vet ./... && go test ./...` |
| **Estimated runtime** | ~60-120 seconds |

---

## Sampling Rate

- **After every task commit:** Run `go test ./<changed-package>/...`
- **After every plan wave:** Run `go build ./... && go vet ./... && go test ./...`
- **Before `/gsd-verify-work`:** Full suite must be green + receive-side fuzz target seeded-run clean
- **Max feedback latency:** 120 seconds

---

## Per-Task Verification Map

> Filled at Wave 0 / planning. Every success criterion below must map to at least one automated test.

| SC | Requirement | Test Type | Notes |
|----|-------------|-----------|-------|
| SC-1 replay rejection survives restart | PUSH-05 | restart-integration | Write nonce, close+reopen bbolt, replay same nonce → rejected, assert zero FS mutation / zero Sentry IPC |
| SC-2 four-step arm on source_count>=2 | ACT-01..04 | integration + unit | overlay written (allow→warn), CmdWatchArm sent, FR card armed, purge NOT initiated |
| SC-3 watch-only on source_count==1 | ACT-05 | unit | tier re-derived locally from evidence; envelope confidence_tier ignored; no overlay write |
| SC-4 action_hint allowlist + fuzz gate | SDEF-01 | fuzz (CI release gate) | non-`watch_and_block` rejected w/ zero FS mutation; receive-side parser fuzz wired into ci.yml |
| SC-5 overlay on all 4 surfaces | ACT-06 | unit per surface | gateway + scan + watch consult overlay (FRB-05 closed), in addition to check |

*Status: ⬜ pending · ✅ green · ❌ red · ⚠️ flaky*

---

## Wave 0 Requirements

- [ ] Receive-side fuzz corpus seed for the envelope parser (mirror Phase 33 aggregator `action_hint` fuzz target)
- [ ] bbolt nonce-store test helper (temp StateDir, close/reopen across "restart")

*Existing Go test infrastructure otherwise covers all phase requirements.*

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual | Test Instructions |
|----------|-------------|------------|-------------------|
| Sentry `CmdWatchArm` actually re-arms the live daemon | ACT-02 | Sentry elevation + per-OS daemon; CI covers linux, Windows manual | Run daemon, trigger local hit, confirm watch re-arm log; best-effort/non-fatal if Sentry down |

*All other phase behaviors have automated verification.*

---

## Validation Sign-Off

- [x] All tasks have `<automated>` verify or Wave 0 dependencies
- [x] Sampling continuity: no 3 consecutive tasks without automated verify
- [x] Wave 0 covers all MISSING references
- [x] No watch-mode flags
- [x] Feedback latency < 120s
- [x] `nyquist_compliant: true` set in frontmatter

**Approval:** approved 2026-07-07 (plan-checker VERIFICATION PASSED, 7 plans)
