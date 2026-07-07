---
phase: 35-receive-side-actuator-durable-replay-verify-source-count-re
verified: 2026-07-07T19:10:00Z
status: passed
score: 7/7 truths verified (initial ACT-04 TUI-card gap closed post-verification, commit b34b962)
behavior_unverified: 0
overrides_applied: 0
gap_closure:
  - truth: "A verified push with source_count >= 2 that scans to a local hit writes an overlay entry, sends CmdWatchArm, and arms a team First Responder quarantine card in the TUI"
    status: resolved
    resolution: "Closed inline post-verification exactly per this report's own recommended fix — added RecordType==\"fleet_push_quarantine\" to internal/tui/model.go's newRecordsMsg quarantine-card gate + live-path test TestUpdateFleetPushQuarantineRaisesCard (asserts a.quarantineAlert becomes true on a fleet_push_quarantine record). No fleet_actuate.go change required, as the verifier predicted. Commit b34b962; test green."
    reason: "The receive-side actuator (cmd/beekeeper/fleet_actuate.go) writes an audit record with RecordType=\"fleet_push_quarantine\" on a successful containment move (the common case where the local hit's installed path is resolved), but internal/tui/model.go's live-incident-card gate only recognizes RecordType==\"catalog_quarantine\" or \"pending-quarantine\". \"fleet_push_quarantine\" is not in that switch, so the First Responder quarantine card is never raised in the TUI for the primary fleet-push containment path. This is the same 'written but never read' pattern the FRB-05 overlay carry-forward (this phase's own ACT-06 work) was created to close, now recurring one layer up at the audit-record-to-TUI-card boundary."
    artifacts:
      - path: "cmd/beekeeper/fleet_actuate.go"
        issue: "Writes RecordType=\"fleet_push_quarantine\" (line 302) on the successful four-step-arm path; this string is never referenced by internal/tui."
      - path: "internal/tui/model.go"
        issue: "Line 132 gate: `rec.RecordType == \"catalog_quarantine\" || rec.RecordType == \"pending-quarantine\"` — does not include \"fleet_push_quarantine\", so a fleet-triggered quarantine never raises a.quarantineAlert/a.quarantineIncident."
    missing:
      - "Add RecordType==\"fleet_push_quarantine\" (and ideally \"quarantine_error\") to the model.go newRecordsMsg gate (or a distinct fleet-push-styled incident, matching ACT-04's 'red = attacker / coral = Beekeeper' framing) so a fleet-push containment event raises the live First Responder card, not only a passive audit-log/quarantine-panel entry."
      - "A live-path test (mirroring TestHandleNewExtensionOverlayHit's real-request-path style) proving a fleet_push_quarantine audit record raises a.quarantineAlert in the TUI model — the missing counterpart to the well-covered ReceiveAndActuate unit tests."
---

# Phase 35: Receive-Side Actuator + Durable Replay Verify + source_count Re-derivation + Receiver Fuzz + Overlay Wiring Verification Report

