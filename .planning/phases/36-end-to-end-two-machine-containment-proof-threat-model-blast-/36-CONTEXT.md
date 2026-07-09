# Phase 36: End-to-End Two-Machine Containment Proof + THREAT-MODEL + Blast-Radius Audit - Context

**Gathered:** 2026-07-07
**Status:** Ready for planning
**Source:** Research-first + today's pre-Phase-36 audit (memory `pre-phase36-audit-2026-07-07`, verified against source). One genuine scope fork resolved by the maintainer via AskUserQuestion (see D-01).

<domain>
## Phase Boundary

The v1.6.0 release gate before any public announcement. Prove the whole fleet loop works end to end across two machines, harden the identity/DoS weaknesses the audit surfaced, then honestly document the trust boundaries and residual risks. Requirements: SDEF-03, SDEF-04, SDEF-05, SDEF-06.

Concretely, this phase delivers:
1. **Two-machine E2E containment proof** (SDEF-04) as a CI release gate: machine A confirms a malicious incident → pushes → machine B receives, verifies, scans, and arms within seconds; plus an aggregator-restart replay-rejection test in the same gate.
2. **Destructive-action unrepresentability** (SDEF-03): `auto_purge` / any non-`watch_and_block` action rejected independently at sender, aggregator, and receiver — compile-time guard + both runtime string-equality checks — each proven by adversarial tests.
3. **THREAT-MODEL rewrite** (SDEF-05): a "Fleet Push Containment" section with honest time-to-containment framing and named residual risks; plus the network-surface trust boundaries.
4. **Blast-radius audit** (SDEF-06): confirm all five PRD §8 guards hold simultaneously at sender/aggregator/receiver.
5. **Security hardening (added via the D-01 fork):** fix S1 (enrollment identity / Sybil) and S2 (rate-limiter ordering DoS) now, rather than merely documenting them.

**Explicitly OUT of scope:** PRD §7 community shared feed / maintained cloud (a later milestone); overlay-entry signing (deferred to a later hardening band — remains a documented warn-tier residual risk); per-org configurability of freshness/rate-limit constants (no requirement).

**Prerequisites that MUST land for the E2E to actuate (mandatory, not optional):**
- Wire `corpus.FetchAndPinOrgKey` into the enroll/subscribe flow — it currently has **no production caller**, so the org key is never pinned and `ReceiveAndActuate` rejects every fan-out envelope (fail-closed safe, but the containment proof cannot actuate until this is wired). Natural home: end of `corpus.Enroll` or a first-connect step in `maybeStartSSESubscribe` (cmd/beekeeper/main.go).
- Fix `mergePushConfig` dropping `PushConfig.OrgSigningPublicKeyPath` (internal/config/layered.go:1030-1055) — same bug class as the v1.4.0 FRB-05 missing-merge; without it the pinned-key path is silently lost through the layered config merge.
</domain>

<decisions>
## Implementation Decisions

### D-01 — Security remediation scope (the genuine fork; maintainer chose "Fix both S1 + S2 now")
The audit found two HIGH issues MORE serious than the residual risks the roadmap anticipated. Maintainer decision: **remediate both in Phase 36**, not defer.

- **S1 — enrollment identity / Sybil + identity-takeover.** Root cause: `handleEnroll` is gated only by a single org-wide shared bearer token (`internal/aggregate/server.go:337-355`); `SignCSR` copies the CSR CommonName verbatim with no uniqueness check (`ca.go:234`); `Store.Add` overwrites any existing record for a MachineID (`store.go:123-128`). This lets one token holder mint N distinct CNs (Sybil self-corroboration to `enforce` tier) or re-enroll a victim's CN (identity takeover). Fix direction (planner to choose the cleaner of): **per-machine single-use enrollment secret** OR **operator CN allowlist**, AND **reject enrollment for an already-active (non-revoked) CN** so re-enroll cannot silently supersede/un-revoke. Must not break the existing fingerprint-pinned enroll UX or the three-key separation.
- **S2 — rate-limiter ordering DoS.** `handlePush` runs the per-machine rate limit LAST (`push_handler.go:120`), after signature-verify (`:97`) and nonce-insert (`:114`), so one enrolled machine flooding validly-signed unique-nonce envelopes grows the in-memory `seenNonces` map unboundedly (prunes only at 900s) and pays O(n²) scan. Fix: move `rateLimiter.Allow(cn)` to immediately after the CN is established (right after `server.go:85`), before verify/nonce-insert. Keep the per-CN isolation contract intact.
- Both fixes get adversarial tests; both are exercised/named in the blast-radius audit (SDEF-06) and THREAT-MODEL (SDEF-05). After the fixes, the "known gaps" the threat model documents shrink to the genuinely-deferred ones (overlay-entry signing, no CRL/OCSP, org-key single-point-of-trust).

