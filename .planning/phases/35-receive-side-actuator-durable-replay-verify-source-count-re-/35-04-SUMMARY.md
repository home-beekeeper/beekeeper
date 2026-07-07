---
phase: 35-receive-side-actuator-durable-replay-verify-source-count-re
plan: 04
subsystem: sentry
tags: [ipc, sentry, unix-socket, named-pipe, detection-only]

# Dependency graph
requires:
  - phase: 35-01/35-02/35-03
    provides: durable nonce store, receive-side envelope parser + verify + fuzz gate, ConfidenceTierFromCount
provides:
  - ipc.CmdWatchArm bare "reload detection targets now" IPC command
  - linux Sentry daemon out-of-band immediate sentry-targets.json reload
  - darwin/windows Sentry daemon uniform best-effort CmdWatchArm ack
affects: [35-07-receive-side-actuator]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Buffered (cap 1) non-blocking signal channel to trigger an out-of-band reload from an IPC handler without blocking the response path"
    - "Cross-platform IPC command with per-OS asymmetric implementation, documented inline, kept uniform at the contract (response) level"

key-files:
  created: []
  modified:
    - internal/ipc/proto.go
    - internal/ipc/proto_test.go
    - internal/ipc/proto_fuzz_test.go
    - internal/sentry/linux/daemon.go
    - internal/sentry/linux/daemon_test.go
    - internal/sentry/darwin/daemon.go
    - internal/sentry/darwin/daemon_test.go
    - internal/sentry/windows/daemon.go
    - internal/sentry/windows/daemon_test.go

key-decisions:
  - "CmdWatchArm is a bare signal carried by the existing IPCCommand.Kind field — no new payload struct, per the plan's locked decision (superseding an earlier PATTERNS.md draft that proposed a WatchArmRequest struct)"
  - "Linux reloads sentry-targets.json immediately via a non-blocking buffered channel selected in correlationEngineLoop; darwin/windows ack uniformly since neither currently wires TargetList into EvaluateEvent's RuleConfig"
  - "CmdWatchArm dispatch is unconditionally best-effort/non-fatal on all three daemons — a missing socket, down daemon, or full reload buffer never surfaces as an error to the caller"

patterns-established:
  - "Non-blocking select-with-default send on a buffered signal channel to bridge an IPC handler (fast, must-not-block) into a long-running event loop (correlationEngineLoop) without adding synchronous I/O to the hot path"

requirements-completed: [ACT-02]

# Metrics
duration: 25min
completed: 2026-07-07
status: complete
---

# Phase 35 Plan 04: Sentry CmdWatchArm IPC Signal Summary

**Added `ipc.CmdWatchArm`, a bare fuzzed IPC command that makes the linux Sentry daemon reload `sentry-targets.json` immediately (bypassing the 60s ticker) while darwin/windows ack uniformly, keeping the receive-side actuator's Sentry-arming call always non-fatal.**

## Performance

- **Duration:** ~25 min
- **Started:** 2026-07-07T00:00:00Z (approx, see git log)
- **Completed:** 2026-07-07
- **Tasks:** 3/3 completed
- **Files modified:** 9

## Accomplishments
- `ipc.CmdWatchArm` (`watch_arm`) added to the length-prefixed JSON IPC protocol as a bare signal, round-tripped in `TestEncodeDecodeCmdRoundTrip` and seeded into `FuzzIPCMessage` (the release-gate fuzz target)
- Linux `daemonState` gained a buffered (cap 1) `reloadTargets` channel; `handleIPCConn`'s `CmdWatchArm` case does a non-blocking send and `correlationEngineLoop` selects on it alongside the existing 60s `targetsTicker` to reload `sentry-targets.json` immediately
- Darwin and windows daemons both dispatch `case ipc.CmdWatchArm` returning an `ok` ack, keeping the cross-platform IPC contract uniform even though neither daemon currently wires `TargetList` into its `RuleConfig`
- Unit tests added for all three daemons exercising `handleIPCConn`'s `CmdWatchArm` case over a fake `net.Pipe()` connection pair (no live Sentry daemon required), including the buffer-full non-blocking no-op case on linux

## Task Commits

Each task was committed atomically:

