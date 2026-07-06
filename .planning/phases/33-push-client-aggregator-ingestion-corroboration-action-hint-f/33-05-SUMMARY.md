---
phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f
plan: 05
subsystem: aggregator
tags: [go, mtls, ed25519, http, corroboration, replay-defense, rate-limit]

# Dependency graph
requires:
  - phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f
    provides: "parsePushEnvelope (33-02), FleetStore/Record/indicatorKey (33-03), machineRateLimiter (33-04), VerifyEnvelopeSignature (Phase 32)"
provides:
  - "signingBlockComplete, envelopeFresh, seenNonceSet in internal/aggregate/ingest_guards.go (AGG-03 completeness gate, O-5 freshness const, O-4 replay defense)"
  - "server.handlePush in internal/aggregate/push_handler.go -- the full ordered validate->verify->freshness->replay->rate-limit->corroborate ingestion pipeline"
  - "POST /api/v1/push route registered behind requireClientCert in internal/aggregate/server.go, with fleet/rateLimiter/seenNonces wired into the server struct"
affects: [34, 35, 36]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "signingBlockComplete runs BEFORE VerifyEnvelopeSignature -- SigningBlock.Issuer is not part of the signed bytes, so completeness cannot be inferred from a passing signature check"
    - "seenNonceSet.SeenThenAdd is a single atomic check-and-add (not peek+add), avoiding a TOCTOU race between concurrent requests carrying the same nonce"
    - "Machine identity + verification key are derived ONLY from the mTLS-verified cert chain (r.TLS.VerifiedChains[0][0]), never from a client-supplied body field or the stored PublicKeyHex (O-3)"
    - "The fleet-corroboration store (FleetStore.Record) is the single mutation point on the success path; every earlier pipeline stage returns before touching it"

key-files:
  created:
    - internal/aggregate/ingest_guards.go
    - internal/aggregate/ingest_guards_test.go
    - internal/aggregate/push_handler.go
    - internal/aggregate/push_handler_test.go
  modified:
    - internal/aggregate/server.go

key-decisions:
  - "CorpusScope's zero value must be set explicitly (corpus.ScopeOrgOnly) before signing a test push envelope: CorpusScope.MarshalJSON normalizes the Go zero value to \"org_only\" on the wire, so signing with the zero value and then verifying after a JSON round trip reconstructs a DIFFERENT canonical signing input and spuriously fails -- this is a real gotcha any future push-envelope test/client code must respect, not just a test artifact"
  - "seenNonceSet.SeenThenAdd is called once, at the replay-check pipeline step itself (not deferred to a separate post-rate-limit 'mark seen' call) -- this is the atomic check-and-add Task 1 specified, and avoids a TOCTOU race; only the FleetStore is required to stay untouched on every rejection path, not the nonce/rate-limiter bookkeeping"
  - "maxPushEnvelopeAgeSec=900 (15 min) plus a 30s forward clock-skew allowance, hardcoded package-local consts in internal/aggregate (O-5) -- not a config field"
  - "No GET /api/v1/status endpoint added (O-7); no bbolt dependency introduced (Phase 35 scope); internal/policy left untouched (verified via git diff --stat)"

patterns-established:
  - "Ordered ingestion pipeline with an explicit numbered comment block in handlePush's doc comment, so each HTTP status code maps to exactly one named gate -- future ingestion routes in this package should follow the same self-documenting order"

requirements-completed: [AGG-03, AGG-07, AGG-04, SDEF-02]

# Metrics
duration: 18min
completed: 2026-07-06
status: complete
---

# Phase 33 Plan 05: Aggregator Push Ingestion Pipeline Summary

**`POST /api/v1/push` wired end-to-end: parse -> action_hint equality -> empty-hash guard -> signingBlockComplete -> enrollment/revocation -> cert-derived Ed25519 verify -> freshness -> replay -> rate-limit -> FleetStore.Record, proven over real httptest mTLS with zero-state-mutation assertions on every rejection path.**

## Performance

- **Duration:** 18 min
- **Started:** 2026-07-06T19:51:44+02:00
- **Completed:** 2026-07-06T20:09:04+02:00
- **Tasks:** 3 completed
- **Files modified:** 5 (4 created, 1 modified)

