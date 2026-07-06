---
phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-f
reviewed: 2026-07-06T00:00:00Z
depth: standard
files_reviewed: 19
files_reviewed_list:
  - .github/workflows/ci.yml
  - cmd/beekeeper/catalogs_daemon.go
  - go.mod
  - internal/aggregate/fleet.go
  - internal/aggregate/fleet_test.go
  - internal/aggregate/ingest_guards.go
  - internal/aggregate/ingest_guards_test.go
  - internal/aggregate/push_handler.go
  - internal/aggregate/push_handler_test.go
  - internal/aggregate/push_parser.go
  - internal/aggregate/push_parser_fuzz_test.go
  - internal/aggregate/push_parser_test.go
  - internal/aggregate/ratelimit.go
  - internal/aggregate/ratelimit_test.go
  - internal/aggregate/server.go
  - internal/corpus/push_client.go
  - internal/corpus/push_client_test.go
  - internal/corpus/pushed_clusters.go
  - internal/corpus/pushed_clusters_test.go
findings:
  critical: 0
  warning: 3
  info: 2
  total: 5
status: issues_found
---

# Phase 33: Code Review Report

**Reviewed:** 2026-07-06
**Depth:** standard
**Files Reviewed:** 19
**Status:** issues_found

## Summary

Reviewed the Phase 33 push client, aggregator ingestion pipeline, fleet
corroboration store, per-machine rate limiter, nonce-replay defense, and the
bounded push-envelope parser (fuzz release gate) against the O-1..O-8 locked
decisions and the project's fail-closed/fail-open invariants.

**Verified correct (no finding):**
- **Fail-open / fail-closed asymmetry is right.** `corpus.PushNewlyConfirmed`
  returns `nil` on every error path (sign, post, transport) — best-effort
  telemetry (PUSH-02). The aggregator ingestion handler rejects on every guard
  and only mutates the fleet store on the full-success path (fail-closed,
  AGG-04). This asymmetry is intentional and implemented correctly.
- **`internal/policy` stays pure.** `FleetStore.Record` derives corroboration
  exclusively through `policy.CorroborateOutcome`; no I/O or mutation leaks into
  `internal/policy`. `CatalogSource=machineID` is a zero-change reuse of the
  distinct-source contract.
- **O-1 behavior-hash key is enforced** (`indicatorKey`), empty-hash is rejected
  before the store is touched (`push_handler.go:68`), and same-machine dedup
  (bucket keyed by machineID) prevents single-machine `source_count` inflation.
- **`signingBlockComplete` runs before `VerifyEnvelopeSignature`** (SC-1), closing
  the Issuer-not-in-signed-bytes gap. Machine identity is derived only from the
  mTLS cert CN, never a body field (O-3). Signature is verified with the
  cert-derived public key, not stored `PublicKeyHex`.
- **Parser is bounded and never-panics** (1MB `LimitReader`, string/slice caps),
  and `FuzzParsePushEnvelope` is wired into `ci.yml` (`fuzz-push`) as a blocking
  release gate (`needs:` on line 297).
- **Dependency invariant holds:** `golang.org/x/time v0.15.0` is present; no
  `go.etcd.io/bbolt` in `go.mod` (Phase 35, correctly absent).
- **Replay defense ordering is deliberate and sound:** nonce `SeenThenAdd` runs
  before the rate-limit check specifically to prevent replay-driven rate-limit
  exhaustion (a replayed valid envelope is caught at 409 before it can burn a
  rate token). Nonce pruning uses receive-time, which is >= `IssuedAt`, so a
  nonce is never pruned while its envelope is still fresh — no replay window.

## Warnings

### WR-01: Idempotence sidecar marks clusters pushed even when the push failed or the envelope was nil — "exactly-once" degrades to silent at-most-once

