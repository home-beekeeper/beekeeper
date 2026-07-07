# Phase 36: End-to-End Two-Machine Containment Proof + THREAT-MODEL + Blast-Radius Audit - Research

**Researched:** 2026-07-07
**Domain:** Multi-machine fleet security (mTLS enrollment identity, aggregator DoS hardening, live-binary E2E CI harness, threat-model documentation, source-grep security gates)
**Confidence:** HIGH (all findings verified by direct code read in this session; no external library research needed — this phase is 100% internal code + docs)

<user_constraints>
## User Constraints (from CONTEXT.md)

### Locked Decisions

**D-01 — Security remediation scope (maintainer-chosen: fix both S1 + S2 now).**
- **S1 — enrollment identity / Sybil + identity-takeover.** Root cause: `handleEnroll` is gated only by a single org-wide shared bearer token (`internal/aggregate/server.go:337-355`); `SignCSR` copies the CSR CommonName verbatim with no uniqueness check (`ca.go:234`); `Store.Add` overwrites any existing record for a MachineID (`store.go:123-128`). Fix direction (planner to choose the cleaner of): **per-machine single-use enrollment secret** OR **operator CN allowlist**, AND **reject enrollment for an already-active (non-revoked) CN**. Must not break the existing fingerprint-pinned enroll UX or the three-key separation.
- **S2 — rate-limiter ordering DoS.** `handlePush` runs the per-machine rate limit LAST (`push_handler.go:120`), after signature-verify (`:97`) and nonce-insert (`:114`). Fix: move `rateLimiter.Allow(cn)` to immediately after the CN is established (right after `server.go:85`), before verify/nonce-insert. Keep the per-CN isolation contract intact.
- Both fixes get adversarial tests; both are exercised/named in the blast-radius audit (SDEF-06) and THREAT-MODEL (SDEF-05).

**D-02 — Two-machine E2E harness (SDEF-04).**
- Follow the existing real-binary E2E idiom (`//go:build e2e`, mirroring `TestE2ELiveBinary` / `TestCorpusMoatLoopE2E`): compile the real `beekeeper` binary, stand up one aggregator + two hermetic `BEEKEEPER_HOME` machine roots, drive A-confirms → push → B-receives-verifies-scans-arms, assert containment within seconds. Planner specifies in-process-aggregator vs subprocess.
- Include the **aggregator-restart replay-rejection** assertion in the SAME gate: after restart, a captured still-fresh envelope is rejected (durable receive-side bbolt nonce store from Phase 35 must hold; the aggregator INGEST-side replay set is in-memory only — document that boundary, known residual per audit LOW-1).
- Wire the E2E as a CI **release-gate** job (mirror the `e2e` job already in `release-gate.needs`).

**D-03 — auto_purge unrepresentability triple-check (SDEF-03).**
- Adversarial tests proving rejection at ALL THREE tiers independently: sender (compile-time), aggregator ingest (string-equality), receiver (string-equality). Existing SDEF-01/02 fuzz gates stay; add explicit adversarial unit tests for the `auto_purge` shape at each tier.
- Blast-radius audit asserts **no `auto_purge` endpoint exists in the aggregator HTTP mux** (grep-gate style, like `fleet_actuate_test.go:400`).

**D-04 — THREAT-MODEL rewrite (SDEF-05) + §11 refresh (folded in).**
- New top-level section (§15) "Fleet Push Containment (v1.6.0)" mirroring §10-14 structure. Must include: the 7-route aggregator surface + new §1 Attack Surface Summary rows; three trust boundaries named explicitly (machine↔aggregator identity, org-signing key as single-point fan-out root, enrollment CA fingerprint-pin TOFU); honest time-to-containment framing; honest residual risks (overlay-entry signing deferred, no CRL/OCSP, ingest-side replay in-memory only, receiver trusts org-asserted `source_count`).
- §11 refresh: install-posture v1.1.0 → v1.5.0 (doc-accuracy only).

**D-05 — Blast-radius audit (SDEF-06).**
- Confirm all five §8 guards hold SIMULTANEOUSLY at sender/aggregator/receiver: (1) `watch_and_block` the only pushable action; (2) corroboration-before-enforce; (3) every push signed + verified; (4) destructive action stays local; (5) enforcement stays local/offline/fail-closed.
- Plus roadmap SC-4 concrete checks: no `auto_purge` endpoint in the mux; `corpus-signing.key` NOT used as the enrollment key; the aggregator org key is runtime-loaded from the self-protected StateDir and never committed.
- Prefer executable/test-enforced checks over prose (source-grep gates + assertions) so the audit is a standing CI gate.

**D-06 — Minor folds (maintainer opted in).**
- De-flake `TestHandlePushRateLimit429` + `TestWatchFirstRunEmptyState`: convert wall-clock dependence to an injected/fake clock. S2's fix reorders the rate-limit path, so `TestHandlePushRateLimit429` will be touched anyway.
- §11 refresh captured in D-04.

### Claude's Discretion
- `FetchAndPinOrgKey` wiring point (end of `corpus.Enroll` vs a first-connect step in `maybeStartSSESubscribe`).
- S1 fix mechanism (per-machine single-use secret vs operator CN allowlist).
- E2E aggregator hosting (in-process vs subprocess) and clock-injection seam shape.

### Deferred Ideas (OUT OF SCOPE)
- **Overlay-entry signing** — documented warn-tier residual risk; later hardening band.
- **CRL/OCSP for enrollment certs** — documented residual, deferred.
- **Aggregator ingest-side durable replay store** — the ingest `seenNonces` stays in-memory only this phase; a durable ingest store is deferred.
- **`ReceiveAndActuate` relocation out of `package main`** — optional refactor, not required.
- **PRD §7 community shared feed / maintained cloud** — a later milestone.
</user_constraints>

<phase_requirements>
## Phase Requirements

| ID | Description | Research Support |
|----|-------------|------------------|
| SDEF-03 | `auto_purge`/any destructive action unrepresentable in a pushable envelope, unacceptable at sender/aggregator/receiver | §"D-03 research: the three existing gates" below identifies exact line numbers of all three existing checks and the precedent grep-gate test to model the new mux-level gate on |
| SDEF-04 | Two-machine E2E containment proof as CI release gate, incl. aggregator-restart replay-rejection | §"E2E harness research" below gives the full existing pattern (`TestCorpusMoatLoopE2E`), the aggregator test-harness building blocks (`server_test.go`), the CLI subcommand shapes (`aggregate serve`/`aggregate init`/`enroll`), and the two blocking prerequisite bugs that must be fixed first |
| SDEF-05 | `THREAT-MODEL.md` §15 "Fleet Push Containment" + honest time-to-containment framing + §11 refresh | §"THREAT-MODEL rewrite research" below gives the exact current-state facts (7 routes, 3 trust boundaries, existing "checked and fine" controls) to write into §15, and confirms §11 is stale at v1.1.0 |
| SDEF-06 | Blast-radius audit — all 5 §8 guards hold simultaneously at sender/aggregator/receiver, standing CI gate preferred | §"Blast-radius audit research" below maps each of the 5 guards + 3 SC-4 checks to a concrete existing code location and an existing grep-gate precedent test to copy |
</phase_requirements>

<project_constraints>
## Project Constraints (from CLAUDE.md)

Directives extracted from `./CLAUDE.md` that this phase's plan must honor:

- **`internal/policy` must stay a pure function library** — the receiver's `policy.ConfidenceTierFromCount` call (fleet_actuate.go:222) is already pure (Phase 35); no plan task should add I/O to `internal/policy`. The S1/S2 fixes and the E2E test live in `internal/aggregate` and `cmd/beekeeper`, not `internal/policy` — no conflict expected, but the plan-checker should confirm no task accidentally routes new logic through the policy package with I/O.
- **Fail closed by default; `beekeeper check`/gateway crash/timeout/unavailability must block, not allow.** Directly relevant: every new adversarial test for S1/S2/SDEF-03 must assert the FAIL-CLOSED direction (reject, zero state mutation) as the default expectation, not merely "eventually succeeds."
- **eBPF: pre-compiled bytecode only, `//go:build linux` guarded, never compiled at runtime.** Not touched by this phase (no Sentry/eBPF changes) — noted for completeness, no action needed.
- **Bubble Tea `charm.land/bubbletea/v2` import path.** Not touched by this phase (no TUI changes to fleet-push surfaces beyond what Phase 35 already wired) — no action needed.
- **Corroboration matching: 1 source → warn, 2 → block, 3 → block+quarantine.** This is the exact model `policy.CorroborateOutcome`/`ConfidenceTierFromCount` already implement and that S1's Sybil-mitigation analysis in this document depends on — no change to these thresholds is in scope this phase.
- **Sentry elevation is opt-in; unprivileged tier is full-featured.** Not touched (no Sentry-elevation changes this phase).
- **Windows primary dev machine; no WSL integration tests; cross-platform validated in CI only.** The new two-machine E2E test MUST be written and validated to run in CI (the `e2e` job pattern targets `ubuntu-latest`) — do not assume local Windows dev-machine execution proves the E2E test works; CI is the actual gate, matching the existing `TestE2ELiveBinary`/`TestCorpusMoatLoopE2E` precedent.
- **Reproducible builds required (`-trimpath -buildvcs=false -mod=readonly`).** The E2E test's own `go build` step should mirror the flags already used by `corpus_moat_e2e_test.go` (which currently builds with `-tags beekeeperhomeoverride -o binPath` — verify during planning whether `-trimpath`/`-buildvcs=false` should also be added to the E2E test's build invocation for consistency with the release build flags, though existing precedent tests do not currently pass them either, so this is not a regression this phase introduces).
- **Release Documentation checklist is mandatory after ANY release** — out of scope for this phase (no release is being cut here); noted for the eventual v1.6.0 release that follows this phase's completion.
- **Toolchain is go1.25.11** (per STATE.md/CONTEXT.md "Carried forward") — confirmed via the ship-blocker B1 fix already landed (`go1.25.11` bump, commit `b118e41` per the audit memory); no action needed this phase, just confirmation the plan does not regress the `go` directive.
</project_constraints>

