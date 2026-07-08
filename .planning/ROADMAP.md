# Roadmap: Beekeeper

> Multi-milestone master. Shipped milestones are collapsed with links to their full archives under `milestones/`. The parked v1.1.0 "Pollen" section is preserved in place (resume artifacts live in `docs/release-runbook.md` + `phases/05-*/.continue-here.md`).

## Milestones

- ✅ **v1.0.0 — Comprehensive Standalone Release** — Phases 1–11 (shipped 2026-06-01)
  Full detail: [`milestones/v1.0.0-ROADMAP.md`](milestones/v1.0.0-ROADMAP.md). Audit: PASSED — [`milestones/v1.0.0-MILESTONE-AUDIT.md`](milestones/v1.0.0-MILESTONE-AUDIT.md).

- 🔄 **v1.1.0 — "Pollen"** — Phases 1–5 (PARKED at maintainer release checkpoint)
  Goal: Own Windows inventory compatibility via a bounded Apache-2.0 Bumblebee derivative so the Windows CI matrix goes fully green. *(The standalone Pollen tool shipped publicly as v0.2.0 in the v1.3.0 cycle; the GSD milestone remains parked, not closed.)*

- ✅ **v1.2.0 — "Runtime Behavioral Hardening"** — Phases 6–9 (shipped 2026-06-04)
  Full detail: [`milestones/v1.2.0-ROADMAP.md`](milestones/v1.2.0-ROADMAP.md).

- ✅ **v1.3.0 — "Web Presence & Documentation"** — Phases 10–21 (shipped 2026-06-11)
  Full detail: [`milestones/v1.3.0-ROADMAP.md`](milestones/v1.3.0-ROADMAP.md). Summary: [`MILESTONES.md`](MILESTONES.md).

- ✅ **v1.4.0 — "Adjudicated Corpus (Local Loop)"** — Phases 22–25 (shipped 2026-06-15)
  Full detail: [`milestones/v1.4.0-ROADMAP.md`](milestones/v1.4.0-ROADMAP.md). Requirements: [`milestones/v1.4.0-REQUIREMENTS.md`](milestones/v1.4.0-REQUIREMENTS.md). Audit: RESOLVED — found the FRB-05 enforcement BLOCKER, fixed same-day at close ([`milestones/v1.4.0-MILESTONE-AUDIT.md`](milestones/v1.4.0-MILESTONE-AUDIT.md)).

- ✅ **v1.5.0 — "Install Posture"** — Phases 26–31 (shipped 2026-06-22 as release `v1.1.0`)
  Full detail: [`milestones/v1.5.0-ROADMAP.md`](milestones/v1.5.0-ROADMAP.md). Requirements: [`milestones/v1.5.0-REQUIREMENTS.md`](milestones/v1.5.0-REQUIREMENTS.md). Audit: `tech_debt` (zero blockers) — [`milestones/v1.5.0-MILESTONE-AUDIT.md`](milestones/v1.5.0-MILESTONE-AUDIT.md). Maintainer-signed `v1.1.0` tag on merged `main`. *Internal GSD number v1.5.0 (decoupled from the parked v1.1.0 "Pollen" milestone); released publicly as v1.1.0.*

- 🔄 **v1.6.0 — "Corpus Flywheel / Team-Enterprise First Responder"** — Phases 32–36 (IN PROGRESS — started 2026-06-30)
  Goal: Propagate the adjudicated-corpus moat across an org's machines via a self-hosted aggregator + signed push + receive-side scan-and-arm, with no maintained cloud and no fleet-pushable destructive action. Scope: `beekeeper-corpus-milestone-prd.md` §6 (first slice — minimal end-to-end two-machine containment loop). Requirements: [`REQUIREMENTS.md`](REQUIREMENTS.md).

## Phases

<details>
<summary>✅ v1.0.0 Comprehensive Standalone Release (Phases 1–11) — SHIPPED 2026-06-01</summary>

