# Technology Stack: v1.6.0 "Corpus Flywheel / Team-Enterprise First Responder"

**Project:** Beekeeper
**Milestone:** v1.6.0 — Corpus Flywheel / Team-Enterprise First Responder
**Researched:** 2026-06-30
**Overall confidence:** MEDIUM — versions verified against pkg.go.dev (LOW-confidence provider); architecture decisions are HIGH-confidence (first-party codebase analysis + established Go patterns)

---

## Scope of This Document

This document covers ONLY the stack additions and integration decisions needed for the v1.6.0 push/aggregator/signing layer. The existing harness stack (Go 1.25, Bubble Tea v2, cilium/ebpf, fsnotify, cosign CI tooling, etc.) is locked and NOT re-researched here.

The four questions this research answers:

1. **Aggregator server** — stdlib `net/http` vs framework vs broker for the org self-hosted endpoint
2. **Push transport** — SSE vs long-poll vs pub/sub broker (NATS/MQTT/Redis) given single-binary + no-CGO + self-host + minimal-deps
3. **Signing layer** — how to populate the frozen `SigningBlock`, per-push verification, replay protection; reuse vs extend
4. **Aggregator binary placement** — new `beekeeper aggregate` subgroup in the same binary vs separate module

---

## Decision Summary (TL;DR)

| Question | Decision |
|----------|----------|
| Aggregator server | `net/http` stdlib mux — zero deps, same pattern as the existing `beekeeper gateway` daemon |
| Push transport | SSE over `net/http` — HTTP-native, proxy-transparent, auto-reconnect via `Last-Event-ID`, trivially handles 5–100 org machines; NATS/MQTT ruled out |
| Push signing | `crypto/ed25519` stdlib (already in `internal/corpus/signer.go`) — extend with `VerifyEnvelope`; aggregator has its own key pair separate from per-machine keys |
| Replay protection | In-memory nonce cache + `issued_at` bounds check; restart-window caveat documented |
| Rate limiting | `golang.org/x/time/rate v0.15.0` — the ONE new go.mod entry; token bucket, no CGO |
| Aggregator storage | JSON enrollment file + NDJSON corpus store (mirrors existing patterns) — zero new deps for first slice |
| Binary placement | Same binary: `beekeeper aggregate serve` subcommand group — reuses all existing config/audit/IPC/Cobra infra |
| Receive-side client | `net/http` SSE client + `internal/catalog/sync.go` ETag pattern for offline pull-sync |

**Net go.mod change:** ONE new direct dependency — `golang.org/x/time v0.15.0`.

---

## What Is REUSED (No go.mod Changes)

Every item below requires NO new dependency. Extend or call directly.

### `internal/corpus/signer.go` — extend, do not rewrite

`LoadOrCreateSigningKey(keyPath string)` and `SignEnvelope(env PushEnvelope, keyPath string)` are already implemented and production-ready. The aggregator reuses `LoadOrCreateSigningKey` to generate its own key pair at `<StateDir>/aggregate/aggregator-signing.key` (separate from the per-machine corpus signing key at `<StateDir>/corpus-signing.key`).

Add one new function alongside the existing ones:

```go
// VerifyEnvelope verifies that env.Signing was produced by the Ed25519 key
// matching pubKey. Uses canonicalSigningInput (already in signer.go) to
// reconstruct the signed bytes. Returns false on any error (fail-closed).
func VerifyEnvelope(env PushEnvelope, pubKey ed25519.PublicKey) bool
```

This is the receive-side counterpart to `SignEnvelope`. The pattern mirrors `internal/catalog/verify.go`'s `VerifySignatureWithKey` exactly (same `ed25519.Verify` call, same canonical-bytes approach).

### `internal/catalog/verify.go` — pattern reuse

`VerifySignatureWithKey(e Entry, pubKey ed25519.PublicKey) bool` establishes the pattern: canonical JSON → `ed25519.Verify`. `VerifyEnvelope` is the same pattern applied to `PushEnvelope` using the already-implemented `canonicalSigningInput` from `signer.go`. No changes to `verify.go` itself.

### `internal/catalog/sync.go` — pull-fallback pattern

