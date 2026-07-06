# Phase 33: Push Client + Aggregator Ingestion + Corroboration + action_hint Fuzz Gate - Context

**Gathered:** 2026-07-06
**Status:** Ready for planning
**Source:** Research-first (33-RESEARCH.md) → maintainer locked the 8 open decisions (O-1..O-8) via plan review Q&A.

<domain>
## Phase Boundary

A machine pushes a signed confirmed-malicious envelope to the aggregator; the aggregator verifies enrollment (client cert), validates a complete signing block, verifies the envelope signature, accumulates fleet corroboration (`source_count`), rate-limits per machine, and enforces `action_hint` string equality — backed by an inbound-parser fuzz release gate. Requirements: PUSH-02, PUSH-03, AGG-03, AGG-04, AGG-07, SDEF-02.

Builds directly on Phase 32 (org PKI, mTLS enrollment, corpus signing with nonce+issued_at, `VerifyEnvelopeSignature`, `internal/aggregate` server).

**Explicitly OUT of scope (do NOT pull in):** durable state/snapshot persistence (Phase 34); receive-side actuator, durable replay-verify, `source_count` re-derivation, durable bbolt nonce store (Phase 35); full two-machine E2E containment proof (Phase 36). The fleet corroboration store is **in-memory only** this phase.
</domain>

<decisions>
## Implementation Decisions (locked)

### Push client (PUSH-02, PUSH-03)
- `PushNewlyConfirmed` hooks into `cmd/beekeeper/catalogs_daemon.go` `runCatalogsSync`, right after `RunAdjudicationBatch` writes a superseding malicious record — off-hot-path, mirroring `ReadMaliciousRecords` discipline. (It has zero existing callers today.)
- The push envelope is signed with the **per-machine enrollment key** — NOT `corpus-signing.key` (three-key model bars corpus-signing from the push path; the enrollment key's public half IS the issued cert's public key). Populate all four signing-block fields (issuer, signature, issued_at, nonce) reusing the Phase 32 signer.
- **FAIL-OPEN contract:** push is best-effort telemetry. Empty `AggregatorURL` → `PushNewlyConfirmed` is a no-op (zero HTTP calls, zero errors). Any HTTP/timeout/transport error is swallowed and MUST NOT affect `beekeeper check` exit codes. (This is the deliberate exception to Beekeeper's usual fail-closed default.)
- mTLS HTTP client presents the machine's enrollment cert.

### Aggregator ingestion (AGG-03)
- New authenticated route on the Phase-32 mTLS server (behind `requireClientCert`). Order: client-cert enrollment check → **`signingBlockComplete()` completeness gate** → `VerifyEnvelopeSignature` → freshness check → accept.
- **Security correction from research (must implement):** `SigningBlock.Issuer` is NOT part of `canonicalSigningInput`'s signed bytes, so a crafted envelope with an empty/partial signing block can pass crypto verification. An explicit `signingBlockComplete()` check (all four fields non-empty) MUST run before `VerifyEnvelopeSignature`. Any failure → reject with **zero state change** (this is what SC-1 tests).
- **O-3 (locked):** verify the signature with the public key **derived from the TLS client cert** (`r.TLS.VerifiedChains[0][0].PublicKey`), not the stored `PublicKeyHex`. `PublicKeyHex` remains an operator display/audit field only.

### action_hint enforcement + fuzz gate (AGG-07, SDEF-02)
- Reject any push whose `action_hint` is not exactly `"watch_and_block"`, mutating **zero** state.
- Add a `Fuzz...` target on the inbound push parser mirroring `internal/gateway/parser_fuzz_test.go`, wired into `ci.yml` as a release gate (fuzz failures block release, per CLAUDE.md).

### Fleet corroboration (AGG-04)
- **O-1 (locked — STRICTER):** the corroboration key is `PackageOrExtensionID + "@" + Version + ":" + BehaviorSignatureHash`. Corroboration requires agreement on the ATTACK BEHAVIOR, not just package+version — two machines flagging the same package for unrelated reasons must NOT corroborate. This diverges from SC-4's literal "same package indicator" wording; update the `indicatorKey` function and the fuzz/unit fixtures accordingly. (Decide fallback if `BehaviorSignatureHash` is empty — treat as its own bucket / reject; planner to specify.)
- Accumulate `source_count` via the PURE `policy.CorroborateOutcome`, keying `CatalogMatch.CatalogSource` by machine `CommonName` (zero-change reuse — the field's contract is just "distinct source identifier"). `internal/policy` stays pure.
- Fleet-record store is an in-memory mutex-guarded / `sync.Map` structure keyed by `machineID` (dedups same-machine repeat pushes so a replay from one machine can't inflate `source_count`). No persistence (Phase 34).

### Per-machine rate limiting (AGG-04)
- **O-2 (locked):** `golang.org/x/time/rate` token bucket, **1 request/sec sustained, burst 5**, per enrolled machine. Exceed → HTTP 429, scoped to that machine only (others unaffected). This is the one new dependency this phase (`golang.org/x/time/rate@v0.15.0`, confirmed on proxy; not yet in go.mod). Limiter map keyed by machine ID with eviction; planner to specify eviction policy.

### Nonce-replay defense (O-4, locked)
- **In-memory seen-nonce set** this phase: bounded/pruned by the freshness window, cleared on aggregator restart. Defense-in-depth against replay-driven rate-limit exhaustion within a single uptime period. The DURABLE (bbolt, survives restart) nonce store remains Phase 35 and will supersede this. Do NOT add bbolt here.

### Envelope freshness (O-5, locked)
- The aggregator ingestion handler bounds `IssuedAt` age via a **hardcoded package-local constant in `internal/aggregate`** (mirroring `machineValidityDays`) — NOT a new config field. (No per-org configurability requirement has been stated; revisit if an org asks.)

### Deliberately NOT in this phase (O-6, O-7, locked)
- **O-6:** no manual `beekeeper push` / push-test CLI — the push is purely automatic via `runCatalogsSync`.
- **O-7:** no `GET /api/v1/status` endpoint — not required by any SC; out of scope.

### Local push-tracking sidecar (O-8, locked)
- `<StateDir>/corpus/pushed-clusters.json` — a flat JSON array of `ClusterID` strings (mirrors `enrolled-machines.json`'s simple-array style). Needed because the corpus schema is frozen at 1.1 (cannot add a `pushed_at` field without a version bump). Prune entries once the corresponding corpus record ages past the audit log's rotation window.

### Carried forward (do not re-litigate)
- `internal/policy` / `internal/pkgparse` / `internal/posture` stay I/O-free; `internal/corpus` is the impure package.
- Fail-closed is the product default EXCEPT the push client, which is fail-open telemetry (see above).
- Corpus schema is FROZEN at 1.1 — no new envelope/record fields this phase (drove the O-8 sidecar decision).
- Only sanctioned new dep this phase: `golang.org/x/time/rate`. `go.etcd.io/bbolt` is Phase 35 — must NOT appear in go.mod yet.
</decisions>
