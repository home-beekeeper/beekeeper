---
phase: 34-aggregator-fan-out-outbound-sse-org-re-sign-bounded-pool-sta
plan: 04
subsystem: infra
tags: [sse, mtls, ed25519, corpus-flywheel, aggregator, go]

# Dependency graph
requires:
  - phase: 34-01
    provides: corpus.SignEnvelopeWithIssuer, aggregate.OrgSigningKeyPath, GET /api/v1/org-key endpoint
provides:
  - "corpus.SSESubscribe — outbound long-lived SSE subscribe client with Last-Event-ID reconnect/resume and exponential backoff (1s->30s)"
  - "corpus.scanSSEEvents — SSE wire-format frame parser (id:/data:/event: fields, comment lines, unknown-field tolerance)"
  - "corpus.FetchAndPinOrgKey — fetches + pins the org Ed25519 public key over the mTLS-verified transport, fail-closed on wrong-length/non-hex/failed connect"
  - "config.PushConfig.OrgSigningPublicKeyPath + corpus.PushClientConfig.OrgSigningPublicKeyPath fields"
  - "cmd/beekeeper maybeStartSSESubscribe + sseSubscribeFn seam, wired into the persistent `catalogs watch` daemon"
  - "PUSH-06/SC-4 regression test locking the offline pull-sync fallback"
affects: [phase-35-receive-side-actuator]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Outbound-only, NAT-transparent long-lived SSE client (stdlib net/http + bufio.Scanner), reconnect via Last-Event-ID with exponential backoff, reusing the existing mTLS transport builder rather than a new library"
    - "Package-level seam vars (sseNewClientFn, sseSubscribeFn) mirroring the established postPushEnvelopeFn/runFirstResponderFn pattern for test-time substitution without a live aggregator"

key-files:
  created:
    - internal/corpus/sse_client.go
    - internal/corpus/sse_client_test.go
  modified:
    - internal/config/config.go
    - internal/config/config_test.go
    - internal/corpus/push_client.go
    - cmd/beekeeper/main.go
    - cmd/beekeeper/catalogs_daemon_test.go

key-decisions:
  - "The long-lived SSE goroutine is hosted by the persistent `catalogs watch` foreground daemon (holds signal.NotifyContext for its full Ctrl+C-bounded lifetime), NOT the scheduled one-shot `catalogs sync` — locked in the plan itself, confirmed correct during execution."
  - "lastEventID is kept in-memory only this phase (no durable sidecar) — 34-RESEARCH Open Question 3's recommendation; a process restart resumes live rather than replaying, acceptable since Phase 35 owns durable state."
  - "scanSSEEvents surfaces an `event: resync` frame to onEvent (as an empty id/data call) rather than special-casing or dropping it — the frame parser makes no behavioral decision, keeping Phase 34 transport-only (T-34-16)."

requirements-completed: [PUSH-04, PUSH-06]

# Metrics
duration: ~20min
completed: 2026-07-07
status: complete
---

# Phase 34 Plan 4: Outbound SSE Subscribe + Org-Key Pinning + Daemon Wiring + SC-4 Regression Lock Summary

**Outbound-only, NAT-transparent SSE client (`corpus.SSESubscribe`) with Last-Event-ID reconnect/backoff, org-key fetch-and-pin over the same mTLS transport, hosted in the persistent `catalogs watch` daemon — plus a regression test locking the SC-4 offline pull-sync fallback.**

## Performance

- **Duration:** ~20 min
- **Completed:** 2026-07-07
- **Tasks:** 3/3
- **Files modified:** 5 modified, 2 created

## Accomplishments
- `internal/corpus/sse_client.go`: `SSESubscribe` (reconnect via `Last-Event-ID`, 1s->30s capped exponential backoff, reset on successful connect, returns only on ctx cancellation), `scanSSEEvents` (SSE frame parser), `FetchAndPinOrgKey` (fetch + pin the org Ed25519 public key over the mTLS-verified transport, fail-closed on any non-32-byte/non-hex/unverified result).
- `config.PushConfig.OrgSigningPublicKeyPath` + `corpus.PushClientConfig.OrgSigningPublicKeyPath` fields wired through with the same doc-comment style as `OrgCACertPath`.
- `cmd/beekeeper/main.go`: `sseSubscribeFn` seam + `maybeStartSSESubscribe` helper, wired into the `catalogs watch` command's RunE right after its `signal.NotifyContext` ctx is built — the SSE stream now lives for the daemon's full lifetime, started only when `cfg.Push.AggregatorURL` is set.
- A dedicated PUSH-06/SC-4 regression test (`TestOfflineFallbackSyncConditionalUnaffectedByPushConfig`) proving `runCatalogsSync` still reaches `catalog.SyncConditional` unconditionally with `cfg.Push == nil` — test-only, zero production changes to `catalogs_daemon.go` or `internal/catalog/`.