- [x] Phase 1: Foundation + Hook Handler (6/6 plans)
- [x] Phase 2: Policy Engine + Multi-Source Catalogs (9/9)
- [x] Phase 3: Editor Extension Defense (5/5)
- [x] Phase 4: Integration Surfaces (5/5)
- [x] Phase 5: Linux Sentry (5/5)
- [x] Phase 6: LlamaFirewall + Audit Sinks (5/5)
- [x] Phase 7: Cross-Platform Sentry (5/5)
- [x] Phase 8: TUI Dashboard (9/9)
- [x] Phase 9: Policy as Code + Self-Defense Capstone (5/5)
- [x] Phase 10: Cross-Phase Integration Closure (1/1)
- [x] Phase 11: v1.0.0 PRD-Gap Closure (pre-push) (1/1)

</details>

### v1.1.0 "Pollen" — Windows Inventory Compatibility (PARKED)

- [x] **Phase 1: Fork Setup & Discipline** — tag `v0.1.1-pollen.1` shipped
- [~] **Phase 2: Windows Root Resolver** — code complete; tag deferred to M2 close
- [~] **Phase 3: Windows Path Representation** — code complete & verified 2026-06-02; tag deferred
- [~] **Phase 4: Windows Extension & MCP Coverage** — code complete & verified 2026-06-02; tag deferred
- [ ] **Phase 5: Contribution-Back & Milestone Close** — not started (parked)

<details>
<summary>✅ v1.2.0 Runtime Behavioral Hardening (Phases 6–9) — SHIPPED 2026-06-04</summary>

- [x] Phase 6: Corroboration Severity Hardening (3/3 plans)
- [x] Phase 7: Sensitive-Path Runtime Enforcement (3/3)
- [x] Phase 8: Package-Manager Nudge + Behavioral Test Suite (8/8)
- [x] Phase 9: v1.2.0 Tech-Debt Cleanup (5/5 +1 fix)

Full detail: [`milestones/v1.2.0-ROADMAP.md`](milestones/v1.2.0-ROADMAP.md).

</details>

<details>
<summary>✅ v1.3.0 Web Presence & Documentation (Phases 10–21) — SHIPPED 2026-06-11</summary>

- [x] Phase 10: Hook-Block Protocol Compliance & Multi-Harness Enforcement (6/6) — seed, shipped 2026-06-05
- [x] Phase 11: Scaffold & Toolchain Isolation (1/1) — SITE-01, SITE-02
- [x] Phase 12: Design System (3/3) — DSYS-01–04
- [x] Phase 13: Docs Content Pipeline (3/3) — DOCS-01
- [x] Phase 14: Changelog Pipeline (2/2) — CHG-01–03
- [x] Phase 15: Marketing Home (3/3) — HOME-01–05 (SITE-03 deferred→Vercel)
- [x] Phase 16: 3D Layer (3/3) — GFX-01–04
- [x] Phase 17: SEO & Static Assets (3/3) — SEO-01
- [x] Phase 18: Full Content Authoring (6/6) — DOCS-02–09
- [x] Phase 18.1: Docs Theme Restyle (quick task, INSERTED) — DSYS-05
- [x] Phase 19: Test Suite & CI (3/3) — QA-01, QA-02
- [x] Phase 20: Runtime Hardening II (Tiers 1–3) (6/6) — CSYNC-01..06, LLMF-01..06, SENT-01..11
- [x] Phase 21: Full-System Validation & CI Calibration (4/4) — VAL-01..08

Full detail: [`milestones/v1.3.0-ROADMAP.md`](milestones/v1.3.0-ROADMAP.md). One intentional deferral: SITE-03 (live Vercel deploy).

</details>

<details>
<summary>✅ v1.4.0 Adjudicated Corpus (Local Loop) (Phases 22–25) — SHIPPED 2026-06-15</summary>

- [x] Phase 22: Schema & Envelope Lock (3/3) — SCHEMA-01..06, SCOPE-01..02 (schema FROZEN at CorpusSchemaVersion 1.0)
- [x] Phase 23: Corpus Store & Adjudication Engine (3/3) — ADJ-01..07, STORE-01..05, ENV-01..03
- [x] Phase 24: First Responder Corpus Binding (3/3) — FRB-01..05
- [x] Phase 25: Launch Readiness (3/3) — LAUNCH-01..04