`SyncConditional` with `If-None-Match` / 304 short-circuit is the exact pattern for the offline pull-sync fallback endpoint (`GET /v1/corpus`). The aggregator exposes this endpoint; the receive-side client calls it with the same conditional-GET logic. The `SyncResult.ETag` / `NotModified` semantics map 1:1. No changes to `sync.go`.

### `internal/audit/http_sink.go` — submit-client pattern

`HTTPSink.Write` (POST a single NDJSON record, fire-and-forget, 5-second timeout) is the pattern for the machine-side corpus record submission to the aggregator. The push submit client in `internal/push/submit.go` follows this pattern with the addition of the Ed25519 auth header. No changes to `http_sink.go`.

### `internal/audit/sink.go` — `Sink` interface

The aggregator writes its own audit trail through the existing `Sink` interface and `MultiSink` fan-out. No changes.

### `crypto/ed25519`, `crypto/rand`, `encoding/json`, `net/http`, `sync` (all stdlib)

All used without any new dependency. `http.NewResponseController(w).Flush()` (Go 1.20+, stable in Go 1.25) handles SSE flushing without `http.Flusher` type assertion.

### `github.com/spf13/cobra` (already in go.mod v1.10.2)

`beekeeper aggregate serve|enroll|join|status` subcommand group added to the existing Cobra root. No version change needed.

---

## What Is Genuinely NEW

### New External Dependency

| Library | Version | Purpose | Why |
|---------|---------|---------|-----|
| `golang.org/x/time` | `v0.15.0` | Rate limiting aggregator `/v1/push` endpoint per enrolled machine | Token-bucket `rate.NewLimiter(r, b)` — thread-safe, no CGO, BSD-3-Clause, already-used x/ family pattern; prevents a compromised machine from flooding the aggregator or faking corroboration counts via rapid-fire identical pushes |

**go.mod addition:**

```
require (
    ...
    golang.org/x/time v0.15.0
    ...
)
```

`golang.org/x/time` is in the same `golang.org/x/` family as `golang.org/x/sys`, `golang.org/x/sync`, `golang.org/x/net`, and `golang.org/x/term` — all already present as direct or indirect deps. Adding it is consistent with the established dep discipline. [LOW confidence on version — verified against pkg.go.dev 2026-06-30]

### New Internal Packages

Two new packages, both CGO-free, no new external deps beyond `golang.org/x/time`.

#### `internal/aggregator/` — the org aggregator server

```
internal/aggregator/
    server.go       # net/http mux; /v1/push, /v1/events (SSE), /v1/corpus endpoints
    enrollment.go   # enrolled-machines.json loader; machine Ed25519 public key registry
    auth.go         # per-request machine authentication (Ed25519 signed timestamp+body-hash)
    nonce.go        # in-memory nonce cache; TTL-based eviction; restart-window caveat
    fanout.go       # SSE subscriber registry (sync.Map of chan []byte); fan-out broadcast
    ratelimit.go    # per-machine token-bucket limiter using golang.org/x/time/rate
```

#### `internal/push/` — receive-side push client + actuator

```
internal/push/
    client.go       # SSE receive client; connects to aggregator; auto-reconnect via Last-Event-ID
    verify.go       # calls corpus.VerifyEnvelope; rejects unverified or replayed pushes
    actuator.go     # watch_and_block dispatch: Sentry watch arm, catalog overlay update, First Responder arm
    submit.go       # machine-side submission to aggregator /v1/push (HTTPS POST + Ed25519 auth header)
    pull.go         # offline pull-sync fallback; mirrors catalog.SyncConditional pattern with ETag
```

---

## Detailed Design Decisions

### 1. Aggregator Server: stdlib `net/http` mux

The aggregator is a simple three-endpoint HTTP server:
- `POST /v1/push` — receives a signed `PushEnvelope` from an enrolled machine
- `GET /v1/events` — SSE fan-out of aggregator-signed envelopes to subscribed machines
- `GET /v1/corpus` — pull-sync fallback; returns NDJSON of the org corpus with ETag

