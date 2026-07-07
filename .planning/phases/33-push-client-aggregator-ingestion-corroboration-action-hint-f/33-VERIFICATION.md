---
phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f
verified: 2026-07-06T00:00:00Z
status: passed
score: 5/5 must-haves verified
behavior_unverified: 0
overrides_applied: 0
---

# Phase 33: Push Client + Aggregator Ingestion + Corroboration + action_hint Fuzz Gate Verification Report

**Phase Goal:** A machine can push a signed confirmed-malicious envelope to the aggregator; the aggregator verifies enrollment, accumulates fleet corroboration, rate-limits per machine, and enforces `action_hint` string equality backed by a fuzz release gate.
**Verified:** 2026-07-06
**Status:** passed
**Re-verification:** No — initial verification

## Goal Achievement

### Observable Truths

| # | Truth (ROADMAP Success Criterion) | Status | Evidence |
|---|---|---|---|
| 1 | A push envelope has all four `signing` block fields populated (issuer, signature, issued_at, nonce); an envelope with an empty or partial `signing` block is rejected by the aggregator with no state change | ✓ VERIFIED | `internal/corpus/push_client.go` `PushNewlyConfirmed` signs via `SignEnvelope` then sets `block.Issuer` from the cert CommonName before attaching `env.Signing` — all four fields populated. `internal/aggregate/ingest_guards.go` `signingBlockComplete()` runs BEFORE `VerifyEnvelopeSignature` in `push_handler.go` (step 4, before step 6). `TestHandlePushRejectsIncompleteSigningBlock` (PASS) asserts 400 + zero fleet-state mutation (`fleetSourceCount` == 0) for an empty-`Issuer` envelope. |
| 2 | `PushNewlyConfirmed` is a no-op (zero HTTP calls, zero errors) when `AggregatorURL` is empty; `beekeeper check` exit codes are unaffected by any push failure (fail-open) | ✓ VERIFIED | `PushNewlyConfirmed`'s first statement: `if cfg.AggregatorURL == "" { return nil }` — zero HTTP calls. Every other exit path (sign error, post error) logs via `logPushFailure` and returns `nil`; no path returns a non-nil error. `PushNewlyConfirmed` is called ONLY from `cmd/beekeeper/catalogs_daemon.go`'s `pushNewlyConfirmedMalicious` (off-hot-path, inside `runCatalogsSync`) — confirmed via repo-wide grep that it is never referenced from `internal/check/handler.go`. The daemon wiring itself never propagates the push error (`if pushErr != nil { fmt.Fprintf(errOut, ...) }`, no `return`). `TestPushNewlyConfirmedNoOpWhenURLEmpty` / `TestPushNewlyConfirmedFailOpen` (33-01) pass. |
| 3 | The aggregator rejects any push whose `action_hint` is not exactly `"watch_and_block"` and mutates zero internal state; a fuzz target on the inbound push parser is green and wired as a CI release gate | ✓ VERIFIED | `push_handler.go` step 2: `if env.ActionHint != corpus.ActionHintWatchAndBlock { ...400... }` runs before any state-mutating step. `TestHandlePushRejectsWrongActionHint` (PASS) asserts 400 + zero fleet mutation for `action_hint:"auto_purge"`. `FuzzParsePushEnvelope` exists in `internal/aggregate/push_parser_fuzz_test.go` (`//go:build fuzz`), seeded with a raw `action_hint` smuggling case; ran an 8s local fuzz burst live during this verification — 792 execs, zero panics, `PASS`. `.github/workflows/ci.yml` has a `fuzz-push` job (line 175) running `go test -tags fuzz -run FuzzParsePushEnvelope -fuzz FuzzParsePushEnvelope -fuzztime 30s ./internal/aggregate/`, and `release-gate.needs` (line 297) includes `fuzz-push` — confirmed via grep. |
| 4 | Fleet corroboration (`source_count`) is accumulated by the aggregator via the pure `policy.CorroborateOutcome`; a second machine pushing the same package indicator increments `source_count` in the aggregator's fleet record | ✓ VERIFIED | `internal/aggregate/fleet.go` `FleetStore.Record` calls `policy.CorroborateOutcome(matches, f.thresholds)` verbatim — no reimplementation. `git log 85df8fe..HEAD -- internal/policy/` returns zero commits (purity preserved; last policy change predates Phase 33 by many phases, `af46de4`/`e8bdf8a`/`6db63b1`). `TestHandlePushCorroborationTwoMachines` (PASS) proves two distinct enrolled mTLS-authenticated machines pushing the same `package@version:behaviorHash` yield `source_count`=2/`confidence_tier`="enforce" over the real handler pipeline. `TestFleetStoreDedupSameMachine` and `TestFleetStoreBehaviorHashDivergenceDoesNotCorroborate` (33-03) additionally prove same-machine dedup and O-1 behavior-hash divergence hold. |
| 5 | A machine exceeding the per-machine token-bucket rate limit receives a 429 response; the limit does not affect other enrolled machines | ✓ VERIFIED | `internal/aggregate/ratelimit.go` `machineRateLimiter.Allow` wraps `golang.org/x/time/rate.Limiter` (`defaultPushRate=1`, `defaultPushBurst=5`, O-2 exact values). `push_handler.go` step 9: `if !s.rateLimiter.Allow(cn) { ...429... }`. `TestHandlePushRateLimit429` (PASS) drives >5 rapid requests from one machine (429) and confirms a second machine still gets 200 — per-machine isolation proven over the real httptest mTLS handler, not just the unit-level limiter test. |