## Summary

This phase touches zero new external dependencies and zero new libraries — it is 100% internal Go code (2 security fixes + 1 wiring fix + 1 config-merge fix + de-flaking), one new `//go:build e2e` test file, and one large documentation section. All "research" here is direct codebase archaeology: every claim below was verified by reading the actual source in this session (server.go, push_handler.go, ca.go, store.go, sse_client.go, enroll_flow.go, fleet_actuate.go, layered.go, ratelimit.go, the existing e2e test files, and the CI workflow). Nothing is `[ASSUMED]`; everything is `[VERIFIED: local source read]` unless marked otherwise.

**The three blocking wiring gaps that MUST land before SDEF-04's E2E proof can actuate anything:**
1. `corpus.FetchAndPinOrgKey` (internal/corpus/sse_client.go:258) has zero production callers — confirmed by reading `maybeStartSSESubscribe` (cmd/beekeeper/main.go:132), which never calls it. Without a pinned org key, `ReceiveAndActuate`'s `corpus.VerifyEnvelopeSignature(env, deps.OrgPubKey)` step (fleet_actuate.go:184) is called with a nil/empty key and every envelope is rejected — fail-closed-safe but the flagship loop cannot fire.
2. `mergePushConfig` (internal/config/layered.go:1030-1055) merges `AggregatorURL`, `EnrollmentKeyPath`, `EnrollmentCertPath`, `OrgCACertPath`, `PushEnabled`, `MaxEnvelopeAgeSec` — but NOT `OrgSigningPublicKeyPath`. Confirmed by reading the full function body: there is no `if src.OrgSigningPublicKeyPath != ""` clause. This means even if something writes the pinned key to disk, a layered (project+user) config merge silently drops the config field that tells the code where to read it back from.
3. The S1/S2 security fixes themselves gate whether the E2E proof is testing hardened or vulnerable code — the maintainer decided (D-01) these ship in this phase, not as documented residuals.

**Primary recommendation:** Fix the two wiring bugs and the two security findings FIRST (as their own early wave/plan), before writing the E2E test — otherwise the E2E test will either not compile against the new S1/S2 shapes, or will pass against vulnerable code and need rewriting. Use `AllowN(now time.Time, n int)` (a real, already-exported method on `golang.org/x/time/rate.Limiter`) as the de-flake seam for `TestHandlePushRateLimit429` — verified in the pinned `golang.org/x/time v0.15.0` source; no fake-clock library or vendoring needed.

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| Enrollment identity issuance (S1 fix) | API / Backend (`internal/aggregate`) | — | `handleEnroll` is the sole issuance chokepoint; the fix must live in the HTTP handler + CA signing layer, not the client |
| Per-machine rate limiting (S2 fix) | API / Backend (`internal/aggregate`) | — | `handlePush` ingest pipeline ordering is a pure backend concern; no client change needed |
| Org-key pinning (wiring gap) | Client daemon (`cmd/beekeeper`, `internal/corpus`) | — | The receiving machine's long-lived daemon (`catalogs watch`) is the natural home; already owns the SSE subscribe lifecycle |
| Config merge correctness (`mergePushConfig`) | Config / Backend (`internal/config`) | — | Pure function, no I/O; a one-line fix inside an existing merge function |
| Two-machine E2E harness | Test / CI infrastructure | API + Client (both binaries under test) | The test drives real compiled binaries in both the aggregator and machine roles; it is neither pure client nor pure server research |
| THREAT-MODEL §15 rewrite | Documentation | — | No code tier; pure docs work reading current code state |
| Blast-radius audit (grep/assertion gates) | Test / CI infrastructure | Backend + Client (source files scanned) | Static source-grep tests live alongside the code they scan (mirrors `fleet_actuate_test.go:400`) |

## Standard Stack

No new external dependencies for this phase. All work uses libraries already present and pinned:

| Library | Version (pinned in go.mod) | Purpose | Why Standard |
|---------|---------|---------|--------------|
| `golang.org/x/time/rate` | v0.15.0 `[VERIFIED: go.mod]` | Per-machine token-bucket rate limiting; the S2 fix and de-flake both live here | Already the project's chosen rate-limit primitive (AGG-07); `Limiter.AllowN(t time.Time, n int) bool` is the exact seam needed for deterministic de-flaking — confirmed present in the pinned version's exported API (`rate.go:116`) |
| `go.etcd.io/bbolt` | (pinned; Phase 35) `[VERIFIED: local source, internal/corpus/nonce_store.go]` | Durable receive-side nonce store; the E2E restart-rejection assertion exercises this directly via `corpus.Open`/`Close`/reopen | Already the project's chosen durable-store primitive (PUSH-05) |
| stdlib `crypto/x509`, `crypto/ed25519`, `crypto/tls` | stdlib | PKI, CSR signing, mTLS — the S1 fix surface | Already the project's PKI foundation (Phase 32) |

### Alternatives Considered

| Instead of | Could Use | Tradeoff |
|------------|-----------|----------|
| `rate.Limiter.AllowN(now, n)` injectable-clock seam | A third-party fake-clock library (e.g. `benbjohnson/clock`) | Unnecessary — `x/time/rate` already exposes a time-parameterized `AllowN`/`ReserveN`/`SetLimitAt` family; adding a new dependency for this is pure scope creep and violates the "no new dependencies" milestone boundary |
| Per-machine single-use enrollment secret (S1 fix option A) | Operator CN allowlist (S1 fix option B) | Single-use secret requires an out-of-band distribution step per machine (operator generates N secrets ahead of time) but needs zero pre-registration of machine identity; CN allowlist requires the operator to know each machine's intended CommonName in advance and pre-register it, but reuses the existing fingerprint-pin UX unchanged and is a smaller code diff (a lookup-table check in `handleEnroll`, no new secret-distribution flow). See "S1 fix research" below for the concrete tradeoff analysis against this codebase's existing `EnrollConfig`/CLI shape. |

**Version verification:** `golang.org/x/time v0.15.0` confirmed via `go.mod`/`go.sum` (lines 21 and 141-142) — already pinned, no action needed. `go.etcd.io/bbolt` already pinned since Phase 35 (PUSH-05), unchanged this phase.

## Package Legitimacy Audit

**Not applicable — this phase installs zero new external packages.** All work uses already-pinned dependencies (`golang.org/x/time`, `go.etcd.io/bbolt`, stdlib). No `go get`/`npm install`/`pip install` of any kind occurs in this phase's scope per CONTEXT.md and the milestone's locked dependency list (REQUIREMENTS.md: "New dependencies... both no-CGO/pure-Go/single-binary compatible" lists only `x/time/rate` and `bbolt`, both already landed in Phases 32-33).

## S1 Fix Research: Enrollment Identity / Sybil + Identity-Takeover

### Current state (verified by direct read)

`internal/aggregate/server.go` `handleEnroll` (lines 335-430):
1. Rejects if `s.cfg.EnrollmentToken == ""` (503, fail-closed on misconfiguration) — this IS the only gate today.
2. Constant-time-compares the request's `Authorization: Bearer <token>` against the single `cfg.EnrollmentToken` (line 350) — **one shared secret for the whole org**, not per-machine.
3. Parses the CSR, calls `SignCSR` (ca.go:211-248), which copies `csr.Subject` (including `CommonName`) **verbatim** into the issued certificate template (line 234: `Subject: csr.Subject`) with zero uniqueness check against already-enrolled CNs.
4. Determines `machineID` from the request body field, falling back to `csr.Subject.CommonName` (server.go:398-401) — attacker-controlled either way (the CSR is client-generated).
5. Calls `s.store.Add(EnrolledMachine{MachineID: machineID, ...})` (store.go:123-128): `s.machines[m.MachineID] = m` — an **unconditional overwrite**. If `machineID` collides with an existing (possibly revoked) machine, the old record — including any `RevokedAt` timestamp — is silently replaced with a fresh, non-revoked record.

**Confirmed exploit chain:** an attacker holding the one shared bearer token can (a) enroll N distinct CNs to Sybil-inflate `source_count` toward the enforce threshold (`policy.CorroborateOutcome`, AGG-04) without controlling N real machines, or (b) re-submit a CSR with a victim's exact CommonName to silently un-revoke/supersede that victim's enrollment record.

**What is NOT exploitable today (already mitigated elsewhere — do not re-fix):** the receiver (`fleet_actuate.go:250-253`, the `len(hits) == 0` early-return) only takes containment action (overlay write, quarantine move) when the receiving machine's OWN local Bumblebee/Pollen scan ALSO finds the package installed. A Sybil'd `source_count` cannot force an arbitrary-benign-package quarantine on a machine that doesn't have that package. It CAN still force an ungated Sentry-watch-arm (`armSentryWatch`, unconditional at `tier != "enforce"`) and an overlay-warn write on a machine that does happen to have the named package — a coercion/noise primitive, not an arbitrary-code-execution primitive.

### Fix option A: per-machine single-use enrollment secret