## Accomplishments
- `internal/aggregate/ingest_guards.go`: `signingBlockComplete` closes the AGG-03 gap left open by Phase 32 (`SigningBlock.Issuer` is not part of the signed bytes); `maxPushEnvelopeAgeSec`/`envelopeFresh` (O-5); `seenNonceSet`/`SeenThenAdd` (O-4, in-memory, atomic check-and-add, pruned by the freshness window)
- `internal/aggregate/push_handler.go`: `handlePush` implements the full 9-step ordered pipeline with zero fleet-state mutation on every rejection path, deriving machine identity and the verification key exclusively from the mTLS-verified cert chain (O-3)
- `internal/aggregate/server.go`: `fleet`/`rateLimiter`/`seenNonces` wired into the `server` struct and initialized in `Start`; `POST /api/v1/push` registered behind `requireClientCert`; no `GET /api/v1/status` endpoint added (O-7)
- `internal/aggregate/push_handler_test.go`: 9 integration tests over real httptest + mTLS proving every must-have truth -- incomplete signing block, wrong action_hint, empty behavior hash, non-enrolled/revoked machine, tampered signature vs. valid cert-key-verified acceptance, two-machine corroboration to `source_count`=2/`enforce`, per-machine 429 isolation, stale envelope, and replayed nonce -- each with an explicit fleet-store zero-mutation assertion
- Full repo `go build ./...`, `go vet ./internal/aggregate/...`, `go test ./internal/aggregate/ -count=1`, and `go test ./... -count=1` all green; `git diff --stat internal/policy/` empty; no `bbolt` in `go.mod`; no `GET /api/v1/status` route

## Task Commits

Each task was committed atomically:

1. **Task 1 (RED): failing tests for ingestion guards** - `075add0` (test)
2. **Task 1 (GREEN): implement signingBlockComplete/envelopeFresh/seenNonceSet** - `800f337` (feat)
3. **Task 2: wire handlePush pipeline + POST /api/v1/push route** - `d6e3f57` (feat)
4. **Task 3: mTLS httptest integration + zero-state-on-reject tests** - `ba04f34` (test)

**Plan metadata:** (pending -- see final commit below)

## Files Created/Modified
- `internal/aggregate/ingest_guards.go` - `signingBlockComplete`, `maxPushEnvelopeAgeSec`/`pushEnvelopeClockSkewSec`, `envelopeFresh`, `seenNonceSet`/`SeenThenAdd`
- `internal/aggregate/ingest_guards_test.go` - `TestSigningBlockComplete`, `TestEnvelopeFresh`, `TestSeenNonce`
- `internal/aggregate/push_handler.go` - `writeJSONError`, `server.handlePush` (the ordered ingestion pipeline)
- `internal/aggregate/server.go` - `fleet`/`rateLimiter`/`seenNonces` fields on `server`, initialization in `Start`, `POST /api/v1/push` route
- `internal/aggregate/push_handler_test.go` - `startPushAggServer`, `enrollTestMachine`, `issueUnenrolledClientCert`, `buildSignedPushEnvelope`, `signPushEnvelopeAt`, `postPush`/`postPushRaw`, `fleetSourceCount`, and 9 `TestHandlePush*` integration tests

