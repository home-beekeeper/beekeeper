# Phase 34: Aggregator Fan-out + Outbound SSE + Org Re-sign + Bounded Pool + State Snapshot - Pattern Map

**Mapped:** 2026-07-06
**Files analyzed:** 9 (new: 5, modified: 4)
**Analogs found:** 9 / 9

**Note:** No CONTEXT.md exists for this phase; file list and design intent are taken from `34-RESEARCH.md`'s "Recommended Project Structure" and "Architecture Patterns" sections. Route prefix decision: `/api/v1/...` (matches every existing route; RESEARCH.md's Gap 3 recommends this over the ROADMAP's bare `/v1/...` wording — planner should lock this explicitly).

## File Classification

| New/Modified File | Role | Data Flow | Closest Analog | Match Quality |
|--------------------|------|-----------|-----------------|----------------|
| `internal/aggregate/signer.go` (new) | service (crypto signer) | transform | `internal/corpus/signer.go` (`canonicalSigningInput`/`SignEnvelope`) | exact (shape reuse) |
| `internal/corpus/signer.go` (modified — add `SignEnvelopeWithIssuer`) | service (crypto signer) | transform | itself (`SignEnvelope`, same file) | exact |
| `internal/aggregate/subscribers.go` (new) | service (registry/state) | pub-sub / event-driven | `internal/aggregate/ratelimit.go` (`machineRateLimiter`) + `internal/aggregate/fleet.go` (`FleetStore`) | role-match (lazy mutex-guarded map idiom) |
| `internal/aggregate/events_handler.go` (new) | controller (route handler) | streaming | `internal/aggregate/server.go` (`handleWhoami`, `requireClientCert`) | role-match (auth shape); streaming is genuinely new to this codebase |
| `internal/aggregate/state_handler.go` (new) | controller (route handler) | request-response (signed snapshot) | `internal/aggregate/push_handler.go` (`handlePush`, `writeJSONError`) | exact (handler + error-response shape) |
| `internal/aggregate/fleet.go` (modified — add `Snapshot()`) | service (CRUD/read) | CRUD (read) | itself, `Record()` method (same file) | exact |
| `internal/aggregate/config.go` (modified — add `OrgSigningKeyPath`) | config | — | `internal/config/config.go`'s `AggregateConfig.OrgSigningKeyPath` (already exists, forward-compat field) | exact |
| `internal/aggregate/server.go` (modified — load org key, register 3 new routes) | controller (route registration) | request-response | itself, `Start()` + route table (same file) | exact |
| `internal/aggregate/push_handler.go` (modified — call broadcast after `fleet.Record`) | controller (route handler) | event-driven (trigger fan-out) | itself, success path (same file) | exact |
| `internal/corpus/sse_client.go` (new) | service (long-lived client) | streaming | RESEARCH.md Code Example `sseSubscribe` (no direct in-repo analog; closest structural cousin is `internal/corpus/push_client.go`'s HTTP client + TLS config construction) | partial (no existing outbound-SSE client in repo) |
| `cmd/beekeeper/catalogs_daemon.go` (modified — start SSE goroutine) | service (daemon wiring) | event-driven | itself, existing `runCatalogsSync` loop start-up (same file) | exact |

## Pattern Assignments

### `internal/aggregate/signer.go` (service, transform) — NEW

**Analog:** `internal/corpus/signer.go` (`canonicalSigningInput`, `SignEnvelope`) — lines 74-168, and `internal/corpus/verify_envelope.go` (`VerifyEnvelopeSignature`) lines 1-51.

**Do NOT duplicate `canonicalSigningInput` inside `internal/aggregate`.** RESEARCH.md's "Don't Hand-Roll" table is explicit: add an exported `corpus.SignEnvelopeWithIssuer(env, priv, issuer string) (SigningBlock, error)` in `internal/corpus/signer.go` that is `SignEnvelope`'s existing body parameterized by `issuer` instead of the hardcoded `Issuer: "local"` at line 163. `internal/aggregate/signer.go` then becomes a thin wrapper that:

1. Loads the org private key (already resident on `server` — see config/server changes below), not from a key-path re-read per call.
2. Generates a **fresh nonce per subscriber** (per Pattern 3 in RESEARCH.md) — call `corpus.SignEnvelopeWithIssuer` once per subscriber dispatch, not once per broadcast.

**Core pattern to copy** (nonce+issuedAt committed to signed bytes, `SignEnvelope` lines 141-168):
```go
nonceBytes := make([]byte, 16)
if _, err := rand.Read(nonceBytes); err != nil {
    return SigningBlock{}, fmt.Errorf("corpus: SignEnvelope: generate nonce: %w", err)
}
nonce := hex.EncodeToString(nonceBytes)
issuedAt := time.Now().UTC().Format(time.RFC3339)

msg, err := canonicalSigningInput(env, nonce, issuedAt)
...
sig := ed25519.Sign(priv, msg)

return SigningBlock{
    Issuer:    issuer,   // parameterize this line — was hardcoded "local"
    Signature: hex.EncodeToString(sig),
    IssuedAt:  issuedAt,
    Nonce:     nonce,
}, nil
```

**Verification symmetry:** `VerifyEnvelopeSignature` (verify_envelope.go lines 30-51) already reconstructs signed bytes from `env.Signing.Nonce`/`env.Signing.IssuedAt` generically — no change needed there; org-signed envelopes verify with the same function against the org public key.

---

### `internal/aggregate/subscribers.go` (service, pub-sub) — NEW

**Analog 1 (lazy mutex-guarded map idiom):** `internal/aggregate/ratelimit.go` lines 30-65 (`machineRateLimiter`).

**Core pattern to copy** (lazy-create-under-lock, release-before-blocking-op):
```go
type machineRateLimiter struct {
    mu       sync.Mutex
    limiters map[string]*rate.Limiter
    ...
}

func (m *machineRateLimiter) Allow(machineID string) bool {
    m.mu.Lock()
    l, ok := m.limiters[machineID]
    if !ok {
        l = rate.NewLimiter(m.rps, m.burst)
        m.limiters[machineID] = l
    }
    m.mu.Unlock()          // release BEFORE the potentially-slow/independent op

    return l.Allow()
}
```
Apply the identical shape to `subscriberRegistry.Register/Deregister` (map[machineID]chan) and to `Broadcast`'s "snapshot the subscriber list under lock, release, then dispatch" step (RESEARCH.md Pitfall 3 — this is the load-bearing lesson: never hold the registry mutex while writing/flushing to a subscriber's HTTP connection).