**Score:** 5/5 truths verified (0 present-but-behavior-unverified)

### Required Artifacts

| Artifact | Expected | Status | Details |
|---|---|---|---|
| `internal/corpus/push_client.go` | PushClientConfig, PushNewlyConfirmed, buildPushTLSConfig, postPushEnvelope, mustReadCertCommonName | ✓ VERIFIED | 249 lines (≥90 min). All named exports present. `InsecureSkipVerify` never set true (T-33-01). |
| `internal/corpus/push_client_test.go` | 8 tests across no-op/fail-open/signing/enrollment-key/cert-CN | ✓ VERIFIED | Present; part of green `go test ./internal/corpus/...` run. |
| `internal/aggregate/push_parser.go` | `parsePushEnvelope` bounded decode | ✓ VERIFIED | 79 lines (≥35 min). `maxPushBody`/`maxIOCDomains`/`maxPushStringLen` bounds present; never panics (fuzz-proven). |
| `internal/aggregate/push_parser_fuzz_test.go` | `FuzzParsePushEnvelope` release-gate target | ✓ VERIFIED | `//go:build fuzz`; 5-entry seed corpus incl. smuggling + oversized cases; live 8s fuzz run in this verification found 0 panics. |
| `.github/workflows/ci.yml` | `fuzz-push` job + `release-gate.needs` entry | ✓ VERIFIED | Confirmed both via grep: job at line 175, `needs` entry at line 297. |
| `internal/aggregate/fleet.go` | FleetStore, NewFleetStore, indicatorKey, Record → policy.CorroborateOutcome | ✓ VERIFIED | 93 lines (≥60 min). `indicatorKey` = `pkgOrExtID + "@" + version + ":" + behaviorHash` (O-1 exact form). Delegates to `policy.CorroborateOutcome` unmodified. |
| `internal/aggregate/fleet_test.go` | two-machine, dedup, behavior-hash divergence, empty-hash, concurrency tests | ✓ VERIFIED | 7 tests present; green in full-suite run (Windows box skips `-race` locally per documented CGO constraint; CI runs it on ubuntu-latest). |
| `go.mod` | `golang.org/x/time` require | ✓ VERIFIED | `golang.org/x/time v0.15.0` present; `go.etcd.io/bbolt` confirmed absent. |
| `internal/aggregate/ratelimit.go` | machineRateLimiter, Allow, defaultPushRate/defaultPushBurst | ✓ VERIFIED | 65 lines (≥40 min). `defaultPushRate=rate.Limit(1)`, `defaultPushBurst=5` — exact O-2 values. |
| `internal/aggregate/ratelimit_test.go` | burst-then-429 + per-machine isolation tests | ✓ VERIFIED | Present; green. |
| `internal/aggregate/ingest_guards.go` | signingBlockComplete, maxPushEnvelopeAgeSec (O-5), seenNonceSet (O-4) | ✓ VERIFIED | 108 lines (≥45 min). All three primitives present and match plan spec exactly. |
| `internal/aggregate/push_handler.go` | `server.handlePush` full ordered pipeline | ✓ VERIFIED | 142 lines (≥70 min). 9-step ordered pipeline matches plan's `<behavior>` spec exactly, verified by reading the source. |
| `internal/aggregate/server.go` | POST /api/v1/push route + fleet/rateLimiter/seenNonce wiring | ✓ VERIFIED | `fleet`, `rateLimiter`, `seenNonces` fields added to `server` struct, initialized in `Start`; route registered `mux.HandleFunc("POST /api/v1/push", requireClientCert(s.handlePush))`; no `GET /api/v1/status` route added (O-7 confirmed absent). |
| `internal/aggregate/push_handler_test.go` | httptest mTLS integration + zero-state-on-reject tests | ✓ VERIFIED | 9 named tests match plan spec exactly (`TestHandlePushRejects*`, `TestHandlePushCorroborationTwoMachines`, `TestHandlePushRateLimit429`); all pass live in this verification run. |
| `internal/corpus/pushed_clusters.go` | LoadPushedClusters, MarkClusterPushed, PrunePushedClusters | ✓ VERIFIED | 141 lines (≥55 min). Flat JSON array of ClusterID strings; owner-only (0600) write via `platform.SetOwnerOnly`; absent file → empty set, no error. |
| `internal/corpus/pushed_clusters_test.go` | idempotence + prune tests | ✓ VERIFIED | Present; green. |
| `cmd/beekeeper/catalogs_daemon.go` | PushNewlyConfirmed wiring in runCatalogsSync | ✓ VERIFIED | `pushNewlyConfirmedMalicious` called after the FRB-05 overlay pass, inside `cfg.Corpus.Enabled` block; never touches `internal/check/handler.go`; push/sidecar errors logged, never returned. |