Full detail: [`milestones/v1.4.0-ROADMAP.md`](milestones/v1.4.0-ROADMAP.md). The milestone audit found the FRB-05 enforcement BLOCKER (the local overlay was written but never read by the live `beekeeper check` path); fixed same-day via quick task `260615-ky4` (overlay now consulted; allow→warn escalation, unsigned per CTLG-07). Carried forward: overlay wiring for gateway/scan/watch; the warn-vs-block design question; STORE-02 fan-out seam unused. See [`milestones/v1.4.0-MILESTONE-AUDIT.md`](milestones/v1.4.0-MILESTONE-AUDIT.md).

</details>

<details>
<summary>✅ v1.5.0 Install Posture (Phases 26–31) — SHIPPED 2026-06-22 (released as v1.1.0)</summary>

- [x] Phase 26: Nudge Removal & Posture Rule Foundation (2/2) — NMIG-01/02/04, IPST-04/05
- [x] Phase 27: Layer 1 Hook Enforcement + Sentry Observation (4/4) — IPST-01/02/03/06, IPBND-01, NMIG-04 (**Gate 1 PASSED**; IPOVR-03 added to v1.0; shim made real; SENTRY-009)
- [x] Phase 28: Layer 2 `beekeeper posture` View (1/1) — IPVIEW-01/02, IPBND-01
- [x] Phase 29: Layer 3 Scoped Override + Per-Rule Severity (2/2) — IPOVR-01/02/03
- [x] Phase 30: Docs, Home Page & Boundary Statements (1/1) — IPBND-02, NMIG-03, REL-01 (prep)
- [x] Phase 31: Test, Coverage & E2E + CI Matrix (1/1) — test coverage, REL-01 (finalize) (**Gate 2 after**)

Full detail: [`milestones/v1.5.0-ROADMAP.md`](milestones/v1.5.0-ROADMAP.md). Released as `v1.1.0` (maintainer-signed tag on merged `main`). Audit `tech_debt` (zero blockers). Deferred to roadmap: per-ecosystem policy matrix, the shim as a first-class enforcement surface, config mutation (PRD Layer 4).

</details>

### v1.6.0 "Corpus Flywheel / Team-Enterprise First Responder" (Phases 32–36) — IN PROGRESS

- [x] **Phase 32: Key Infrastructure + Aggregator Scaffold + Enrollment + TLS Gate** - Three-key model, org CA + per-machine enrollment certs, aggregator TLS gate, nonce wire-format fix before any transport code (completed 2026-07-01)
- [x] **Phase 33: Push Client + Aggregator Ingestion + Corroboration + action_hint Fuzz Gate** - Signed push, aggregator verify + fleet corroboration, per-machine rate-limiting, aggregator-side action_hint string check + fuzz gate (completed 2026-07-06)
- [x] **Phase 34: Aggregator Fan-out + Outbound SSE + Org Re-sign + Bounded Pool + State Snapshot** - SSE fan-out, org re-sign per machine, bounded worker pool, signed offline catch-up state snapshot (completed 2026-07-07)
- [x] **Phase 35: Receive-Side Actuator + Durable Replay Verify + source_count Re-derivation + Receiver Fuzz + Overlay Wiring** - Four-step containment arm, durable bbolt nonce store, independent corroboration, receiver fuzz gate, FRB-05 overlay wiring (completed 2026-07-07)
- [x] **Phase 36: End-to-End Two-Machine Containment Proof + THREAT-MODEL + Blast-Radius Audit** - Two-machine E2E release gate, THREAT-MODEL honest framing, blast-radius audit before any public announcement (completed 2026-07-08)

### Phase 32: Key Infrastructure + Aggregator Scaffold + Enrollment + TLS Gate