**Analog 2 (bounded/count-keyed in-memory store, eviction-on-write idiom):** `internal/aggregate/fleet.go`'s `FleetStore` (mutex + map, lines 20-36) and `internal/aggregate/ingest_guards.go`'s `seenNonceSet.SeenThenAdd` (lines 92-108) for the **ring buffer's** prune-then-check-then-add idiom:
```go
// ingest_guards.go seenNonceSet.SeenThenAdd — mirror this shape for ring eviction
s.mu.Lock()
defer s.mu.Unlock()
cutoff := now.Add(-time.Duration(maxPushEnvelopeAgeSec) * time.Second)
for n, t := range s.seen {
    if t.Before(cutoff) {
        delete(s.seen, n)
    }
}
```
For the ring buffer, use a **count-bounded** circular slice (RESEARCH.md Pitfall 2 recommends count over time, e.g. `fanoutRingCapacity = 500`, mirroring `maxPushEnvelopeAgeSec = 900`'s package-local-constant convention in `ingest_guards.go` lines 18-21) — same declaration style: a `const` block with an explanatory comment, not a new config field.

**Semaphore-bounded dispatch:** copy RESEARCH.md's Pattern 2 verbatim (`fanoutPool` struct wrapping `chan struct{}`, `select` with `time.After(skipTimeout)` fallback) — this has no direct existing-code analog (first bounded-worker-pool in the codebase) but is fully specified in RESEARCH.md lines 268-291.

---

### `internal/aggregate/events_handler.go` (controller, streaming) — NEW

**Analog:** `internal/aggregate/server.go`'s `handleWhoami` (lines 345-367) for the auth + CommonName-extraction shape, and `requireClientCert` (lines 214-224) for the middleware wrapping.

**Auth pattern to copy** (server.go lines 346-347, 352-357):
```go
cn := r.TLS.VerifiedChains[0][0].Subject.CommonName

if s.store.IsRevoked(cn) {
    w.Header().Set("Content-Type", "application/json")
    w.WriteHeader(http.StatusForbidden)
    _, _ = fmt.Fprint(w, `{"error":"machine revoked"}`)
    return
}
```
RESEARCH.md's Security Domain section (threat pattern table) flags that a long-lived SSE connection must **re-check revocation per-broadcast-dispatch**, not just at connect time — this is a deviation from the `handleWhoami`/`handlePush` "check once at request time" pattern that must be called out explicitly in the plan.

**Route registration:** mirror `server.go`'s `mux.HandleFunc` line style (line 183):
```go
mux.HandleFunc("POST /api/v1/push", requireClientCert(s.handlePush))
// becomes, for this phase:
mux.HandleFunc("GET /api/v1/events", requireClientCert(s.handleEvents))
mux.HandleFunc("GET /api/v1/state", requireClientCert(s.handleState))
mux.HandleFunc("GET /api/v1/org-key", requireClientCert(s.handleOrgKey))
```

**Streaming pattern (no direct in-repo analog — copy from RESEARCH.md Pattern 1 verbatim):** `http.NewResponseController(w).Flush()`, `Last-Event-ID` header replay-or-resync branch, `ctx.Done()` as the sole subscriber-exit trigger. See RESEARCH.md lines 219-258.

---

### `internal/aggregate/state_handler.go` (controller, request-response) — NEW

**Analog:** `internal/aggregate/push_handler.go` in full (lines 1-142) — specifically `writeJSONError` (lines 12-21) and the overall handler shape (guard-then-respond, `requireClientCert` already applied by the router).

**Error-response pattern to copy verbatim** (push_handler.go lines 12-21):
```go
func writeJSONError(w http.ResponseWriter, status int, msg string) {
    w.Header().Set("Content-Type", "application/json")
    w.WriteHeader(status)
    _ = json.NewEncoder(w).Encode(struct {
        Error string `json:"error"`
    }{Error: msg})
}
```
Reuse this exact function (already package-scoped in `internal/aggregate`) — do not redefine a second error writer in `state_handler.go`.

**Success-response encoding pattern to copy** (push_handler.go lines 134-141):
```go
w.Header().Set("Content-Type", "application/json")
_ = json.NewEncoder(w).Encode(struct {
    SourceCount    int    `json:"source_count"`
    ConfidenceTier string `json:"confidence_tier"`
}{ ... })
```
For `/api/v1/state`, the equivalent is a signed JSON array from `s.fleet.Snapshot()` plus a single signature over the whole body (RESEARCH.md lines 144-154) — sign once, not per-entry.

---

### `internal/aggregate/fleet.go` — MODIFIED (add `Snapshot()`)

**Analog:** itself — `Record()` (lines 69-93) shows the exact map-iteration + `policy.CorroborateOutcome` call shape to reuse.

**Pattern to copy** (fleet.go lines 72-92, adapted to iterate ALL keys instead of one):
```go
f.mu.Lock()
defer f.mu.Unlock()

for key, bucket := range f.byKey {
    matches := make([]policy.CatalogMatch, 0, len(bucket))
    for _, m := range bucket {
        matches = append(matches, m)
    }
    outcome := policy.CorroborateOutcome(matches, f.thresholds)
    // append one snapshot entry per key using outcome.SourceCount / outcome.ConfidenceTier
}
```
Snapshot must recompute `policy.CorroborateOutcome` per bucket at call time (never cache a stale outcome) — this matches `Record`'s existing "always recompute from the live bucket" behavior and is what makes AGG-06/SC-5 "current outcome, not a replay log."

---

### `internal/aggregate/config.go` — MODIFIED (add `OrgSigningKeyPath`)

**Analog:** `internal/config/config.go`'s `AggregateConfig.OrgSigningKeyPath` field (already exists per RESEARCH.md Gap 1 — confirm exact field name/tag there and mirror it 1:1 in `internal/aggregate.Config`, following the same style as the existing `CAKeyPath`/`CACertPath`/`EnrolledMachinesPath` fields in this same struct, visible in `server.go`'s `Start()` usage at lines 146, 158).