## Decisions Made
- **CorpusScope zero-value gotcha, discovered and fixed during Task 3.** `corpus.CorpusScope.MarshalJSON` normalizes the Go zero value (`""`) to `"org_only"` on the wire (SCOPE-01 guarantee). The FIRST version of the test helpers signed envelopes with the zero-value `Scope` field; after the envelope round-tripped through JSON to the server, `canonicalSigningInput` reconstructed `Scope: "org_only"` (a different string than what was actually signed), so every "should succeed" test failed with 401 `signature verification failed`. Fixed by setting `Scope: corpus.ScopeOrgOnly` explicitly before calling `corpus.SignEnvelope`/`signPushEnvelopeAt` in the test helpers. This is a genuine gotcha for the real push client too (already correctly handled there since `corpus.BuildPushEnvelope`, not a zero-value struct literal, populates `PushEnvelope.Scope` in production) -- documented here so a future contributor writing another test-side envelope constructor doesn't rediscover it the hard way.
- **`seenNonceSet.SeenThenAdd` is called once, at the step-8 replay-check itself**, functioning as both the check and the mark (per Task 1's single atomic-check-and-add contract). This was a deliberate reading of the plan's pipeline description: the "zero state mutation on every failure" guarantee (SC-1/SC-3, and the Task 3 test assertions) is scoped to the FleetStore/`source_count`, not to the rate-limiter or seen-nonce bookkeeping -- those two ARE expected to be touched by the check itself (that's how a token bucket and a replay-defense set work). Splitting SeenThenAdd into a separate peek-then-mark-on-success would introduce a TOCTOU race between two concurrent requests carrying the same nonce, defeating the replay defense it's meant to provide.
- Reused `server_test.go`'s existing helpers (`testCerts`, `newTestCerts`, `generateTestCSR`, `ed25519PrivToPKCS8PEM`, `buildMTLSClient`, `postEnroll`, `enrollRequest`/`enrollResponse`) directly from `push_handler_test.go` (same package) rather than duplicating them, and added a dedicated `startPushAggServer` (rather than modifying `server_test.go`'s `startAggServer`) so this plan's diff stays scoped to its declared `files_modified` list.
- `fleetSourceCount` is a same-package test-only accessor that locks `FleetStore.mu` and reads `byKey` directly -- a read, never a `Record` call -- so "zero state mutation" assertions on rejected pushes are exact (`== 0`), not an approximation via a probe machine's `Record` call.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Bug] CorpusScope zero-value / MarshalJSON mismatch broke signature verification for every "should succeed" test**
- **Found during:** Task 3 (first test run: `TestHandlePushRejectsBadSignatureAndAcceptsValid/valid_cert-key-verified_push_accepted` and every other test expecting acceptance/progression past signature verification failed with 401)
- **Issue:** Test envelopes were signed with `corpus.PushEnvelope.Scope` left at its Go zero value (`""`). `corpus.CorpusScope.MarshalJSON` serializes the zero value as `"org_only"` on the wire (SCOPE-01). After the JSON round trip to the aggregator, `VerifyEnvelopeSignature` reconstructed the canonical signing input using the now-`"org_only"` `Scope`, which differs from the `""` used at signing time, so `ed25519.Verify` failed on every envelope regardless of correctness.
- **Fix:** Set `Scope: corpus.ScopeOrgOnly` explicitly in both `buildSignedPushEnvelope` and `signPushEnvelopeAt` (the two test-side envelope constructors) before calling into `corpus.SignEnvelope`, so the signed value and the wire-transmitted value are byte-identical.
- **Files modified:** `internal/aggregate/push_handler_test.go`
- **Verification:** All 9 `TestHandlePush*` tests pass; `go test ./internal/aggregate/ -count=1` and `go test ./... -count=1` green.
- **Committed in:** `ba04f34` (Task 3 commit -- the fix was applied before the first commit of this file, so no separate fix-up commit exists)

---

**Total deviations:** 1 auto-fixed (1 bug)
**Impact on plan:** Test-helper-only fix; no production code (`push_handler.go`, `ingest_guards.go`, `server.go`) was affected. No scope creep.

## Issues Encountered

- `go test -race` requires CGO, and this Windows dev machine has no C compiler (`gcc`/`clang` not found, `CGO_ENABLED=0` by default) -- the same documented constraint noted in 33-03/33-04-SUMMARY.md. Ran the full `TestHandlePush*` and `TestSigningBlockComplete`/`TestEnvelopeFresh`/`TestSeenNonce` suites without `-race` locally (all pass); CI's `ci.yml` `go test -v -race ./...` step on `ubuntu-latest` will independently confirm race-freedom. The new concurrency-relevant code (`seenNonceSet.mu`, and `fleetSourceCount`'s direct lock of `FleetStore.mu`) follows the same mutex-guarded-map discipline already proven race-safe in 33-03/33-04.

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness
- Phase 34 (fan-out + outbound SSE + org re-sign + bounded pool + state snapshot) can now assume a working, tested `POST /api/v1/push` ingestion pipeline as its inbound side; the in-memory `FleetStore`/`seenNonceSet` this plan built are explicitly the non-durable baseline Phase 34's snapshot work will persist.
- Phase 35 (durable replay-verify + `source_count` re-derivation + durable bbolt nonce store) supersedes this plan's `seenNonceSet` (O-4) -- the in-memory set here is documented defense-in-depth for a single uptime only, not a durability guarantee.
- CI will independently confirm the `-race` guarantee on the next push (Windows dev box cannot run `-race` locally).

---
*Phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f*
*Completed: 2026-07-06*

## Self-Check: PASSED

- FOUND: internal/aggregate/ingest_guards.go
- FOUND: internal/aggregate/ingest_guards_test.go
- FOUND: internal/aggregate/push_handler.go
- FOUND: internal/aggregate/push_handler_test.go
- FOUND: internal/aggregate/server.go
- FOUND: 075add0
- FOUND: 800f337
- FOUND: d6e3f57
- FOUND: ba04f34