### Key Link Verification

| From | To | Via | Status | Details |
|---|---|---|---|---|
| `push_client.go` | `signer.go` | `SignEnvelope(env, cfg.EnrollmentKeyPath)` | ✓ WIRED | Confirmed by source read; enrollment key path passed, never `corpus-signing.key`. |
| `push_client.go` | `enroll_flow.go` pattern | mTLS config with pinned RootCAs, `InsecureSkipVerify=false` | ✓ WIRED | `buildPushTLSConfig` distinct from `buildEnrollmentTLSConfig`'s fingerprint-skip config. |
| `push_parser.go` | `internal/corpus/types.go` | decodes into `corpus.PushEnvelope` | ✓ WIRED | Confirmed by source read. |
| `ci.yml` | `push_parser_fuzz_test.go` | `release-gate.needs` includes `fuzz-push` | ✓ WIRED | Confirmed by grep at both the job definition and needs-list. |
| `fleet.go` | `internal/policy/corroboration.go` | `policy.CorroborateOutcome(matches, f.thresholds)` | ✓ WIRED | Confirmed by source read; zero `internal/policy` diff since before Phase 33. |
| `push_handler.go` | `verify_envelope.go` | `VerifyEnvelopeSignature(env, certPubKey)` AFTER `signingBlockComplete` | ✓ WIRED | Confirmed ordering in source: step 4 (`signingBlockComplete`) precedes step 6 (`VerifyEnvelopeSignature`). |
| `push_handler.go` | `fleet.go` | `s.fleet.Record(...)` on success path only | ✓ WIRED | Confirmed: `Record` call is the last statement before the 200 response, after all 9 rejection gates. |
| `server.go` | `push_handler.go` | `mux.HandleFunc("POST /api/v1/push", requireClientCert(s.handlePush))` | ✓ WIRED | Confirmed by source read. |
| `catalogs_daemon.go` | `push_client.go` | `corpus.PushNewlyConfirmed(cmd.Context(), pushCfg, rec)` | ✓ WIRED | Confirmed inside `pushNewlyConfirmedMalicious`, off-hot-path. |
| `catalogs_daemon.go` | `pushed_clusters.go` | `LoadPushedClusters`/`MarkClusterPushed`/`PrunePushedClusters` | ✓ WIRED | Confirmed: sidecar loaded before the loop, marked per-record, pruned after. |

### Behavioral Spot-Checks