### D-02 — Two-machine E2E harness (SDEF-04)
- Follow the existing real-binary E2E idiom (`//go:build e2e`, mirroring `TestE2ELiveBinary` / `TestCorpusMoatLoopE2E`): compile the real `beekeeper` binary, stand up one aggregator + two hermetic `BEEKEEPER_HOME` machine roots, drive A-confirms → push → B-receives-verifies-scans-arms, assert containment within seconds. Planner specifies in-process-aggregator vs subprocess.
- Include the **aggregator-restart replay-rejection** assertion in the SAME gate: after restart, a captured still-fresh envelope is rejected (durable receive-side bbolt nonce store from Phase 35 must hold; note the aggregator INGEST-side replay set is in-memory only — document that boundary, it is a known residual per the audit LOW-1).
- Wire the E2E as a CI **release-gate** job (mirror the `e2e` job already in `release-gate.needs`). This is the first time the fleet loop runs under CI end to end.

### D-03 — auto_purge unrepresentability triple-check (SDEF-03)
- Adversarial tests proving rejection at ALL THREE tiers independently: sender (compile-time — `auto_purge` not constructible in a pushable envelope), aggregator ingest (`push_handler.go` string-equality `!= watch_and_block` → reject, zero state change), receiver (`ReceiveAndActuate` / `fleet_actuate.go` string-equality). Existing SDEF-01/02 fuzz gates stay; add explicit adversarial unit tests for the `auto_purge` shape at each tier.
- Blast-radius audit asserts **no `auto_purge` endpoint exists in the aggregator HTTP mux** (grep-gate style, like the existing `fleet_actuate_test.go:400` no-Purge source gate).

### D-04 — THREAT-MODEL rewrite (SDEF-05) + §11 refresh (folded in)
- New top-level section (§15) "Fleet Push Containment (v1.6.0)" mirroring the existing §10–14 structure. Must include:
  - The 7-route aggregator surface (`/api/v1/{ca.crt, enroll, whoami, push, org-key, events, state}`) + new rows in the §1 Attack Surface Summary.
  - **Three trust boundaries named explicitly:** machine↔aggregator (identity = mTLS cert CN; the enrollment secret is the root of identity issuance — now hardened per S1); aggregator org-signing key as a **single-point fan-out root** (compromise = fleet-wide false-intel injection; document the org-key TOFU-re-pin behavior); enrollment CA fingerprint-pin TOFU (what it does and does not protect).
  - **Honest "Fleet Push Containment" time-to-containment framing:** faster containment for CONFIRMED incidents within an OPTED-IN fleet only; NOT a broader or more authoritative catalog than OSV.
  - **Honest residual risks (post-S1/S2-fix):** overlay-entry signing deferred (unsigned overlay is warn-tier); no CRL/OCSP (≤365-day stolen-leaf window); aggregator ingest-side replay set is in-memory only; receiver trusts the org-asserted `source_count` (inherent to the org-trust boundary).
- **§11 refresh (folded in):** update the install-posture section from v1.1.0 to reflect v1.5.0 (posture rules, view, scoped overrides, SENTRY-009). Doc-accuracy only.

### D-05 — Blast-radius audit (SDEF-06)
- Confirm all five §8 guards hold SIMULTANEOUSLY at sender/aggregator/receiver: (1) `watch_and_block` the only pushable action (`auto_purge` compile-time-unrepresentable); (2) corroboration-before-enforce; (3) every push signed + verified; (4) destructive action stays local (purge never fleet-pushable); (5) enforcement stays local/offline/fail-closed.
- Plus the roadmap SC-4 concrete checks: no `auto_purge` endpoint in the mux; `corpus-signing.key` NOT used as the enrollment key (three-key separation intact); the aggregator org key is runtime-loaded from the self-protected StateDir and never committed.
- Prefer executable/test-enforced checks over prose where possible (source-grep gates + assertions), so the audit is a standing CI gate, not a one-time review.