`http.NewServeMux()` (Go 1.25) handles the routing. The aggregator listens on a configurable address (default `127.0.0.1:4100`) and is intended to sit behind a TLS-terminating reverse proxy (nginx, Caddy) in org deployments. The aggregator does not handle TLS itself — the same pattern as `beekeeper gateway` (MCP proxy listens on localhost, TLS is the operator's concern).

No framework (Gin, Chi, Echo) is warranted. The route surface is three endpoints. Any framework would add a new go.mod entry larger than the problem it solves.

### 2. Push Transport: SSE over stdlib `net/http`

**Why SSE, not NATS/MQTT/Redis/long-poll/WebSocket:**

| Transport | New Deps | CGO Risk | Self-Host Burden | Binary Impact | Verdict |
|-----------|----------|----------|-----------------|---------------|---------|
| SSE (stdlib) | 0 | None | None | ~0 | **USE** |
| Long-poll (stdlib) | 0 | None | None | ~0 | Fallback only — less efficient, same deps |
| NATS embedded | ~20MB+ lib | None | None (embedded) | Unacceptable | REJECT — bloat violates minimal-deps |
| NATS server (external) | Client only | None | Requires separate NATS binary | Small | REJECT — violates single-binary/self-host (org must run TWO binaries) |
| MQTT | MQTT client | None | Requires broker (Mosquitto/EMQX) | Small | REJECT — same broker problem as NATS |
| Redis pub/sub | go-redis | None | Requires Redis | Small | REJECT — external service, org complexity |
| WebSocket | nhooyr.io or gorilla | None | None | Medium | REJECT — SSE achieves identical push semantics with zero deps; WebSocket adds handshake/frame complexity |

SSE is HTTP/1.1 text over a persistent connection. The handler pattern is:
1. Set `Content-Type: text/event-stream`, `Cache-Control: no-cache`, `Connection: keep-alive`
2. Register the client's channel in `fanout.go`'s subscriber registry
3. Select on `r.Context().Done()` (client disconnect) and the fan-out channel
4. Write `data: <json>\n\n` and call `http.NewResponseController(w).Flush()`

Clients reconnect automatically using `Last-Event-ID` (the nonce of the last received envelope) — the aggregator replays any envelopes the client missed since that nonce from the corpus NDJSON store.

**When to graduate to NATS:** If the org fleet exceeds ~500 machines or needs JetStream message persistence (guaranteed delivery, replay, retention policies beyond what the corpus NDJSON provides), embed `github.com/nats-io/nats-server/v2/server` as a library. At that scale the binary size cost is justified. The `internal/aggregator/fanout.go` channel registry is designed to be swappable — the aggregator API contracts (`/v1/push`, `/v1/events`, `/v1/corpus`) remain identical regardless of the underlying fan-out mechanism.

### 3. Signing Layer: Aggregator Key + `VerifyEnvelope`

**Two separate Ed25519 key pairs:**

| Key | Path | Owner | Purpose |
|-----|------|-------|---------|
| Per-machine corpus signing key | `<StateDir>/corpus-signing.key` | Machine | Signs corpus records when submitted to the aggregator; already generated by `LoadOrCreateSigningKey` in v1.4.0 |
| Aggregator signing key | `<StateDir>/aggregate/aggregator-signing.key` | Aggregator | Signs outgoing push envelopes so machines can verify they came from the org aggregator, not a compromised relay |

The aggregator key is generated via the same `LoadOrCreateSigningKey` function at first start of `beekeeper aggregate serve`. The org admin distributes the aggregator's public key to enrolled machines as a hex string in config or via `beekeeper aggregate join --aggregator-key <hex>`.

**Submit flow (machine → aggregator):**

The machine calls `corpus.SignEnvelope(env, machineKeyPath)` to populate `env.Signing` with `issuer="machine:<machine-pubkey-hex>"`, then POSTs to `/v1/push` with:
```
X-Beekeeper-Machine: <machine-pubkey-hex>
X-Beekeeper-Nonce: <same nonce as env.Signing.Nonce>
X-Beekeeper-Issued-At: <same RFC3339 as env.Signing.IssuedAt>
```

The aggregator:
1. Looks up `X-Beekeeper-Machine` in the enrollment registry
2. Calls `corpus.VerifyEnvelope(env, machinePubKey)` — rejects if false
3. Checks nonce not seen before (nonce cache) — rejects replay
4. Checks `|now - IssuedAt| < 5 minutes` — rejects stale
5. Deduplicates by `(PackageOrExtensionID, Version, BehaviorSignatureHash)` — skips if already in corpus
6. Re-signs with aggregator key: `signedEnv = SignEnvelope(env, aggregatorKeyPath)` then sets `signedEnv.Signing.Issuer = "agg:<agg-pubkey-hex>"`
7. Writes to corpus NDJSON + fans out to SSE subscribers

**Fan-out flow (aggregator → machines):**

SSE event body is the re-signed `PushEnvelope` JSON. Receiving machine calls `corpus.VerifyEnvelope(env, aggregatorPubKey)` — rejects if false — then dispatches to `actuator.go`.

**Nonce cache design:**

```go
// internal/aggregator/nonce.go
type NonceCache struct {
    mu      sync.Mutex
    entries map[string]time.Time // nonce hex → expiry time
}

// Seen returns true if nonce was already processed (replay detected).
// If not seen, records it with expiry = now + 10 minutes.
// Evicts expired entries on every call (amortized O(n) cleanup).
func (c *NonceCache) Seen(nonce string, issuedAt time.Time) bool
```

The 10-minute expiry (5-minute validity window + 5-minute grace) is conservative. Restart caveat: if the aggregator restarts, the in-memory cache is empty and a replay within the window is possible. This is documented as an accepted risk for v1.6.0 first slice; durable nonce storage (bbolt) is the v1.7+ hardening path.

### 4. Machine Enrollment: JSON File, No New Deps

Enrollment is managed via a single JSON file at `<StateDir>/aggregate/enrolled-machines.json`:

```json
{
  "schema_version": "1.0",
  "machines": [
    {
      "pubkey_hex": "aabbcc...",
      "label": "alice-laptop",
      "enrolled_at": "2026-06-30T12:00:00Z",
      "rate_limit_rps": 10
    }
  ]
}
```

The org admin edits this file (or uses `beekeeper aggregate enroll <pubkey-hex> --label <name>`). The aggregator loads it at startup and watches it with `fsnotify` (already in go.mod) for hot-reload without daemon restart.

Machine enrollment flow:
1. Machine: `beekeeper aggregate enroll-machine` → calls `LoadOrCreateSigningKey` (idempotent), prints `pubkey_hex` to stdout
2. Org admin: runs `beekeeper aggregate enroll <pubkey-hex> --label <name>` on the aggregator host → appends to `enrolled-machines.json`
3. Machine: `beekeeper aggregate join --url https://agg.corp --aggregator-key <agg-pubkey-hex>` → starts SSE subscription

### 5. Aggregator Storage: JSON + NDJSON, No New Deps for First Slice

| Data | Storage | Rationale |
|------|---------|-----------|
| Enrolled machines | `enrolled-machines.json` | Admin-edited; fsnotify hot-reload; small (<100 entries in typical org) |
| Received envelopes (deduplicated org corpus) | `<StateDir>/aggregate/corpus.ndjson` (append-only, 0600) | Mirrors existing corpus store pattern; dedup set loaded into memory on startup |
| Nonce cache | In-memory `NonceCache` | Small (10-minute TTL); restart opens brief replay window (documented) |
| SSE subscriber connections | In-memory `sync.Map[string, chan []byte]` | Ephemeral; SSE clients reconnect automatically |

**Why NOT bbolt for v1.6.0:** bbolt v1.5.0 is pure Go and CGO-free, but adds ~700KB binary weight and a new go.mod entry for a problem that JSON + NDJSON files already solve at the cardinality of a typical org fleet (5–100 machines, dozens to hundreds of corpus records). The v1.6.0 first slice is a minimal end-to-end proof; durability requirements harden across the v1.1–1.9 band.

**bbolt as the v1.7+ upgrade path:** When the aggregator needs durable nonce storage (preventing replay across restarts) or richer per-machine corpus querying, add `go.etcd.io/bbolt v1.5.0`. The `enrollment.go` and `nonce.go` interfaces are designed as seams that swap storage backends without changing the aggregator HTTP surface. bbolt is pure Go, no CGO — it satisfies all constraints and is the correct choice at that point.

### 6. Same Binary: `beekeeper aggregate` Subcommand Group

`beekeeper aggregate serve` is a new daemon mode alongside the existing `beekeeper gateway`, `beekeeper watch`, and `beekeeper catalogs watch` daemons. The aggregator:
- Loads config via the existing layered config system (`internal/config`)
- Writes its audit trail via the existing `audit.MultiSink`
- Uses the existing `internal/platform.StateDir()` for key/enrollment/corpus paths
- Is wired via a new `cmd/beekeeper/aggregate.go` Cobra file (same thin-wiring pattern as `cmd/beekeeper/gateway.go`)

A separate module would require a separate release pipeline, separate signing key, separate docs, and a separate distribution channel. The aggregator is 4–5 source files in `internal/aggregator/` plus Cobra wiring — it belongs in the same binary.

### 7. Receive-Side Actuator Integration

`internal/push/actuator.go` dispatches a verified `watch_and_block` envelope to three existing surfaces:

| Surface | What actuator calls | Existing code |
|---------|---------------------|---------------|
| Sentry watch | `internal/sentry.AddWatchRule(pkg, version)` | Existing Sentry watch API |
| Catalog overlay | `internal/catalog.NewMultiIndexWithOverlay` path — add org-push entry to the local overlay | `internal/catalog/local_overlay.go` (already wired to `beekeeper check` hot path since FRB-05 fix) |
| First Responder | Emit `QuarantineCardMsg` on the TUI event bus | Existing message type (v1.4.0 Phase 24) |

The actuator is NOT on the hot path. It runs in the SSE client goroutine, which is separate from `beekeeper check`.

---

## What NOT to Add

| Do Not Add | Why | What to Use Instead |
|------------|-----|---------------------|
| NATS server or client lib | Requires a separate broker process or ~20MB embedded lib; violates single-binary + minimal-deps constraint | SSE over stdlib `net/http` |
| MQTT client + broker | Same broker-dependency problem as NATS | SSE |
| `nhooyr.io/websocket` or `gorilla/websocket` | SSE achieves identical push semantics at zero dep cost; WebSocket handshake/frame complexity adds no value for unidirectional aggregator→machine push | SSE |
| `go-redis/redis` | External Redis service required; defeats self-host single-binary constraint | In-memory fan-out channels + NDJSON |
| `go.etcd.io/bbolt` | Correct choice but premature for first slice; JSON + NDJSON is sufficient for 5–100 machines | JSON enrollment file + NDJSON corpus; revisit for v1.7+ |
| `modernc.org/sqlite` | ~15MB binary impact, overkill for corpus cardinality | JSON + NDJSON |
| Any JWT library | JWT is a credential format, not a signature format; raw Ed25519 over the canonical envelope bytes is already implemented in `corpus/signer.go` | `crypto/ed25519` + `corpus.SignEnvelope` |
| `github.com/sigstore/cosign` (as Go lib) | Designed for artifact bundles, not per-record inline signing; 30+ transitive deps; stays CI-only | `crypto/ed25519` stdlib |
| `google.golang.org/grpc` + protobuf | Binary format adds build toolchain complexity; JSON/NDJSON is sufficient at corpus cardinality | `encoding/json` + `net/http` |
| Any CGO-touching library | Hard constraint from CLAUDE.md: "No CGO in core" | — |
| A separate `beekeeper-aggregate` module/binary | Splits the release pipeline, signing key, and distribution channel; the aggregator is 4–5 files | `beekeeper aggregate serve` subcommand in the same binary |
| Promoted scope (`community_shareable`) in push envelopes | PRD §6 explicitly defers community feed to §7 (a later milestone); all org pushes are `org_only` | `scope: "org_only"` in all v1.6.0 envelopes |
| `auto_purge` in any push envelope | Compile-time guard via `ActionHint` typed constant; `auto_purge` is not a defined `ActionHint` constant | `ActionHintWatchAndBlock` only |
| TLS in the aggregator binary | Org deploys behind nginx/Caddy; aggregator listens on localhost by default; same pattern as `beekeeper gateway` | Reverse proxy for TLS |
| Signed HTTP (HTTP Signatures) spec | Heavier than needed; raw Ed25519 signed request headers achieve the same machine authentication at zero deps | Custom `X-Beekeeper-Sig` header |

---

## Installation / go.mod Changes

```bash
# The one new direct dependency
go get golang.org/x/time@v0.15.0
```

No other `go get` commands are needed. All other capabilities come from existing deps or stdlib.

---

## Confidence Assessment

| Area | Confidence | Basis |
|------|------------|-------|
| SSE as push transport | HIGH | Pure stdlib, established Go pattern, confirmed zero CGO, handles 5–100 machines trivially; NATS/MQTT/WebSocket rejection is well-reasoned against concrete constraints |
| `golang.org/x/time/rate` version | LOW | Verified against pkg.go.dev on 2026-06-30; v0.15.0 is current; x/ packages have no stable v1 tag |
| `crypto/ed25519` reuse for push verification | HIGH | First-party codebase — `signer.go` and `catalog/verify.go` already implement the full pattern; `VerifyEnvelope` is a 10-line addition |
| Same binary placement | HIGH | Matches every prior daemon (gateway, watch, catalogs watch); Cobra wiring pattern is proven |
| JSON/NDJSON aggregator storage | HIGH | Mirrors v1.4.0 corpus store exactly; cardinality argument (5–100 machines) is conservative |
| bbolt deferral | HIGH | v1.6.0 scope is first slice; JSON suffices; bbolt decision criteria (durable nonce, rich queries) are not triggered yet |
| NATS/MQTT rejection | HIGH | Both require a separate broker process or large embedded lib — directly violates the single-binary self-host constraint stated in the question |

---

## Sources

- [pkg.go.dev/golang.org/x/time/rate](https://pkg.go.dev/golang.org/x/time/rate) — v0.15.0 (Feb 11, 2026); `NewLimiter`, `Allow`, `Wait`, `Reserve`; BSD-3-Clause. LOW confidence (webfetch).
- [pkg.go.dev/go.etcd.io/bbolt](https://pkg.go.dev/go.etcd.io/bbolt) — v1.5.0 (Jun 3, 2026); pure Go confirmed; `Open`, `Update`, `View`, `Bucket.Put/Get`. LOW confidence (webfetch).
- [freecodecamp.org/news/how-to-implement-server-sent-events-in-go](https://www.freecodecamp.org/news/how-to-implement-server-sent-events-in-go/) — SSE handler pattern, broker pattern, `http.Flusher` / `ResponseController.Flush()`. LOW confidence (web).
- [docs.nats.io/nats-concepts/overview/compare-nats](https://docs.nats.io/nats-concepts/overview/compare-nats) — NATS fan-out capabilities; confirmed single-binary for NATS server itself but as a SEPARATE binary. LOW confidence (web).
- `C:\Users\Bantu\mzansi-agentive\beekeeper\internal\corpus\signer.go` — `LoadOrCreateSigningKey`, `SignEnvelope`, `canonicalSigningInput`; first-party. HIGH confidence.
- `C:\Users\Bantu\mzansi-agentive\beekeeper\internal\corpus\types.go` — frozen `PushEnvelope`, `SigningBlock`, `ActionHint`, `ActionHintWatchAndBlock`; first-party. HIGH confidence.
- `C:\Users\Bantu\mzansi-agentive\beekeeper\internal\catalog\verify.go` — `VerifySignatureWithKey` Ed25519 pattern; first-party. HIGH confidence.
- `C:\Users\Bantu\mzansi-agentive\beekeeper\internal\catalog\sync.go` — ETag/If-None-Match conditional GET pattern; first-party. HIGH confidence.
- `C:\Users\Bantu\mzansi-agentive\beekeeper\internal\audit\http_sink.go` — HTTPS POST fire-and-forget submit pattern; first-party. HIGH confidence.
- `C:\Users\Bantu\mzansi-agentive\beekeeper\internal\audit\sink.go` — `Sink` interface, `MultiSink` fan-out; first-party. HIGH confidence.
- `C:\Users\Bantu\mzansi-agentive\beekeeper\go.mod` — confirmed existing deps; `golang.org/x/time` not currently present; Go 1.25. HIGH confidence.
- `C:\Users\Bantu\mzansi-agentive\beekeeper\beekeeper-corpus-milestone-prd.md` §6 — authoritative scope; self-host aggregation constraints. HIGH confidence.

---

*v1.6.0 corpus push/aggregator/signing stack researched: 2026-06-30*