| Behavior | Command | Result | Status |
|---|---|---|---|
| Full aggregate + corpus package tests | `go test ./internal/aggregate/... ./internal/corpus/... -count=1` | both `ok` | ✓ PASS |
| Full repo test suite | `go test ./... -count=1` | all packages `ok` (27 packages) | ✓ PASS |
| `go build ./...` | clean | ✓ PASS |
| `go vet ./internal/aggregate/... ./internal/corpus/... ./cmd/...` | clean | ✓ PASS |
| Fuzz seed-corpus run | `go test -tags fuzz -run FuzzParsePushEnvelope ./internal/aggregate/ -count=1` | `ok` | ✓ PASS |
| Live 8s fuzz burst | `go test -tags fuzz -run FuzzParsePushEnvelope -fuzz FuzzParsePushEnvelope -fuzztime 8s ./internal/aggregate/` | 792 execs, 0 panics, `PASS` | ✓ PASS |
| All 9 `TestHandlePush*` integration tests (named, single run) | `go test ./internal/aggregate/ -run 'TestHandlePush' -v -count=1` | all 9 `PASS` | ✓ PASS |
| `internal/policy` purity | `git log 85df8fe..HEAD -- internal/policy/` | 0 commits | ✓ PASS |
| `golang.org/x/time` present, `bbolt` absent | `grep go.mod` | `golang.org/x/time v0.15.0` present, `bbolt` absent | ✓ PASS |
| No `beekeeper push` CLI command (O-6) | `grep '"push"' cmd/beekeeper/*.go` | no match | ✓ PASS |
| No `GET /api/v1/status` route (O-7) | source read of `server.go` | absent, explicit comment confirms | ✓ PASS |
| `PushNewlyConfirmed` never called from hot path | `grep -rn PushNewlyConfirmed internal/ cmd/` | only referenced in `push_client.go` (def) and `catalogs_daemon.go` (call site) | ✓ PASS |

### Requirements Coverage

| Requirement | Source Plan | Description | Status | Evidence |
|---|---|---|---|---|
| PUSH-02 | 33-01, 33-06 | Push-envelope signing block populated on emit; no-op/fail-open when unconfigured | ✓ SATISFIED | Verified truths #1, #2 above |
| PUSH-03 | 33-01, 33-06 | Machine pushes newly-confirmed adjudication over TLS; no-op when no aggregator | ✓ SATISFIED | Verified truths #1, #2 above |
| AGG-03 | 33-05 | Aggregator verifies inbound push (enrollment cert + signature + freshness) before accepting | ✓ SATISFIED (Phase-33 scope) | Verified truth #1; see note below on REQUIREMENTS.md wording |
| AGG-04 | 33-03, 33-04, 33-05 | Fleet corroboration via pure `policy.CorroborateOutcome`, `source_count` accumulation | ✓ SATISFIED (Phase-33 scope) | Verified truth #4; see note below on REQUIREMENTS.md wording |
| AGG-07 | 33-04, 33-05 | Per-machine rate limiting via `golang.org/x/time/rate` | ✓ SATISFIED | Verified truth #5 |
| SDEF-02 | 33-02, 33-05 | Aggregator `action_hint` string-equality check + fuzz release gate | ✓ SATISFIED | Verified truth #3 |