---

### `internal/aggregate/server.go` — MODIFIED

**Analog:** itself. Two concrete anchor points:

1. **Key loading in `Start()`** — mirror the existing CA-load pattern (lines 146-149):
```go
caPriv, caCertDER, err := LoadCA(cfg.CAKeyPath, cfg.CACertPath)
if err != nil {
    return fmt.Errorf("aggregate: load CA: %w", err)
}
```
Add an equivalent `orgPriv, err := corpus.LoadOrCreateSigningKey(cfg.OrgSigningKeyPath)` call (reusing the corpus helper directly rather than reimplementing key load/generate — same helper `internal/corpus/signer.go` lines 31-72 already handles create-if-absent + 0600 perms), store as a new `server.orgSigningKey` field alongside `caPriv` (line 25 area, `server` struct at lines 21-33).

2. **Route registration block** (lines 174-183) — append the three new routes in the same `mux.HandleFunc(...)` style shown above. Keep `/api/v1/org-key` behind `requireClientCert` per RESEARCH.md's Open Question 1 recommendation (conservative default, matches `whoami`/`push` posture — do NOT make it public like `ca.crt`).

---

### `internal/aggregate/push_handler.go` — MODIFIED

**Analog:** itself, success path (lines 125-141).

**Insertion point** (after `s.fleet.Record(...)`, BEFORE writing the HTTP response — but fire-and-forget, must not block/delay the response per RESEARCH.md's Anti-Patterns section):
```go
outcome := s.fleet.Record(
    env.Signature.PackageOrExtensionID,
    env.Signature.Version,
    env.Signature.BehaviorSignatureHash,
    cn,
)

// NEW: fan out to subscribers — fire-and-forget, never blocks this response.
if env.ActionHint == corpus.ActionHintWatchAndBlock {
    s.subscribers.Broadcast(env, outcome)  // must return quickly; async dispatch inside
}

w.Header().Set("Content-Type", "application/json")
_ = json.NewEncoder(w).Encode(...)
```
Note: `handlePush` already gates on `env.ActionHint != corpus.ActionHintWatchAndBlock` earlier in the pipeline (line 60) and returns before reaching here — so by the time this insertion point is reached, the action_hint check has already passed; do not re-check it (RESEARCH.md's explicit "don't re-derive corroboration or ActionHint on the fan-out path" anti-pattern).

---

### `internal/corpus/sse_client.go` (service, streaming client) — NEW

**No direct in-repo analog for an outbound long-lived SSE client** — this transport pattern is new to the codebase. Use RESEARCH.md's fully-worked Code Example (lines 379-429) verbatim as the primary source:
```go
func sseSubscribe(ctx context.Context, cfg PushClientConfig, onEvent func(corpus.PushEnvelope, string)) {
    lastEventID := ""
    backoff := time.Second
    const maxBackoff = 30 * time.Second

    for {
        select {
        case <-ctx.Done():
            return
        default:
        }
        req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
            strings.TrimRight(cfg.AggregatorURL, "/")+"/api/v1/events", nil)
        if lastEventID != "" {
            req.Header.Set("Last-Event-ID", lastEventID)
        }
        ...
    }
}
```
**TLS config construction** should reuse the existing `buildPushTLSConfig`-style helper already used by the machine-side push client (`internal/corpus/push_client.go` — confirm exact function name there before writing new TLS-setup code; do not duplicate cert/key-loading logic for the mTLS client transport).

---

### `cmd/beekeeper/catalogs_daemon.go` — MODIFIED

**Analog:** itself — the existing `runCatalogsSync` interval-loop startup call. RESEARCH.md is explicit (Architecture diagram, "Offline fallback" section) that `catalog.SyncConditional` must remain **unconditional/unchanged**; only ADD the new SSE-subscribe goroutine alongside it (started only `if cfg.Push != nil && cfg.Push.AggregatorURL != ""`), never replacing or gating the existing sync call.

---

## Shared Patterns

### mTLS client-cert auth on protected routes
**Source:** `internal/aggregate/server.go` lines 214-224 (`requireClientCert`)
**Apply to:** `handleEvents`, `handleState`, `handleOrgKey` — wrap with the existing middleware exactly as `handleWhoami`/`handlePush` already are; do not write a new auth check.
```go
func requireClientCert(next http.HandlerFunc) http.HandlerFunc {
    return func(w http.ResponseWriter, r *http.Request) {
        if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
            w.Header().Set("Content-Type", "application/json")
            w.WriteHeader(http.StatusUnauthorized)
            _, _ = fmt.Fprint(w, `{"error":"client certificate required"}`)
            return
        }
        next(w, r)
    }
}
```

### JSON error responses
**Source:** `internal/aggregate/push_handler.go` lines 12-21 (`writeJSONError`)
**Apply to:** All three new handlers — reuse the existing package-scoped function, do not redefine.

### Revocation check on the CommonName derived from the verified TLS chain
**Source:** `internal/aggregate/server.go` lines 346-357 (`handleWhoami`), `internal/aggregate/push_handler.go` lines 84-90 (`handlePush`)
**Apply to:** `handleEvents` (at connect AND, per RESEARCH.md's threat-pattern table, periodically/per-broadcast-dispatch for a live SSE connection — this is a deliberate deviation from the connect-time-only pattern used elsewhere), `handleState`.
```go
leaf := r.TLS.VerifiedChains[0][0]
cn := leaf.Subject.CommonName
if _, enrolled := s.store.Get(cn); !enrolled || s.store.IsRevoked(cn) {
    writeJSONError(w, http.StatusForbidden, "machine not enrolled or revoked")
    return
}
```

### Ed25519 sign/verify via corpus primitives (never hand-rolled)
**Source:** `internal/corpus/signer.go` lines 74-168 (`canonicalSigningInput`, `SignEnvelope`), `internal/corpus/verify_envelope.go` lines 1-51 (`VerifyEnvelopeSignature`)
**Apply to:** `internal/aggregate/signer.go` (org re-sign), `internal/aggregate/state_handler.go` (whole-snapshot signature) — both MUST route through `corpus.SignEnvelopeWithIssuer`/`corpus.canonicalSigningInput`-derived logic, never a second copy of the signing-input struct.

### Package-local hardcoded constants over new config fields
**Source:** `internal/aggregate/ingest_guards.go` lines 10-21 (`maxPushEnvelopeAgeSec`, `pushEnvelopeClockSkewSec`)
**Apply to:** `fanoutRingCapacity`, semaphore pool size (50), `skipTimeout` (200ms) — all should be `const` declarations in `subscribers.go` with an explanatory comment in this exact style, not new `Config` struct fields (mirrors the O-2/O-5 convention carried forward from Phase 33's `33-CONTEXT.md`).

### Lazy mutex-guarded map, release-before-blocking-op
**Source:** `internal/aggregate/ratelimit.go` lines 30-65 (`machineRateLimiter`)
**Apply to:** `subscriberRegistry`'s `Register`/`Deregister`, and `Broadcast`'s snapshot-then-release-then-dispatch step (RESEARCH.md Pitfall 3).

## No Analog Found

| File | Role | Data Flow | Reason |
|------|------|-----------|--------|
| SSE server streaming handler body (`handleEvents`'s `for { select ... }` loop) | controller | streaming | First long-lived streaming connection in this codebase; fully specified instead in RESEARCH.md Pattern 1 (lines 219-258) — treat that as the primary source |
| Bounded semaphore worker pool (`fanoutPool`) | service | event-driven | First bounded-concurrency pool in this codebase; fully specified in RESEARCH.md Pattern 2 (lines 268-291) |
| `internal/corpus/sse_client.go` reconnect/backoff loop | service | streaming | First outbound long-lived client in this codebase; fully specified in RESEARCH.md Code Example (lines 379-429) — reuse existing TLS-config helper from `push_client.go` for the transport setup only |

## Metadata

**Analog search scope:** `internal/aggregate/` (all .go files), `internal/corpus/` (signer.go, verify_envelope.go, push_client.go, types.go), `internal/config/config.go`, `cmd/beekeeper/catalogs_daemon.go`
**Files scanned:** 9 read in full or targeted (server.go, push_handler.go, ingest_guards.go, fleet.go, ratelimit.go, push_handler_test.go, corpus/signer.go, corpus/verify_envelope.go), plus 34-RESEARCH.md as the primary source for genuinely-new patterns (SSE, semaphore pool, SSE client) that have no in-repo precedent
**Pattern extraction date:** 2026-07-06