**Goal**: The org trust root is established and a machine can enroll into the fleet with mutual-TLS authentication; the nonce wire-format fix is committed before any transport code runs
**Depends on**: Phase 31
**Requirements**: ENROLL-01, ENROLL-02, ENROLL-03, ENROLL-04, ENROLL-05, AGG-01, AGG-02, PUSH-01
**Success Criteria** (what must be TRUE):

  1. `beekeeper enroll` generates a distinct per-machine push keypair, connects to the aggregator, and requires typed fingerprint confirmation before trusting the org CA; `--skip-verification` does not exist as a flag
  2. The aggregator starts only when a valid TLS certificate is present; attempting `beekeeper aggregate serve` without a TLS cert fails with a clear error and no plaintext listener opens
  3. Three signing roles are confirmed separate (corpus-signing key, per-machine enrollment key, aggregator org key) and held in distinct config fields; tests assert zero overlap between key paths
  4. A machine whose enrollment cert has been revoked is rejected by the aggregator on subsequent pushes
  5. `corpus.canonicalSigningInput` includes `nonce` and `issued_at`; canonical-input stability tests pass and this breaking wire-format change is committed before any push integration test file is written

**Plans**: 5/5 plans complete

- [x] 32-01-PLAN.md — PUSH-01: nonce+issued_at into canonicalSigningInput, schema bump 1.0→1.1, folded IPv6 normalize fix (Wave 1)
- [x] 32-02-PLAN.md — ENROLL-01/04: aggregator PKI core (CA bootstrap, SignCSR, fingerprint, enrolled-machines store + revoked-set), runtime-only keys (Wave 1)
- [x] 32-03-PLAN.md — ENROLL-02/03: per-machine enrollment key + CSR, three-key zero-overlap, VerifyEnvelopeSignature, Push/Aggregate config surface (Wave 2)
- [x] 32-04-PLAN.md — AGG-02/ENROLL-05: aggregator mutual-TLS server + TLS-required gate (no plaintext/--no-tls), enrollment endpoint, revocation 403 (Wave 2)
- [x] 32-05-PLAN.md — AGG-01: `beekeeper aggregate` (init/serve/revoke) + `beekeeper enroll` (fingerprint pin + mandatory typed confirm, no --skip-verification) (Wave 3)

### Phase 33: Push Client + Aggregator Ingestion + Corroboration + action_hint Fuzz Gate

**Goal**: A machine can push a signed confirmed-malicious envelope to the aggregator; the aggregator verifies enrollment, accumulates fleet corroboration, rate-limits per machine, and enforces `action_hint` string equality backed by a fuzz release gate
**Depends on**: Phase 32
**Requirements**: PUSH-02, PUSH-03, AGG-03, AGG-04, AGG-07, SDEF-02
**Success Criteria** (what must be TRUE):

  1. A push envelope has all four `signing` block fields populated (issuer, signature, issued_at, nonce); an envelope with an empty or partial `signing` block is rejected by the aggregator with no state change
  2. `PushNewlyConfirmed` is a no-op (zero HTTP calls, zero errors) when `AggregatorURL` is empty; `beekeeper check` exit codes are unaffected by any push failure
  3. The aggregator rejects any push whose `action_hint` is not exactly `"watch_and_block"` and mutates zero internal state; a fuzz target on the inbound push parser is green and wired as a CI release gate
  4. Fleet corroboration (`source_count`) is accumulated by the aggregator via the pure `policy.CorroborateOutcome`; a second machine pushing the same package indicator increments `source_count` in the aggregator's fleet record
  5. A machine exceeding the per-machine token-bucket rate limit receives a 429 response; the limit does not affect other enrolled machines

**Plans**: 6/6 plans complete

- [x] 33-01-PLAN.md — Machine-side push client (PushNewlyConfirmed no-op + fail-open + enrollment-key signing) [PUSH-02, PUSH-03] (wave 1)
- [x] 33-02-PLAN.md — Inbound push parser + FuzzParsePushEnvelope CI release gate [SDEF-02] (wave 1)
- [x] 33-03-PLAN.md — Fleet corroboration store (behavior-hash keyed, pure CorroborateOutcome) [AGG-04] (wave 1)
- [x] 33-04-PLAN.md — Per-machine rate limiter (1/s burst 5) + golang.org/x/time dep [AGG-04, AGG-07] (wave 1)
- [x] 33-05-PLAN.md — Aggregator ingestion handler (POST /api/v1/push: verify→freshness→replay→rate-limit→corroborate) [AGG-03, AGG-07, AGG-04, SDEF-02] (wave 2)
- [x] 33-06-PLAN.md — Daemon hook wiring + pushed-clusters idempotence sidecar [PUSH-02, PUSH-03] (wave 2)