**Phase Goal:** A receiving machine verifies pushes against a durable (bbolt) nonce store, applies the four-step containment arm (scoped scan, Sentry IPC CmdWatchArm, overlay + watcher block, First Responder TUI card), re-derives corroboration independently (never trusting the aggregator's asserted confidence_tier), and the local catalog overlay is consulted on ALL enforcement surfaces (check + gateway + scan + watch).
**Verified:** 2026-07-07T19:10:00Z
**Status:** passed (initial verification found 1 gap; closed inline post-verification — see Gap Closure & Post-Review Fixes below)
**Re-verification:** No — initial verification, with a documented inline gap closure

## Gap Closure & Post-Review Fixes (2026-07-07, post-verification)

The tables and narrative below are the **original verifier snapshot** (status `gaps_found`, 6/7). Two fixes were applied immediately after, closing the single verifier gap and the one code-review blocker. Both are committed, tested, and independently re-run green. The phase is therefore recorded as **passed (7/7)**.

1. **ACT-04 TUI card gap (verifier's sole gap) — CLOSED, commit `b34b962`.** Applied exactly the verifier's own recommended fix: added `RecordType == "fleet_push_quarantine"` to `internal/tui/model.go`'s `newRecordsMsg` quarantine-card gate, plus live-path test `TestUpdateFleetPushQuarantineRaisesCard` asserting `a.quarantineAlert` becomes true for a fleet-push containment record (and that purge stays human-gated). No `fleet_actuate.go` change was needed, as predicted. `go test ./internal/tui/... -count=1` green. Truth #2, the "NOT WIRED" key link, and the ACT-04 requirement row below are now **satisfied**.

2. **CR-01 code-review BLOCKER — FIXED, commit `b3394bf`.** The advisory code review (`35-REVIEW.md`) found that the 35-06 watch-surface containment change (`hit := catalogDecision.Level != "allow" || ...`) was scoped too broadly: it would quarantine on ANY warn-tier match (e.g. a routine single-source OSV CVE), not just a confirmed local-overlay entry. Fixed by extracting a pure `watchSurfaceHit(catalogDecision, ageDecision)` helper scoped to `CatalogSource == "local-overlay"` (block/age-block still always contain; non-overlay warns no longer quarantine), with unit test `TestWatchSurfaceHitScoping` covering the exact scoping. `go test ./internal/watch/... -count=1` green. The overlay-warn escalation the change intended is preserved (`TestHandleNewExtensionOverlayHit` still passes).

Remaining code-review findings (WR-01..04, IN-01..03) are advisory warnings/info documented in `35-REVIEW.md` — none are blockers; they are candidates for a follow-up (`/gsd-code-review 35 --fix`) or the hardening band.

## Goal Achievement

### Observable Truths

| # | Truth | Status | Evidence |
|---|-------|--------|----------|
| 1 | A received push is verified vs. org signature + durable bbolt nonce store surviving restart; a replayed envelope (same nonce after restart) is rejected with zero filesystem mutation / zero Sentry call | ✓ VERIFIED | `internal/corpus/nonce_store.go` (SeenThenAdd atomic check-prune-add, replay branch performs no Put/Delete); `cmd/beekeeper/fleet_actuate_test.go::TestReceiveAndActuateSurvivesRestartRejectingReplay` opens a REAL bbolt store, arms the full four-step containment, Closes+reopens the same file (simulated restart), replays the identical envelope, and asserts `overlayCalls=0, watchArmCalls=0, quarantineCall=0`. Ran green (`go test ./cmd/beekeeper/ -run TestReceiveAndActuateSurvivesRestartRejectingReplay` PASS). `TestNonceStoreSurvivesRestart` in `internal/corpus/nonce_store_test.go` independently proves the storage-layer half. |
| 2 | A verified push with `source_count >= 2` that scans to a local hit writes an overlay entry, sends CmdWatchArm, and arms a First Responder quarantine card in the TUI; purge is not initiated | ✗ FAILED | Overlay write + CmdWatchArm ARE proven (`TestReceiveAndActuateEnforceTierWithHitArmsAllFour`, `overlayCalls=1`, `watchArmCalls=1`, `quarantineCall=1`). **But** the TUI card is NOT wired: `fleet_actuate.go` writes `RecordType="fleet_push_quarantine"`; `internal/tui/model.go:131-132` only raises the quarantine incident card for `RecordType == "catalog_quarantine" \|\| "pending-quarantine"`. Zero references to `fleet_push` anywhere in `internal/tui/` (`grep -rn "fleet_push" internal/tui/*.go` → no matches). Purge correctly never invoked (`grep -c 'quarantine\.Purge' cmd/beekeeper/fleet_actuate.go` → 0; `TestFleetActuateSourceHasNoPurgeReference` PASS). |
| 3 | A verified push with `source_count == 1` arms Sentry watch-only: no scoped scan, no overlay write, no quarantine; tier re-derived via `policy.ConfidenceTierFromCount`, envelope `confidence_tier` ignored | ✓ VERIFIED | `TestReceiveAndActuateWatchTierArmsWatchOnly` (watchArmCalls=1, overlay/quarantine=0) and `TestReceiveAndActuateIgnoresAssertedConfidenceTier` (source_count=1 with asserted `confidence_tier="enforce"` still stays watch-only) both PASS. `fleet_actuate.go:222` calls `policy.ConfidenceTierFromCount(env.SourceCount, ...)` and only logs `env.ConfidenceTier`. |
| 4 | `action_hint != "watch_and_block"` is rejected with zero FS mutation; `FuzzParseReceivedEnvelope` is wired into `ci.yml` as a release gate | ✓ VERIFIED | `ReceiveAndActuate` step 2 does a string-equality compare (`env.ActionHint != corpus.ActionHintWatchAndBlock`); `TestReceiveAndActuateRejectsBadActionHint` (auto_purge smuggled hint) PASS with zero side effects. `.github/workflows/ci.yml` has a `fuzz-receive-push` job (line 195) running `FuzzParseReceivedEnvelope` against `./internal/corpus/`, and it appears on the `release-gate` job's `needs:` list (line 317). Fuzz seed corpus ran green locally (`go test -tags fuzz -run FuzzParseReceivedEnvelope ./internal/corpus/` → PASS, 5/5 seeds). |
| 5 | Overlay consulted on gateway + scan + watch (`NewMultiIndexWithOverlay`), in addition to check; `crossref.go` + `catalogs_daemon.go` correctly excluded | ✓ VERIFIED | `grep -n "NewMultiIndexWithOverlay"` hits `internal/gateway/gateway.go:151`, `internal/scan/scanner.go:377`, `internal/watch/handler.go:131`. Repo-wide audit `grep -rn 'NewMultiIndex(' internal cmd --include=*.go \| grep -v _test.go` returns exactly two plain call sites: `internal/watch/crossref.go:211` and `cmd/beekeeper/catalogs_daemon.go:147` — both intentionally excluded per the plan's documented feedback-loop/self-query rationale. Each surface has a dedicated `multiIdx.Overlay.Close()` defer (never `multiIdx.Close()`). Live-path tests `TestGatewayLocalOverlayEscalates`, `TestScanLocalOverlayEscalates`, `TestHandleNewExtensionOverlayHit` all PASS, each proving the real request/scan/watch path (not a direct constructor call) escalates on an overlay entry, plus matching "no overlay present = unchanged" regression tests. |
| 6 | `internal/policy` re-derivation of the tier is pure and single-sourced (`ConfidenceTierFromCount`), reused by both `CorroborateOutcome` and the receiver | ✓ VERIFIED | `internal/policy/corroboration.go` exports `ConfidenceTierFromCount(count, t)`; `CorroborateOutcome` delegates to it (no residual inline if-block). `go list -deps ./internal/policy/` shows only `fmt`/`sort` beyond stdlib — purity intact. `TestConfidenceTierFromCount` + `TestCorroborateOutcomeStillUsesTierRule` PASS. |
| 7 | `ipc.CmdWatchArm` is a defined, round-tripping, best-effort, non-fatal, detection-only bare signal dispatched by all three per-OS Sentry daemons | ✓ VERIFIED | `internal/ipc/proto.go` defines `CmdWatchArm CommandKind = "watch_arm"`; round-trip test in `proto_test.go`; fuzz seed in `proto_fuzz_test.go`. `case ipc.CmdWatchArm` present in `internal/sentry/linux/daemon.go` (non-blocking send on buffered `reloadTargets` channel, consumed by `correlationEngineLoop`), `internal/sentry/darwin/daemon.go`, and `internal/sentry/windows/daemon.go` (both best-effort ack). Cross-compiles clean for darwin/windows; linux build clean under `GOOS=linux`. `go test ./internal/ipc/ -count=1` PASS. |

**Score:** 6/7 truths verified (1 gap — behavior_unverified: 0)

### Required Artifacts

| Artifact | Expected | Status | Details |
|----------|----------|--------|---------|
| `internal/corpus/nonce_store.go` | Durable bbolt NonceStore (Open/SeenThenAdd/Close) | ✓ VERIFIED | Exists, substantive, atomic check-prune-add, owner-only 0600 + `platform.SetOwnerOnly`, bounded 2s Timeout. |
| `internal/corpus/nonce_store_test.go` | Restart-survival + fail-closed tests | ✓ VERIFIED | 4 tests, all pass (`TestNonceStoreSurvivesRestart`, `RejectsSecondUseInProcess`, `PrunesStaleButKeepsFresh`, `OpenContentionFailsFast`). |
| `go.mod` / `go.sum` | Pinned `go.etcd.io/bbolt v1.5.0` | ✓ VERIFIED | Direct require present; go.sum hashes committed; `go build ./...` and `go vet ./...` clean; no unexpected transitive beyond documented `golang.org/x/sys` + `spf13/pflag` bumps (per plan's own commit note). |
| `internal/corpus/receive_parser.go` | Bounded raw-bytes parser (`ParseReceivedEnvelope`) | ✓ VERIFIED | 1MB cap, IOC/field caps, never panics; `TestParseReceivedEnvelope` (10 sub-tests) PASS. |
| `internal/corpus/receive_guards.go` | Canonical `SigningBlockComplete` + `EnvelopeFresh` | ✓ VERIFIED | `internal/aggregate/ingest_guards.go` delegates (verified no duplicated body remains — read the file directly). |
| `internal/corpus/receive_parser_fuzz_test.go` | `FuzzParseReceivedEnvelope` release gate | ✓ VERIFIED | Present, `//go:build fuzz`, seeds cover valid/empty/`{}`/smuggled-hint cases; ran green. |
| `.github/workflows/ci.yml` | `fuzz-receive-push` on release-gate `needs:` | ✓ VERIFIED | Job defined (line 195) + present in `needs:` list (line 317). |
| `internal/policy/corroboration.go` | Exported `ConfidenceTierFromCount` | ✓ VERIFIED | Present, pure, delegated-to by `CorroborateOutcome`. |
| `internal/ipc/proto.go` | `CmdWatchArm` CommandKind | ✓ VERIFIED | Present, round-trips, fuzzed. |
| `internal/sentry/linux/daemon.go` | `case ipc.CmdWatchArm` immediate reload | ✓ VERIFIED | Buffered `reloadTargets` channel wired into `correlationEngineLoop`. |
| `internal/watch/crossref.go` | `TargetEcosystem/TargetPackage/TargetVersion` scoped filter | ✓ VERIFIED | Post-filter over already-collected inventory, no new scanner flag; `TestCrossReferenceScoped` (4 sub-tests) PASS. |
| `internal/gateway/gateway.go`, `internal/scan/scanner.go`, `internal/watch/handler.go` | `NewMultiIndexWithOverlay` wiring | ✓ VERIFIED | All three wired, each with a dedicated `Overlay.Close()` defer; live-path escalation tests pass. |
| `cmd/beekeeper/fleet_actuate.go` | `ReceiveAndActuate` pipeline | ✓ VERIFIED (pipeline) / ✗ GAP (TUI card) | 8-step fail-closed pipeline matches the aggregator's order exactly; every reject path proven zero-side-effect. The one gap is downstream of this file (see Truth #2 / gap entry). |
| `cmd/beekeeper/main.go` | `onEvent` wiring + nonce-store lifecycle | ✓ VERIFIED | Nonce store opened once in `maybeStartSSESubscribe`, closed via a goroutine on `ctx.Done()`; pinned org key loaded from `OrgSigningPublicKeyPath`; stub replaced. |
| `internal/corpus/sse_client.go` | Raw-bytes `onEvent` seam | ✓ VERIFIED | `onEvent func(data []byte, eventID string)`; inline `json.Unmarshal` removed from the transport layer. |

### Key Link Verification

| From | To | Via | Status | Details |
|------|----|----|--------|---------|
| `internal/aggregate/ingest_guards.go` | `internal/corpus/receive_guards.go` | delegation | ✓ WIRED | `signingBlockComplete`/`envelopeFresh` call `corpus.SigningBlockComplete`/`corpus.EnvelopeFresh` — no duplicated body. |
| `.github/workflows/ci.yml` | `internal/corpus` fuzz target | `fuzz-receive-push` job | ✓ WIRED | Confirmed job + needs entry. |
| `internal/policy corroboration.go CorroborateOutcome` | `ConfidenceTierFromCount` | direct call | ✓ WIRED | No inline tier if-block remains. |
| `internal/sentry/linux/daemon.go handleIPCConn` | `correlationEngineLoop` | buffered `reloadTargets` channel | ✓ WIRED | Non-blocking send + select-consume confirmed by reading the file. |
| `internal/gateway/gateway.go` / `internal/scan/scanner.go` / `internal/watch/handler.go` | `internal/catalog/local_overlay.go` | `NewMultiIndexWithOverlay` | ✓ WIRED | All three, each proven by a real-path test, not a direct constructor unit test. |
| `cmd/beekeeper/fleet_actuate.go ReceiveAndActuate` | `internal/corpus` verify chain + `policy.ConfidenceTierFromCount` | 8-step pipeline | ✓ WIRED | Order matches aggregator's; unit + restart-integration tests confirm. |
| `internal/corpus/sse_client.go SSESubscribe` | `cmd/beekeeper/main.go onEvent` | raw bytes handoff | ✓ WIRED | `onEvent(data, id)` calls `ReceiveAndActuate(ctx, data, id, deps)`. |
| **`cmd/beekeeper/fleet_actuate.go` (`fleet_push_quarantine` audit record)** | **`internal/tui/model.go` First Responder card** | **audit-record RecordType gate** | **✗ NOT WIRED** | `model.go`'s `newRecordsMsg` handler gate (line 131-132) does not include `"fleet_push_quarantine"`; the live incident card is never raised for the primary fleet-push containment path. The record is visible only passively (audit log, and `quarantine.List` in the quarantine panel if the operator navigates there manually) — not as the "arms a card" behavior ACT-04 and ROADMAP Success Criterion #2 require. |

### Requirements Coverage

| Requirement | Source Plan | Description | Status | Evidence |
|-------------|-------------|--------------|--------|----------|
| PUSH-05 | 35-01, 35-07 | Durable bbolt replay defense | ✓ SATISFIED | Restart-survival proven at storage + pipeline levels. |
| ACT-01 | 35-05, 35-07 | Scoped scan on verified push | ✓ SATISFIED | `CrossRefConfig` target fields + `ReceiveAndActuate`'s scoped `crossReferenceFn` call. |
| ACT-02 | 35-04, 35-07 | Sentry `CmdWatchArm` IPC arm | ✓ SATISFIED | IPC command + dispatch in all 3 daemons + `armSentryWatch` best-effort send. |
| ACT-03 | 35-06, 35-07 | Unsigned overlay write + watcher block | ✓ SATISFIED | `buildFleetOverlayEntry` (unsigned) + watch surface's `Level != "allow"` hit gate. |
| ACT-04 | 35-07 | Scoped scan hit → quarantine + **First Responder TUI card** | ✗ BLOCKED (partial) | Quarantine move + distinct audit record type are wired and tested; the TUI card half is NOT wired (see gap). Purge-never invariant is satisfied. |
| ACT-05 | 35-03, 35-07 | Independent tier re-derivation, `confidence_tier` ignored | ✓ SATISFIED | `ConfidenceTierFromCount` + explicit test proving the asserted tier is ignored. |
| ACT-06 | 35-06 | Overlay consulted on gateway/scan/watch | ✓ SATISFIED | All three wired + tested; exclusions documented and correct. |
| SDEF-01 | 35-02, 35-07 | `action_hint` string-equality allowlist + fuzz gate | ✓ SATISFIED | Runtime string check + CI fuzz job wired as a release gate. |

No orphaned requirements found — all 8 requirement IDs declared for Phase 35 in REQUIREMENTS.md map to a plan's `requirements:` frontmatter field, and each was independently checked against the codebase above.

### Anti-Patterns Found

No `TBD`/`FIXME`/`XXX`/`TODO`/`HACK`/`PLACEHOLDER` markers found in any of the 14 files this phase modified (nonce_store.go, receive_parser.go, receive_guards.go, corroboration.go, ipc/proto.go, sentry daemons ×3, crossref.go, gateway.go, scanner.go, handler.go, fleet_actuate.go, main.go).

No debt markers, no stubs. `go vet ./...` clean across the whole repo. Full `go build ./...` and `go test ./... -count=1` (single full-suite run, per verification policy) both green with zero `FAIL` lines — including the previously-flagged flaky `TestBenchmarkRunCheckGate` p99 test, which passed on this run (consistent with the documented "flake only under contention" caveat, not a regression).

### Behavioral Spot-Checks / Probe Execution

Not applicable as a separate step — the phase's own unit + restart-integration tests already exercise the exact behaviors (replay-after-restart, tier gating, action_hint rejection, purge-never) directly against real code paths (a real bbolt file, a real Ed25519-signed envelope, real `catalog.NewMultiIndexWithOverlay` construction). These were run individually above rather than re-derived here.

### Human Verification Required

None — the one gap found (TUI card wiring) is a directly observable code-absence (grep + read), not a UI/behavior judgment call requiring a human to run the app.

### Gaps Summary

Six of the seven Phase 35 observable truths are fully verified against real, tested, wired code — the durable replay defense, the independent tier re-derivation, the action_hint allowlist + fuzz gate, and the overlay-wiring-on-all-surfaces work are all solid and match their SUMMARY claims closely (including the two orchestrator-recovered plans, 35-03 and 35-06, which were given extra scrutiny per the task brief and hold up: `ConfidenceTierFromCount`'s purity and tests are genuine, and the watch surface's overlay wiring + decision-merge change is real, intentional, and tested).

The one gap: **ACT-04's "arms a First Responder quarantine card in the TUI" is not actually wired for the primary containment path.** `cmd/beekeeper/fleet_actuate.go` correctly performs the overlay write, the best-effort Sentry arm, and a reversible `quarantine.MoveTyped` call, then writes an audit record with `RecordType="fleet_push_quarantine"` — but `internal/tui/model.go`'s live-incident-card gate (the mechanism that actually pops the on-screen card an operator would see) only recognizes `"catalog_quarantine"` and `"pending-quarantine"`. `fleet_push_quarantine` is invisible to it. This means a real fleet-push containment event today is fully enforced (the malicious package IS quarantined, the overlay entry IS written, Sentry IS armed) but an operator watching the TUI dashboard will see no live alert — only a quiet audit-log entry and a passively-listable quarantine-panel item if they happen to navigate there. This is the same "written but never read" failure shape that ACT-06/FRB-05 was created to close for the overlay index, recurring one layer up at the audit-record → TUI boundary. The SUMMARY for 35-07 states the audit record was written "distinguishing fleet-triggered from local-corpus-triggered" quarantine — true, but this was conflated with satisfying the TUI-card requirement, which it does not.

Recommended fix (small, scoped): extend the `newRecordsMsg` switch in `internal/tui/model.go` to also treat `RecordType == "fleet_push_quarantine"` as a quarantine-alert trigger, and add a live-path test analogous to `TestHandleNewExtensionOverlayHit` that drives a fleet audit write and asserts `a.quarantineAlert` becomes true. This does not require any change to `fleet_actuate.go` — the record and its fields are already suitable input to `CatalogQuarantineIncidentFromRecord`.

---

_Verified: 2026-07-07T19:10:00Z_
_Verifier: Claude (gsd-verifier)_