**Note on REQUIREMENTS.md wording vs. delivered scope (informational, not a gap):** `REQUIREMENTS.md`'s full-text description of AGG-03 mentions "nonce freshness against the **durable** store" and AGG-04 mentions the aggregator "**re-signs fan-out envelopes with the org key**." Neither the durable (bbolt) nonce store nor org re-signing of fan-out envelopes is delivered in Phase 33 — both are explicitly out of scope per `33-CONTEXT.md`'s locked decisions (O-4: in-memory seen-nonce set this phase, durable store is Phase 35; org re-sign + fan-out is Phase 34's SC-2). The ROADMAP.md Phase 33 Success Criteria (the authoritative goal-backward contract for this phase, reproduced as truths 1-5 above) do NOT require either capability, and Phase 34/35's own ROADMAP requirements/success-criteria sections independently cover durable replay defense and org re-signing. This is a pre-existing wording granularity mismatch in REQUIREMENTS.md's per-requirement prose (which describes the eventual end-state of a capability that spans phases) versus the phase-by-phase Traceability table (which marks the requirement fully "Complete" after the first phase that touches it). It does not block Phase 33's own goal achievement, since the ROADMAP contract for this phase was fully met. Flagging so it is not silently forgotten if PUSH-05/AGG-05/AGG-06 in Phase 34/35 are ever cross-checked against the AGG-03/AGG-04 requirement text expecting it to be untouched.

No orphaned requirements: PUSH-02, PUSH-03, AGG-03, AGG-04, AGG-07, SDEF-02 all appear in plan frontmatter `requirements:` fields and are cross-referenced in REQUIREMENTS.md's traceability table as mapped to Phase 33.

### Anti-Patterns Found

None. Scanned all 9 phase-modified/created production files (`push_client.go`, `pushed_clusters.go`, `push_parser.go`, `fleet.go`, `ratelimit.go`, `ingest_guards.go`, `push_handler.go`, `server.go`, `catalogs_daemon.go`) for `TODO|FIXME|XXX|TBD|placeholder|not yet implemented|not available|coming soon` — zero matches.

### Locked Architectural Invariants (33-CONTEXT O-1..O-8)

| Invariant | Status | Evidence |
|---|---|---|
| O-1: behavior-encoded corroboration key | ✓ HELD | `indicatorKey` = `pkgOrExtID + "@" + version + ":" + behaviorHash`, exact form; empty-hash pushes additionally rejected at the handler (step 3) |
| O-2: rate limit 1/s burst 5 keyed by mTLS CommonName | ✓ HELD | `defaultPushRate=rate.Limit(1)`, `defaultPushBurst=5`; `rateLimiter.Allow(cn)` where `cn` is `leaf.Subject.CommonName` from `r.TLS.VerifiedChains[0][0]` |
| O-3: signature verified with cert-derived key, not stored PublicKeyHex | ✓ HELD | `certPubKey, ok := leaf.PublicKey.(ed25519.PublicKey)` then `corpus.VerifyEnvelopeSignature(env, certPubKey)` — `PublicKeyHex` never read in `push_handler.go` |
| O-4: in-memory seen-nonce set | ✓ HELD | `seenNonceSet` is a plain `map[string]time.Time` guarded by `sync.Mutex`; no persistence; comment explicitly defers durable store to Phase 35 |
| O-5: hardcoded freshness const | ✓ HELD | `const maxPushEnvelopeAgeSec = 900` (package-local, not a config field) |
| O-6: no new CLI command | ✓ HELD | grep confirms no `push` subcommand added to `cmd/beekeeper/` |
| O-8: exactly-once idempotence sidecar | ✓ HELD | `pushed-clusters.json` flat JSON array outside the frozen 1.1 corpus schema; `TestPushNewlyConfirmedIdempotentAcrossSyncRuns` (33-06) proves exactly one push across two simulated sync passes |

`internal/policy` purity: ✓ HELD — zero commits touched `internal/policy/` since the phase context was locked (`git log 85df8fe..HEAD -- internal/policy/` returns empty); `policy.CorroborateOutcome` called unmodified.

Dependency hygiene: ✓ HELD — only `golang.org/x/time v0.15.0` added; `go.etcd.io/bbolt` confirmed absent from `go.mod`.

### Human Verification Required

None. All must-haves are either directly observable via source inspection or proven by automated tests/fuzz runs executed live during this verification.

### Gaps Summary

No gaps. All 5 ROADMAP Success Criteria are verified against the actual codebase (not just SUMMARY.md claims): source was read end-to-end for every listed artifact, the full repository test suite (`go test ./... -count=1`, 27 packages) passes, the fuzz target was run live (both a seed-corpus pass and an 8-second fuzz burst) and found zero panics, the CI wiring was confirmed via grep against the real `ci.yml`, and all 8 locked architectural invariants (O-1 through O-8, excluding O-7 which is a scope exclusion also confirmed held) were independently verified against the source rather than trusted from the SUMMARY narrative.

One informational note is recorded above regarding REQUIREMENTS.md's per-requirement prose text for AGG-03/AGG-04 describing capabilities (durable nonce store, org re-signing) that are correctly deferred to Phase 34/35 per the ROADMAP's own phase boundaries — this does not block Phase 33.

---

*Verified: 2026-07-06*
*Verifier: Claude (gsd-verifier)*