### Phase 34: Aggregator Fan-out + Outbound SSE + Org Re-sign + Bounded Pool + State Snapshot

**Goal**: The aggregator fans out verified `watch_and_block` signals to subscribed machines over SSE, re-signed with the org key via a bounded worker pool; a signed state-snapshot endpoint enables offline machines to catch up on reconnect
**Depends on**: Phase 33
**Requirements**: AGG-05, AGG-06, PUSH-04, PUSH-06
**Success Criteria** (what must be TRUE):

  1. A machine subscribing to `GET /v1/events` receives SSE events for confirmed `watch_and_block` signals and auto-reconnects using `Last-Event-ID` without missing events
  2. Fan-out envelopes carry the aggregator org re-signature with a fresh nonce per machine; a receiver can verify the org public key on received envelopes
  3. The fan-out worker pool is bounded at 50 concurrent goroutines; a saturated pool logs a skip-and-timeout for the delayed subscriber without blocking other subscribers or the ingest path
  4. A machine with no configured aggregator URL falls back to the existing `SyncConditional` pull-sync path with unchanged protection semantics and requires no new code
  5. `GET /v1/state` returns a signed state-snapshot; a machine that was offline retrieves the current org watchlist and catches up without replaying individual push events

> Route-prefix note (locked during planning): the two streaming/catch-up endpoints ship at `/api/v1/events` and `/api/v1/state` (plus `/api/v1/org-key` for Gap-1 org-key distribution) — the `/v1/...` wording above is shorthand; every shipped aggregator route uses the `/api/v1/` prefix.

**Plans**: 4/4 plans complete
**Wave 1**

- [x] 34-01-PLAN.md — Org-signing foundation: corpus.SignEnvelopeWithIssuer + aggregate signer + `GET /api/v1/org-key` (Gap 1) [AGG-05] (wave 1)

**Wave 2** *(blocked on Wave 1 completion)*

- [x] 34-02-PLAN.md — Subscriber registry + bounded fan-out pool (50) + count-bounded replay ring + Broadcast (fresh nonce per machine, per-dispatch revocation) [AGG-05] (wave 2)
- [x] 34-04-PLAN.md — Machine outbound SSE subscribe + org-key fetch/pin + `catalogs watch` daemon wiring + SC-4 fallback regression [PUSH-04, PUSH-06] (wave 2)

**Wave 3** *(blocked on Wave 2 completion)*

- [x] 34-03-PLAN.md — SSE `GET /api/v1/events` + signed `GET /api/v1/state` + FleetStore.Snapshot + handlePush broadcast trigger [AGG-05, AGG-06] (wave 3)

### Phase 35: Receive-Side Actuator + Durable Replay Verify + source_count Re-derivation + Receiver Fuzz + Overlay Wiring

**Goal**: A receiving machine verifies pushes against a durable nonce store, applies the four-step containment arm (scoped scan, Sentry IPC, overlay + watcher block, First Responder TUI card), re-derives corroboration independently, and the local overlay is consulted on all enforcement surfaces
**Depends on**: Phase 34
**Requirements**: PUSH-05, ACT-01, ACT-02, ACT-03, ACT-04, ACT-05, ACT-06, SDEF-01
**Success Criteria** (what must be TRUE):

  1. A received push is verified against the org signature and a durable (bbolt) nonce store that survives aggregator and machine restarts; a replayed envelope (same nonce after restart) is rejected with zero filesystem mutation or Sentry call
  2. A verified push with `source_count >= 2` triggers a scoped Bumblebee/Pollen scan; on a local hit the actuator writes an overlay entry (allow→warn), sends `CmdWatchArm` over IPC, and arms a team First Responder quarantine card in the TUI; purge is not initiated
  3. A verified push with `source_count == 1` arms Sentry watch-only without writing an overlay entry or blocking the watcher; the receiver derives the enforcement tier from `source_count` independently, never from the aggregator's asserted `confidence_tier`
  4. A received envelope with any `action_hint` other than `"watch_and_block"` is rejected with zero filesystem mutation; a fuzz target on the receive-side parser is green and wired as a CI release gate
  5. The local catalog overlay is consulted by the MCP gateway, `beekeeper scan`, and `beekeeper watch` in addition to `beekeeper check`, completing enforcement surface coverage across all four surfaces (FRB-05 carry-forward closed)

