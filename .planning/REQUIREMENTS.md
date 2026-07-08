# Requirements: Beekeeper — v1.6.0 "Corpus Flywheel / Team-Enterprise First Responder"

**Defined:** 2026-06-30
**Core Value:** A hijacked or off-task agent cannot successfully act on the developer's machine without Beekeeper deciding to permit it.
**Scope source:** `beekeeper-corpus-milestone-prd.md` §6 (self-host org aggregation + signed push, the v1.1–1.9 band). First slice only — a minimal end-to-end two-machine containment loop. Builds on v1.4.0's frozen `CorpusSchemaVersion 1.0` + emitted-in-shape push envelope: **transport wiring, not redesign.**

**Milestone boundary decisions (maintainer, 2026-06-30):**

- Enrollment = **PKI bootstrap** (org CA / cert-chain + mutual TLS), not trust-on-first-use.
- Replay defense = **durable bbolt nonce store** in the first slice (closes the aggregator-restart replay window now).
- Receive-side enforce tier = **unsigned overlay (allow→warn) + watcher block** as the enforce-tier; overlay-entry signing (hard block) deferred to the hardening band.

**New dependencies (both no-CGO / pure-Go / single-binary compatible):** `golang.org/x/time/rate` (aggregator rate-limiting), `go.etcd.io/bbolt` (durable nonce store). PKI uses stdlib `crypto/x509` + `crypto/tls`.

---

## v1.6.0 Requirements

Requirements for this milestone. Each maps to exactly one roadmap phase (32–36).

### ENROLL — Fleet Enrollment & PKI Key Model

- [x] **ENROLL-01**: An org operator can stand up an org trust root (CA) and enroll a machine into the fleet, the machine receiving a per-machine enrollment certificate issued by the org CA (no trust-on-first-use).
- [x] **ENROLL-02**: Each enrolled machine holds a distinct per-machine push keypair bound to its enrollment-certificate identity, stored owner-only, separate from the local corpus-signing key.
- [x] **ENROLL-03**: The three signing roles are separated and never conflated — (a) local corpus-signing key (integrity only, never used for push); (b) per-machine push/enrollment key+cert (authenticates the machine to the aggregator); (c) aggregator org-signing key + org CA root (signs fan-out, anchors fleet trust).
- [x] **ENROLL-04**: The aggregator org-signing key and org CA private key are runtime-configurable and generated outside the repo (CI/operator), never committed and never shared with any test key; tests use a generated-in-CI throwaway key.
- [x] **ENROLL-05**: An operator can revoke a machine's enrollment so the aggregator rejects further pushes from that machine.

### AGG — Self-Hosted Org Aggregator

- [x] **AGG-01**: An org can run a self-hosted aggregator via `beekeeper aggregate serve`, a subcommand of the same single binary; no vendor-maintained cloud is required or used.
- [x] **AGG-02**: The aggregator serves over TLS only — mutual TLS using the org CA, where enrollment certs are the client certs; there is no plaintext / `--no-tls` mode.
- [x] **AGG-03**: The aggregator verifies each inbound push before accepting it — machine enrollment cert (chains to the org root, not revoked) + Ed25519 envelope signature + nonce freshness against the durable store.
- [x] **AGG-04**: The aggregator accumulates fleet-level corroboration across machines via the pure `policy.CorroborateOutcome`, records `source_count`, and re-signs fan-out envelopes with the org key.
- [x] **AGG-05**: The aggregator fans out confirmed `watch_and_block` signals to subscribed machines over SSE using a bounded worker pool.
- [x] **AGG-06**: The aggregator exposes a signed state-snapshot endpoint so a machine that was offline can catch up on reconnect.
- [x] **AGG-07**: The aggregator applies per-machine rate limiting on ingest (`golang.org/x/time/rate`).

### PUSH — Signed Push Channel & Durable Replay Defense

- [x] **PUSH-01**: `corpus.canonicalSigningInput` includes `nonce` and `issued_at`, so a captured envelope cannot be replayed with a fresh nonce/timestamp — the breaking wire-format fix, landed BEFORE any transport code.
- [x] **PUSH-02**: The push-envelope `signing` block (issuer / signature / issued_at / nonce) is populated on emit for the first time.
- [x] **PUSH-03**: A machine pushes a newly-confirmed adjudication to the configured aggregator over TLS; `PushNewlyConfirmed` is a no-op when no aggregator is configured.
- [x] **PUSH-04**: A receiving machine subscribes to the aggregator via an outbound long-lived SSE stream (NAT-transparent; resumes via `Last-Event-ID`).
- [x] **PUSH-05**: Every received push is verified (org signature + `issued_at` freshness) and checked against a durable (bbolt) nonce store that survives aggregator/machine restart, rejecting replays.
- [x] **PUSH-06**: With no push channel available, the machine falls back to the existing pull-sync path (`SyncConditional` + local overlay) with unchanged protection.

### ACT — Receive-Side Containment Actuator

- [x] **ACT-01**: A verified `watch_and_block` push triggers a scoped Bumblebee/Pollen scan for the named package/extension version on the receiving machine.
- [x] **ACT-02**: On a local hit, the actuator arms a Sentry watch on the matching process tree via the IPC `CmdWatchArm` path.
- [x] **ACT-03**: On a local hit, the actuator writes an unsigned local catalog overlay entry (escalating allow→warn at the check path) AND the watcher blocks the agent from pulling the flagged version — the watcher block is the enforce-tier containment (overlay-entry signing for a hard block is deferred to the hardening band).
- [x] **ACT-04**: On a local hit, the actuator arms a team First Responder quarantine card in the TUI (red = attacker / coral = Beekeeper); purge stays human/org-policy gated and is never fleet-pushable.
- [x] **ACT-05**: warn(1 source) vs enforce(2+) gating is applied on the actuator path; the receiver re-derives `source_count` locally from verified evidence and never trusts the aggregator's asserted `confidence_tier`.
- [x] **ACT-06**: The local overlay is consulted on the MCP gateway, scan, and watch surfaces (the FRB-05 carry-forward), not only the `beekeeper check` hot path.

