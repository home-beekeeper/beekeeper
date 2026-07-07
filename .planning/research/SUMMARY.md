# Research Summary -- v1.6.0 "Corpus Flywheel / Team-Enterprise First Responder"

**Project:** Beekeeper
**Domain:** Self-hosted org fleet threat-intel aggregation + signed push containment for a local-first agent safety harness
**Researched:** 2026-06-30
**Confidence:** HIGH (all four files grounded in first-party codebase analysis + PRD ss6/ss8 as authoritative scope; MEDIUM on one library version)

---

## Executive Summary

Beekeeper v1.6.0 wires transport onto the frozen v1.4.0 corpus schema -- it is not a redesign. The four-layer corpus schema, push-envelope wire format, Ed25519 signer stub, and local catalog overlay hot path are already shipped. The milestone populates the previously-empty SigningBlock, stands up a self-hosted org aggregator subcommand in the same binary (beekeeper aggregate serve), connects machine-to-aggregator push over outbound SSE (NAT-transparent, zero inbound ports on dev machines), and wires the receive-side actuator so a verified push arms Sentry watch, blocks the agent from pulling the flagged version via the existing overlay, and surfaces a team quarantine card in the TUI. The minimal end-to-end proof is a two-machine containment loop: one machine confirms an incident, pushes to the aggregator, and the second machine receives, verifies, scans, and arms within seconds rather than waiting the default 1-hour catalog sync interval.

The recommended technical approach is maximally conservative: one new external dependency (golang.org/x/time v0.15.0 for aggregator rate-limiting), SSE over stdlib net/http for the push channel (NAT-transparent, auto-reconnect via Last-Event-ID, trivially handles 5-100 org machines), and a three-key model (local corpus signing key / per-machine push enrollment key / aggregator org signing key) that keeps key rotation lifecycles independent. All other capabilities reuse existing code: SignEnvelope/canonicalSigningInput from corpus/signer.go, AddLocalOverlayEntry + NewMultiIndexWithOverlay from catalog/local_overlay.go, the Sentry IPC protocol in ipc/proto.go, and the audit Sink interface. The offline fallback requires zero new code: PushNewlyConfirmed is a no-op when AggregatorURL is empty; SyncConditional and local adjudication continue unchanged.

The critical risk is the fleet action channel itself. The aggregator is a remote-influence channel into every enrolled machine simultaneously; PRD ss8 calls it "the highest-blast-radius component in the product." Five security guards must not slip to the later hardening band: (1) add nonce + issued_at to canonicalSigningInput before any transport code (the current v1.4.0 signing input omits them, making pushes trivially replayable); (2) receiver-side string-equality action_hint allowlist + fuzz gate (the Go compile-time type guard evaporates at the network boundary); (3) receiver re-derives corroboration from source_count, never trusting the aggregator confidence_tier claim; (4) org aggregator key is runtime-configurable and CI-generated, never committed (ties directly to the beekeeper-self key-rotation incident); (5) TLS required on the aggregator with no --no-tls flag. Every deferred hardening item (rate-limit circuit breakers, M-of-N signing, durable bbolt nonce store, Merkle/delta sync, full pub/sub maturity, overlay-entry signing) is explicitly out of first slice.

---

## Key Findings

### Recommended Stack

The v1.6.0 stack change is deliberately minimal. The existing harness (Go 1.25, Bubble Tea v2, cilium/ebpf, fsnotify, cosign CI tooling) is locked and not re-researched. The single new external dependency is golang.org/x/time v0.15.0 for token-bucket rate-limiting on the aggregator /v1/push endpoint -- consistent with the existing golang.org/x/ family already in go.mod. All other capabilities come from stdlib (crypto/ed25519, net/http, encoding/json, sync) or extend existing internal packages without new go get commands.

**Core technologies:**
- net/http stdlib mux: aggregator server (three endpoints) -- zero new deps, same pattern as beekeeper gateway
- SSE over net/http: push fan-out transport -- HTTP-native, proxy-transparent, auto-reconnect via Last-Event-ID, zero CGO, handles 5-100 machines; NATS/MQTT/WebSocket rejected
- crypto/ed25519 stdlib: three-key signing model -- reuses corpus/signer.go and catalog/verify.go patterns; VerifyEnvelope is a 10-line addition
- golang.org/x/time/rate: aggregator per-machine rate limiting -- token bucket, no CGO, BSD-3-Clause, one new go.mod entry
- JSON enrollment file + NDJSON corpus store: aggregator-side storage -- mirrors existing corpus store; no bbolt/sqlite for 5-100 machines (deferred to v1.7+)
- beekeeper aggregate serve: same binary subcommand -- reuses config/audit/IPC/Cobra infra; no separate module or release pipeline

