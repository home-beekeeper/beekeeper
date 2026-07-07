---
phase: 34-aggregator-fan-out-outbound-sse-org-re-sign-bounded-pool-sta
verified: 2026-07-07T12:20:00Z
status: passed
score: 5/5 must-haves verified
behavior_unverified: 0
overrides_applied: 0
---

# Phase 34: Aggregator Fan-Out (Outbound SSE + Org Re-Sign + Bounded Pool + State Snapshot) Verification Report

**Phase Goal:** The aggregator fans out verified `watch_and_block` signals to subscribed machines over SSE, re-signed with the org key via a bounded worker pool; a signed state-snapshot endpoint enables offline machines to catch up on reconnect.
**Verified:** 2026-07-07
**Status:** passed
**Re-verification:** No — initial verification (post-code-review-fix)

## Goal Achievement

### Observable Truths

| # | Truth | Status | Evidence |
|---|-------|--------|----------|
| 1 | A machine subscribing to `GET /api/v1/events` receives SSE events for confirmed `watch_and_block` signals and auto-reconnects using `Last-Event-ID` without missing events (gap-free) | VERIFIED | `internal/aggregate/events_handler.go` implements `handleEvents` using `RegisterWithReplay` (subscribers.go:283-306), which captures the replay tail and inserts the subscriber under a **single** mutex hold, closing the WR-03 register/replay race. `TestSSEFanoutReconnectGapFree` and `TestRegisterWithReplayNoSeamGap` pass. `TestSSEFanoutStaleLastEventIDTriggersResync` confirms the resync path for aged-out ids. |
| 2 | Fan-out envelopes carry the aggregator org re-signature with a fresh nonce PER machine; a receiver can verify the org public key (`GET /api/v1/org-key` + machine-side pin). Single canonical `SignEnvelopeWithIssuer` used (not a duplicated `canonicalSigningInput`) | VERIFIED | `internal/corpus/signer.go` has the sole `canonicalSigningInput` in the repo (`grep -rn 'func canonicalSigningInput' internal/` → 1 hit, in `internal/corpus/signer.go`). `internal/aggregate/signer.go`'s `signFanoutEnvelope` calls `corpus.SignEnvelopeWithIssuer` and defines no signing-input struct of its own. `TestFanoutFreshNoncePerMachine` passes (two subscribers get different nonces, both verify). `handleOrgKey` (server.go:471-491) serves `hex(s.orgSigningKey.Public())` only, mTLS+revocation gated; `TestOrgKeyEndpointRequiresClientCert` and `TestOrgKeyEndpointRevokedMachineRejected` pass. `corpus.FetchAndPinOrgKey` (sse_client.go) pins the key only over the mTLS-verified transport, fail-closed on wrong-length/non-hex. |
| 3 | Fan-out worker pool bounded at 50 concurrent goroutines; saturated pool skip-and-timeouts a slow subscriber WITHOUT blocking others or ingest; a subscriber disconnecting mid-broadcast must NOT panic (CR-01 fix — delivery channel never closed, teardown via `done` channel) | VERIFIED | `subscribers.go` const `maxFanoutConcurrency = 50`, `fanoutSkipTimeout = 200ms`; `fanoutPool.dispatch` semaphore-gates delivery. `Deregister` closes `sub.done`, **never** `sub.ch` (subscribers.go:177-197); `Broadcast`'s delivery `select` sends on `ch` OR `<-done` OR `default` (subscribers.go:369-375) — a send can never target a closed channel. `TestFanoutBroadcastConcurrentWithDeregisterNoPanic` (64 subscribers, 200 concurrent broadcasts racing against concurrent Deregister calls) passes — this is the direct CR-01 regression test. `TestFanoutPoolBoundedSaturationDoesNotBlock` and `TestSubscriberRegistrySameCNReconnectSupersedesWithoutDroppingNew` (WR-01 fix — same-CN reconnect supersedes cleanly instead of orphaning/cross-closing channels) pass. |
| 4 | A machine with no configured aggregator URL falls back to the existing `SyncConditional` pull-sync path with unchanged semantics and NO new code | VERIFIED | `git diff --stat 99109e3..HEAD -- cmd/beekeeper/catalogs_daemon.go internal/catalog/` returns **empty** — zero production changes to either file across the entire phase. `TestOfflineFallbackSyncConditionalUnaffectedByPushConfig` (cmd/beekeeper/catalogs_daemon_test.go:839) asserts `runCatalogsSync` with `cfg.Push == nil` still reaches `catalog.SyncConditional` (via the wrapped error + advanced `LastAttempt` freshness field). Test passes. |
| 5 | `GET /api/v1/state` returns a SIGNED state-snapshot with a freshness field (issued_at + nonce) INSIDE the signed bytes (WR-05 fix); an offline machine catches up without replaying individual events | VERIFIED | `internal/aggregate/state_handler.go`'s `signedStateSnapshot{Entries, IssuedAt, Nonce}` is the exact struct signed via `ed25519.Sign(s.orgSigningKey, signingInput)` (state_handler.go:94-104) — `IssuedAt` and a fresh 16-byte CSPRNG `Nonce` are both marshalled INTO the signed bytes, not appended alongside them. `TestStateSnapshotFreshnessBoundToSignature` and `TestStateSnapshotSigned` pass. `TestStateSnapshotCatchUpNoEventReplay` proves the snapshot reflects current per-indicator state after more pushes than the ring can hold (`FleetStore.Snapshot()` recomputes `policy.CorroborateOutcome` per bucket at call time — fleet.go). |