**File:** `cmd/beekeeper/catalogs_daemon.go:409-414`
**Issue:** In `pushNewlyConfirmedMalicious`, `MarkClusterPushed` is called
unconditionally after `PushNewlyConfirmed`, regardless of whether the push
actually reached the aggregator. Because `PushNewlyConfirmed` is fail-open and
returns `nil` on transport/timeout/non-200 errors (`push_client.go:233-236`),
the caller has no signal that the push failed — yet it still records the
ClusterID as pushed. Two concrete consequences:

1. **Transient aggregator outage permanently drops the contribution.** If the
   aggregator is down during the hourly sync, the record is marked pushed and is
   never retried on a later sync, so that machine's vote never reaches fleet
   corroboration. The whole point of v1.6.0 is accumulating `source_count`
   across machines; a one-hour outage silently erases a machine from the
   corroboration set for that cluster.
2. **Nil-envelope records are marked pushed too.** The loop does not check
   `rec.PushEnvelope != nil` before marking (unlike the overlay loop above it at
   line 212). A malicious record whose envelope is not yet built is a no-op in
   `PushNewlyConfirmed` (`push_client.go:214`) but is still marked pushed here,
   so if its envelope materializes on a later sync it will never be transmitted.

This weakens the O-8 "exactly-once across repeated syncs" guarantee to
"at-most-once, silently zero on any failure."