**Rejected options (documented):** NATS embedded (~20MB lib violates minimal-deps), NATS server (requires second binary, violates self-host constraint), MQTT (requires external broker), Redis pub/sub (external service), WebSocket (SSE achieves identical semantics at zero dep cost), bbolt (correct but premature for first slice), gRPC/protobuf (JSON/NDJSON sufficient), JWT libraries (raw Ed25519 already implemented), Sigstore cosign as Go lib (30+ transitive deps, CI-only), separate beekeeper-aggregate binary (splits release pipeline).

### Expected Features

**Must have -- table stakes (all P1 for first slice):**
- Self-hosted org aggregator endpoint (beekeeper aggregate serve) -- org runs it, Beekeeper does not
- Machine-to-aggregator signed push of confirmed-malicious records -- first population of SigningBlock; watch_and_block only via compile-time guard
- Fleet enrollment (beekeeper fleet enroll) -- opt-in; generates Ed25519 enrollment key; mandatory fingerprint confirmation (no --skip-verification flag)
- Per-push Ed25519 signature verification on receive side -- against pinned org public key; nonce dedup; freshness window check
- Receive-side scoped Bumblebee/Pollen scan -- independent verification before arming; prevents false-positive card arms
- Sentry watch elevation on scan hit -- reuses Phase 24 FRB-02 watch directive via IPC CmdWatchArm
- Block agent from pulling flagged version -- AddLocalOverlayEntry with verdict: block; overlay already wired to beekeeper check hot path
- First Responder team quarantine card arm -- reuses Phase 24 FRB-01..05 with team-provenance label
- warn vs enforce gating on push path -- enforced by receiver from source_count, not from confidence_tier claim
- Offline pull-sync fallback documented -- no code change; PushNewlyConfirmed is no-op when AggregatorURL empty
- Local catalog overlay wiring for MCP gateway + scan + watch -- carry-forward from v1.4.0 FRB-05

**Should have -- differentiators:**
- No maintained Beekeeper cloud -- aggregator ships as a subcommand; org data never leaves org
- Compile-time auto_purge exclusion already in place (SCHEMA-02 from Phase 22)
- Corroboration gate on push path enforced independently by receiver
- Receive-side independent scoped scan before arming
- Bounded fan-out worker pool (50 concurrent) + idempotent receiver
- Signed state-snapshot endpoint for offline catch-up

**Defer to v1.1-1.9 hardening band:**
Rate-limit circuit breakers; M-of-N threshold signing; durable bbolt nonce store; Merkle/delta sync; full persistent WebSocket/SSE; overlay-entry signing; grace-period dual-key rotation; multi-org aggregator isolation; aggregator Merkle transparency log; community_shareable anonymization pipeline.

**Out entirely (all v1.x):**
PRD ss7 community shared feed / maintained vendor cloud (v2.0 only); auto_purge as fleet-pushable action (compile-time guard, never); full network host isolation as pushable action; agent-mediated push relay.

### Architecture Approach

The push/aggregator layer integrates via new packages (internal/corpus/{enrollment,push_client,push_receiver,receiver_actuator,verify_envelope}.go and new internal/aggregate/ package) plus modifications to IPC proto, Sentry daemon handlers, config, and Cobra wiring. The enforcement hot path (internal/check/handler.go RunCheck) is explicitly unmodified -- the only way the push path affects it is passively via the existing NewMultiIndexWithOverlay mmap read. Push submission runs after RunAdjudicationBatch in the runCatalogsSync daemon loop; push reception runs in a separate goroutine; both are off the hot path. The pure function libraries (internal/policy, internal/pkgparse, internal/posture) are untouched.

