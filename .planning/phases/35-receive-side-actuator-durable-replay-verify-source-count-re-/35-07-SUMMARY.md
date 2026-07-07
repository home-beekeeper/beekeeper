---
phase: 35-receive-side-actuator-durable-replay-verify-source-count-re-
plan: 07
subsystem: security
tags: [fleet-push, actuator, sse, replay-defense, corroboration, sentry, quarantine, overlay, capstone]

# Dependency graph
requires:
  - phase: 35-01
    provides: "corpus.NonceStore (Open/SeenThenAdd/Close) — durable bbolt replay store"
  - phase: 35-02
    provides: "corpus.ParseReceivedEnvelope (bounded raw-bytes parse) + corpus.SigningBlockComplete / corpus.EnvelopeFresh"
  - phase: 35-03
    provides: "policy.ConfidenceTierFromCount(count, thresholds) — pure tier from re-derived source_count"
  - phase: 35-04
    provides: "ipc.CmdWatchArm — bare best-effort Sentry re-arm signal"
  - phase: 35-05
    provides: "watch.CrossRefConfig.TargetEcosystem/TargetPackage/TargetVersion scoped scan post-filter"
  - phase: 35-06
    provides: "Local catalog overlay consulted on gateway/scan/watch surfaces (the surfaces ReceiveAndActuate's overlay write is now read by)"
provides:
  - "cmd/beekeeper/fleet_actuate.go ReceiveAndActuate — the receive-side verify+actuate pipeline wiring all six Wave-1 primitives together"
  - "internal/corpus/sse_client.go SSESubscribe raw-bytes seam — the hardened fuzzed parser is now on the live receive path"
  - "Durable nonce-store lifecycle opened once per catalogs-watch daemon run, closed on ctx.Done"
  - "The fleet-push containment loop is end-to-end functional for the first time (PUSH-05, ACT-01..05, SDEF-01 all wired together)"
affects: [36-end-to-end-two-machine-containment-proof]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "ActuatorDeps injectable-seam struct (CrossReferenceFn/AddOverlayFn/QuarantineMoveFn/SendWatchArmFn/AuditFn) defaulting to real implementations via zero-value-nil-check accessors, mirroring the existing scanOnDeltaFn/runFirstResponderFn/sseSubscribeFn package-var seam convention but scoped per-call instead of package-global (needed because a single daemon process handles many envelopes, each needing the same production defaults)"
    - "Transport/decode boundary relocation: SSESubscribe now hands onEvent raw frame bytes instead of a pre-decoded struct, so the fuzz-gated parser (not an unbounded inline json.Unmarshal) is the live decode boundary"
    - "Fail-closed nonce-store/org-key unavailability: rather than refusing to start the SSE stream, the daemon starts it with a nil OrgPubKey/NonceStore and relies on ReceiveAndActuate's own guards (VerifyEnvelopeSignature returns false on an empty key; an explicit NonceStore==nil check) to reject every envelope — avoids a crash-the-watch-loop failure mode while staying fail-closed"

key-files:
  created:
    - cmd/beekeeper/fleet_actuate.go
    - cmd/beekeeper/fleet_actuate_test.go
  modified:
    - internal/corpus/sse_client.go
    - internal/corpus/sse_client_test.go
    - cmd/beekeeper/main.go
    - cmd/beekeeper/catalogs_daemon_test.go

key-decisions:
  - "ReceiveAndActuate lives in cmd/beekeeper (package main), not internal/corpus, per the plan's locked decision — internal/watch already imports internal/corpus, so an internal/corpus function calling into watch/catalog/ipc/sentry would be an import cycle"
  - "ActuatorDeps' injectable seams (CrossReferenceFn, AddOverlayFn, QuarantineMoveFn, SendWatchArmFn, AuditFn) default to the real production implementations via a d.xxx() accessor pattern when the field is nil, so tests substitute call-counting stubs without any production-wiring change"
  - "Sentry arming (armSentryWatch) runs identically on both tiers (watch and enforce) — the only difference is which containment actions additionally fire on enforce+hit (overlay, quarantine); this matches ACT-02's 'on a local hit, arm a Sentry watch via IPC' plus the watch-tier's own Sentry-detection-only mandate"
  - "The default MaxEnvelopeAgeSec fallback (900s) inside ReceiveAndActuate mirrors config.Config.MaxEnvelopeAgeSec()'s own documented default, so a caller that forgets to thread the config value through still gets the correct fail-closed freshness bound rather than an unbounded (always-fresh) window"
  - "A literal 'quarantine.Purge' substring must not appear anywhere in fleet_actuate.go, including comments — the plan's grep verification gate (`grep -rc 'quarantine\\.Purge' cmd/beekeeper/fleet_actuate.go`) checks for zero textual occurrences, so doc comments describing the purge-never invariant were phrased as 'the quarantine purge API' rather than the literal symbol name"