- Aggregator config gains a mapping (or a directory of files) of `secret -> allowed_machine_id` (or `secret -> one-time, consumed-on-use`), generated ahead of time by the operator (e.g. `beekeeper aggregate secret generate <machine-label>`).
- `handleEnroll` looks up the presented bearer token against this per-secret map instead of (or in addition to) the org-wide token; on successful enroll, the secret is marked consumed/deleted so it cannot be replayed for a second CN.
- **Pro:** no pre-registration of the machine's intended CommonName is required; the secret itself is the one-time credential.
- **Con:** requires a new secret-generation CLI subcommand + a new persisted secret store (parallel to `Store`) + an out-of-band distribution step the operator must perform once per machine (mirrors how `EnrollmentToken`/CA fingerprint are already distributed out-of-band today, so the operational pattern is not new — only the granularity is).

### Fix option B: operator CN allowlist

- Aggregator config/store gains an allowlist of CommonNames the operator pre-authorizes (e.g. `beekeeper aggregate allow <machine-cn>` writes to a small JSON file mirroring `enrolled-machines.json`'s persistence pattern).
- `handleEnroll` checks `csr.Subject.CommonName` (or the request's `machine_id` field — **must reconcile which is authoritative**, since today the code lets the body field override the CSR CommonName; a hardened version should either require them to match or drop the body override entirely and derive identity from the CSR only) against the allowlist before signing.
- **Pro:** smaller diff — reuses the existing `Store`-like persistence pattern (owner-only JSON, atomic write) already proven in `store.go`; the shared `EnrollmentToken` stays as a coarse "is this request from someone who has org access at all" gate, and the allowlist becomes the fine-grained "is this specific CN authorized" gate — two independent checks, not a replacement.
- **Con:** the operator must know and pre-register each machine's intended CommonName before that machine can enroll — a heavier upfront workflow than "hand the machine a secret."

### The "reject re-enroll of an already-active CN" sub-fix (mandatory regardless of A vs B)

Independent of which option is chosen, `Store.Add` must change from unconditional overwrite to: if `machines[id]` exists AND `RevokedAt == nil` (i.e., the CN is currently active/non-revoked), reject the new enrollment (409-style handler response) rather than silently superseding it. This closes the identity-takeover half of S1 on its own and is a small, isolated change to `store.go`'s `Add` method (or a new `AddIfAbsentOrRevoked` variant called from `handleEnroll` instead of `Add`). **This sub-fix should ship regardless of which of A/B is chosen for the Sybil half.**

### Recommendation

Option B (CN allowlist) is the better fit for this codebase: it reuses the exact persistence pattern already proven in `store.go` (owner-only JSON file, `sync.RWMutex`-guarded in-memory map, atomic `Save`), requires no new secret-distribution UX beyond what the fingerprint-pin flow already trains operators to do, and composes cleanly as a SECOND gate alongside the existing shared token rather than replacing it (defense in depth: token proves "you have org access", allowlist proves "you are this specific machine"). Option A is not wrong, but is a larger new subsystem (secret generation + consumption semantics) for a first-slice fix. **Final choice is Claude's discretion per CONTEXT.md** — this section gives the concrete tradeoff, not a mandate.

## S2 Fix Research: Rate-Limiter Ordering DoS

### Current state (verified)

`push_handler.go` `handlePush`'s documented pipeline order (lines 27-41, matching the actual code):
1. `parsePushEnvelope` (1MB cap) → 400
2. `action_hint` equality → 400
3. empty `BehaviorSignatureHash` → 400
4. `signingBlockComplete` → 400
5. enrolled/revoked check (cn from cert) → 403
6. `VerifyEnvelopeSignature` → 401
7. `envelopeFresh` → 400
8. `seenNonces.SeenThenAdd` replay → 409
9. **`rateLimiter.Allow(cn)` → 429 (LAST)**

The CN is established at line 85 (`leaf.Subject.CommonName`) — well before signature verify (line 97) and nonce-insert (line 114). An enrolled machine can therefore submit an unbounded stream of validly-signed, unique-nonce envelopes; each one pays the full Ed25519-verify + nonce-map-insert cost before finally being rate-limited. `seenNonces` (an in-memory map, pruned only at 900s per the audit) grows without bound during the attack window, and CPU is burned on real signature verification for every rejected request.

### Fix (locked by D-01, mechanical)

Move the `rateLimiter.Allow(cn)` check to immediately after `cn := leaf.Subject.CommonName` is established (right after line 85), before the enrolled/revoked check even. New order:
1. parse (400)
2. action_hint (400)
3. empty-hash (400)
4. signingBlockComplete (400)
5. **`cn := leaf.Subject.CommonName`**
6. **`rateLimiter.Allow(cn) → 429`** (moved here)
7. enrolled/revoked (403)
8. VerifyEnvelopeSignature (401)
9. envelopeFresh (400)
10. replay (409)

**Consideration:** rate-limiting before the enrolled/revoked check means an unenrolled-but-somehow-mTLS-authenticated CN (should not be possible under `requireClientCert`, since only certs chaining to the org CA reach here — but a revoked machine's cert still chains) now consumes a rate-limit token before being told "you're revoked." This is a minor, acceptable tradeoff: the rate limiter is keyed per-CN and bounded (§ratelimit.go doc comment: "the map's key space is bounded by the enrolled-machine set... An unauthenticated request never reaches Allow"), and a revoked machine still holds a valid cert so it is within the intended key space, not an attacker who never enrolled. No structural change to `machineRateLimiter` is needed — only the call-site order in `handlePush` moves.

### Existing test impact (confirmed)

`TestHandlePushRateLimit429` (push_handler_test.go:566-602) drives `defaultPushBurst+1` requests through the FULL pipeline (each call to `buildSignedPushEnvelope` mints a real signature) and asserts "at least one 429." This test's assertions are order-agnostic (it does not assert WHICH step returns 429 first for a request that would ALSO fail a later check) — moving the rate-limit check earlier does not break its correctness, but the test's file-level flake noted in D-06 (see below) should be fixed in the same commit since S2 already touches this test.

## De-flake Research (D-06)

### `TestHandlePushRateLimit429`

**Confirmed:** `golang.org/x/time v0.15.0`'s `rate.Limiter` (source read directly from the module cache) exposes `func (lim *Limiter) AllowN(t time.Time, n int) bool` (rate.go:116) as a first-class exported method — `Allow()` itself is just `AllowN(time.Now(), 1)`. There is **no `Clock` field or constructor parameter** on `Limiter` (checked: `NewLimiter(r Limit, b int) *Limiter` takes no clock argument), so a literal "inject a fake clock into rate.Limiter" is not directly possible without wrapping. The available, zero-new-dependency seam is:

- Change `machineRateLimiter.Allow(machineID string) bool` to a two-method shape: keep `Allow` calling `l.Allow()` for production (unchanged behavior), and add `AllowAt(machineID string, now time.Time) bool` calling `l.AllowN(now, 1)` for tests. `handlePush` continues to call the production `Allow` method unchanged.
- The test then drives a sequence of explicit, monotonically-advancing but NOT wall-clock-tied `time.Time` values through `AllowAt` (or, if driving through the full HTTP handler is required for fidelity, the test can construct its own `machineRateLimiter` directly and unit-test `AllowAt`'s boundary behavior deterministically, separate from the full `TestHandlePushRateLimit429` HTTP-level test). This removes CPU-scheduling jitter from the assertion entirely — the burst boundary becomes a pure function of the `now` values passed in, not of how fast the test goroutine actually runs under CI load.
- **Simpler alternative** if a full seam refactor is out of scope for this phase: since S2 already touches `handlePush`'s call site, the flake's root cause per the audit is "one enrolled machine floods... under load", i.e., the SAME flake this phase's S2 fix is designed to reduce exposure to. Re-verify after the S2 reorder whether the flake rate changes; if a deterministic `AllowAt` seam is judged excess scope, a documented, generous `-count=5` / retry-tolerant assertion is an acceptable fallback, but the seam above is the "genuine" fix D-06 asks for.

### `TestWatchFirstRunEmptyState`

**Confirmed:** `internal/catalog/watch_test.go:342-387` drives a real `time.NewTicker`-backed `Watch()` loop with `testPollInterval = 30 * time.Millisecond` and asserts the first `onDelta` fires within a hard-coded `2 * time.Second` timeout (line 372). Production `Watch` (`watch.go:234`) does not expose an injectable ticker/trigger channel — `ticker := time.NewTicker(cfg.PollInterval)` is internal. Two options:
1. **Minimal fix (recommended for this phase's scope):** increase the timeout generously (e.g., 10-15s) — under CI/full-suite CPU contention a 30ms-interval ticker firing within 2s is already a fairly tight bound; widening it removes the flake with a one-line change and no seam work.
2. **Full fix (larger, likely out of scope):** add an injectable "tick trigger" channel to `WatchConfig` (test-only field, mirroring the existing `minPollInterval` test-only field pattern already in the struct) so tests can force a tick deterministically instead of waiting on a real ticker. This is more invasive to a package (`internal/catalog`) untouched by the rest of this phase's diff — likely disproportionate for a "minor fold."

**Recommendation:** option 1 for `TestWatchFirstRunEmptyState` (timeout widening), option with `AllowAt` for `TestHandlePushRateLimit429` (genuine determinism, since S2 already touches that file's production code this phase).

## E2E Harness Research (SDEF-04)

### The existing pattern to extend (verified: `cmd/beekeeper/corpus_moat_e2e_test.go`, `internal/check/e2e_test.go`)

Both existing `//go:build e2e` gates follow the same shape:
1. `go build -tags beekeeperhomeoverride -o <tmp>/beekeeper ./cmd/beekeeper` — the `beekeeperhomeoverride` tag is REQUIRED for `BEEKEEPER_HOME` env-var override to take effect (production builds ignore it per the 2026-06-15 remediation, finding #1 in THREAT-MODEL §14). Any new E2E test for Phase 36 MUST use this same tag.
2. Arrange a hermetic `BEEKEEPER_HOME` directory tree per "machine" (`t.TempDir()`), writing `config.json` directly (not via CLI) for fast, deterministic setup.
3. Drive the real binary via `exec.Command(binPath, ...)` with `Env: append(os.Environ(), "BEEKEEPER_HOME=" + home)`.
4. Assert on on-disk artifacts (audit NDJSON, catalog overlay files, corpus NDJSON) rather than parsing stdout — this project's established E2E assertion style.

### What's new for the two-machine case: CLI commands available (verified: `cmd/beekeeper/aggregate.go`, `enroll.go`)

- `beekeeper aggregate init` — generates the org CA + serving cert (`aggregate.go:53`).
- `beekeeper aggregate serve` — starts the aggregator (`aggregate.go:135`); this is a **foreground, blocking** command (mirrors `catalogs watch`) — the E2E test must run it with `exec.CommandContext` + a cancelable context, or as a background goroutine if hosting in-process (see decision below).
- `beekeeper aggregate revoke <machine-id>` — for the (optional, not required by SC list but useful for the restart-replay test's realism) revocation path.
- `beekeeper enroll` — the machine-side enrollment flow (wraps `corpus.Enroll`, `internal/corpus/enroll_flow.go:151`), which requires: (a) fetching `GET /api/v1/ca.crt`, (b) an interactive typed fingerprint confirmation read from `cfg.Stdin` (NO skip flag exists — the E2E test must pipe the correct fingerprint string to stdin, computed the same way `Enroll` computes `displayedFingerprint`, i.e., SHA-256 over `caCert.RawSubjectPublicKeyInfo`), (c) POSTing the CSR with `Authorization: Bearer <EnrollmentToken>`.

### In-process vs subprocess aggregator hosting — the concrete tradeoff (Claude's discretion, D-02)

- **In-process** (`aggregate.Start(ctx, cfg)` called directly from the test goroutine, mirroring `internal/aggregate/server_test.go`'s `startAggServer` helper, which already builds a `*server`, registers routes, and calls `tls.NewListener` + `http.Serve` on `127.0.0.1:0`): faster (no process-spawn overhead × 3 binaries), and the test can directly inspect aggregator-internal state (e.g., `agg.store`, `agg.fleet`) for stronger assertions. **However**, the CONTEXT.md-mandated "aggregator-restart replay-rejection" assertion needs the aggregator's in-memory `seenNonces` set to actually be discarded and re-created — an in-process aggregator "restart" means calling `Start` a second time with a fresh `*server` (straightforward: just call `aggregate.Start` again after canceling the first context and waiting for shutdown), which is achievable in-process without a real OS process restart.
- **Subprocess** (`exec.Command(binPath, "aggregate", "serve", ...)`, matching the machine-side binaries' invocation style for full binary-level fidelity, including the real CLI flag parsing and `Config` construction path from `cmd/beekeeper/aggregate.go`): higher fidelity (tests the actual shipped `beekeeper aggregate serve` entrypoint end-to-end, not just the library function), but requires: managing 3 OS processes (aggregator + 2 machines) with independent lifecycles, health-check polling before the machines attempt to enroll (the aggregator needs a moment to bind its TLS listener), and OS-level process kill/restart for the aggregator-restart assertion (`cmd.Process.Kill()` then a fresh `exec.Command` on the same `--serve` args pointed at the same on-disk CA/store paths).

**Recommendation:** subprocess for the aggregator (matches the "two-machine" framing literally — a real aggregator binary, not a test harness function — and directly exercises `cmd/beekeeper/aggregate.go`'s CLI wiring, which is otherwise untested by anything in this codebase's existing E2E suite) and subprocess for both machines (mirrors `TestCorpusMoatLoopE2E`'s existing single-binary-driving style, extended to two `BEEKEEPER_HOME` roots + real `beekeeper enroll` + real `catalogs watch --tags e2e`-launched daemon holding the SSE subscribe goroutine). This is the highest-fidelity option and reuses 100% of the existing CLI surface with no new library-level test seams needed. The aggregator's TLS listener binds to `127.0.0.1:0` by default is NOT true — `ListenAddr` defaults to `"0.0.0.0:4100"` per `config.go:24-25`; the E2E test MUST pass an explicit `--listen 127.0.0.1:<free-port>` (or set `Config.ListenAddr` via the init-generated config file) to avoid port collisions between parallel test runs and to stay loopback-only for CI safety.

### Driving "A confirms a malicious incident"

The existing moat-loop precedent (`TestCorpusMoatLoopE2E`) seeds a pre-adjudicated `CorpusRecord` directly to `corpus.ndjson` rather than driving the full adjudication pipeline live, and documents why (only npm-ecosystem installs are drivable through the real `beekeeper check` hook parser without touching the network). The same seeding pattern is appropriate for machine A's "confirms a malicious incident" step: seed a `TrueLabel: "malicious"`, `AdjudicationSource: "catalog_confirmation"` `CorpusRecord` with a populated `PushEnvelope` (matching `MapToCorpusRecord`'s shape) directly into machine A's `corpus.ndjson`, then drive `beekeeper catalogs sync --force` (or the daemon path that calls `pushNewlyConfirmedMalicious`) to trigger the actual PUSH-03 signed-push-to-aggregator call over the real mTLS transport. This keeps the network-facing legs of the test (enroll → push → fan-out → receive → verify → scan → arm) fully live while keeping the "how did A first learn this was malicious" leg seeded, exactly matching the existing precedent's live-vs-seeded philosophy.

### Timing assertion ("within seconds")

The aggregator's `Broadcast` (subscribers.go:332) is documented as "fire-and-forget... dispatches per-subscriber delivery on its own bounded pool/goroutines and returns immediately" — so the push HTTP response to machine A returns before fan-out completes. The E2E test's "B receives... within seconds" assertion should poll (with a bounded total timeout, e.g. `context.WithTimeout` + a retry loop checking for the expected overlay/audit artifact on machine B's `BEEKEEPER_HOME`) rather than assume a fixed sleep — this matches the polling style already used in `internal/check/e2e_test.go`-family tests for other async assertions in this codebase (per the two-file grep confirming the `//go:build e2e` pattern).

## THREAT-MODEL Rewrite Research (SDEF-05)

### Current document state (verified: full read of `docs/THREAT-MODEL.md`, 1465 lines, §1-14)

- Table of contents runs through §14 ("Security Remediation (2026-06-15)"). **Zero mention** of aggregator, enrollment, mTLS, org-key, SSE, or fan-out anywhere in the document — confirmed by reading every section header and the §1 Attack Surface Summary table (10 rows, none reference the fleet-push surface).
- §11 ("Runtime Hardening (v1.2.0): SPATH, CORR, and install posture (v1.1.0)") ends its "Install posture" subsection describing the **v1.1.0** three-rule warn layer — no mention of v1.5.0's Layer 2 (`beekeeper posture` view), Layer 3 (scoped override + per-rule severity/block opt-up), or SENTRY-009 install observation, all of which shipped in the v1.5.0 milestone (Phases 26-31, per ROADMAP.md and STATE.md). This confirms CONTEXT.md's "§11 stale at v1.1.0" claim exactly.
- The document's established honesty convention (stated explicitly in the v1.0.0-era intro and reinforced at every subsequent section, e.g. §11's inline "Honesty note" blocks and §14's "Inline claims superseded by this section") is: **name the gap, state root cause, name the mitigation, do not silently edit away a discrepancy found in an earlier draft.** New §15 content must follow this same voice.

### The 7-route aggregator surface to document (verified: `server.go` mux registration, lines 213-232)

| Route | Auth | Purpose |
|-------|------|---------|
| `GET /api/v1/ca.crt` | none (pre-enrollment) | fetch org CA cert for fingerprint pinning |
| `POST /api/v1/enroll` | shared bearer token (S1 fix target) | CSR signing → issued enrollment cert |
| `GET /api/v1/whoami` | mTLS | enrollment status + revocation check |
| `POST /api/v1/push` | mTLS | push-envelope ingestion (S2 fix target) |
| `GET /api/v1/org-key` | mTLS | org public-key distribution (TOFU-pin on first fetch, per client) |
| `GET /api/v1/events` | mTLS | outbound SSE fan-out stream |
| `GET /api/v1/state` | mTLS | signed whole-fleet state snapshot (offline catch-up) |

### The three trust boundaries to name explicitly (per D-04)

1. **Machine ↔ aggregator (enrollment).** Identity = mTLS cert CommonName. Root of issuance = the enrollment secret (bearer token today; hardened by the S1 fix this phase). Certs are 365-day validity (`machineValidityDays`, ca.go:26); no CRL/OCSP — revocation is app-layer only (`Store.IsRevoked`, reloaded every `revocationReloadInterval` = 5s from the out-of-process `aggregate revoke` CLI's on-disk writes, union-only/monotonic so a stale read can never un-revoke).
2. **Aggregator org-signing key as single-point fan-out root.** `orgSigningKey` (server.go:45-50) is generated-or-loaded once at `Start()` via `corpus.LoadOrCreateSigningKey`; every fan-out envelope is re-signed with it (`signFanoutEnvelope`, `orgSignerIssuer = "org"`). A compromised org key = fleet-wide false-intel injection capability (an attacker with the org key can forge ANY `watch_and_block` fan-out to ANY subscribed machine). The org public key is distributed to machines via `GET /api/v1/org-key`, TOFU-pinned on first fetch (`FetchAndPinOrgKey` silently overwrites on every call today per the audit's "Mediums" list — no change-detection; this is a documented residual, not something this phase fixes, since HARD-06 "grace-period dual-key rotation" is explicitly deferred to the hardening band).
3. **Enrollment CA fingerprint-pin TOFU.** `beekeeper enroll` requires a mandatory typed confirmation of the CA's SHA-256 SPKI fingerprint (no skip flag — `enroll_flow.go:151` doc comment: "There is NO flag to skip this step"). This protects against a network-path MITM substituting a different CA at first-enroll time, PROVIDED the operator obtained the real fingerprint out-of-band correctly. It does NOT protect against a compromised aggregator operator issuing certs for arbitrary CNs (that is exactly the S1 gap being fixed this phase) nor against a stolen/leaked CA private key (no revocation-of-the-CA-itself mechanism exists; this is the same class of residual as "no CRL/OCSP" but one level up the chain — worth naming explicitly in §15 as a distinct residual from the leaf-cert CRL/OCSP gap).

### "Checked and fine" controls to CREDIT in §15 (from the audit memory `pre-phase36-audit-2026-07-07`, verified against source in this session)

Per the memory's closing line and independently re-confirmed by this session's reads: fail-closed receive pipeline at every step (`ReceiveAndActuate`'s 9-step ordered rejection chain, fleet_actuate.go:151-303, each step returns before any side effect); mTLS identity derived ONLY from the verified cert CN, never a client-supplied field (`push_handler.go:84-85` comment + code); durable bbolt nonce store (Phase 35, restart-survival is exactly what the new E2E test proves); canonical signing completeness (`signingBlockComplete`/`SigningBlockComplete` gates run BEFORE signature verify at both aggregator and receiver, since `Issuer` is not part of the signed bytes — verified identically implemented in both `push_handler.go:73-80` and `fleet_actuate.go:174-180`); the overlay cannot self-amplify or downgrade a block (unsigned overlay entries are always warn-tier per `buildFleetOverlayEntry`'s `CatalogSignature: ""`); quarantine path-traversal-safe (inherited from Phase 24's symlink/root refusals, unchanged this phase); CA key-usage correct (`GenerateCA`'s `MaxPathLenZero: true` — only leaf certs issuable, verified ca.go:61); both new fuzz gates (`FuzzParsePushEnvelope`, `FuzzParseReceivedEnvelope`) wired into `release-gate.needs` with seed corpora (confirmed in ci.yml); `-race` runs on 3 OSes in CI.

### Honest residual risks to name (per D-04, confirmed still accurate post-S1/S2-fix)

- Overlay-entry signing deferred (unsigned overlay stays warn-tier — HARD-01).
- No CRL/OCSP for leaf enrollment certs (≤365-day stolen-leaf exposure window) AND no revocation mechanism for the CA itself beyond the app-layer `Store.IsRevoked` set (distinguish these as two separate residuals, see trust-boundary #3 above).
- Aggregator ingest-side `seenNonces` replay defense is in-memory only (resets on aggregator restart) — the receive-side is durable (bbolt, Phase 35), the ingest side is not (deferred per CONTEXT.md). This is the exact asymmetry the E2E test's restart assertion is designed to make visible and honest about, not hide.
- Receiver trusts the org-asserted `source_count` for corroboration counting itself (the receiver does NOT independently re-derive `source_count` — it DOES independently re-derive the ENFORCEMENT TIER from that count via `policy.ConfidenceTierFromCount`, never trusting the aggregator's asserted `confidence_tier` string — this is an important, precise distinction: `source_count` is trusted as a number coming from a cryptographically verified org-signed envelope; `confidence_tier` is NOT trusted as a pre-computed label). State this precisely in §15 — do not overstate it as "the receiver trusts nothing from the aggregator," which would be inaccurate.
- Org-key TOFU-pin-and-silently-reclobber-on-every-fetch (no change detection) — name as a residual, not a defect to fix this phase.

## Blast-Radius Audit Research (SDEF-06)

### Mapping the 5 PRD §8 guards to concrete code + a grep-gate test model

| # | Guard | Sender evidence | Aggregator evidence | Receiver evidence | Test-gate model |
|---|-------|------------------|----------------------|---------------------|-----------------|
| 1 | `watch_and_block` only pushable action; `auto_purge` compile-time-unrepresentable | `corpus.ActionHintWatchAndBlock` is the only constructor path used by `PushNewlyConfirmed`/`corpus.SignEnvelope` call sites — confirm via grep for `ActionHint:` literal assignments outside `_test.go` | `push_handler.go:60` string-equality `env.ActionHint != corpus.ActionHintWatchAndBlock` | `fleet_actuate.go:163` identical string-equality check | New grep test mirroring `fleet_actuate_test.go:400`'s pattern, extended to assert NO literal `"auto_purge"` string appears in `internal/aggregate/*.go` or the mux route table, AND no `ActionHint` type/const named for a purge/destructive value exists anywhere under `internal/corpus/` |
| 2 | Corroboration-before-enforce | N/A (sender side) | `fleet.Record` (AGG-04) only runs on success path, i.e. AFTER all validation | `policy.ConfidenceTierFromCount(env.SourceCount, ...)` gates `tier != "enforce"` at fleet_actuate.go:222-235 — scan/overlay/quarantine only reachable past this gate | Existing Phase 35 tests already cover this (35-03 pure `ConfidenceTierFromCount` extraction); confirm still green, cite in audit rather than re-test |
| 3 | Every push signed + verified | `corpus.SignEnvelope`/`SignEnvelopeWithIssuer` populate `SigningBlock` | `VerifyEnvelopeSignature` (push_handler.go:97) + `signingBlockComplete` gate before it | `corpus.VerifyEnvelopeSignature(env, deps.OrgPubKey)` (fleet_actuate.go:184) — **key point: verified against the PINNED org key, never a key on the envelope itself** — confirm the receiver's `OrgPubKey` field is ALWAYS sourced from `PushConfig.OrgSigningPublicKeyPath` and never from any field inside `env` | Existing fuzz gates + Phase 33/35 signature tests; audit should assert (grep or code-read note) that `deps.OrgPubKey` construction sites never read from envelope-carried data |
| 4 | Destructive action stays local, purge never fleet-pushable | N/A | N/A — no purge endpoint exists (see SC-4 below) | `fleet_actuate.go`'s doc comment + `TestFleetActuateSourceHasNoPurgeReference` (fleet_actuate_test.go:400, EXISTING, already covers this — reuse, do not duplicate) | Reuse existing test; cite it in the audit doc rather than re-implement |
| 5 | Enforcement stays local/offline/fail-closed | N/A | N/A | Every one of `ReceiveAndActuate`'s 9 steps returns on failure BEFORE any state mutation (verified by direct read, fleet_actuate.go:151-216); `NonceStore == nil` fails closed (line 204-207); a nonce-store error fails closed (line 209-212, explicit comment "MUST fail closed") | A new adversarial test asserting: nonce-store error → zero overlay/quarantine/IPC calls (mirrors the existing `ActuatorDeps` call-counting stub pattern already used elsewhere in `fleet_actuate_test.go`, e.g. the restart-replay test at lines ~380-393) |

### SC-4 concrete checks (roadmap-mandated, verified feasible)

1. **No `auto_purge` endpoint in the aggregator HTTP mux.** Verified: the mux registration in `server.go:213-232` has exactly 7 routes (listed above), none named/related to purge. A grep-gate test reading `server.go`'s source for the literal string `"purge"` (case-insensitive) finding zero matches outside comments is directly modelable on `TestFleetActuateSourceHasNoPurgeReference`.
2. **`corpus-signing.key` NOT used as the enrollment key.** Verified structurally: `internal/corpus/enrollment.go`'s `LoadOrCreateEnrollmentKey` is a DISTINCT function/path from the corpus-signing key loader (confirmed by the file existing separately + `TestEnrollmentKeyPathDistinct` already present in `enrollment_test.go:41` — reuse/cite this existing test rather than duplicate it for the audit). Additionally `TestPushUsesEnrollmentKeyNotCorpusSigningKey` already exists (`push_client_test.go:222`) — cite both existing tests in the audit doc as already-enforced.
3. **Aggregator org key runtime-loaded from self-protected StateDir, never committed.** Verified: `corpus.LoadOrCreateSigningKey(cfg.OrgSigningKeyPath)` (server.go:191) generates-or-reads at `Start()`; `OrgSigningKeyPath` is a config-resolved path under the StateDir (mirrors the existing self-protection guard already covering the whole StateDir prefix per THREAT-MODEL §9). Confirm via grep that no literal key bytes appear in any `_test.go` fixture that isn't clearly marked as a throwaway CI-generated test key (mirrors ENROLL-04's "tests use a generated-in-CI throwaway key" requirement already satisfied by `newTestCerts` in `server_test.go` generating fresh keys via `GenerateCA` per test run, never a hardcoded literal).

### Precedent for making this a standing CI gate, not one-time prose

`TestFleetActuateSourceHasNoPurgeReference` (fleet_actuate_test.go:400-408) is the exact, already-shipped model: a `testing.T` function that `os.ReadFile`s a specific source file and asserts a forbidden substring is absent. This pattern requires zero new tooling and runs in the default `go test ./...` suite (no build tag needed) — so it executes on every PR, not just release gates. The plan should model 2-3 new tests directly on this pattern: (a) no purge-related string in `internal/aggregate/*.go`, (b) no purge-capable endpoint registered in the mux (can literally grep `server.go`'s `mux.HandleFunc` call list), (c) optionally, a cross-check that `internal/aggregate` package as a whole has no import of `internal/quarantine` at all (an import-level check is even stronger than a string grep and trivially expressible as `go list -json` inspection in a test, or simply noting in the audit doc that `aggregate.go`'s import block, verified read in this session, contains no `quarantine` import).

## Prerequisite Wiring Fixes (must land before/alongside SDEF-04's E2E test)

### `FetchAndPinOrgKey` wiring

Two candidate call sites (per CONTEXT.md, Claude's discretion):
- **End of `corpus.Enroll`** (enroll_flow.go, after line 291's write of the enrollment cert): pro — happens exactly once, at enrollment time, co-located with the other one-time cert/CA writes; con — the org key may not exist yet on the aggregator at first-enroll time if the aggregator was JUST initialized (unlikely in practice since `Start()` generates-or-loads it, but worth a retry/graceful-skip if the fetch fails — do not fail the whole enroll flow over a missing org key, since PUSH channel usage is optional per PUSH-06's fallback semantics).
- **First-connect step in `maybeStartSSESubscribe`** (main.go:132, before calling `sseSubscribeFn`): pro — co-located with the SSE subscribe lifecycle that actually NEEDS the key to verify incoming envelopes, and naturally retries on every daemon start (self-healing if the first enroll-time fetch failed or the key rotates); con — happens on every `catalogs watch` daemon start, not just once (mostly harmless — `FetchAndPinOrgKey` is idempotent, just re-writes the same file, though see the audit's noted "silently reclobbers" residual).

**Recommendation:** wire it in `maybeStartSSESubscribe`, matching the doc comment already present at main.go:120-131 which describes this exact function as the intended home for verify+actuate wiring ("The onEvent closure passed to sseSubscribeFn... calls ReceiveAndActuate... The durable replay-defense nonce store... is opened ONCE here") — the org-key fetch is a natural sibling one-time-per-daemon-start setup step alongside the nonce-store open, in the SAME function, using the SAME fail-soft-but-fail-closed-on-verify philosophy already documented there ("If the nonce store cannot be opened, or the pinned org public key cannot be loaded, the failure is logged and the SSE stream still starts, but ReceiveAndActuate's own fail-closed guards... make every received envelope reject rather than silently skip verification"). This existing doc comment already anticipates this exact wiring — strong signal this is the intended integration point.

### `mergePushConfig` fix

One-line addition to `internal/config/layered.go`'s `mergePushConfig` (after line 1044's `OrgCACertPath` clause):
```go
if src.OrgSigningPublicKeyPath != "" {
    dst.OrgSigningPublicKeyPath = src.OrgSigningPublicKeyPath
}
```
A regression-locking test should follow the FRB-05 precedent CONTEXT.md explicitly names ("same class as the v1.4.0 FRB-05 missing-merge bug") — a test constructing two config layers where only the lower layer sets `OrgSigningPublicKeyPath` and asserting the merged result preserves it (mirrors `TestPushConfigOrgSigningPublicKeyPath` in `config_test.go:373`, which currently tests JSON unmarshaling of the field but NOT the merge function — confirm during planning whether a merge-specific test already exists elsewhere or needs to be added new).

## Common Pitfalls

### Pitfall 1: Writing the E2E test before the S1/S2 fixes land
**What goes wrong:** the E2E test's enrollment step would need to be rewritten once S1's CN-allowlist-or-secret gate is added (the test currently would only need the shared bearer token; post-S1 it needs the additional gate satisfied too).
**Why it happens:** natural temptation to write the "big flashy" E2E test first since it's the headline deliverable.
**How to avoid:** sequence S1+S2 fixes (+ their adversarial unit tests) as an earlier wave/plan than the E2E test plan.
**Warning signs:** E2E test enrollment helper function needs a second edit pass after S1 lands.

### Pitfall 2: Testing "within seconds" with a fixed sleep instead of polling
**What goes wrong:** a fixed `time.Sleep(3 * time.Second)` before asserting machine B's state is either too short (flaky under CI load) or wastes wall-clock time on every green run.
**Why it happens:** simplest thing that works locally.
**How to avoid:** poll with a bounded total timeout and a short interval, matching this codebase's established async-assertion style elsewhere in the `//go:build e2e` suite.
**Warning signs:** CI-only flakiness that doesn't reproduce locally.

### Pitfall 3: Forgetting the `beekeeperhomeoverride` build tag on the E2E-compiled binary
**What goes wrong:** `BEEKEEPER_HOME` env var is silently ignored by a binary built without this tag (per the 2026-06-15 remediation, production builds intentionally ignore it), so the "hermetic" test roots leak into the real machine's actual StateDir.
**Why it happens:** copy-pasting a `go build` invocation without the existing E2E tests' comment explaining why the tag is there.
**How to avoid:** always build with `-tags beekeeperhomeoverride` for any new E2E harness, exactly as both existing precedent files do.
**Warning signs:** test artifacts appearing under the real `~/.beekeeper` / `%APPDATA%\beekeeper` instead of the test's `t.TempDir()`.

### Pitfall 4: Rate-limiter test still using wall-clock after adding the `AllowAt` seam
**What goes wrong:** adding `AllowAt` but leaving `TestHandlePushRateLimit429` calling the full HTTP handler (which still uses production `Allow()`/wall-clock) means the flake is unchanged; the seam only helps if a NEW, lower-level test exercises `AllowAt` directly, or if `TestHandlePushRateLimit429` itself is restructured to inject time.
**Why it happens:** adding the method without wiring a test to actually use it.
**How to avoid:** decide explicitly during planning whether `TestHandlePushRateLimit429` itself gets rewritten to use `AllowAt`-driven determinism, or whether a NEW `TestMachineRateLimiterAllowAtDeterministic`-style unit test is added alongside the existing HTTP-level test (which then stays a looser "at least one 429 eventually" integration check).
**Warning signs:** the flake persists after the "fix" ships.

### Pitfall 5: §15 THREAT-MODEL overstating what "the receiver never trusts the aggregator" means
**What goes wrong:** writing "the receiver trusts nothing from the aggregator" is FALSE and would itself be a THREAT-MODEL accuracy regression (this document's own established honesty convention would flag this) — the receiver DOES trust the aggregator for `source_count` (a signed, verified number) and for the fact that a package/version pair was flagged at all; it only refuses to trust the aggregator's asserted ENFORCEMENT TIER LABEL.
**Why it happens:** oversimplifying a nuanced trust boundary for punchy prose.
**How to avoid:** state precisely: "verified but derived" (source_count, package ID, version, behavior hash — cryptographically authenticated, used as input) vs. "verified but re-derived, never trusted as asserted" (confidence_tier — present in the signed envelope for logging/audit, but the enforcement decision always recomputes it locally from source_count).
**Warning signs:** a reviewer (or future `/gsd-secure-phase`) catching an overclaim in §15 that contradicts the code.

## Code Examples

### The existing grep-gate test to model SDEF-06's new no-auto_purge-endpoint gate on

```go
// Source: cmd/beekeeper/fleet_actuate_test.go:396-408 (existing, verified)
// TestFleetActuateSourceHasNoPurgeReference is a static grep-style gate: the
// fleet-push actuator must NEVER reference the quarantine purge API on any
// code path (T-35-75) — purge stays human/org-policy gated and is never
// fleet-pushable.
func TestFleetActuateSourceHasNoPurgeReference(t *testing.T) {
	data, err := os.ReadFile("fleet_actuate.go")
	if err != nil {
		t.Fatalf("read fleet_actuate.go: %v", err)
	}
	if strings.Contains(string(data), "quarantine.Purge") {
		t.Error("fleet_actuate.go must never reference quarantine.Purge — the fleet-push path must never be able to trigger purge")
	}
}
```
A new SDEF-06 test for "no auto_purge endpoint in the aggregator mux" is a direct structural copy of this: `os.ReadFile("server.go")`, assert no `"auto_purge"` (or `"Purge"`) substring, colocated in `internal/aggregate/*_test.go`.

### The `rate.Limiter.AllowN` seam for deterministic rate-limit testing

```go
// Source: golang.org/x/time@v0.15.0/rate/rate.go:116 (verified in module cache)
// AllowN is shorthand for AllowN(time.Now(), 1). Allow reports whether an
// event may happen now.
func (lim *Limiter) Allow() bool {
	return lim.AllowN(time.Now(), 1)
}

// AllowN reports whether n events may happen at time t. Use this method if
// you intend to drop / skip events that exceed the rate limit. Otherwise use
// Reserve or Wait.
func (lim *Limiter) AllowN(t time.Time, n int) bool {
	return lim.reserveN(t, n, 0).ok
}
```
This is the exact, already-available (no new dependency) mechanism for injecting deterministic time into the rate-limit de-flake work.

### The E2E build-tag + `beekeeperhomeoverride` invocation to copy

```go
// Source: cmd/beekeeper/corpus_moat_e2e_test.go:69-82 (existing, verified)
buildOut, buildErr := exec.CommandContext(buildCtx,
	"go", "build",
	// Honor BEEKEEPER_HOME in the built binary for hermetic E2E isolation;
	// production builds omit this tag (remediation 260615, finding #1).
	"-tags", "beekeeperhomeoverride",
	"-o", binPath,
	"github.com/home-beekeeper/beekeeper/cmd/beekeeper",
).CombinedOutput()
```

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|------------------|---------------|--------|
| Rate limit checked last in `handlePush` (after verify + nonce-insert) | Rate limit checked immediately after CN established | This phase (S2 fix) | Removes the CPU/memory amplification DoS window; also the root cause the audit ties to `TestHandlePushRateLimit429`'s flake |
| Single org-wide shared enrollment bearer token, unconditional CN overwrite on re-enroll | Per-machine secret or CN allowlist + reject-active-CN-reenroll | This phase (S1 fix) | Closes Sybil self-corroboration + identity-takeover primitives |
| `FetchAndPinOrgKey` unwired (dead code with tests only) | Wired into the `catalogs watch` daemon's SSE-subscribe first-connect step | This phase | Makes the fan-out→actuate loop actually fire in production for the first time this milestone |
| THREAT-MODEL newest section §14 (2026-06-15, pre-fleet-push) | New §15 "Fleet Push Containment (v1.6.0)" | This phase | First threat-model coverage of the entire v1.6.0 aggregator/enrollment/mTLS/org-key/SSE/fan-out surface (previously undocumented) |
| No CI job runs any part of the two-machine fleet loop | New `e2e`-style release-gate job exercising real enroll→push→fan-out→receive→scan→arm + aggregator-restart replay-rejection | This phase | First time the v1.6.0 fleet code is exercised end-to-end under CI at all (per the audit's ship-blocker B1: "local `main` is 144 commits ahead of origin... All 'wired as release gate' claims are YAML-only, unexecuted" — this phase closes that gap for the fleet loop specifically) |

**Deprecated/outdated:** none — this is additive hardening + first-time documentation + first-time CI coverage, not a replacement of a previously-shipped mechanism.

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|----------------|
| — | (none) | — | Every claim in this document was verified by direct source read in this session (server.go, push_handler.go, ca.go, store.go, sse_client.go, enroll_flow.go, layered.go, ratelimit.go, fleet_actuate.go, THREAT-MODEL.md full read, corpus_moat_e2e_test.go, server_test.go, ci.yml, go.mod/go.sum, and the pinned x/time module cache source). No package names, version numbers, or library APIs were sourced from training-data recall without independent verification against the actual pinned dependency version in this repository. |

**This table is empty except for this note** — all claims are `[VERIFIED: local source read]`. No user confirmation is needed on factual/technical grounds. The two genuine OPEN DECISIONS in this phase (S1 fix mechanism A vs B; E2E hosting in-process vs subprocess) are explicitly marked "Claude's Discretion" in CONTEXT.md, not assumptions requiring confirmation — this research provides the tradeoff analysis for the planner to decide, per the discretion grant.

## Open Questions (RESOLVED at planning)

> Both resolved by the pattern-mapper + planner: (1) S1 gates on `csr.Subject.CommonName` (36-02); (2) the two-machine E2E job sets an explicit `timeout-minutes: 10` (36-04).

1. **(RESOLVED — gate on `csr.Subject.CommonName`)** Should the S1 CN-allowlist (if chosen) reconcile the `machine_id` body-field-vs-CSR-CommonName precedence?
   - What we know: `handleEnroll` currently lets the request body's `machine_id` field override `csr.Subject.CommonName` for STORE purposes (server.go:398-401), but `SignCSR` always issues the cert with the CSR's own CommonName (ca.go:234). This means the stored `MachineID` key and the cert's actual CN can already diverge today (a latent, pre-existing inconsistency, not introduced by this phase).
   - What's unclear: whether a CN-allowlist check should gate on the CSR's CommonName (the cryptographically-bound identity) or the body's `machine_id` field (attacker-fully-controlled, no binding to the CSR at all) — gating on the body field would be a weaker check than gating on the CSR CommonName.
   - Recommendation: gate the allowlist on `csr.Subject.CommonName` (the value actually baked into the issued certificate), and consider whether to also fix the pre-existing `MachineID` storage inconsistency as a small bonus hardening (not required by SDEF-03..06, but directly adjacent to the S1 fix and cheap to close in the same diff) — planner's call whether this is in-scope for "the cleaner fix" language in D-01.

2. **(RESOLVED — explicit `timeout-minutes: 10` on the new job, 36-04)** Exact CI runner/timeout budget for the new two-machine E2E job.
   - What we know: the existing `e2e` job in `release-gate.needs` runs on `ubuntu-latest` with no explicit job-level timeout override (relies on the workflow/org default). The new job will spawn 3 subprocesses (aggregator + 2 machines) with real TLS handshakes and polling loops.
   - What's unclear: whether the existing default timeout is generous enough, or whether an explicit `timeout-minutes:` should be added to the new job given it's meaningfully heavier than the existing single-binary E2E jobs.
   - Recommendation: planner should size this based on the actual test's expected wall-clock (subprocess spawn × 3 + TLS handshake × several + polling loop for "within seconds" assertions) — likely well under 5 minutes total, but worth an explicit generous `timeout-minutes: 5` (or similar) to fail fast and legibly rather than hitting a workflow-level default timeout with a less clear error.

## Validation Architecture

`workflow.nyquist_validation` is `true` in `.planning/config.json` — this section is required.

### Test Framework

| Property | Value |
|----------|-------|
| Framework | Go stdlib `testing` (no third-party test framework anywhere in this repo — confirmed by the absence of testify/ginkgo/etc. in `go.mod`) |
| Config file | none — `go.mod` module + per-package `_test.go` files; `//go:build e2e` and `//go:build fuzz` tags gate the heavier suites |
| Quick run command | `go test ./internal/aggregate/... ./cmd/beekeeper/... -run <TestName> -count=1 -v` (targeted, per-package, matches this repo's existing plan-execution convention) |
| Full suite command | `go test ./... -count=1` (default suite); `go test -tags e2e ./cmd/beekeeper/... ./internal/check/... -count=1` (E2E suite, release-gate only); `go test -tags fuzz -run <FuzzName> -fuzz <FuzzName> -fuzztime 30s ./internal/aggregate/... ./internal/corpus/... ./internal/gateway/...` (fuzz gates, release-gate only) |

### Phase Requirements → Test Map

| Req ID | Behavior | Test Type | Automated Command | File Exists? |
|--------|----------|-----------|---------------------|-------------|
| SDEF-03 | `auto_purge` rejected at sender (compile-time) | static/grep | new test mirroring `TestFleetActuateSourceHasNoPurgeReference` scanning `internal/aggregate/*.go` for purge references | ❌ Wave 0 — new file, `internal/aggregate/*_test.go` |
| SDEF-03 | `auto_purge` rejected at aggregator ingest | unit | `go test ./internal/aggregate/... -run TestHandlePushRejectsNonWatchAndBlockActionHint` (extend existing SDEF-02 test coverage with an explicit `auto_purge`-shaped payload, or add a sibling test) | ⚠️ existing coverage for SDEF-02 general non-allowlisted hints; confirm an explicit `auto_purge` literal case exists or add one — Wave 0 |
| SDEF-03 | `auto_purge` rejected at receiver | unit | `go test ./cmd/beekeeper/... -run TestReceiveAndActuateRejects` (extend Phase 35's receiver adversarial suite with an explicit `auto_purge` case) | ⚠️ existing SDEF-01 general coverage; confirm explicit `auto_purge` case — Wave 0 |
| SDEF-04 | Two-machine E2E: A confirms → push → B receives/verifies/scans/arms within seconds | e2e | `go test -tags e2e -run TestTwoMachineFleetContainmentE2E ./cmd/beekeeper/...` | ❌ Wave 0 — new file |
| SDEF-04 | Aggregator-restart replay-rejection in the SAME gate | e2e | same test function, additional sub-test/stage | ❌ Wave 0 — same new file |
| SDEF-05 | THREAT-MODEL §15 accuracy | manual/doc-review | none automatable; `/gsd-verify-work` or maintainer read-through is the check | n/a — documentation, no test command |
| SDEF-06 | 5 §8 guards + 3 SC-4 checks hold simultaneously, standing CI gate | unit + static/grep | new tests modeled on `TestFleetActuateSourceHasNoPurgeReference`, `TestEnrollmentKeyPathDistinct`, `TestPushUsesEnrollmentKeyNotCorpusSigningKey` (last two already exist — cite, do not duplicate) | ⚠️ 2 of 5 checks already covered by existing tests (cite); 3 need new tests — Wave 0 |
| (S1 fix) | Sybil enrollment / identity-takeover closed | unit | new adversarial tests in `internal/aggregate/server_test.go` (re-enroll active CN rejected; unauthorized CN rejected under allowlist, or secret-reuse rejected under per-machine-secret) | ❌ Wave 0 — new test cases |
| (S2 fix) | Rate-limit-before-verify ordering | unit | `go test ./internal/aggregate/... -run TestHandlePushRateLimit429` (existing test, re-verify still green + de-flaked post-reorder) | ✅ exists, needs de-flake + reorder-compat re-verification |

### Sampling Rate

- **Per task commit:** targeted `go test ./internal/aggregate/... ./cmd/beekeeper/... ./internal/config/... ./internal/corpus/... -count=1` (the packages touched this phase)
- **Per wave merge:** `go test ./... -count=1` (default suite) + `go vet ./...`
- **Phase gate:** full default suite green + `-tags e2e` suite green (including the new two-machine test) + `-tags fuzz` gates green (existing, unaffected) + coverage floors (`internal/aggregate` ≥80, `internal/corpus` ≥88 per `internal/coveragegate/floor.go`) green before `/gsd-verify-work`

### Wave 0 Gaps

- [ ] New `//go:build e2e` test file (name TBD, e.g. `cmd/beekeeper/fleet_two_machine_e2e_test.go`) — covers SDEF-04 (both the containment proof and the restart-replay-rejection assertion)
- [ ] New grep/static-gate test(s) in `internal/aggregate/*_test.go` — covers SDEF-03 (aggregator-side) and SDEF-06 (no-auto_purge-endpoint, org-key-not-committed spot-checks)
- [ ] Extend or add explicit `auto_purge`-literal adversarial test cases at sender/aggregator/receiver — covers SDEF-03's "each proven by adversarial tests" requirement precisely (the existing SDEF-01/02 tests may already exercise "not watch_and_block" generically without an `auto_purge`-specific literal — confirm during planning and add if missing)
- [ ] New S1 adversarial tests in `internal/aggregate/server_test.go` (or a new `enroll_security_test.go`) — re-enroll-active-CN rejection, and either allowlist-rejection or secret-reuse-rejection depending on which fix option is chosen
- [ ] `machineRateLimiter.AllowAt(machineID string, now time.Time) bool` new method + a new deterministic unit test — covers the D-06 de-flake requirement for `TestHandlePushRateLimit429` genuinely (not just timeout-widening)
- [ ] `mergePushConfig` regression test for `OrgSigningPublicKeyPath` (mirrors the FRB-05 precedent) — covers the prerequisite wiring fix, not itself a phase requirement ID but blocking for SDEF-04

## Security Domain

`security_enforcement` is absent from `.planning/config.json` — treated as enabled per the default. This section is required.

### Applicable ASVS Categories

| ASVS Category | Applies | Standard Control |
|---------------|---------|-------------------|
| V2 Authentication | yes | mTLS client-certificate authentication (S1 fix directly strengthens the enrollment-time authentication step — the bearer-token-plus-CN-allowlist-or-secret design); constant-time bearer-token comparison already in place (`subtle.ConstantTimeCompare`, server.go:350) |
| V3 Session Management | yes (loosely — no HTTP sessions, but analogous) | mTLS certs ARE the "session" (365-day validity, revocation via `Store.IsRevoked`); the S1 "reject re-enroll of active CN" fix is a session/identity-integrity control in this framing |
| V4 Access Control | yes | `requireClientCert` middleware gates every protected route; the S1 CN-allowlist (if chosen) adds a second, finer-grained access-control layer beyond the shared bearer token |
| V5 Input Validation | yes | `parsePushEnvelope`/`ParseReceivedEnvelope` bounded, fuzzed parsers (existing, unaffected this phase); the new grep-gate tests are themselves a form of static input/surface validation (asserting an endpoint literally does not exist) |
| V6 Cryptography | yes | Ed25519 signing/verification throughout (never hand-rolled — stdlib `crypto/ed25519`); `crypto/x509` for CSR/cert handling; no new crypto primitives introduced this phase, only new call-site ordering (S2) and new identity checks (S1) |
| V9 Communications | yes | mTLS (`tls.VersionTLS13` minimum, `InsecureSkipVerify` always false — verified `buildTLSConfig`, server.go:133-151); unaffected this phase but directly load-bearing for every trust boundary §15 documents |
| V13 API and Web Service | yes | The aggregator IS a REST-ish JSON-over-HTTPS API; S1/S2 are both API-layer hardening; the SDEF-06 grep gates are effectively API-surface-inventory controls |

### Known Threat Patterns for This Stack

| Pattern | STRIDE | Standard Mitigation |
|---------|--------|-----------------------|
| Shared-secret Sybil enrollment (S1) | Spoofing | Per-machine secret or CN allowlist (this phase); constant-time token compare (existing) |
| Identity takeover via re-enroll overwrite (S1) | Spoofing / Tampering | Reject enrollment for an already-active (non-revoked) CN (this phase) |
| Resource-exhaustion via post-verify rate limiting (S2) | Denial of Service | Move rate-limit check before the expensive verify/nonce-insert steps (this phase) |
| Replay of a captured signed envelope | Tampering / Spoofing | Durable (receive-side, Phase 35) and in-memory (aggregator ingest, existing — documented residual, not fixed this phase) nonce stores + `issued_at`/`nonce` in the canonical signed bytes (Phase 32, PUSH-01) |
| Forged fan-out envelope via a compromised org key | Spoofing / Tampering / Elevation of Privilege | Single-point-of-trust, documented as a residual in §15 (no M-of-N signing this milestone — HARD-03 deferred); mitigated only by StateDir self-protection on the key file itself |
| Destructive-action smuggling (`auto_purge` over the wire) | Elevation of Privilege | Triple-independent string-equality/compile-time checks at sender/aggregator/receiver (SDEF-03, existing for SDEF-01/02, extended this phase with explicit adversarial tests + a new mux-level grep gate) |
| MITM at first-enrollment (CA substitution) | Spoofing | Mandatory typed SHA-256 SPKI fingerprint confirmation, no skip flag (existing, `corpus.Enroll`) |

## Sources

### Primary (HIGH confidence — all `[VERIFIED: local source read]` this session)
- `internal/aggregate/server.go` (full read) — mux routes, `handleEnroll`, `handleWhoami`, `handleOrgKey`, `Start`, `requireClientCert`
- `internal/aggregate/push_handler.go` (full read) — the documented + actual `handlePush` pipeline order (S2 evidence)
- `internal/aggregate/ca.go` (full read) — `GenerateCA`, `SignCSR`, `FingerprintHex` (S1 evidence)
- `internal/aggregate/store.go` (full read) — `Store.Add` overwrite behavior, `IsRevoked`, `ReloadRevocations` (S1 evidence)
- `internal/aggregate/ratelimit.go` (full read) — `machineRateLimiter`, `rate.NewLimiter` usage (S2/de-flake evidence)
- `internal/aggregate/server_test.go` (partial read, lines 1-130) — `newTestCerts`/`startAggServer` test-harness pattern
- `internal/aggregate/push_handler_test.go` (partial read, lines 560-629) — `TestHandlePushRateLimit429` current implementation
- `internal/aggregate/config.go` (partial read, `Config` struct) — confirms single shared `EnrollmentToken`
- `internal/aggregate/signer.go`, `subscribers.go` (grep-confirmed) — `orgSignerIssuer`, `Broadcast` fire-and-forget doc comment
- `internal/corpus/sse_client.go` (full read) — `SSESubscribe`, `FetchAndPinOrgKey` (wiring-gap evidence)
- `internal/corpus/enroll_flow.go` (partial read, lines 140-300) — `Enroll` full flow, fingerprint-confirmation, no-skip-flag evidence
- `internal/corpus/enrollment.go`/`enrollment_test.go` (grep-confirmed) — `LoadOrCreateEnrollmentKey` distinct-key-path existing test
- `internal/config/layered.go` (partial read, lines 1000-1080) — `mergePushConfig` missing-field bug (verified exact function body)
- `internal/config/config.go`/`config_test.go` (grep-confirmed) — `PushConfig.OrgSigningPublicKeyPath` field + existing JSON-unmarshal test
- `cmd/beekeeper/main.go` (partial read, lines 90-150) — `maybeStartSSESubscribe` doc comment and body (wiring-point evidence + rationale for the recommended integration point)
- `cmd/beekeeper/fleet_actuate.go` (full read) — `ReceiveAndActuate`'s 9-step fail-closed pipeline, `ActuatorDeps`, `TestFleetActuateSourceHasNoPurgeReference` model file
- `cmd/beekeeper/aggregate.go` (grep-confirmed) — CLI subcommand shapes (`init`/`serve`/`revoke`)
- `cmd/beekeeper/corpus_moat_e2e_test.go` (full read) — the E2E pattern to extend, `beekeeperhomeoverride` tag requirement
- `docs/THREAT-MODEL.md` (full read, both halves, 1465 lines total) — current document structure, §1/§8/§9/§10/§11/§14 content, honesty-convention precedent
- `.github/workflows/ci.yml` (partial read, lines 150-300) — `fuzz-push`/`fuzz-receive-push`/`fuzz-gateway`/`e2e`/`release-gate` job definitions
- `golang.org/x/time@v0.15.0/rate/rate.go` (module-cache source read) — confirmed `AllowN(t time.Time, n int) bool` exported method, no injectable `Clock` field
- `.planning/CONTEXT.md`, `.planning/REQUIREMENTS.md`, `.planning/STATE.md`, `.planning/ROADMAP.md`, `./CLAUDE.md`, `.planning/config.json` — phase scope, locked decisions, project constraints, workflow flags
- Memory `pre-phase36-audit-2026-07-07` (read via file path) — the source audit this phase's CONTEXT.md is built from; independently re-verified every specific line-number claim in this session

### Secondary (MEDIUM confidence)
- None — no web/docs sources were consulted for this phase; it required zero external library research.

### Tertiary (LOW confidence)
- None.

## Metadata

**Confidence breakdown:**
- Standard stack: HIGH — no new dependencies; existing pinned versions confirmed directly against `go.mod`/`go.sum` and the module cache source
- Architecture (S1/S2 fixes, wiring gaps, E2E harness): HIGH — every claim traced to an exact file:line read in this session, not recalled from training data
- THREAT-MODEL rewrite content: HIGH for factual claims (route list, current section structure, staleness of §11) — the actual PROSE of the new §15 is a writing task for the plan/execution phase, not something this research can pre-verify beyond providing accurate raw material
- Pitfalls: HIGH — each pitfall is grounded in a specific, cited code fact (build tag requirement, fire-and-forget broadcast doc comment, etc.), not generic advice

**Research date:** 2026-07-07
**Valid until:** This phase's own completion — the research is tightly coupled to the exact current-commit state of a fast-moving milestone (144 commits of new fleet code per the audit memory); if planning is deferred more than a few days, re-verify the "current state" claims (especially exact line numbers) against HEAD before trusting them verbatim.