**Major components:**
1. Push client (internal/corpus/push_client.go) -- reads confirmed-malicious corpus records, signs with enrollment key, HTTP-POSTs to aggregator; no-op when AggregatorURL empty
2. Org aggregator server (internal/aggregate/) -- receives signed push envelopes, verifies machine enrollment + Ed25519 + nonce, accumulates fleet-level corroboration via policy.CorroborateOutcome, re-signs fan-out with org key, fans out via SSE
3. Push receiver + actuator (internal/corpus/push_receiver.go, receiver_actuator.go) -- SSE client on each machine; verifies org signature + nonce ring + freshness; four-step arm (overlay entry, IPC CmdWatchArm, watch block, First Responder card)
4. Enrollment (internal/corpus/enrollment.go, beekeeper enroll) -- generates per-machine push enrollment key, registers with aggregator, pins org public key with mandatory fingerprint confirmation
5. Envelope verifier (internal/corpus/verify_envelope.go) -- VerifyEnvelopeSignature; reuses canonicalSigningInput from same package

**Three-key model (locked):** Local corpus signing key (Issuer "local", NOT used for push) / per-machine push enrollment key (authenticates push submissions) / aggregator org signing key (signs all fan-out; CI-generated test key is separate from production; enrolled machines pin only the public key).

**Zero-code offline fallback:** SyncConditional + existing local overlay are the fallback. PushNewlyConfirmed is a no-op when AggregatorURL is empty.

### Critical Pitfalls

1. **Nonce not in canonicalSigningInput (trivially replayable pushes)** -- The v1.4.0 signer intentionally excludes Nonce and IssuedAt from the signed payload. With transport, an attacker can copy a valid signed envelope, replace Nonce with fresh CSPRNG and IssuedAt with current timestamp, and the signature still verifies. Fix BEFORE writing any transport code. This is a breaking wire-format change that must precede all push integration tests.

2. **Fleet action channel blast radius: all four guards must hold simultaneously** -- The compile-time ActionHint typed constant evaporates at the network boundary. Aggregator and receiver must independently apply string-equality action_hint checks. Receiver must re-derive corroboration from source_count, never trusting confidence_tier. Fuzz target on receive-side parser is a first-slice release gate.

3. **Org aggregator key rotation without bricking the fleet** -- Mirrors the beekeeper-self key-rotation incident (THREAT-MODEL ss6). Org key must be runtime-configurable (loaded from self-protected StateDir, not compiled in); test suite uses CI-generated key never committed. Grace-period dual-key rotation deferred but runtime-configurable design is first-slice mandatory.

4. **TLS required on the aggregator with no loopback escape** -- Unlike beekeeper gateway (loopback default), the aggregator is always remote-facing. Must refuse to start without TLS; no --no-tls flag in any form. Per-machine bearer tokens are the first-slice auth primitive.

5. **TOFU enrollment is a silent MITM window** -- Enrollment command must display aggregator Ed25519 public key fingerprint in SSH-style colon-separated hex and require typed confirmation. No --skip-verification flag.

6. **Over-claiming time-to-containment** -- Push beats pull only for confirmed incidents within the opted-in fleet. THREAT-MODEL.md ss15 and CLI success messages must carry PRD ss6 honesty language before any public announcement.

---

## Implications for Roadmap

**FIRST SLICE = Phases 32-36.** Phase numbering continues from the current highest phase 31.

### Phase 32: Key Infrastructure + Aggregator Scaffold + Enrollment + TLS Gate

**Rationale:** The nonce fix is a breaking wire-format change that must precede all transport code. All five mandatory security guards depend on the three-key model and enrollment being correct first. No phase after this can be safe if this phase is incomplete.

**Delivers:**
- Fix canonicalSigningInput to include Nonce + IssuedAt (done before any integration test)
- internal/corpus/enrollment.go -- LoadOrCreateEnrollmentKey; separate key path from corpus-signing.key
- internal/corpus/verify_envelope.go -- VerifyEnvelopeSignature; canonical-input stability tests
- internal/config/ -- add PushConfig struct (AggregatorURL, EnrollmentKeyPath, OrgPublicKeyPath, PushEnabled, ReceiveListenAddr, MaxEnvelopeAgeSec)
- internal/aggregate/server.go -- /api/v1/enroll only (skeleton); store.go -- enrolled-machines JSON; TLS-required startup gate (no --no-tls)
- beekeeper aggregate serve (enrollment only) + beekeeper enroll (mandatory fingerprint confirmation; no --skip-verification)
- CI-generated test key separate from production key; zero test key literals in non-test files

**Self-defense deliverable:** nonce fix + test/prod key separation + TLS gate + enrollment fingerprint requirement

**Avoids:** Pitfalls 2, 5, 6, 11