patterns-established:
  - "Fleet-push containment loop: SSE raw bytes -> ParseReceivedEnvelope -> action_hint allowlist -> signing-completeness -> pinned-key signature verify -> freshness -> durable replay -> re-derived tier -> scoped scan -> overlay/watch-arm/quarantine, all inside one auditable function with zero side effects on any rejection"

requirements-completed: [PUSH-05, ACT-01, ACT-02, ACT-03, ACT-04, ACT-05, SDEF-01]

# Metrics
duration: 55min
completed: 2026-07-07
status: complete
---

# Phase 35 Plan 07: Receive-Side Actuator Capstone Summary

**Wired the six already-built, already-tested Wave-1 primitives (durable nonce store, bounded envelope parser + canonical guards, pure tier-from-count, Sentry CmdWatchArm, scoped-scan filter, overlay consultation) into `ReceiveAndActuate`, a single fail-closed pipeline that makes the fleet-push containment loop end-to-end functional for the first time.**

## Performance

- **Duration:** ~55 min
- **Completed:** 2026-07-07
- **Tasks:** 3 completed
- **Files modified:** 6 (2 created, 4 modified)

## Accomplishments

- `internal/corpus/sse_client.go`: `SSESubscribe`'s `onEvent` callback now delivers raw, undecoded frame bytes (`func(data []byte, eventID string)`) instead of a pre-decoded `PushEnvelope` — the inline `json.Unmarshal` is gone from the transport layer, putting the fuzz-gated `corpus.ParseReceivedEnvelope` (plan 35-02) on the live receive path for the first time. Reconnect/backoff/Last-Event-ID behavior is byte-for-byte unchanged; a new `TestSSESubscribeDeliversRawFrameBytes` proves the raw bytes and event id both arrive correctly.
- `cmd/beekeeper/fleet_actuate.go` (new): `ReceiveAndActuate(ctx, data, eventID, deps ActuatorDeps)` — the 8-step fail-closed verify+actuate pipeline mirroring `internal/aggregate/push_handler.go`'s ingest order (parse → action_hint equality → empty-hash guard → signing-block-completeness → signature verify against the pinned org key → freshness → durable replay → re-derive tier → act), minus the aggregator's rate-limiter. Every rejection returns before any overlay write, quarantine move, or IPC call.
- Tier gating: `watch` tier (`source_count==1`) arms Sentry watch-only (sentry-targets.json write + best-effort `ipc.CmdWatchArm`) with **no** scoped scan, overlay write, or quarantine. `enforce` tier (`source_count>=2`) runs the ACT-01 scoped scan (`watch.CrossReference` with `TargetEcosystem/TargetPackage/TargetVersion`); on a local hit it performs all three remaining steps — ACT-03 unsigned overlay write, ACT-02 Sentry arm, and ACT-04 reversible quarantine move with a distinct `fleet_push_quarantine` audit record (distinguishing fleet-triggered from local-corpus-triggered `catalog_quarantine` in forensic logs).
- The enforcement tier is **always** re-derived from `env.SourceCount` via `policy.ConfidenceTierFromCount` (plan 35-03) — `env.ConfidenceTier` (the aggregator-asserted, signed-but-not-authoritative string) is read for logging only, proven by `TestReceiveAndActuateIgnoresAssertedConfidenceTier` (a `confidence_tier:"enforce"`, `source_count:1` envelope still stays watch-only).
- The quarantine purge API is never referenced anywhere in `fleet_actuate.go` — verified both by a static grep (`grep -rc 'quarantine\.Purge'` returns 0) and by `TestFleetActuateSourceHasNoPurgeReference`, a Go test reading the source file directly.
- `cmd/beekeeper/main.go`'s `maybeStartSSESubscribe` replaces the T-34-16 transport-only stub: it opens the durable bbolt nonce store (plan 35-01) ONCE for the `catalogs watch` daemon's full lifetime (closed on `ctx.Done`, never per-envelope), loads the pinned org public key from `OrgSigningPublicKeyPath`, and wires `onEvent` to call `ReceiveAndActuate`. A missing/malformed key or an unopenable nonce store is logged and non-fatal — `ReceiveAndActuate`'s own guards (`VerifyEnvelopeSignature` fails closed on an empty key; an explicit `NonceStore == nil` check) make every envelope reject rather than skip verification, so the watch loop never crashes and stays fail-closed.
- `TestReceiveAndActuateSurvivesRestartRejectingReplay` drives a REAL bbolt nonce store end-to-end (temp-dir file, not a stub): a valid enforce-tier envelope with a local hit fires the full four-step arm; the identical envelope replayed after `Close()`+reopen of the same on-disk file (simulating a daemon restart) is rejected as a replay with zero overlay/quarantine/watcharm calls (SC-1 restart + zero-mutation).