**Plans**: 7/7 plans complete

Wave 1 *(foundational primitives, parallel — zero shared files)*:

- [x] 35-01-PLAN.md — Durable bbolt nonce store + pinned dependency [PUSH-05] (wave 1)
- [x] 35-02-PLAN.md — Receive-side bounded parser + canonical signing/freshness guards + fuzz release gate [SDEF-01] (wave 1)
- [x] 35-03-PLAN.md — Pure ConfidenceTierFromCount extraction (independent tier re-derivation) [ACT-05] (wave 1)
- [x] 35-04-PLAN.md — IPC CmdWatchArm command + best-effort 3-daemon dispatch [ACT-02] (wave 1)
- [x] 35-05-PLAN.md — Scoped scan filter on CrossReference (post-filter over full inventory) [ACT-01] (wave 1)
- [x] 35-06-PLAN.md — Overlay wiring on gateway/scan/watch surfaces (FRB-05 carry-forward + watcher block) [ACT-06, ACT-03] (wave 1)

Wave 2 *(blocked on Wave 1 completion)*:

- [x] 35-07-PLAN.md — ReceiveAndActuate verify+actuate pipeline + SSE raw-bytes seam + nonce lifecycle [PUSH-05, ACT-01..05, SDEF-01] (wave 2)

**UI hint**: yes

### Phase 36: End-to-End Two-Machine Containment Proof + THREAT-MODEL + Blast-Radius Audit

**Goal**: A two-machine containment proof passes end-to-end in CI, `docs/THREAT-MODEL.md` is updated with honest time-to-containment framing, and a blast-radius audit confirms all five PRD §8 guards hold simultaneously — this phase is the release gate before any public announcement
**Depends on**: Phase 35
**Requirements**: SDEF-03, SDEF-04, SDEF-05, SDEF-06
**Success Criteria** (what must be TRUE):

  1. Machine A confirms a malicious incident, pushes to the aggregator, and Machine B receives, verifies, scans, and arms within seconds; an aggregator-restart replay-rejection test passes as part of the same CI gate
  2. A push envelope carrying `auto_purge` or any destructive `action_hint` is rejected independently at sender, aggregator, and receiver; the compile-time guard plus both runtime string-equality checks are each verified by adversarial tests
  3. `docs/THREAT-MODEL.md` includes a "Fleet Push Containment" section naming honest time-to-containment scope (faster containment for confirmed incidents within an opted-in fleet only; not a broader or more authoritative catalog than OSV) and the first-slice residual risks (unsigned overlay is warn-tier; overlay-entry signing deferred to hardening band)
  4. The blast-radius audit confirms: no `auto_purge` endpoint exists in the aggregator HTTP mux; `corpus-signing.key` is not used as the enrollment key; the aggregator org key is runtime-loaded from self-protected StateDir and never committed; all five PRD §8 guards hold simultaneously at sender, aggregator, and receiver

**Plans**: 8/8 plans complete

- [x] 36-08-PLAN.md

- [x] 36-07-PLAN.md

Wave 1 *(prerequisites + S1/S2 hardening + de-flake + threat-model doc — disjoint files, parallel)*:

- [x] 36-01-PLAN.md — Prerequisite wiring: mergePushConfig OrgSigningPublicKeyPath merge fix + FetchAndPinOrgKey wired into maybeStartSSESubscribe [SDEF-04]
- [x] 36-02-PLAN.md — S1 enrollment identity: per-CN allowlist + `aggregate allow` + AddIfAbsentOrRevoked (closes Sybil + identity-takeover) [SDEF-04, SDEF-06]
- [x] 36-03-PLAN.md — S2 rate-limit-before-verify reorder + AllowAt de-flake seam + watch-test timeout widen [SDEF-04, SDEF-06]
- [x] 36-06-PLAN.md — THREAT-MODEL §15 Fleet Push Containment + §1 rows + §11 v1.5.0 refresh [SDEF-05]