**Research flag:** Standard patterns -- Ed25519 key management, TLS startup gate, enrollment fingerprint are well-documented stdlib patterns

---

### Phase 33: Push Client + Aggregator Ingestion + Machine Corroboration + action_hint Fuzz Gate

**Rationale:** Depends on Phase 32. Aggregator push ingestion and corroboration re-check must exist before fan-out -- otherwise Phase 34 would fan out unverified content.

**Delivers:**
- internal/corpus/push_client.go -- PushNewlyConfirmed: corpus scan + BuildPushEnvelope + SignEnvelope with enrollment key; HTTP POST to /api/v1/push (10s timeout); push failure never changes RunCheck exit code
- internal/aggregate/ingester.go -- verify machine Ed25519 + nonce cache + freshness + string-equality action_hint == "watch_and_block" check + corroboration accumulation
- internal/aggregate/corroborator.go -- fleet-level CorroborateOutcome wrapper; calls policy.CorroborateOutcome (pure lib untouched)
- cmd/beekeeper/catalogs_daemon.go -- call PushNewlyConfirmed after RunAdjudicationBatch; no-op when AggregatorURL empty
- golang.org/x/time/rate per-machine token bucket
- Fuzz target: aggregator inbound push envelope parser; assert action_hint != "watch_and_block" rejected + zero state mutation

**Self-defense deliverable:** aggregator-side action_hint string check; corroboration re-check; fuzz gate as release gate

**Avoids:** Pitfalls 1, 4, 9

**Research flag:** Standard patterns -- follows http_sink.go submit pattern + ENV-03 fuzz precedent

---

### Phase 34: Aggregator Fan-out + Outbound SSE Channel + Org Re-signing + Bounded Worker Pool + State Snapshot

**Rationale:** Depends on Phase 33. State-snapshot endpoint must exist before Phase 35 can test offline catch-up.

**Delivers:**
- internal/aggregate/signer.go -- re-signs fan-out PushEnvelope with org key; fresh nonce per machine
- internal/aggregate/fanout.go -- SSE subscriber registry (sync.Map); SSE fan-out (Content-Type: text/event-stream; http.NewResponseController(w).Flush(); Last-Event-ID reconnect replay); bounded worker pool (max 50 concurrent; 30s per-machine timeout; skip-and-log on timeout)
- Aggregator GET /v1/events SSE endpoint; GET /v1/corpus pull-sync fallback with ETag
- Signed state-snapshot endpoint (GET /v1/state): aggregator signs full current watchlist; 1h freshness; machine uses for offline catch-up (not expired push replay)
- Full beekeeper aggregate serve (push + fan-out + SSE + state snapshot)

**Self-defense deliverable:** bounded worker pool (structural cap against push storm); idempotent fan-out; state snapshot (offline divergence prevention)

**Avoids:** Pitfalls 7, 8

**Research flag:** Standard patterns -- SSE handler, bounded goroutine pool, ETag conditional GET are well-documented Go patterns

---

### Phase 35: Receive-Side Actuator + action_hint Check + source_count Re-derivation + Receiver Fuzz Gate + Overlay Wiring Carry-forward

**Rationale:** Depends on Phase 34 (fan-out envelope shape must be finalized before receiver is written against it). Closes the loop on the receiving machine. Completes FRB-05 carry-forward.

**Delivers:**
- internal/corpus/push_receiver.go -- SSE client; auto-reconnect via Last-Event-ID; VerifyEnvelopeSignature first; nonce ring (in-memory TTL, 15-min window); freshness check [now - 15min, now + 5min] with beekeeper diag clock-skew diagnostic; string-equality action_hint == "watch_and_block" check
- internal/corpus/receiver_actuator.go -- receiverActuate: (a) AddLocalOverlayEntry (unsigned, warn-only -- watcher block is the enforce-tier); (b) ipc.Encode(CmdWatchArm); (c) watch daemon version-block rule; (d) TUI First Responder card arm with team-provenance label; source_count re-derivation (enforce only when source_count >= 2, independent of confidence_tier)
- internal/ipc/proto.go -- add CmdWatchArm, WatchArmCommand{PackageID, Version, ConfidenceTier}, WatchArmResponse
- internal/sentry/{linux,darwin,windows}/daemon.go -- handle CmdWatchArm: update RuleConfig.Targets, tighten threshold to 1
- cmd/beekeeper/main.go -- wire beekeeper push-receive serve
- Local catalog overlay wiring for MCP gateway + beekeeper scan + beekeeper watch (FRB-05 carry-forward)
- Fuzz target: receive-side envelope parser; assert action_hint != "watch_and_block" and tampered signatures cause rejection + zero filesystem mutation or Sentry call