1. **Task 1: Add the CmdWatchArm CommandKind + round-trip and fuzz coverage** - `3a39d83` (feat)
2. **Task 2: Linux daemon — immediate targets reload on CmdWatchArm** - `4b44d65` (feat)
3. **Task 3: Darwin + Windows daemons — best-effort CmdWatchArm ack** - `045f6ba` (feat)

**Plan metadata:** (this commit) `docs(35-04): complete Sentry CmdWatchArm IPC plan`

## Files Created/Modified
- `internal/ipc/proto.go` - Added `CmdWatchArm CommandKind = "watch_arm"` constant (bare signal, no new struct)
- `internal/ipc/proto_test.go` - Extended the `CommandKind` round-trip table to cover `CmdWatchArm`
- `internal/ipc/proto_fuzz_test.go` - Added a `CmdWatchArm` seed to the `FuzzIPCMessage` corpus
- `internal/sentry/linux/daemon.go` - Added `reloadTargets` buffered channel field, `case ipc.CmdWatchArm` in `handleIPCConn`, and a matching `case <-state.reloadTargets:` in `correlationEngineLoop`
- `internal/sentry/linux/daemon_test.go` - Added `net.Pipe`-based tests for the `CmdWatchArm` dispatch (normal + buffer-full cases)
- `internal/sentry/darwin/daemon.go` - Added `case ipc.CmdWatchArm` returning `ok`, with a comment documenting the per-OS asymmetry
- `internal/sentry/darwin/daemon_test.go` - Added a `net.Pipe`-based test for the `CmdWatchArm` ack
- `internal/sentry/windows/daemon.go` - Added `case ipc.CmdWatchArm` returning `ok`, with the same asymmetry comment
- `internal/sentry/windows/daemon_test.go` - Added a `net.Pipe`-based test for the `CmdWatchArm` ack

## Decisions Made
- Followed the plan's locked decision over the (stale) PATTERNS.md text: `CmdWatchArm` carries no payload struct — it is a bare signal on the existing `IPCCommand.Kind` field. This keeps the IPC protocol's wire format unchanged and lets the existing 64KB-capped `Encode`/`Decode` framing and `FuzzIPCMessage` release-gate fuzz test cover it for free.
- Chose a buffered (capacity 1), non-blocking-send channel to bridge the IPC handler into `correlationEngineLoop` on linux rather than performing the `sentry.LoadTargets` I/O directly inside `handleIPCConn` — this keeps the IPC response path fast and avoids adding a second writer/reader race around the `targets` variable that only `correlationEngineLoop`'s single goroutine owns.
- Left darwin/windows exactly as-is functionally (no target-tightening added) since expanding target-tightening to those OSes is explicitly out of scope for this plan; only the IPC ack was added to keep the receive-side actuator's cross-platform contract uniform.

## Deviations from Plan

None - plan executed exactly as written. (Note: the plan itself explicitly overrode a stale suggestion in 35-PATTERNS.md to add a `WatchArmRequest` payload struct — the plan's own `<action>` and `<prohibitions>` sections were authoritative and were followed as written, so this is not a deviation from the PLAN.md being executed.)

## Issues Encountered
- This machine is Windows-primary (per CLAUDE.md build constraints), so linux and darwin packages cannot be natively `go test`-executed here. Verified correctness via `GOOS=linux go build`/`go vet` and `GOOS=darwin go build`/`go vet` (both fully typecheck test files too), plus native `go test ./internal/sentry/...` for the windows package and `go test ./internal/ipc/...` for the protocol layer — all green. Live cross-platform test execution is deferred to CI per the established Phase 34 precedent (see CLAUDE.md "No WSL integration tests").

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness
- The IPC half of ACT-02 is complete: `ipc.CmdWatchArm` is defined, fuzzed, and dispatched (best-effort) on all three Sentry daemons.
- Plan 35-07 (the receive-side actuator) can now send `ipc.IPCCommand{Kind: ipc.CmdWatchArm}` over the existing IPC client (`internal/ipc/client.go`) after writing a fresh `sentry-targets.json`, and rely on the call never blocking the containment path even if Sentry is down or unreachable.
- No blockers for downstream plans in this phase.

---
*Phase: 35-receive-side-actuator-durable-replay-verify-source-count-re-*
*Completed: 2026-07-07*

## Self-Check: PASSED

All 9 modified files verified present on disk; all 3 task commit hashes (3a39d83, 4b44d65, 045f6ba) verified present in git log.