## Task Commits

Each task was committed atomically:

1. **Task 1: Deliver raw frame bytes from SSESubscribe to onEvent** - `52b33fc` (feat)
2. **Task 2: ReceiveAndActuate pipeline + containment helpers + unit tests** - `1d6de40` (feat)
3. **Task 3: Wire onEvent + nonce-store lifecycle in main.go + integration gates** - `fcf59d5` (feat)

**Plan metadata:** (this commit, docs: complete plan)

## Files Created/Modified

- `internal/corpus/sse_client.go` - `SSESubscribe`'s `onEvent` signature changed to `func(data []byte, eventID string)`; inline `json.Unmarshal` removed from the transport layer
- `internal/corpus/sse_client_test.go` - updated callers to the new signature; added `TestSSESubscribeDeliversRawFrameBytes`
- `cmd/beekeeper/fleet_actuate.go` (new) - `ReceiveAndActuate`, `ActuatorDeps`, and all containment helpers (`armSentryWatch`, `defaultSendWatchArm`, `buildFleetOverlayEntry`, `splitPackageID`, `defaultFleetAudit`, `fleetEcosystemToProcess`)
- `cmd/beekeeper/fleet_actuate_test.go` (new) - unit tests for every pipeline branch (bad action_hint, watch-tier, enforce-tier+hit, enforce-tier+no-hit, replay, confidence_tier-ignored, empty-hash/incomplete-signing/bad-signature/stale rejections) plus the real-bbolt restart-survival integration test and the static no-purge-reference gate
- `cmd/beekeeper/main.go` - `maybeStartSSESubscribe` opens the nonce store once, loads the pinned org key, and wires `onEvent` to `ReceiveAndActuate`
- `cmd/beekeeper/catalogs_daemon_test.go` - `sseSubscribeFn` stub signatures updated to `func([]byte, string)`

## Decisions Made

- `ActuatorDeps`'s five injectable function-seam fields default to the real production implementation (`watch.CrossReference`, `catalog.AddLocalOverlayEntry`, `quarantine.MoveTyped`, `defaultSendWatchArm`, `defaultFleetAudit`) through a `d.xxx()` accessor method that checks for nil, rather than a package-level var seam (the `scanOnDeltaFn` convention) — this keeps every `ReceiveAndActuate` call self-contained per envelope rather than requiring test-only global mutation across concurrent envelope deliveries.
- Sentry arming happens on both tiers (via the shared `armSentryWatch` helper) because ACT-02 ("on a local hit, arm a Sentry watch") is the enforce-tier trigger, while the watch tier's own contract ("arms Sentry watch-only") independently requires the same target-list write + `CmdWatchArm` dispatch — the code path is shared, the difference is entirely in which of the three additional enforce-only actions (overlay, quarantine) also fire.
- Doc comments in `fleet_actuate.go` deliberately avoid the literal substring `quarantine.Purge` (writing "the quarantine purge API" instead), since the plan's own verification gate is a textual grep, not an AST/call-graph check — a prose mention of the literal symbol name would have tripped the same gate meant to catch an actual call.

## Deviations from Plan