**Self-defense deliverable:** receiver-side action_hint string check; source_count re-derivation independent of aggregator claim; receiver fuzz gate as release gate; overlay wiring completes enforcement surface coverage

**Avoids:** Pitfalls 1, 3, 4, 9

**Research flag:** Needs attention -- Sentry daemon CmdWatchArm handler differences across linux/darwin/windows; IPC backward-compat; beekeeper diag current state; FRB-05 carry-forward call sites

---

### Phase 36: End-to-End Two-Machine Containment Proof + THREAT-MODEL Update + Blast-Radius Audit (Release Gate)

**Rationale:** Integration tests are the only way to verify all five mandatory security guards hold simultaneously. THREAT-MODEL.md ss15 and blast-radius audit are release gates before any public announcement.

**Delivers:**
- End-to-end two-machine containment integration test: Machine A adjudicates malicious -> push client sends -> aggregator ingests + re-signs -> Machine B SSE client receives -> actuator arms overlay + Sentry IPC -> beekeeper check after arm returns warn for flagged package
- Adversarial tests: replayed nonce rejected; tampered action_hint rejected + audit record; confidence_tier: enforce with source_count: 1 grants watch-only; expired IssuedAt (>15min) rejected
- Offline fallback test: AggregatorURL = "" -> PushNewlyConfirmed no-op -> RunCheck unaffected
- State-snapshot catch-up test: machine reconnecting after 24h receives current org watchlist state
- docs/THREAT-MODEL.md ss15: "Fleet Push Containment" with honest time-to-containment scope per PRD ss8; CLI success messages say "armed watchlist on enrolled machines for confirmed incident" not "fleet protected"
- Full blast-radius audit: all five mandatory guards hold simultaneously; no purge endpoint in aggregator HTTP mux; corpus-signing.key not used as enrollment key
- Looks-Done-But-Isnt checklist from PITFALLS.md committed as CI gate

**Self-defense deliverable:** the entire phase IS the self-defense; blast-radius audit is the release gate

**Avoids:** All 11 pitfalls via adversarial verification

**Research flag:** Standard patterns -- integration test harness follows Phase 23 ENV-03 fuzz pattern; THREAT-MODEL update follows v1.4.0 precedent

---

### Phase Ordering Rationale

- Phase 32 first: nonce fix is a breaking wire-format change that must precede all transport code; all five security guards depend on the three-key model and enrollment being correct
- Phase 33 before 34: corroboration accumulation must exist in aggregator before fan-out fires
- Phase 34 before 35: fan-out envelope shape must be finalized before receiver is written against it
- Phase 35 before 36: end-to-end tests require all components to exist
- Phase 36 is the release gate: no public announcement before the blast-radius audit passes

### Deferred to v1.1-1.9 Hardening Band

Rate-limit circuit breakers; M-of-N / threshold signing; durable bbolt nonce store (closes aggregator-restart replay window; in-memory is documented accepted risk); efficient Merkle/delta sync; full persistent WebSocket/SSE with guaranteed delivery and retry; overlay-entry signing (first slice ships warn-only unsigned overlay + watcher block as enforce-tier); grace-period dual-key rotation; per-machine token rotation automation; mTLS for airgapped orgs; multi-org aggregator isolation; aggregator Merkle transparency log; push log in TUI; aggregator monitoring/alerting; community_shareable anonymization pipeline.

### Out Entirely (all v1.x)

PRD ss7 community shared feed / maintained Beekeeper vendor cloud (v2.0 only); auto_purge as fleet-pushable action (compile-time guard, never); full network host isolation as pushable action; agent-mediated push relay.

### Research Flags

Phases needing deeper research or careful attention during planning:
- **Phase 35:** Sentry daemon CmdWatchArm handler differences across linux/darwin/windows; IPC protocol extension backward-compat; beekeeper diag current subcommand state; FRB-05 carry-forward call sites for MCP gateway/scan/watch