### SDEF — Self-Defense & First-Slice Launch Gate

- [x] **SDEF-01**: The receiver applies a string-equality `action_hint` allowlist (`watch_and_block` only) independent of the Go type system, with a fuzz gate on the receive-side envelope parser as a release gate.
- [x] **SDEF-02**: The aggregator applies a string-equality `action_hint` check on ingest (rejecting and mutating zero state on anything other than `watch_and_block`), with a fuzz gate on the inbound-push parser as a release gate.
- [ ] **SDEF-03**: `auto_purge` / any destructive action remains unrepresentable in a pushable envelope and unacceptable at sender, aggregator, and receiver (the compile-time guard plus both string checks).
- [ ] **SDEF-04**: A two-machine end-to-end containment proof (machine A confirms → pushes → machine B receives, verifies, scans, arms within seconds) passes as a first-slice release gate, including an aggregator-restart replay-rejection test.
- [x] **SDEF-05**: `THREAT-MODEL.md` is updated with the honest time-to-containment framing (faster containment for confirmed incidents within an opted-in fleet; not a broader or more authoritative catalog than OSV) and names the first-slice residual risks (the unsigned overlay is warn-tier; overlay signing deferred).
- [ ] **SDEF-06**: A blast-radius audit confirms all PRD §8 guards hold simultaneously at sender, aggregator, and receiver before any public announcement.

---

## Hardening Band (deferred — later points in the PRD §6 v1.1–1.9 range)

Tracked, not in this milestone's roadmap.

### Push hardening

- **HARD-01**: Overlay-entry signing so a confirmed push can hard-BLOCK at the check path (not just warn).
- **HARD-02**: Rate-limit circuit breakers / adaptive throttling beyond per-machine token buckets.
- **HARD-03**: M-of-N / threshold org signing (no single org key can forge fan-out).
- **HARD-04**: Merkle / delta sync protocol + aggregator transparency log.
- **HARD-05**: Graduate transport from SSE to embedded pub/sub (only past ~500-machine fleets).
- **HARD-06**: Grace-period dual-key rotation for the org key; multi-org aggregator isolation.
- **HARD-07**: Transparency-log-backed enrollment beyond the first-slice org CA.

## Out of Scope

Explicitly excluded. Documented to prevent scope creep.

| Feature | Reason |
|---------|--------|
| PRD §7 community shared corpus feed | A later milestone (v2.0) — the harder case with a maintained vendor-run host |
| Maintained vendor cloud / shared push host | Org self-hosts its own aggregator in §6; no vendor cloud in any version of this milestone |
| `community_shareable` scope promotion + anonymization pipeline | v2.0 gate; records stay `org_only`; promotion is never automatic |
| `auto_purge` as a fleet-pushable action | **Anti-feature, never in any version** — unbounded blast radius; purge stays local and human/org-policy gated |
| Automatic `community_shareable` promotion | **Anti-feature** — anonymization is a required explicit step |
| Network host isolation / full EDR containment | Not Beekeeper's job; complements EDR, does not replace it |
| Positioning as a broader/more-authoritative catalog than OSV | Honesty boundary (PRD §8) — the win is faster containment of confirmed incidents within an opted-in fleet |

## Traceability

Final mapping (roadmapper-confirmed 2026-06-30; ROADMAP.md written). Each requirement maps to exactly one phase.

| Requirement | Phase | Status |
|-------------|-------|--------|
| ENROLL-01 | Phase 32 | Planned (32-02) |
| ENROLL-02 | Phase 32 | Planned (32-03) |
| ENROLL-03 | Phase 32 | Planned (32-03) |
| ENROLL-04 | Phase 32 | Planned (32-02) |
| ENROLL-05 | Phase 32 | Planned (32-04) |
| AGG-01 | Phase 32 | Planned (32-05) |
| AGG-02 | Phase 32 | Planned (32-04) |
| PUSH-01 | Phase 32 | Planned (32-01) |
| PUSH-02 | Phase 33 | Complete |
| PUSH-03 | Phase 33 | Complete |
| AGG-03 | Phase 33 | Complete |
| AGG-04 | Phase 33 | Complete |
| AGG-07 | Phase 33 | Complete |
| SDEF-02 | Phase 33 | Complete |
| AGG-05 | Phase 34 | Complete |
| AGG-06 | Phase 34 | Complete |
| PUSH-04 | Phase 34 | Complete |
| PUSH-06 | Phase 34 | Complete |
| PUSH-05 | Phase 35 | Complete |
| ACT-01 | Phase 35 | Complete |
| ACT-02 | Phase 35 | Complete |
| ACT-03 | Phase 35 | Complete |
| ACT-04 | Phase 35 | Complete |
| ACT-05 | Phase 35 | Complete |
| ACT-06 | Phase 35 | Complete |
| SDEF-01 | Phase 35 | Complete |
| SDEF-03 | Phase 36 | Pending |
| SDEF-04 | Phase 36 | Pending |
| SDEF-05 | Phase 36 | Complete |
| SDEF-06 | Phase 36 | Pending |

**Coverage:**

- v1.6.0 requirements: 30 total
- Mapped to phases: 30
- Unmapped: 0 ✓

---
*Requirements defined: 2026-06-30*
*Last updated: 2026-06-30 — traceability finalized after roadmap creation (Phases 32–36)*