**Score:** 5/5 truths verified (0 present, behavior-unverified)

### Required Artifacts

| Artifact | Expected | Status | Details |
|----------|----------|--------|---------|
| `internal/corpus/signer.go` | `SignEnvelopeWithIssuer` exported, single canonical signer | VERIFIED | Present, `SignEnvelope` delegates to it (line 144); only 1 `canonicalSigningInput` in repo |
| `internal/aggregate/signer.go` | `signFanoutEnvelope` thin wrapper, fresh nonce per call | VERIFIED | Present; copies env, calls `corpus.SignEnvelopeWithIssuer`, replaces `Signing` pointer only |
| `internal/aggregate/config.go` | `Config.OrgSigningKeyPath` | VERIFIED | Field present, wired from `cmd/beekeeper/aggregate.go` (config-map + StateDir default) |
| `internal/aggregate/server.go` | `orgSigningKey` field, `GET /api/v1/org-key` + `handleOrgKey` | VERIFIED | Field + handler present; route registered under `requireClientCert` |
| `internal/aggregate/subscribers.go` | `subscriberRegistry`, `fanoutPool`, ring, `Broadcast`, `RegisterWithReplay` | VERIFIED | All present; doc comments explicitly document the CR-01/WR-01/WR-03 fix rationale |
| `internal/aggregate/events_handler.go` | `handleEvents` SSE handler | VERIFIED | Present; uses `RegisterWithReplay`, `parseLastEventID` fail-closed, `ResponseController.Flush` |
| `internal/aggregate/state_handler.go` | `handleState` signed snapshot | VERIFIED | Present; signs `{entries, issued_at, nonce}` per WR-05 |
| `internal/aggregate/fleet.go` | `FleetStore.Snapshot()` | VERIFIED | Present; recomputes `CorroborateOutcome` per bucket, deterministic sort order |
| `internal/corpus/sse_client.go` | `SSESubscribe`, `scanSSEEvents`, `FetchAndPinOrgKey` | VERIFIED | All present; reuses `buildPushTLSConfig` (mTLS, `InsecureSkipVerify=false`) |
| `cmd/beekeeper/main.go` | `maybeStartSSESubscribe` + `sseSubscribeFn` seam | VERIFIED | Present; wired into `catalogs watch` RunE after `signal.NotifyContext` construction |

### Key Link Verification

| From | To | Via | Status | Details |
|------|-----|-----|--------|---------|
| `internal/aggregate/signer.go` | `internal/corpus/signer.go` | `signFanoutEnvelope` → `corpus.SignEnvelopeWithIssuer` | WIRED | grep confirms call; no duplicate signing-input struct |
| `internal/aggregate/server.go` | `internal/corpus/signer.go` | `Start()` → `corpus.LoadOrCreateSigningKey(cfg.OrgSigningKeyPath)` | WIRED | Confirmed in server.go struct-literal construction |
| `cmd/beekeeper/aggregate.go` | `internal/aggregate/config.go` | `OrgSigningKeyPath` mapping + StateDir default | WIRED | Both grep hits present (config-map + default) |
| `internal/aggregate/subscribers.go` | `internal/aggregate/signer.go` | `Broadcast` → `signFanoutEnvelope` per subscriber | WIRED | Confirmed inside the pool-dispatched closure (subscribers.go:357) |
| `internal/aggregate/subscribers.go` | `internal/aggregate/store.go` | per-dispatch `isRevoked` re-check | WIRED | `r.isRevoked(sub.id)` inside `Broadcast`'s dispatch closure |
| `internal/aggregate/push_handler.go` | `internal/aggregate/subscribers.go` | `handlePush` → `s.subscribers.Broadcast` (nil-guarded, fire-and-forget) | WIRED | `TestPushTriggersFanout` passes |
| `internal/aggregate/server.go` | `internal/aggregate/events_handler.go` / `state_handler.go` | Route registration under `requireClientCert` | WIRED | Both `GET /api/v1/events` and `GET /api/v1/state` registered, mTLS-gated |
| `internal/corpus/sse_client.go` | `internal/corpus/push_client.go` | `SSESubscribe`/`FetchAndPinOrgKey` reuse `buildPushTLSConfig` | WIRED | Confirmed — no `InsecureSkipVerify` override |
| `cmd/beekeeper/main.go` | `internal/corpus/sse_client.go` | `catalogs watch` → `sseSubscribeFn` (= `corpus.SSESubscribe`) | WIRED | Confirmed at main.go:669 inside `catalogs watch` RunE |
| `cmd/beekeeper/catalogs_daemon.go` | `internal/catalog` | `runCatalogsSync` → `catalog.SyncConditional` unconditionally | WIRED (unchanged) | Zero-diff proof via `git diff --stat` across the whole phase |

