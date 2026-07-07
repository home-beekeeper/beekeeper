---
phase: 35-receive-side-actuator-durable-replay-verify-source-count-re-
plan: 06
subsystem: enforcement
tags: [overlay, FRB-05, gateway, scan, watch, ACT-03, ACT-06, watcher-block]

# Dependency graph
requires:
  - phase: 24-first-responder-corpus-binding
    provides: "local catalog overlay (written by the first-responder) + the NewMultiIndexWithOverlay swap proven at internal/check/handler.go (quick task 260615-ky4)"
provides:
  - "Local catalog overlay now CONSULTED on the MCP gateway, beekeeper scan, and beekeeper watch surfaces (FRB-05 write-but-never-read gap CLOSED)"
  - "ACT-03 watcher-block enforce-tier: on the watch surface any non-allow catalog decision (incl. a warn-tier unsigned overlay entry) is treated as containment, blocking the flagged version"
affects: [35-07 ReceiveAndActuate (writes the overlay entry these surfaces now read), 36-end-to-end-two-machine-containment-proof]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "One-line NewMultiIndex→NewMultiIndexWithOverlay swap at each enforcement surface, mirroring internal/check/handler.go:220-250; overlayPath derived from the surface's cache/state dir, nil-safe (missing overlay file = no escalation, fail-closed)"
    - "Overlay index closed via a dedicated defer that guards against double-closing the already-deferred Bumblebee index"

key-files:
  created:
    - internal/gateway/gateway_overlay_test.go
    - internal/scan/scanner_overlay_test.go
    - internal/watch/handler_overlay_test.go
  modified:
    - internal/gateway/gateway.go
    - internal/scan/scanner.go
    - internal/watch/handler.go

key-decisions:
  - "Exactly THREE sites wired: internal/gateway/gateway.go, internal/scan/scanner.go, internal/watch/handler.go. internal/watch/crossref.go and cmd/beekeeper/catalogs_daemon.go DELIBERATELY left plain NewMultiIndex (feedback-loop / self-query hazards) — verified still plain post-change; this is an intended exclusion, NOT a coverage gap"
  - "ACT-03 watcher block: the watch surface has no live channel back to the process that dropped the extension, so a warn-only outcome would leave a confirmed-malicious overlay entry unenforced. Decision merge changed to `hit := catalogDecision.Level != \"allow\" || !ageDecision.Allow` so any non-allow decision (incl. single-source unsigned overlay warn) triggers containment here — distinct from the interactive check/gateway paths which forward warn to the agent"
  - "Overlay-entry SIGNING for a hard BLOCK is deferred to the hardening band (HARD-01); the watcher block IS the enforce-tier containment for this slice"

patterns-established:
  - "Enforcement-surface parity: every catalog-consulting surface (check + gateway + scan + watch) constructs its MultiIndex with the local overlay, so a confirmed local-overlay entry escalates uniformly instead of only on the check hot path"

requirements-completed: [ACT-03, ACT-06]

# Metrics
duration: recovered
completed: 2026-07-07
status: complete
---

# Phase 35 Plan 06: Overlay Wiring (FRB-05 Close) + ACT-03 Watcher Block Summary

**Wired the local catalog overlay into the MCP gateway, `beekeeper scan`, and `beekeeper watch` surfaces (closing the FRB-05 written-but-never-read carry-forward so the overlay is now read on all four surfaces), and added the ACT-03 watcher-block enforce-tier so a confirmed local-overlay entry blocks the flagged version on the watch surface.**

## Performance

- **Duration:** recovered close-out (executor process hit an API ConnectionRefused after ~26 min / 81 tool calls, having committed the gateway + scan surfaces and left the watch surface + its test uncommitted; orchestrator validated and committed the remainder)
- **Completed:** 2026-07-07
- **Tasks:** 3 (gateway, scan, watch+watcher-block)

## Accomplishments

- `internal/gateway/gateway.go` + `gateway_overlay_test.go` — overlay wired into the stateless MCP gateway proxy (committed `92b4d56`)
- `internal/scan/scanner.go` + `scanner_overlay_test.go` — overlay wired into `beekeeper scan` (committed `9f938dc`)
- `internal/watch/handler.go` + `handler_overlay_test.go` — overlay wired into `beekeeper watch` + ACT-03 watcher-block decision-merge change (committed `35fdf56`)
- Confirmed the two intended exclusions remain plain `NewMultiIndex`: `internal/watch/crossref.go` and `cmd/beekeeper/catalogs_daemon.go` (feedback-loop / self-query safety)

## Task Commits

1. **Task 1: Wire overlay into MCP gateway** - `92b4d56` (feat)
2. **Task 2: Wire overlay into beekeeper scan** - `9f938dc` (feat)
3. **Task 3: Wire overlay into watch + ACT-03 watcher block** - `35fdf56` (feat, recovered commit)

## Deviations from Plan

- **Recovery close-out:** the executor committed the gateway (`92b4d56`) and scan (`9f938dc`) surfaces, then lost its API connection before committing the watch surface, writing this SUMMARY, or updating tracking. The orchestrator verified the surviving uncommitted work (`internal/watch/handler.go` overlay wiring + ACT-03 watcher-block clause + `handler_overlay_test.go`) via `go build ./...` (green) and `go test ./internal/gateway/... ./internal/scan/... ./internal/watch/... ./internal/check/...` (all four green), then committed it and completed tracking. No code was re-generated — the complete surviving implementation was validated and closed out (safe-resume "close out manually").

## Issues Encountered

None with the code. All four overlay-affected packages pass: gateway, scan, watch, check (the previously-flaky `internal/check` p99 gate passed cleanly on this run).

## Next Phase Readiness

- The overlay is now read on all four enforcement surfaces (check + gateway + scan + watch). Plan 35-07's `ReceiveAndActuate` writes the overlay entry on a local hit; that entry is now consulted everywhere — the full FRB-05 loop is closed.

## Self-Check: PASSED

- FOUND: internal/gateway/gateway.go:NewMultiIndexWithOverlay
- FOUND: internal/scan/scanner.go:NewMultiIndexWithOverlay
- FOUND: internal/watch/handler.go:NewMultiIndexWithOverlay
- FOUND: 92b4d56, 9f938dc, 35fdf56 (git log)
- CONFIRMED PLAIN: internal/watch/crossref.go + cmd/beekeeper/catalogs_daemon.go (intended exclusions)

---
*Phase: 35-receive-side-actuator-durable-replay-verify-source-count-re-*
*Completed: 2026-07-07 (recovered)*