### D-06 — Minor folds (maintainer opted in)
- **De-flake `TestHandlePushRateLimit429` + `TestWatchFirstRunEmptyState`:** convert wall-clock dependence to an injected/fake clock so the E2E release gate cannot flake under load. (Both pass isolated today; they flake only under full-suite CPU contention. Note S2's fix reorders the rate-limit path, so `TestHandlePushRateLimit429` will be touched anyway.)
- **THREAT-MODEL §11 refresh** — captured in D-04.

### Claude's Discretion
- FetchAndPinOrgKey wiring point (Enroll vs first-connect subscribe) — planner/researcher decides per the existing daemon lifecycle.
- S1 fix mechanism (single-use secret vs CN allowlist) — planner picks the cleaner fit for the existing enroll flow, honoring the fingerprint-pin UX and three-key model.
- E2E aggregator hosting (in-process vs subprocess) and clock-injection seam shape.

### Carried forward (do not re-litigate)
- `internal/policy` / `internal/pkgparse` / `internal/posture` stay I/O-free; `internal/corpus` is the impure package; aggregator business logic stays out of `cmd/beekeeper` where a non-cyclic `internal/` home exists (note: `ReceiveAndActuate` currently lives in `package main` by an import-cycle justification the audit flagged as not fully holding — optional refactor, not required this phase).
- Fail-closed is the product default EXCEPT the push client (fail-open telemetry).
- Corpus schema FROZEN at 1.1 — no new envelope/record fields.
- Toolchain is now go1.25.11 (govulncheck clean); coverage floors aggregate 80 / corpus 88 must stay green.
</decisions>

<canonical_refs>
## Canonical References

**Downstream agents MUST read these before planning or implementing.**

### Phase scope + requirements
- `.planning/ROADMAP.md` §"Phase 36" — goal, 4 success criteria, the SC-4 concrete blast-radius checks.
- `.planning/REQUIREMENTS.md` — SDEF-03..06 (lines 61-64) + the §8 guard/anti-feature rows.
- `.planning/PROJECT.md` §"Enforcement-stays-local + blast-radius invariants" (line 28) + §"Self-defense" (line 84) — the authoritative five §8 guards.

### The network surface under test (v1.6.0 code)
- `internal/aggregate/` — server.go (routes + handleEnroll S1), push_handler.go (ingest order S2), ca.go (SignCSR CN copy), store.go (Add overwrite), subscribers.go (fan-out).
- `internal/corpus/` — sse_client.go (FetchAndPinOrgKey wiring gap), fleet_actuate.go via cmd (ReceiveAndActuate), nonce_store.go (durable replay), signer.go / verify_envelope.go.
- `cmd/beekeeper/fleet_actuate.go` + `main.go` (maybeStartSSESubscribe) — the receive-side actuator + daemon wiring.
- `internal/config/layered.go:1030-1055` — mergePushConfig (OrgSigningPublicKeyPath drop).

### Threat model + audit inputs
- `docs/THREAT-MODEL.md` — the doc to rewrite; §14 (2026-06-15) is the current newest section; §11 is the stale install-posture section to refresh; §10-14 are the structural template for the new §15.
- Memory `pre-phase36-audit-2026-07-07` — the full audit: S1/S2 evidence, the dismissed-suspicions list (do not re-chase), the "checked and fine" controls to credit in the threat model.

### Prior-phase precedent
- `.planning/phases/33-*/33-CONTEXT.md`, `.planning/phases/34-*/`, `.planning/phases/35-*/` — the ingest/fan-out/receive decisions this phase validates end to end.
</canonical_refs>

<code_context>
## Existing Code Insights

### Reusable Assets
- Real-binary E2E harness pattern: `TestE2ELiveBinary`, `TestCorpusMoatLoopE2E` (`//go:build e2e`), and the `e2e` CI job already in `release-gate.needs` — extend, don't invent.
- Aggregator test harness: `internal/aggregate/{server_test.go newTestCerts/startAggServer, start_test.go}` — real CA + serving cert + mTLS client on `127.0.0.1:0`; the new `TestStartServesCACertAndShutsDownCleanly` shows how to drive the real `Start()`.
- Durable replay defense (Phase 35): `internal/corpus/nonce_store.go` bbolt store — the receive-side restart-survival the E2E must exercise.
- Source-grep audit gate precedent: `cmd/beekeeper/fleet_actuate_test.go:400` (no-`quarantine.Purge` grep) — model for the SDEF-06 no-`auto_purge`-endpoint gate.

### Established Patterns
- Fuzz release gates wired into `.github/workflows/ci.yml` `release-gate.needs` (fuzz-push, fuzz-receive-push, and the newly-added fuzz-gateway) — the E2E gate joins them.
- Three-key separation (corpus-signing / per-machine enrollment / aggregator org key) — S1 fix must not violate it.
- `-race` runs in CI on all three OSes (local Windows box has no cgo) — the concurrent fan-out paths validate there.

### Integration Points
- `maybeStartSSESubscribe` (cmd/beekeeper/main.go) — where FetchAndPinOrgKey must be wired so the receive path can actuate.
- `handlePush` ingest order (push_handler.go) — S2 reorder point.
- `handleEnroll` + SignCSR + Store.Add — S1 remediation surface.
</code_context>

<specifics>
## Specific Ideas

- Blast-radius audit should be TEST/GREP-enforced wherever possible (a standing CI gate), not a one-time prose review — the roadmap SC-4 checks map naturally to assertions.
- Threat-model tone: honest and non-overclaiming (matches the repo's documented style — "stronger on paper than in code" discrepancies are called out, not edited away). Credit the real fail-closed controls the audit verified ("checked and fine" list), not just the gaps.
</specifics>

<deferred>
## Deferred Ideas

- **Overlay-entry signing** — remains a documented warn-tier residual risk (unsigned local overlay); a later hardening band. NOT this phase.
- **CRL/OCSP for enrollment certs** — no revocation transparency beyond the app-layer `IsRevoked` set; documented residual, deferred.
- **Aggregator ingest-side durable replay store** — the ingest `seenNonces` is in-memory only (resets on aggregator restart); the receive-side is durable (Phase 35). Documented residual; a durable ingest store is deferred.
- **`ReceiveAndActuate` relocation out of `package main`** — the audit noted the import-cycle justification does not fully hold (a new `internal/fleetact` would work). Optional refactor; not required for SDEF-03..06.
- **PRD §7 community shared feed / maintained cloud** — a later milestone.

</deferred>

---

*Phase: 36-End-to-End Two-Machine Containment Proof + THREAT-MODEL + Blast-Radius Audit*
*Context gathered: 2026-07-07*