### Code Review Findings — Fix Verification (34-REVIEW.md)

The phase's own code review (2026-07-07, standard depth, 24 files) found 1 BLOCKER + 5 warnings. All 6 fix commits were verified present in the actual source, not just claimed in commit messages:

| ID | Finding | Fix Commit | Verified in Code | Regression Test |
|----|---------|-----------|-------------------|-----------------|
| CR-01 | Send-on-closed-channel panic on subscriber disconnect mid-broadcast | `225741a` | `Deregister` closes `done`, never `ch` (subscribers.go:177-197); `Broadcast` selects on `ch`/`done`/`default` (subscribers.go:369-375) | `TestFanoutBroadcastConcurrentWithDeregisterNoPanic` PASS |
| WR-01 | Same-CN reconnect overwrites channel without closing, widening CR-01 | `70c364c` | `RegisterWithReplay` closes the prior subscriber's `done` before superseding (subscribers.go:293-297); per-instance `Deregister` (compares `cur != sub`) | `TestSubscriberRegistrySameCNReconnectSupersedesWithoutDroppingNew` PASS |
| WR-02 | Per-dispatch revocation re-check reads stale in-memory store (CLI revoke doesn't stop mid-stream subscriber) | `f0df00b` | `Store.ReloadRevocations()` (store.go:184-219, union-only/fail-closed) + `server.go`'s bounded `time.Ticker` (5s) calling it in a background goroutine | `TestReloadRevocationsObservesOutOfProcessRevoke`, `TestReloadRevocationsIsUnionOnlyAndFailClosed` PASS |
| WR-03 | Replay/register lock-acquisition gap drops events broadcast during connect handshake | `dd057cb` | `RegisterWithReplay` (subscribers.go:283-306) captures replay tail + inserts subscriber under ONE `mu` hold | `TestRegisterWithReplayNoSeamGap`, `TestSSEFanoutReconnectGapFree` PASS |
| WR-04 | No `ReadHeaderTimeout` — slowloris/connection-exhaustion risk | `6706072` | `newAggregatorHTTPServer` sets `ReadHeaderTimeout: 10s`, `IdleTimeout: 120s`; `ReadTimeout`/`WriteTimeout` deliberately left 0 (documented, SSE needs unbounded write) | `TestAggregatorHTTPServerTimeouts` PASS |
| WR-05 | Signed `/api/v1/state` has no freshness binding — captured body replays as current forever | `1ed6513` | `signedStateSnapshot{Entries, IssuedAt, Nonce}` is what's actually signed (state_handler.go:94-104), not `entries` alone | `TestStateSnapshotFreshnessBoundToSignature` PASS |

Info-level findings (IN-01: silent skip on replay-sign error; IN-02: goroutine-per-subscriber-per-broadcast before the pool gate) were left unfixed as documented in 34-REVIEW.md — both are explicitly non-blocking (IN-01 is a near-impossible failure mode with a loaded key; IN-02 is a scale optimization, not a correctness bug). Confirmed these are genuinely info-severity and do not affect any of the 5 must-have truths.

### Locked Invariants

| Invariant | Status | Evidence |
|-----------|--------|----------|
| Route prefix `/api/v1/...` (not `/v1/...`) | VERIFIED | All 3 new routes (`org-key`, `events`, `state`) registered under `/api/v1/` in server.go |
| All 3 new routes mTLS-gated behind `requireClientCert` | VERIFIED | `mux.HandleFunc("GET /api/v1/org-key", requireClientCert(s.handleOrgKey))` etc. (server.go:225-232) |
| Per-dispatch revocation re-check works AND server observes out-of-process revocations | VERIFIED | `isRevoked` re-checked in `Broadcast`; `Store.ReloadRevocations` + 5s bounded ticker (WR-02), union-only/fail-closed |
| `internal/policy` untouched/pure | VERIFIED | `git diff --stat 99109e3..HEAD -- internal/policy/` → empty |
| ZERO new external dependencies | VERIFIED | `git diff --stat 99109e3..HEAD -- go.mod go.sum` → empty |
| Fail-closed by default | VERIFIED | `parseLastEventID` fails closed to first-connect on malformed/oversized header; `FetchAndPinOrgKey` writes nothing on wrong-length/non-hex/unverified; `ReloadRevocations` is union-only (can only add revocations, never clear) |
| SSE uses bounded ring (never unbounded memory) | VERIFIED | `fanoutRingCapacity = 500`, hard eviction in `appendRing` (subscribers.go:206-223) |
| `ReadHeaderTimeout` present (WR-04) | VERIFIED | `newAggregatorHTTPServer`: `ReadHeaderTimeout: 10 * time.Second` |

### Requirements Coverage

| Requirement | Source Plan | Description | Status | Evidence |
|-------------|------------|-------------|--------|----------|
| AGG-05 | 34-01, 34-02, 34-03 | Aggregator fans out confirmed `watch_and_block` signals over SSE via bounded worker pool | SATISFIED | Truths 1-3 verified above |
| AGG-06 | 34-03 | Signed state-snapshot endpoint for offline catch-up | SATISFIED | Truth 5 verified above |
| PUSH-04 | 34-04 | Machine subscribes via outbound long-lived SSE (NAT-transparent, resumes via `Last-Event-ID`) | SATISFIED | `corpus.SSESubscribe` reconnect/backoff verified; Truth 1 |
| PUSH-06 | 34-04 | No-push-channel fallback to `SyncConditional` unchanged | SATISFIED | Truth 4 verified above (zero-diff proof) |

No orphaned requirements — REQUIREMENTS.md maps exactly AGG-05, AGG-06, PUSH-04, PUSH-06 to Phase 34, and all four are claimed across the 4 plans' `requirements` frontmatter.

### Anti-Patterns Found

None in phase-34-modified files. A single "not yet implemented" comment exists in `internal/config/config.go` (line 558, `CorpusConfig.Enabled` doc comment) but it predates this phase (Phase 22/23 scope) and is unrelated to any Phase 34 artifact — confirmed via `git diff --stat` that this line is not part of Phase 34's changes.

### Behavioral Spot-Checks / Test Execution

| Behavior | Command | Result | Status |
|----------|---------|--------|--------|
| Full build | `go build ./...` | Clean, no errors | PASS |
| `go vet` | `go vet ./internal/aggregate/... ./internal/corpus/... ./cmd/beekeeper/...` | Clean | PASS |
| Full package test suite | `go test ./internal/aggregate/... ./internal/corpus/... ./internal/config/... ./cmd/beekeeper/... -count=1` | All packages `ok` | PASS |
| CR-01 regression (concurrent Broadcast + Deregister) | `go test ./internal/aggregate/... -run TestFanoutBroadcastConcurrentWithDeregisterNoPanic -v -count=1` | PASS, no panic across 64 subscribers × 200 broadcasts | PASS |
| WR-01/WR-02/WR-03/WR-04/WR-05 targeted tests | (see fix table above) | All PASS | PASS |
| `-race` on `internal/aggregate` | `go test ./internal/aggregate/... -race` | Skipped — `CGO_ENABLED=0` on this Windows dev box (`-race requires cgo`); per CLAUDE.md, `-race` is CI-only on this machine | SKIP (documented constraint, not a gap) |

Note: the `-race` skip is a pre-existing, documented environment constraint (CLAUDE.md: "No WSL integration tests... integration tests are CI-only"; `-race` requires cgo which is disabled on this Windows box). The CR-01 regression test itself is specifically designed to exercise the race window (64 concurrent subscribers, 200 concurrent broadcasts, concurrent deregistration) and passes without `-race`; CI will additionally run it under `-race` per the project's standard gate.

### Human Verification Required

None. All 5 must-have truths, all locked invariants, and all 6 code-review fixes are verifiable via source inspection + automated tests, with no UI/visual/real-time/external-service component in this phase's scope.

### Gaps Summary

No gaps. All 5 observable truths verified with passing regression tests; all 6 code-review findings (1 blocker + 5 warnings) confirmed fixed in the actual source with dedicated tests, not merely claimed in commit messages; both info-level findings left open are genuinely non-blocking and documented as such; zero new dependencies; `internal/policy` untouched; PUSH-06/SC-4 zero-production-diff claim independently verified via `git diff --stat`.

---

_Verified: 2026-07-07_
_Verifier: Claude (gsd-verifier)_