**1. [Rule 3 - blocking, self-resolving] Task-boundary compilation ordering**
- **Found during:** Task 1 verification
- **Issue:** The plan's Task 1 (raw-bytes `SSESubscribe`) changes `internal/corpus`'s exported signature, which `cmd/beekeeper/main.go` and `cmd/beekeeper/catalogs_daemon_test.go` already called with the old signature — so `go build ./...` (not just `go build ./internal/corpus/`) breaks between Task 1's commit and Task 3's main.go wiring. This is inherent to the plan's own task decomposition (Task 1's automated verify is scoped to `internal/corpus` only), not a bug in this execution.
- **Fix:** Followed the plan's task-scoped verification exactly (Task 1: `go build ./internal/corpus/`, Task 2: `go build ./cmd/beekeeper/`... which itself requires Task 3's main.go fix to succeed). To keep every commit individually meaningful without leaving a long red window, `catalogs_daemon_test.go`'s three `sseSubscribeFn` stub signatures were updated as part of Task 3 (matching the plan's own instruction in Task 1's `<action>`: "Grep for every caller of SSESubscribe / sseSubscribeFn (main.go and tests) and update each to the new signature") — main.go's caller fix and the test-stub fix landed together in the Task 3 commit, immediately after Task 2's `fleet_actuate.go` was in place.
- **Verification:** `go build ./...` and `go vet ./...` are clean at the final commit (`fcf59d5`); the full `go test ./... -count=1` suite is green across all 28 packages.
- **Commit:** `fcf59d5`

**2. [Rule 1 - Bug] `corpus.ScopeOrgOnly` required in test-built envelopes for signature verification to succeed**
- **Found during:** Task 2, initial test run
- **Issue:** The first test run failed every "verified push" test path with "signature verification failed", even for a correctly-matched keypair. Root cause: `PushEnvelope.Scope`'s custom `MarshalJSON` resolves the Go zero value to the wire string `"org_only"`, but `canonicalSigningInput` reads `string(env.Scope)` directly (bypassing `MarshalJSON`), which is `""` for the zero value. Signing a zero-value-`Scope` envelope, marshaling it to JSON for the wire (which writes `"org_only"`), then re-parsing that JSON on the receive side produces a decoded envelope whose `Scope` field is now the *explicit* `"org_only"` value — asymmetric with what was actually signed (`""`), so `VerifyEnvelopeSignature`'s reconstructed `canonicalSigningInput` no longer matches the original signed bytes.
- **Fix:** Test envelopes now set `Scope: corpus.ScopeOrgOnly` explicitly (matching the convention already used by every other test in `internal/corpus` that constructs and signs a `PushEnvelope`, e.g. `signer_test.go`), eliminating the zero-value/explicit-value JSON round-trip asymmetry. This is a test-construction fix only — production envelope construction (`corpus.BuildPushEnvelope`) already sets `Scope` explicitly and was never affected.
- **Files modified:** `cmd/beekeeper/fleet_actuate_test.go`
- **Verification:** All `ReceiveAndActuate` unit tests and the restart-integration test pass after the fix.
- **Commit:** `1d6de40`

## Issues Encountered

None beyond the two deviations documented above. `internal/check`'s previously-documented load-flaky `TestBenchmarkRunCheckGate` p99 latency gate passed cleanly in the full `go test ./... -count=1` run (no isolation re-run was needed this time).

## User Setup Required

None — no external service configuration required. The pinned org public key and enrollment credentials are provisioned by the existing `beekeeper enroll` flow (Phase 32) and Phase 34's `FetchAndPinOrgKey`; this plan only consumes them.

## Next Phase Readiness

- The fleet-push containment loop (SSE receive → verify → actuate) is end-to-end functional for the first time. Phase 36 (End-to-End Two-Machine Containment Proof) can now drive a real two-machine scenario against this pipeline.
- `go build ./...`, `go vet ./...`, and `go test ./... -count=1` are all green across the full repository (28 packages, `cmd/beekeeper` at 17.7s, `internal/corpus` at 13.8s, no regressions in any Wave-1 plan's package).
- `grep -rc 'NewMultiIndex(' ` repo-wide still shows only `internal/watch/crossref.go` and `cmd/beekeeper/catalogs_daemon.go` as plain (unwired) call sites (both intentional exclusions per 35-06) — this plan did not touch overlay-consultation wiring, only overlay-writing.
- No blockers for Phase 36.

## Self-Check: PASSED

- FOUND: internal/corpus/sse_client.go (modified)
- FOUND: internal/corpus/sse_client_test.go (modified)
- FOUND: cmd/beekeeper/fleet_actuate.go
- FOUND: cmd/beekeeper/fleet_actuate_test.go
- FOUND: cmd/beekeeper/main.go (modified)
- FOUND: cmd/beekeeper/catalogs_daemon_test.go (modified)
- FOUND: 52b33fc (git log --oneline --all)
- FOUND: 1d6de40 (git log --oneline --all)
- FOUND: fcf59d5 (git log --oneline --all)

---
*Phase: 35-receive-side-actuator-durable-replay-verify-source-count-re-*
*Completed: 2026-07-07*