Phases with standard patterns (skip research-phase):
- **Phase 32:** Ed25519 key management, TLS startup gate, enrollment fingerprint -- well-documented stdlib
- **Phase 33:** SSE/HTTP POST transport, golang.org/x/time/rate, aggregator fuzz target -- follows existing patterns
- **Phase 34:** Bounded goroutine pool, SSE handler, ETag conditional GET -- well-documented Go patterns; mirrors SyncConditional
- **Phase 36:** Integration test harness, THREAT-MODEL update -- follows Phase 23 fuzz gate and v1.4.0 blast-radius audit precedents

---

## Confidence Assessment

| Area | Confidence | Notes |
|------|------------|-------|
| Stack | HIGH (one LOW caveat) | All decisions grounded in first-party codebase analysis; golang.org/x/time v0.15.0 version is LOW confidence (webfetch 2026-06-30; verify before go.mod addition) |
| Features | HIGH | PRD ss6/ss8 authoritative; prior art (MISP, TAXII 2.1, CrowdStrike, Sigstore, Headscale, HMAC webhook) corroborated against multiple HIGH-confidence sources |
| Architecture | HIGH | All component boundaries and integration seams verified against named source files with line references; data flow traced through first-party code |
| Pitfalls | HIGH | Grounded in real beekeeper-self key-rotation incident, THREAT-MODEL ss4/ss6/ss8/ss14, PRD ss8 risk register, and canonicalSigningInput code inspection |

**Overall confidence:** HIGH

### Gaps to Address During Planning

- golang.org/x/time v0.15.0 version: verify against go list -m -u golang.org/x/time before adding to go.mod; may have newer point release
- Aggregator-restart replay window: in-memory nonce cache is documented accepted risk; Phase 36 must include a test that documents the window size and asserts behavior on restart
- Overlay-entry signing (warn-vs-block tradeoff): Phase 35 ships warn-only unsigned overlay + watcher block as enforce-tier; hardening band must revisit before watcher block reliance becomes a single point of failure
- beekeeper diag surface for clock-skew rejection: subcommand current state needs verification before Phase 35 planning
- IPC CmdWatchArm backward compatibility: new CommandKind must be tested against daemon handlers on all three platforms before Phase 35 integration work begins

---

## Sources

### Primary (HIGH confidence -- first-party codebase)

- internal/corpus/signer.go -- LoadOrCreateSigningKey, SignEnvelope, canonicalSigningInput (nonce omission confirmed)
- internal/corpus/types.go -- frozen PushEnvelope, SigningBlock, ActionHint, ActionHintWatchAndBlock
- internal/corpus/action_hint.go -- compile-time blast-radius guard
- internal/catalog/verify.go -- VerifySignatureWithKey Ed25519 pattern
- internal/catalog/sync.go -- SyncConditional ETag/If-None-Match pattern
- internal/catalog/local_overlay.go -- AddLocalOverlayEntry, NewMultiIndexWithOverlay
- internal/audit/http_sink.go -- HTTP POST fire-and-forget submit pattern
- internal/catalog/selfkey.go -- key rotation commentary and ROTATION incident history
- internal/check/handler.go -- enforcement hot path; NewMultiIndexWithOverlay wiring (line 243)
- internal/ipc/proto.go -- IPC command framing
- docs/THREAT-MODEL.md ss4, ss6, ss8, ss14 -- coordinated poisoning, key-rotation incident, gateway plaintext-HTTP residual
- beekeeper-corpus-milestone-prd.md ss6, ss8 -- authoritative scope and risk register
- go.mod -- confirmed existing deps; golang.org/x/time not currently present

### Secondary (HIGH confidence -- established prior art)

- MISP server synchronization docs -- push/pull sync, sharing groups
- OASIS TAXII 2.1 spec -- Collections vs Channels, authenticated subscription
- CrowdStrike falconpy / automation blog -- automated containment patterns, MTTC
- Sigstore/Rekor docs (chainguard.dev) -- append-only log semantics
- Headscale (github.com/juanfont/headscale) -- pre-authkey enrollment, Ed25519 machine identity
- Webhook HMAC + replay protection guides -- nonce + timestamp best practices

### Tertiary (LOW confidence -- webfetch)

- pkg.go.dev/golang.org/x/time/rate -- v0.15.0 (Feb 11, 2026); verify before go.mod addition
- SSE handler pattern (freecodecamp.org) -- http.NewResponseController(w).Flush() usage
- NATS comparison docs (docs.nats.io) -- confirmed separate binary requirement; basis for rejection

---
*Research completed: 2026-06-30*
*Ready for roadmap: yes*