Wave 2 *(blocked on Wave 1)*:

- [x] 36-04-PLAN.md — Two-machine E2E containment proof + aggregator-restart replay-rejection + e2e-fleet CI release gate [SDEF-04]
- [x] 36-05-PLAN.md — SDEF-03 auto_purge triple-check + SDEF-06 blast-radius standing gates (mux/import/key + fail-closed) [SDEF-03, SDEF-06]

## Carried Candidates for the Next Milestone

- Live external `beekeeper-self` hosting (separate host + signing key) + end-to-end refuse-to-run validation; independent external security review + VDP publication (from v1.0.0).
- Deferred nudge/corroboration follow-ups: NUDGE-F1 (hard-rewrite on-by-default), NUDGE-F2 (Yarn Berry + pip/cargo/gem/composer), NUDGE-F3 (`GHSA-*` vs `MAL-*`), CORR-F1 (OSV/Socket as automatic hot-path second source).
- **SITE-03** — live Vercel deploy of the v1.3.0 site (page already build-verified; pending repo push / Vercel setup).
- Docs: command-card-per-copy split + a full Fumadocs-theme redesign (own UI-SPEC).
- **From v1.5.0 (install posture):** deep per-rule per-ecosystem policy matrix + custom thresholds; the package-manager shim as a first-class machine-wide enforcement surface; config mutation (opt-in/reversible/audited recommended-config generation, PRD Layer 4); the deferred tech-debt items M-01/M-02 + lows (see `phases/31-test-coverage-e2e-ci/31-REVIEW-DECISION.md`).
- **Independent of any milestone:** v1.1.0 "Pollen" resumes via `docs/release-runbook.md` when the maintainer chooses.

## Progress