## Task Commits

Each task was committed atomically:

1. **Task 1: PushConfig.OrgSigningPublicKeyPath + corpus/sse_client.go** - `f4b21f0` (feat)
2. **Task 2: Host the SSE goroutine in the persistent `catalogs watch` daemon** - `f560fc6` (feat)
3. **Task 3: PUSH-06 / SC-4 offline-fallback regression test** - `a2e7e10` (test)

**Plan metadata:** (this commit, docs)

## Files Created/Modified
- `internal/corpus/sse_client.go` - `SSESubscribe`, `scanSSEEvents`, `FetchAndPinOrgKey`, `buildSSEHTTPClient`/`sseNewClientFn` seam
- `internal/corpus/sse_client_test.go` - reconnect/resume, ctx-cancel-during-backoff, frame-parser, and org-key fetch/pin tests (happy path + 3 fail-closed error paths)
- `internal/config/config.go` - `PushConfig.OrgSigningPublicKeyPath` field
- `internal/config/config_test.go` - `TestPushConfigOrgSigningPublicKeyPath` (round-trip + omitted-field cases)
- `internal/corpus/push_client.go` - `PushClientConfig.OrgSigningPublicKeyPath` field
- `cmd/beekeeper/main.go` - `sseSubscribeFn` seam, `maybeStartSSESubscribe`, `catalogs watch` RunE wiring
- `cmd/beekeeper/catalogs_daemon_test.go` - `TestMaybeStartSSESubscribe` (wiring/defaults/no-op-gate) and `TestOfflineFallbackSyncConditionalUnaffectedByPushConfig` (SC-4 regression lock)

## Decisions Made
- Kept `lastEventID` in-memory-only per the RESEARCH recommendation (Open Question 3) — no new durable sidecar this phase.
- `scanSSEEvents` treats `event: resync` as a plain field that still triggers `onEvent` (no special-casing), keeping the parser purely transport-level; Phase 35 owns any resync-driven state action.
- `TestSSESubscribeReconnectResumesLastEventID`'s test server lets the second connection's handler return naturally (rather than blocking on `r.Context().Done()`) to keep the reconnect-then-cancel sequence deterministic and avoid a race between the client's ctx-cancel propagation and a third dial.

## Deviations from Plan

None - plan executed exactly as written. Task 3 confirmed (rather than found pre-existing) that no prior test in `catalogs_daemon_test.go` explicitly asserted the SC-4 "no push config" path, so a new dedicated test was added per the plan's own fallback instruction ("If not, add ONE regression test").

## Issues Encountered
None.

## User Setup Required
None - no external service configuration required.

## Next Phase Readiness
- Phase 35 (Receive-Side Actuator) can now read `PushConfig.OrgSigningPublicKeyPath` / `PushClientConfig.OrgSigningPublicKeyPath` and consume `SSESubscribe`'s `onEvent` callback to add real verification (`corpus.VerifyEnvelopeSignature` against the pinned org key) and actuation — the transport-only log seam in `maybeStartSSESubscribe` is the exact insertion point.
- Plan 34-03 (aggregator-side `/api/v1/events` SSE handler, wave 2, depends only on 34-01/34-02) is independent of this plan and was not yet executed at the time of this run; `SSESubscribe`'s wire-format expectations (`id:`/`data:` frames, `Last-Event-ID` header) are locked by this plan's tests and match 34-RESEARCH.md's Code Example, so 34-03's server-side implementation has a concrete client-side contract to satisfy.
- No blockers.

---
*Phase: 34-aggregator-fan-out-outbound-sse-org-re-sign-bounded-pool-sta*
*Completed: 2026-07-07*

## Self-Check: PASSED

All created/modified files confirmed present on disk; all 3 task commit hashes (f4b21f0, f560fc6, a2e7e10) confirmed in git log.