**Fix:** Only mark a cluster pushed when the push actually succeeded, and skip
nil-envelope records so a later sync can retry them:
```go
if rec.PushEnvelope == nil {
    continue // envelope not built yet — do not mark; retry on a later sync
}
if pushErr := corpus.PushNewlyConfirmed(cmd.Context(), pushCfg, rec); pushErr != nil {
    fmt.Fprintf(errOut, "beekeeper: corpus push: %v\n", pushErr)
    continue // do NOT mark pushed on failure — retry next sync
}
if markErr := corpus.MarkClusterPushed(sidecarPath, clusterID); markErr != nil { ... }
```
This requires `PushNewlyConfirmed` to distinguish "genuinely delivered" from
"skipped/failed" — expose a `(bool, error)` or a delivered-count without
breaking the fail-open exit-code contract (the error must still never propagate
into `runCatalogsSync`'s return value). Server-side dedup by machineID
(`fleet.go:80`) already makes an occasional duplicate push harmless, so favoring
re-push over silent drop is safe.

### WR-02: `canonicalSigningInput` signs the raw `Scope` string while the wire uses `MarshalJSON`-normalized `Scope` — a zero-value Scope makes signature verification fail across the wire

**File:** `internal/corpus/scope.go:37-42` interacting with the push path (`internal/corpus/push_client.go:144-176`, verified against `internal/aggregate/push_handler.go:96-100`)
**Issue:** `CorpusScope` defines a custom `MarshalJSON` that rewrites the zero
value `""` to `"org_only"`, but has **no** matching `UnmarshalJSON`, and
`canonicalSigningInput` (signer.go) signs `string(env.Scope)` — the raw,
un-normalized value. This produces an asymmetry across the JSON wire boundary:

- Client with `env.Scope == ""` (zero value) signs over `"scope":""`.
- `json.Marshal(env)` in `postPushEnvelope` emits `"scope":"org_only"` (MarshalJSON).
- Aggregator `parsePushEnvelope` unmarshals `"org_only"` into `env.Scope`.
- `VerifyEnvelopeSignature` reconstructs `canonicalSigningInput` with
  `string(env.Scope) == "org_only"` — different bytes than were signed →
  **`ed25519.Verify` fails → 401.**

This is not currently a live failure because records flow through disk
(`ReadMaliciousRecords`), where the persisted `push_envelope.scope` was already
normalized to `"org_only"` by `MarshalJSON` and reads back non-empty, so both
sides agree. But the `CorpusScope` type is deliberately designed (SCOPE-01) to
treat the zero value as a valid, serializable state. Any future in-memory push
path that does not round-trip through disk — e.g. the deferred O-6 manual
`beekeeper push` CLI, or a test constructing an envelope directly — will silently
fail verification on a legitimately-signed envelope. This is a signature-
verification landmine hiding in a "valid" state.

**Fix:** Make the signed representation match the serialized representation.
Either normalize before signing/verifying, or add a `UnmarshalJSON`/normalizer so
the in-memory value is canonical on both sides:
```go
// in canonicalSigningInput, before building the struct:
scope := env.Scope
if scope == "" {
    scope = ScopeOrgOnly // sign what the wire will actually carry
}
...
Scope: string(scope),
```
Apply the identical normalization in both `SignEnvelope`/`canonicalSigningInput`
and `VerifyEnvelopeSignature` (they already share the function, so a single edit
there fixes both). Add a regression test that constructs an envelope with a
zero-value `Scope`, marshals -> unmarshals -> verifies.

### WR-03: Nonce is recorded before the rate-limit decision — a 429-rejected envelope mutates the seen-nonce set (state change on a rejected request)

**File:** `internal/aggregate/push_handler.go:114-123`
**Issue:** `seenNonces.SeenThenAdd` (which *adds* the nonce) runs at step 8,
before `rateLimiter.Allow(cn)` at step 9. When a request is rejected with 429,
its nonce has already been permanently inserted into the seen set even though the
server never accepted the push. Two effects:

1. The 429 reject path is not truly zero-state-change — it leaves a nonce entry
   behind, which is inconsistent with the "reject -> zero state" discipline the
   phase enforces elsewhere (SC-1, SDEF-02).
2. If a client ever re-sends the *same* signed envelope after its rate budget
   refills (the natural retry), it now hits 409 replay and can never deliver that
   specific envelope — the nonce was burned by an attempt the server rejected.

Practical impact today is limited because the fail-open client never retries a
429'd envelope (WR-01 marks it pushed and moves on), and the nonce-before-
ratelimit ordering is the deliberate replay-exhaustion defense. But the state
mutation on a rejected request is a real ordering smell worth correcting.

**Fix:** Only commit the nonce on the path that will actually accept the request.
Move the rate-limit check ahead of the nonce commit, or split `SeenThenAdd` into
a peek + a commit-on-accept. If nonce-before-ratelimit must stay for the
replay-exhaustion property, document explicitly that a 429 consumes a nonce and
that clients must mint a fresh envelope (new nonce) on retry rather than resend.

## Info

### IN-01: Push parser bounds count and top-level string fields but not IOC element/pattern lengths

**File:** `internal/aggregate/push_parser.go:65-76`
**Issue:** The parser caps `IOCs.Domains` length (50) and the
`PackageOrExtensionID`/`Version`/`BehaviorSignatureHash` string lengths (4096),
but does not bound the length of individual `Domains[i]` strings, nor
`DNSTunnelPattern`/`DeadDropPattern`. The 1MB body cap makes this non-exploitable
(no panic, no unbounded read — the fuzz contract holds), so this is defense-in-
depth only, not a correctness bug.
**Fix:** If tightening is desired, cap each `Domains[i]` and the two pattern
fields at `maxPushStringLen` in the same bounds block, so a single 900KB domain
string is rejected with a precise error rather than accepted within the body cap.

### IN-02: Sequential per-record push with a 10s timeout each can extend a background sync under a hung aggregator

**File:** `cmd/beekeeper/catalogs_daemon.go:397-415` with `internal/corpus/push_client.go:21`
**Issue:** `pushNewlyConfirmedMalicious` pushes each newly-confirmed record
sequentially, each bounded by `pushHTTPTimeout` (10s). Under a hung (accepting
but non-responding) aggregator, N un-pushed records can add up to N*10s to the
hourly `runCatalogsSync`. This is off the hot path (`beekeeper check` is never
affected) so it is not a correctness or fail-closed violation, and performance is
out of v1 review scope — noted only for awareness.
**Fix:** If this ever matters operationally, bound the whole push pass with a
single parent context/deadline derived from the sync budget, or cap the number of
records pushed per sync.

---

_Reviewed: 2026-07-06_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