| Phase | Milestone | Plans | Status | Completed |
|-------|-----------|-------|--------|-----------|
| 1. Foundation + Hook Handler | v1.0.0 | 5/5 | Complete | 2026-05-26 |
| 2. Policy Engine + Multi-Source Catalogs | v1.0.0 | 4/4 | Complete | 2026-05-27 |
| 3. Editor Extension Defense | v1.0.0 | 5/5 | Complete | 2026-05-26 |
| 4. Integration Surfaces | v1.0.0 | 3/3 | Complete | 2026-05-27 |
| 5. Linux Sentry | v1.0.0 | 5/5 | Complete | 2026-05-28 |
| 6. LlamaFirewall + Audit Sinks | v1.0.0 | 5/5 | Complete | 2026-06-03 |
| 7. Cross-Platform Sentry | v1.0.0 | 5/5 | Complete | 2026-05-28 |
| 8. TUI Dashboard | v1.0.0 | 9/9 | Complete | 2026-05-29 |
| 9. Policy as Code + Self-Defense Capstone | v1.0.0 | 5/5 | Complete | 2026-05-29 |
| 10. Cross-Phase Integration Closure | v1.0.0 | 6/6 | Complete | 2026-06-05 |
| 11. v1.0.0 PRD-Gap Closure (pre-push) | v1.0.0 | 1/1 | Complete | 2026-06-01 |
| **1. Fork Setup & Discipline** | **v1.1.0** | **5/5** | **Complete** | **2026-05-26** |
| **2. Windows Root Resolver** | **v1.1.0** | **3/4** | **Code complete — release deferred to M2 close** | **—** |
| **3. Windows Path Representation** | **v1.1.0** | **3/3** | **Code complete & verified — release deferred** | **2026-06-02** |
| **4. Windows Extension & MCP Coverage** | **v1.1.0** | **3/3** | **Code complete & verified — release deferred** | **2026-06-02** |
| **5. Contribution-Back & Milestone Close** | **v1.1.0** | **0/5** | **PARKED** | **—** |
| 6. Corroboration Severity Hardening | v1.2.0 | 3/3 | Complete | 2026-06-03 |
| 7. Sensitive-Path Runtime Enforcement | v1.2.0 | 3/3 | Complete | 2026-06-04 |
| 8. Package-Manager Nudge + Behavioral Test Suite | v1.2.0 | 8/8 | Complete | 2026-06-04 |
| 9. v1.2.0 Tech-Debt Cleanup | v1.2.0 | 5/5 | Complete | 2026-06-04 |
| 10. Hook-Block Protocol Compliance | v1.3.0 | 6/6 | Complete (seed) | 2026-06-05 |
| 11. Scaffold & Toolchain Isolation | v1.3.0 | 1/1 | Complete | 2026-06-07 |
| 12. Design System | v1.3.0 | 3/3 | Complete | 2026-06-08 |
| 13. Docs Content Pipeline | v1.3.0 | 3/3 | Complete | 2026-06-08 |
| 14. Changelog Pipeline | v1.3.0 | 2/2 | Complete | 2026-06-08 |
| 15. Marketing Home | v1.3.0 | 3/3 | Complete (SITE-03 deferred→Vercel) | 2026-06-08 |
| 16. 3D Layer | v1.3.0 | 3/3 | Complete | 2026-06-09 |
| 17. SEO & Static Assets | v1.3.0 | 3/3 | Complete | 2026-06-09 |
| 18. Full Content Authoring | v1.3.0 | 6/6 | Complete | 2026-06-09 |
| 18.1 Docs Theme Restyle | v1.3.0 | quick-task | Complete | 2026-06-09 |
| 19. Test Suite & CI | v1.3.0 | 3/3 | Complete | 2026-06-10 |
| 20. Runtime Hardening II (Tiers 1–3) | v1.3.0 | 6/6 | Complete | 2026-06-11 |
| 21. Full-System Validation & CI Calibration | v1.3.0 | 4/4 | Complete | 2026-06-11 |
| 22. Schema & Envelope Lock | v1.4.0 | 3/3 | Complete | 2026-06-13 |
| 23. Corpus Store & Adjudication Engine | v1.4.0 | 3/3 | Complete | 2026-06-14 |
| 24. First Responder Corpus Binding | v1.4.0 | 3/3 | Complete | 2026-06-14 |
| 25. Launch Readiness | v1.4.0 | 3/3 | Complete | 2026-06-14 |
| 26. Nudge Removal & Posture Rule Foundation | v1.5.0 | 2/2 | Complete | 2026-06-21 |
| 27. Layer 1 Hook Enforcement + Sentry Observation (Gate 1) | v1.5.0 | 4/4 | Complete — **Gate 1 PASSED** (+ IPOVR-03 added to v1.0) | 2026-06-21 |
| 28. Layer 2 `beekeeper posture` View | v1.5.0 | 1/1 | Complete | 2026-06-21 |
| 29. Layer 3 Scoped Override + Per-Rule Severity | v1.5.0 | 2/2 | Complete | 2026-06-21 |
| 30. Docs, Home Page & Boundary Statements | v1.5.0 | 1/1 | Complete | 2026-06-22 |
| 31. Test, Coverage & E2E + CI Matrix (Gate 2 after) | v1.5.0 | 1/1 | Complete — **Gate 2 PASSED** (maintainer-signed v1.1.0 tag) | 2026-06-22 |
| 32. Key Infrastructure + Aggregator Scaffold + Enrollment + TLS Gate | v1.6.0 | 5/5 | Complete    | 2026-07-01 |
| 33. Push Client + Aggregator Ingestion + Corroboration + action_hint Fuzz Gate | v1.6.0 | 6/6 | Complete    | 2026-07-06 |
| 34. Aggregator Fan-out + Outbound SSE + Org Re-sign + Bounded Pool + State Snapshot | v1.6.0 | 4/4 | Complete    | 2026-07-07 |
| 35. Receive-Side Actuator + Durable Replay Verify + source_count Re-derivation + Receiver Fuzz + Overlay Wiring | v1.6.0 | 7/7 | Complete    | 2026-07-07 |
| 36. End-to-End Two-Machine Containment Proof + THREAT-MODEL + Blast-Radius Audit | v1.6.0 | 8/8 | Complete   | 2026-07-08 |
