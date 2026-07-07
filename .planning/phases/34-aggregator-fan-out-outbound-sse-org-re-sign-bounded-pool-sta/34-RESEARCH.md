# Phase 34: Aggregator Fan-out + Outbound SSE + Org Re-sign + Bounded Pool + State Snapshot - Research

**Researched:** 2026-07-06
**Domain:** SSE fan-out transport, Ed25519 org re-signing, bounded-concurrency goroutine pools, signed state-snapshot catch-up — all inside the existing `internal/aggregate` Go package
**Confidence:** HIGH — grounded in direct reading of the actual Phase 32/33 shipped code (not the pre-implementation milestone research, which has already drifted in places — see "Drift from milestone-wide research" below)

## Summary

Phase 34 is wiring, not redesign, but it closes three real gaps left open by Phase 32/33's actual (as-shipped) code, which diverges in small but load-bearing ways from the original `.planning/research/ARCHITECTURE.md` milestone research written before Phase 32 existed. This phase must be planned against the CODE, not the old milestone doc.

**Gap 1 (must fix):** No mechanism exists for an enrolled machine to learn the aggregator's **org Ed25519 signing public key**. `internal/aggregate/config.go`'s `Config` struct has no `OrgSigningKeyPath` field (though `internal/config/config.go`'s `AggregateConfig` already added it as a forward-compat field in 32-03), and `handleEnroll`'s response (`server.go`) returns only `{cert_pem, ca_cert_pem}` — never an org public key. AGG-05's SC-2 ("a receiver can verify the org public key on received envelopes") is impossible until this is closed. Recommend a new `GET /api/v1/org-key` endpoint (mTLS-authenticated, mirrors `whoami`'s auth style) returning the hex-encoded org Ed25519 public key, fetched once at first SSE connect (or added to the `Enroll` response) and pinned by the machine at `PushConfig` path (new field needed, e.g. `OrgSigningPublicKeyPath`).

**Gap 2 (must fix):** No `internal/aggregate/signer.go` (or equivalent) exists yet. `AGG-04`'s traceability row claims "Complete" in `REQUIREMENTS.md` and its checkbox text says the aggregator "re-signs fan-out envelopes with the org key" — but reading `fleet.go` and `push_handler.go` in full shows Phase 33 only accumulated corroboration (`FleetStore.Record` → `policy.CorroborateOutcome`); it never signed anything with an org key. Treat AGG-05 in this phase as the FIRST implementation of org re-signing, not a refinement of existing code. The `REQUIREMENTS.md` checkbox is aspirational/stale relative to the code; do not assume prior art exists beyond what is documented here.

**Gap 3 (must decide, not silently pick):** `ROADMAP.md`'s literal success-criteria text uses bare `GET /v1/events` and `GET /v1/state`, but every existing aggregator route uses the `/api/v1/...` prefix (`/api/v1/ca.crt`, `/api/v1/enroll`, `/api/v1/whoami`, `/api/v1/push`). This is either a deliberate new API-version namespace for streaming/catch-up endpoints, or shorthand in the roadmap prose. Recommend the planner pick ONE explicitly (this research recommends keeping the existing `/api/v1/` prefix for consistency — `/api/v1/events`, `/api/v1/state` — and treating the roadmap's `/v1/...` wording as shorthand) and have the plan-checker verify the SC test literally hits whichever path is chosen.

**Primary recommendation:** Build SSE fan-out entirely on stdlib `net/http` (`http.NewResponseController(w).Flush()`, no third-party SSE library, zero new deps for the transport). Model fan-out as a **subscriber registry** (`map[machineID]chan *corpus.PushEnvelope`, one per live SSE connection), NOT as the aggregator dialing out to each machine (that was the *original*, now-superseded milestone-research design). Bound concurrent delivery with a **semaphore channel of size 50** (stdlib, zero new deps) around each subscriber's per-event send; a saturated semaphore or a full subscriber channel is a non-blocking skip-and-log, never a block on the ingest path or on other subscribers. Maintain a small in-memory ring buffer of recent fan-out events (each with a monotonic integer `Last-Event-ID`) so a shortly-reconnecting client resumes gap-free; when the requested `Last-Event-ID` has already aged out of the ring, tell the client (via a distinguished SSE `event: resync` message or a 409) to instead call the new signed `GET /api/v1/state` snapshot endpoint — this is what makes AGG-06 the deliberate backstop for AGG-05's bounded ring, not a redundant feature.

<phase_requirements>
## Phase Requirements

| ID | Description | Research Support |
|----|-------------|------------------|
| AGG-05 | The aggregator fans out confirmed `watch_and_block` signals to subscribed machines over SSE using a bounded worker pool | Architecture Patterns 1–3, Don't Hand-Roll (bounded concurrency), Pitfalls 1–3, Validation Architecture rows for AGG-05/SC-2/SC-3 |
| AGG-06 | The aggregator exposes a signed state-snapshot endpoint so a machine that was offline can catch up on reconnect | Architecture diagram's `GET /api/v1/state` section, Pitfall 2 (ring-buffer bound + state-snapshot backstop), Validation Architecture rows for AGG-06/SC-5 |
| PUSH-04 | A receiving machine subscribes to the aggregator via an outbound long-lived SSE stream (NAT-transparent; resumes via `Last-Event-ID`) | Architecture diagram's machine-side `sseSubscribe` section, Code Examples (SSE reconnect resume), State of the Art (SSE-subscribe vs. dial-out), Validation Architecture row for PUSH-04 |
| PUSH-06 | With no push channel available, the machine falls back to the existing pull-sync path (`SyncConditional` + local overlay) with unchanged protection | Architecture diagram's "Offline fallback (SC-4, zero new code)" section, Validation Architecture row for PUSH-06/SC-4 (regression test, no new gating logic) |
</phase_requirements>

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| SSE fan-out server (subscriber registry, broadcast) | API / Backend (`internal/aggregate`) | — | Aggregator is the only stateful long-lived-connection holder; machines are thin subscribers |
| Org re-signing of fan-out envelope | API / Backend (`internal/aggregate`) | — | Only the aggregator host holds the org private key (three-key model, ENROLL-03) |
| Bounded worker pool for fan-out delivery | API / Backend (`internal/aggregate`) | — | Concurrency control is a server-side resource-protection concern, not a client concern |
| SSE client (subscribe, parse, reconnect via Last-Event-ID) | Client / Machine daemon (`internal/corpus`, invoked from `cmd/beekeeper`) | — | Runs inside the existing `beekeeper catalogs daemon` process on each enrolled machine |
| Signed state-snapshot endpoint (`/v1/state`) | API / Backend (`internal/aggregate`) | — | Aggregator is the sole holder of the authoritative fleet watchlist + org signing key |
| Offline pull-sync fallback (`SyncConditional`) | Client / Machine daemon (`internal/catalog`) | — | Pre-existing, unrelated to the org aggregator; zero new code this phase (SC-4) |
| Envelope verification on receive (org pubkey) | Client / Machine daemon (`internal/corpus`) | — | Explicitly OUT of scope this phase — Phase 35's PUSH-05/ACT-01..06 own verification + actuation; Phase 34 only owns SSE *transport* connectivity |

## Package Legitimacy Audit

No new external packages are required for this phase's core deliverables. `golang.org/x/time/rate` (already a direct dependency since Phase 33) is not touched further. If the planner elects to use `golang.org/x/sync/errgroup`'s `SetLimit` for the bounded worker pool instead of a stdlib semaphore channel, note it is **already present in `go.mod` as an indirect dependency at v0.20.0** (pulled in transitively, confirmed via `go list -m -versions golang.org/x/sync` showing v0.20.0 through v0.21.0 available) — promoting it to a direct `require` line adds zero new downloads and zero new supply-chain surface, but per CLAUDE.md's "prefer none" guidance, **the stdlib semaphore-channel approach is recommended as primary** and `errgroup.SetLimit` is documented only as a fallback if the planner prefers its call-site ergonomics.

| Package | Registry | Age | Downloads | Source Repo | Verdict | Disposition |
|---------|----------|-----|-----------|-------------|---------|-------------|
| golang.org/x/sync (errgroup, optional) | Go proxy | Go team official, years old | very high | go.googlesource.com/sync | OK | Already vendored indirect; promote-to-direct only if chosen over stdlib semaphore |

**Packages removed due to [SLOP] verdict:** none
**Packages flagged as suspicious [SUS]:** none

## Standard Stack

### Core
| Library | Version | Purpose | Why Standard |
|---------|---------|---------|--------------|
| `net/http` (stdlib) | Go 1.25.0 (pinned in go.mod) | SSE server + client, both directions | Zero deps; proxy/NAT-transparent by design; already the aggregator's entire HTTP stack (server.go) |
| `crypto/ed25519` (stdlib) | Go 1.25.0 | Org re-signing + verification | Reuses `corpus.LoadOrCreateSigningKey`/`SignEnvelope`/`canonicalSigningInput` primitives verbatim — same pattern as the CA/serving/enrollment keys in `internal/aggregate/ca.go` |
| `sync` (stdlib: `sync.Mutex`, `sync.Map`, buffered channel as semaphore) | Go 1.25.0 | Subscriber registry + bounded worker pool | Zero deps; mirrors `FleetStore`'s existing `sync.Mutex`-guarded map pattern in `fleet.go` |
| `golang.org/x/time/rate` | v0.15.0 (already direct dep, unchanged) | Not new work this phase — already wired in `ratelimit.go` for ingest; no new use needed for fan-out | Confirmed present; do not re-add |

### Supporting
| Library | Version | Purpose | When to Use |
|---------|---------|---------|-------------|
| `golang.org/x/sync/errgroup` (`SetLimit`) | v0.20.0 (already indirect dep) | Alternative bounded-pool primitive | Only if the planner prefers `errgroup.SetLimit(50)` ergonomics over a raw semaphore channel; zero new download either way |

### Alternatives Considered
| Instead of | Could Use | Tradeoff |
|------------|-----------|----------|
| SSE over stdlib net/http | WebSocket | Rejected in the original milestone research (SUMMARY.md) — SSE achieves identical fan-out semantics (one-directional server→client push) at zero new dependency cost; WebSocket needs `gorilla/websocket` or `nhooyr.io/websocket`, both new deps, for a capability (bidirectional) this phase does not need |
| SSE | NATS/MQTT/Redis pub-sub | Rejected in milestone research — all require either a large embedded lib, a second binary, or an external broker, violating the self-host/single-binary constraint (CLAUDE.md) |
| Semaphore channel for bounded pool | `golang.org/x/sync/errgroup.SetLimit` | Both are zero-new-download; errgroup is slightly more ergonomic for "launch N, wait for all, collect first error" shapes, but this phase's shape is "launch N, each is independent, none should block the others or propagate an error" — a raw semaphore fits better and needs no new import at all |
| In-memory event ring buffer | Persistent (bbolt) event log | bbolt is explicitly reserved for Phase 35's durable NONCE store (33-CONTEXT: "do NOT add bbolt or any other on-disk store here" — that constraint was stated for Phase 33/34 and Phase 35 is where bbolt is finally introduced). An in-memory ring is correct for this phase; `/v1/state` is the deliberate backstop for anything the ring can't cover |

**Installation:**
```bash
# No new go get / go.mod changes required for the recommended (stdlib semaphore) path.
# Only IF the planner chooses errgroup.SetLimit:
go get golang.org/x/sync@v0.20.0   # already resolved in go.sum; this only adds a direct require line
```

**Version verification:** `golang.org/x/time v0.15.0` is already the resolved and direct dependency (confirmed in `go.mod`, unchanged this phase). `golang.org/x/sync` is confirmed present at v0.20.0 as an indirect dependency via `go list -m -versions golang.org/x/sync` (up to v0.21.0 available upstream, but no version bump is needed unless the planner adopts errgroup).

## Architecture Patterns

### System Architecture Diagram

```
[Aggregator host — beekeeper aggregate serve, internal/aggregate]

  POST /api/v1/push (Phase 33, existing, UNCHANGED)
       │
       ▼
  handlePush() success path
       │  s.fleet.Record(...) → policy.CorroborationOutcome{SourceCount, ConfidenceTier}
       ▼
  [NEW] buildFanoutEnvelope(env, outcome)
       │  copies the verified PushEnvelope; sets ConfidenceTier/SourceCount from the
       │  outcome (never trusts the original submitter's claimed values)
       ▼
  [NEW] signFanoutEnvelope(fanoutEnv, orgPriv) — internal/aggregate/signer.go
       │  reuses corpus.SignEnvelope-shaped logic (canonicalSigningInput,
       │  same JSON struct) but signs with s.orgSigningKey; Issuer = aggregator
       │  identity (e.g. "org:<listen-host>" or a configured org name)
       │  A FRESH NONCE IS GENERATED PER SUBSCRIBER, not once per event —
       │  see "Fresh nonce per machine" pattern below.
       ▼
  [NEW] s.subscribers.Broadcast(fanoutEnvelopeTemplate)
       │
       ├─ ring buffer: append {id: monotonic uint64, envelope: fanoutEnvelopeTemplate}
       │     (bounded size, e.g. last 500 or last N minutes — oldest evicted)
       │
       └─ for each currently-connected subscriber (map[machineID]*subscriber):
             acquire semaphore slot (max 50 in flight across ALL subscribers)
               │
               ├─ slot acquired within budget:
               │     re-sign a COPY of the envelope with a fresh nonce for
               │     THIS machine (SC-2: "fresh nonce per machine")
               │     non-blocking send to subscriber's buffered channel
               │       (small buffer, e.g. 8; a full channel = slow reader)
               │     release semaphore slot
               │
               └─ semaphore not acquired within a short timeout (e.g. 200ms):
                     log "skip-and-timeout for subscriber <machineID>"
                     (SC-3) — do NOT block the broadcast loop or handlePush's
                     caller; this subscriber catches up via Last-Event-ID
                     replay from the ring, or via /api/v1/state if it fell
                     further behind than the ring retains

  GET /api/v1/events  [NEW] (or GET /v1/events — planner must pick ONE, see Gap 3)
       │  requireClientCert (existing middleware, server.go) — mTLS required
       │  Content-Type: text/event-stream; http.NewResponseController(w).Flush()
       │  reads Last-Event-ID request header (if present):
       │     - id found in ring buffer → replay events after that id, THEN
       │       register as a live subscriber and continue streaming
       │     - id older than ring's oldest entry → send one "resync" event
       │       telling the client to call /api/v1/state, THEN register live
       │     - no Last-Event-ID (first connect) → register live only, no replay
       │  connection lifecycle: ctx = r.Context(); on ctx.Done() (client
       │  disconnect / TLS close), deregister the subscriber and close its
       │  channel — this is the ONLY place a subscriber goroutine exits

  GET /api/v1/state  [NEW]
       │  requireClientCert (existing middleware) — mTLS required
       │  s.fleet.Snapshot() — NEW method on FleetStore: iterate byKey,
       │  recompute policy.CorroborateOutcome per bucket, return one entry
       │  per known indicator (package/version/behavior-hash) with its
       │  current SourceCount + ConfidenceTier
       │  sign the WHOLE snapshot body once with the org key (single
       │  signature over the JSON array, not per-entry)
       │  machine applies it idempotently: replace its local view of "current
       │  fleet watchlist" wholesale — this is NOT a replay of individual
       │  push events, it is a full-state GET (AGG-06, SC-5)

[Enrolled machine — beekeeper catalogs daemon, internal/corpus]

  [NEW, PUSH-04 scope for THIS phase — transport only]
  sseSubscribe(ctx, cfg) — long-lived goroutine started alongside the
  existing runCatalogsSync interval loop (NOT a one-shot call)
       │  mTLS GET https://<AggregatorURL>/api/v1/events
       │    Header: Last-Event-ID: <last persisted id> (if any)
       │  on each SSE "data:" frame: parse corpus.PushEnvelope, hand off to
       │    an injectable seam (Phase 35 wires the real verify+actuate;
       │    Phase 34 may wire only a logging/no-op seam + persist the last
       │    event id for reconnect resume)
       │  on connection drop (EOF, timeout, TLS error): backoff + reconnect
       │    with Last-Event-ID set to the last successfully parsed event id
       │  on 409/"resync" event: call GET /api/v1/state (still Phase-34-only
       │    transport — persisting/acting on the snapshot is Phase 35)

  Offline fallback (SC-4, zero new code):
  runCatalogsSync (existing, UNCHANGED) continues to call
  catalog.SyncConditional(...) unconditionally, regardless of cfg.Push
  state — this is already true in the shipped Phase-33 code
  (cmd/beekeeper/catalogs_daemon.go: pushNewlyConfirmedMalicious returns
  early when cfg.Push is nil/AggregatorURL empty, but the SyncConditional
  call is NOT gated on push config at all). Verify with a regression test;
  do not add new gating logic.
```

### Recommended Project Structure
```
internal/aggregate/
├── signer.go            [NEW] signFanoutEnvelope(env, orgPriv, nonce) — reuses corpus's
│                         canonicalSigningInput SHAPE (same JSON struct fields) but is a
│                         package-local function since aggregate cannot introduce an import
│                         cycle back into corpus for a NEW exported symbol; may re-export
│                         corpus.SignEnvelope-compatible logic via a small package-local copy
│                         OR (preferred) add an exported corpus.SignEnvelopeWithIssuer(env,
│                         priv, issuer) so both push_client.go and aggregate/signer.go share
│                         ONE canonical implementation (Don't Hand-Roll — see below)
├── subscribers.go        [NEW] subscriber registry: Register/Deregister/Broadcast,
│                         semaphore-bounded fan-out, ring buffer for Last-Event-ID replay
├── events_handler.go     [NEW] GET /api/v1/events SSE handler (or state_handler.go combined)
├── state_handler.go      [NEW] GET /api/v1/state signed snapshot handler
├── fleet.go              [MODIFIED] add FleetStore.Snapshot() method
├── config.go             [MODIFIED] add OrgSigningKeyPath field (mirrors internal/config's
│                         AggregateConfig.OrgSigningKeyPath, which already exists but is not
│                         yet plumbed through from cmd/beekeeper/aggregate.go)
├── server.go             [MODIFIED] load org signing key in Start(); register new routes;
│                         add GET /api/v1/org-key (Gap 1 closure)
├── push_handler.go        [MODIFIED] after s.fleet.Record(...), call the new broadcast path
internal/corpus/
├── sse_client.go         [NEW] SSE subscribe + reconnect-via-Last-Event-ID (Phase 34 scope:
│                         transport only; hands parsed envelopes to an injectable seam)
cmd/beekeeper/
├── catalogs_daemon.go    [MODIFIED] start the SSE subscribe goroutine when cfg.Push is
│                         configured, alongside (not replacing) the existing sync loop
```

### Pattern 1: SSE handler with stdlib only (no third-party SSE library)

**What:** Standard Go SSE server pattern using `http.NewResponseController` (Go 1.20+, available on the project's pinned Go 1.25.0) instead of the older `w.(http.Flusher)` type assertion.

**When to use:** The new `GET /api/v1/events` handler.

**Example:**
```go
// Source: Go stdlib net/http docs (http.ResponseController added Go 1.20);
// pattern is well-established Go community practice for SSE, no CGO, zero deps.
func (s *server) handleEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	rc := http.NewResponseController(w)

	cn := r.TLS.VerifiedChains[0][0].Subject.CommonName // requireClientCert guarantees this

	ch := s.subscribers.Register(cn) // buffered channel, e.g. cap 8
	defer s.subscribers.Deregister(cn)

	// Last-Event-ID replay before switching to live mode.
	if lastID := r.Header.Get("Last-Event-ID"); lastID != "" {
		if !s.subscribers.ReplayFrom(w, rc, lastID) {
			fmt.Fprintf(w, "event: resync\ndata: {}\n\n")
			_ = rc.Flush()
		}
	}

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return // client disconnected — this goroutine's only exit
		case env, ok := <-ch:
			if !ok {
				return
			}
			data, _ := json.Marshal(env)
			fmt.Fprintf(w, "id: %d\ndata: %s\n\n", env.seq, data)
			if err := rc.Flush(); err != nil {
				return // write failed — client gone
			}
		}
	}
}
```

### Pattern 2: Bounded fan-out with a semaphore channel (stdlib, zero deps)

**What:** Cap concurrent delivery goroutines at exactly 50, non-blocking skip-and-log on saturation, never block the ingest path (`handlePush`) or other subscribers.

**When to use:** The broadcast step after `s.fleet.Record(...)` succeeds in `handlePush`.

**Example:**
```go
// Source: idiomatic Go concurrency pattern (bounded worker pool via buffered
// channel used as a semaphore); no external library needed.
type fanoutPool struct {
	sem chan struct{} // capacity 50 — SC-3
}

func newFanoutPool() *fanoutPool {
	return &fanoutPool{sem: make(chan struct{}, 50)}
}

// dispatch delivers env to one subscriber without blocking the broadcast
// loop for longer than skipTimeout. Called once per currently-registered
// subscriber from Broadcast; each call runs in its own goroutine.
func (p *fanoutPool) dispatch(subID string, deliver func()) {
	select {
	case p.sem <- struct{}{}:
		defer func() { <-p.sem }()
		deliver()
	case <-time.After(skipTimeout): // e.g. 200ms
		log.Printf("aggregate: fan-out pool saturated, skip-and-timeout for subscriber %s", subID)
	}
}
```

**IMPORTANT — do not conflate "50 concurrent goroutines" with "50 subscribers":** SC-3's "bounded at 50 concurrent goroutines" governs how many DELIVERY operations are in flight at once across ALL subscribers, not a cap on the number of enrolled/subscribed machines (a fleet may have more than 50 machines; only 50 delivery attempts run concurrently at any instant — the rest queue briefly or, if they'd exceed the timeout, are skipped-and-logged, relying on Last-Event-ID replay or `/api/v1/state` for catch-up).

### Pattern 3: Fresh nonce per machine on re-sign (per SC-2)

**What:** The org re-signs a logically-identical fan-out envelope once per subscriber, each with its own nonce, so no two machines ever receive byte-identical signed bytes (defense against a captured envelope being replayed machine-to-machine, and gives each machine an independent replay-detection anchor for its own future durable nonce store in Phase 35).

**When to use:** Immediately before writing to each subscriber's channel — NOT once per ingest event.

**Example:**
```go
// Source: reuses the corpus package's canonicalSigningInput shape (same
// struct/fields as internal/corpus/signer.go) — do not invent a new signed-
// bytes format; extend corpus with an exported issuer-aware signer instead
// of duplicating canonicalSigningInput logic in internal/aggregate.
func signForSubscriber(env corpus.PushEnvelope, orgPriv ed25519.PrivateKey, orgIssuer string) (corpus.PushEnvelope, error) {
	out := env // shallow copy; Signing is a pointer, must be replaced not mutated
	block, err := corpus.SignEnvelopeWithIssuer(out, orgPriv, orgIssuer) // proposed new exported fn
	if err != nil {
		return corpus.PushEnvelope{}, err
	}
	out.Signing = &block
	return out, nil
}
```

### Anti-Patterns to Avoid

- **Dialing out to each machine's inbound HTTP endpoint (`fanout.go` POSTing to a `ReceiveListenAddr`):** This was the ORIGINAL milestone-research design (`.planning/research/ARCHITECTURE.md`, written 2026-06-30 before Phase 32 existed) and it is now SUPERSEDED — `REQUIREMENTS.md` PUSH-04 explicitly says "outbound long-lived SSE stream (NAT-transparent)", meaning the MACHINE dials the AGGREGATOR, never the reverse. Do not resurrect the old `ReceiveListenAddr`/inbound-push-receiver design; `internal/config`'s `PushConfig` has no such field today and should not gain one.
- **Blocking `handlePush`'s response on fan-out delivery:** The broadcast MUST be fire-and-forget relative to the HTTP response for `POST /api/v1/push` — the submitting machine's push should return its `{source_count, confidence_tier}` response immediately; fan-out to OTHER subscribers happens concurrently/after, never gating the submitter's own response latency.
- **Persisting the ring buffer or subscriber registry to disk:** Both are in-memory only this phase (mirrors 33-CONTEXT's O-4 "in-memory nonce set... cleared on aggregator restart" precedent). `/api/v1/state` (AGG-06) is the deliberate persistence-free backstop — do not add bbolt or any file-backed queue here; that's out of scope until (if ever) the hardening band's HARD-04/HARD-05 items are picked up.
- **Trusting `PublicKeyHex` (or any client-supplied field) for org-key distribution:** Mirrors the O-3 lesson from Phase 33 (verify with the TLS-derived key, not a stored hex field). The new `GET /api/v1/org-key` endpoint must serve the key the aggregator itself loaded from `OrgSigningKeyPath` at `Start()` — never accept an org key from any request.
- **Re-deriving corroboration or ActionHint on the fan-out path:** Phase 34 fans out whatever `handlePush`'s existing pipeline already validated (action_hint == watch_and_block, signature verified, fresh, rate-limited, recorded). Do not add a second action_hint check here — that would duplicate Phase 33's SDEF-02 gate without adding value, and duplicated checks tend to drift out of sync over time.

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| SSE framing (`id:`/`data:`/`event:` lines, `\n\n` delimiter) | A custom SSE encoder library | Plain `fmt.Fprintf` writes following the WHATWG EventSource wire format (3 lines, well documented, ~10 lines of code) | The format is trivial and stable; a dependency adds supply-chain surface for zero benefit |
| Canonical signed-bytes construction for the org re-sign | A second, slightly-different JSON struct in `internal/aggregate/signer.go` | Extend `internal/corpus/signer.go`'s `canonicalSigningInput`/`SignEnvelope` with an issuer-parameterized variant (e.g. `SignEnvelopeWithIssuer`) so ONE function is the single source of truth for "what bytes get signed" across local, machine-push, AND org-resign paths | `canonicalSigningInput` already has a documented BREAKING CHANGE history (nonce+issued_at added Phase 32); a second copy in `aggregate` would silently drift and reintroduce exactly the replay bug PUSH-01 fixed |
| Bounded concurrency | A hand-rolled worker-pool package with job queues, retries, backpressure signaling | A raw `chan struct{}` semaphore (Pattern 2 above) or `golang.org/x/sync/errgroup.SetLimit` (already vendored) | The actual requirement (SC-3) is simple: cap at 50, skip-and-log on saturation, never block. Either stdlib option is ~15 lines; a custom pool package would be over-engineering for this shape |
| Reconnect-with-backoff for the SSE client | A generic retry/backoff library | A small hand-written loop with exponential backoff bounded to a sane ceiling (e.g. 1s→30s cap) — this is standard, well-understood Go, no library needed | The reconnect logic here is simple (dial, on error sleep+retry) and a library would be one more dependency for ~20 lines of code |

**Key insight:** Every "don't hand-roll" item in this phase already has an existing, proven implementation pattern SOMEWHERE in this codebase (`canonicalSigningInput` for signing, `FleetStore`'s mutex-guarded map for concurrent state, `machineRateLimiter`'s lazy-per-key pattern for the subscriber registry). The discipline for this phase is "extend/mirror what already exists" rather than "invent something new that happens to solve the same problem differently."

## Common Pitfalls

### Pitfall 1: Signing the fan-out envelope ONCE and reusing the same signed bytes for every subscriber

**What goes wrong:** SC-2 explicitly requires "a fresh nonce per machine." If the aggregator signs once and broadcasts the identical signed envelope to all subscribers, every machine gets a byte-identical `SigningBlock`, meaning a captured envelope from machine B could be replayed and appear equally valid to machine C (no per-recipient replay isolation).

**Why it happens:** It is tempting to compute the fan-out envelope + signature once in `handlePush`'s success path (since the underlying data doesn't change per-recipient) and just write the same bytes to every subscriber channel.

**How to avoid:** Sign per-subscriber, inside the dispatch/delivery step (Pattern 3), not once in the broadcast trigger. This does mean N `ed25519.Sign` calls per event (N = subscriber count) rather than 1 — Ed25519 signing is microsecond-scale, so this is not a performance concern at the 2–50 machine fleet sizes this phase targets (per the milestone research's scaling table).

### Pitfall 2: Last-Event-ID replay reading from a ring buffer without bounds, causing unbounded memory growth

**What goes wrong:** If the ring buffer is implemented as an ever-growing slice (append-only, no eviction), a long-running aggregator with a busy fleet accumulates unbounded memory, eventually OOMing the process — directly contradicting the phase's own "bounded" theme.

**Why it happens:** The naive "just keep everything so we can always replay" instinct is the wrong default for a long-lived server process; it's easy to defer eviction as a "later" concern.

**How to avoid:** Implement the ring as a fixed-capacity circular buffer (or a bounded slice with `copy`-based eviction of the oldest N entries) from day one, sized by a small constant (e.g. last 500 events, or a time window like 15 minutes — mirroring the existing `maxPushEnvelopeAgeSec` constant style in `ingest_guards.go`). Document the eviction policy explicitly, and make the `/api/v1/state` fallback (AGG-06) the tested, working answer for "my Last-Event-ID is older than anything in the ring" — this is not a rare edge case, it's the expected behavior for any machine offline longer than the ring's retention window.

**Warning signs:** A test that reconnects after a SHORT gap (e.g. 3 events) passes, but there's no test proving what happens for a LONG gap (e.g. 10,000 events or 24 hours) — that's the exact scenario AGG-06 exists for, and it must be explicitly tested (see Validation Architecture below), not just assumed to "probably fall through to state.")

### Pitfall 3: A slow or hung subscriber's blocked HTTP response write stalling the SSE handler's goroutine, and that goroutine holding a lock the broadcast path needs

**What goes wrong:** If `Broadcast` holds `s.subscribers.mu` (a `sync.Mutex`) while iterating subscribers AND while attempting to write/flush to each one synchronously, one slow TCP peer (e.g. a machine on a bad network) can stall the entire mutex-holding goroutine, which in turn blocks EVERY other subscriber's delivery and — if the same lock is used elsewhere — potentially the ingest path too.

**Why it happens:** It's natural to write "for each subscriber, under the lock, send" as a single synchronous loop; the semaphore-bounded goroutine-per-delivery pattern (Pattern 2) exists specifically to decouple "iterate the registry" (fast, lock-held briefly) from "deliver to one subscriber" (potentially slow, must never hold the registry lock).

**How to avoid:** `Broadcast` should snapshot the current subscriber list under the lock (copy the map's values into a slice), release the lock, THEN spawn the semaphore-bounded delivery goroutines. No delivery goroutine should ever need to re-acquire the registry lock except very briefly for its own channel send (which is itself non-blocking via `select` with a `default`/timeout branch, per SC-3).

**Warning signs:** A load/adversarial test that connects one intentionally-slow (or non-draining) subscriber and asserts that OTHER subscribers still receive events within a bounded time, and that a concurrent `POST /api/v1/push` from a different machine still returns promptly — this is exactly SC-3's phrasing ("without blocking other subscribers or the ingest path") and should be a literal test, not just an implementation detail trusted to be correct.

### Pitfall 4: Treating `GET /v1/events`/`GET /v1/state` route naming as settled when it isn't

**What goes wrong:** Half the codebase (and the plan-checker's literal SC-1/SC-5 test assertions) end up checking `/v1/events` while the actual registered route is `/api/v1/events` (or vice versa), causing tests to pass against a mock but fail against the real server, or causing the plan to silently under-specify the route and have two plans disagree.

**Why it happens:** `ROADMAP.md`'s prose uses `/v1/...` while every existing route in `server.go` uses `/api/v1/...`; nobody has yet reconciled this (see Gap 3 in the Summary).

**How to avoid:** The planner must make an explicit, single decision (recorded in the plan, not left implicit) and use that exact path string in every task, every test assertion, and the plan-checker's must-haves.

## Code Examples

### SSE reconnect resume via Last-Event-ID (client side, machine daemon)

```go
// Source: WHATWG EventSource / HTML Living Standard reconnection semantics
// (Last-Event-ID header on subsequent connections after a `id:` field was
// received) — standard behavior, adapted to a manual Go HTTP client since
// this project intentionally avoids browser-oriented SSE client libraries.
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

		tlsCfg, err := buildPushTLSConfig(cfg.EnrollmentCertPath, cfg.EnrollmentKeyPath, cfg.OrgCACertPath)
		if err != nil {
			time.Sleep(backoff)
			continue
		}
		client := &http.Client{Transport: &http.Transport{TLSClientConfig: tlsCfg}}

		resp, err := client.Do(req)
		if err != nil {
			time.Sleep(backoff)
			backoff = min(backoff*2, maxBackoff)
			continue
		}
		backoff = time.Second // reset on successful connect

		scanEvents(resp.Body, func(id string, data []byte) {
			var env corpus.PushEnvelope
			if json.Unmarshal(data, &env) == nil {
				onEvent(env, id)
				lastEventID = id
			}
		})
		resp.Body.Close()
		// Connection closed (server restart, network blip) — loop reconnects
		// with the last-seen event id.
	}
}
```

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|------------------|---------------|--------|
| Milestone-research's inbound `push_receiver.go` HTTP server + aggregator-dials-out `fanout.go` | Machine-initiated outbound SSE subscribe | Decided sometime between the 2026-06-30 milestone research and the final `REQUIREMENTS.md`/`ROADMAP.md` (PUSH-04's exact wording: "outbound long-lived SSE stream (NAT-transparent)") | No inbound port needed on any enrolled machine (dev laptops behind NAT/VPN work fine); the aggregator becomes the only party that must be reachable, which it already must be for the existing `POST /api/v1/push` |
| `w.(http.Flusher)` type assertion for streaming responses | `http.NewResponseController(w).Flush()` | Go 1.20 (2023); this project is pinned to Go 1.25.0, well past the cutover | The old pattern still works but is considered legacy; `ResponseController` is the documented current stdlib idiom and handles wrapped `ResponseWriter`s (e.g. from middleware) more robustly |

**Deprecated/outdated:**
- The original `internal/aggregate/fanout.go` design from `.planning/research/ARCHITECTURE.md` (aggregator POSTs to each machine's `ReceiveListenAddr`) — superseded by the SSE-subscribe model; do not resurrect it.

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|---------------|
| A1 | The route prefix should stay `/api/v1/...` (not bare `/v1/...`) for consistency with existing routes | Summary Gap 3, Pitfall 4 | Low — either choice is internally consistent as long as it's applied uniformly; wrong guess just means a find-replace across the plan before execution |
| A2 | The org public key should be distributed via a new `GET /api/v1/org-key` endpoint rather than folded into the existing `/api/v1/enroll` response | Summary Gap 1 | Medium — if the planner instead extends `handleEnroll`'s response struct, that's equally valid and arguably simpler (one round trip instead of two), but loses the independent-rotation-friendliness a dedicated endpoint gives for the hardening-band's future HARD-06 (dual-key rotation) |
| A3 | `internal/aggregate/signer.go` should call a NEW exported `corpus.SignEnvelopeWithIssuer` rather than duplicate `canonicalSigningInput` locally | Don't Hand-Roll | Low-Medium — if the planner instead keeps a private copy inside `internal/aggregate`, functionality is identical today but the two implementations could silently drift on a future schema change; extending `corpus.signer.go` is the safer default given PUSH-01's history |
| A4 | AGG-04's "Complete" status in `REQUIREMENTS.md`/`STATE.md` referring to "re-signs fan-out envelopes with the org key" is stale/aspirational and no org-resign code actually exists yet | Summary Gap 2 | Medium — verified by direct reading of `fleet.go`/`push_handler.go`/`ca.go`/`config.go` (no signer.go file, no OrgSigningKeyPath field in aggregate.Config, no org-key endpoint) — this is the strongest-grounded assumption in this document since it's a direct absence-of-code finding, not an inference |
| A5 | 50 concurrent goroutines means 50 concurrent DELIVERY operations across all subscribers, not a cap on subscriber COUNT | Pattern 2 | Low — this is the only reading consistent with "a saturated pool logs a skip-and-timeout for the delayed subscriber" (SC-3's wording implies per-subscriber delivery attempts compete for the pool, not that only 50 machines total can ever subscribe) |

**If this table is empty:** N/A — see entries above; none are HIGH-risk-if-wrong, all are structurally reversible during planning/plan-check.

## Open Questions

1. **Should `/api/v1/org-key` require mTLS (`requireClientCert`) or be public like `/api/v1/ca.crt`?**
   - What we know: `ca.crt` is deliberately unauthenticated (pre-enrollment machines need it before they have a cert). The org signing key is different — it's only ever needed by an ALREADY-enrolled machine (post-mTLS-trust).
   - What's unclear: whether there's value in also exposing it pre-enrollment (e.g., to let an operator sanity-check the org key out-of-band the same way the CA fingerprint is checked).
   - Recommendation: gate it behind `requireClientCert` (only enrolled, non-revoked machines can fetch it) — this is the more conservative default and matches `whoami`'s and `push`'s existing auth posture; nothing in the requirements calls for pre-enrollment access to the org signing key.

2. **How should the in-memory ring buffer's retention window/size be chosen, and should it be configurable?**
   - What we know: `ingest_guards.go` already establishes the convention of a hardcoded package-local constant for a similar bound (`maxPushEnvelopeAgeSec = 900`), with an explicit comment that "no per-org configurability has been requested this phase."
   - What's unclear: whether the SAME reasoning applies here, or whether fan-out ring size should scale with expected event VOLUME rather than TIME (a busy fleet could fill a time-bounded ring faster than a time-based eviction assumes).
   - Recommendation: mirror the existing convention — a hardcoded constant (e.g. `fanoutRingCapacity = 500` events, count-bounded not time-bounded, since event arrival rate is unpredictable and a count bound gives a hard memory ceiling) — and treat "should this be configurable" as a hardening-band question, matching the pattern already set by `maxPushEnvelopeAgeSec`.

3. **Does the SSE client (machine side) need to persist `lastEventID` across process restarts, or is in-memory-per-process sufficient for this phase?**
   - What we know: Phase 34 explicitly scopes PUSH-04 as transport-only; Phase 35 owns verification/actuation and (per its own SC-1) a DURABLE nonce store. It's ambiguous whether "resumes via Last-Event-ID" (PUSH-04's exact wording) is satisfied by an in-process-only variable that resets to empty on every daemon restart (falling back to "no replay, just live-stream from now" after a restart) or whether it needs to survive a `beekeeper catalogs daemon` restart.
   - What's unclear: SC-1's test only needs to prove "auto-reconnects... without missing events" for a live-process disconnect/reconnect (e.g., a simulated TCP drop), which an in-memory variable satisfies. A machine-process RESTART losing its last-event-id and just resuming live (accepting it may miss the gap, covered by `/api/v1/state` if the gap is large) seems acceptable for THIS phase, since durable state is explicitly Phase 35's territory (bbolt).
   - Recommendation: keep `lastEventID` in-memory (a package-local var or struct field) for this phase; do not add a new sidecar file. If the planner wants belt-and-suspenders, note it as a candidate for the Phase 35 durable-store work rather than building parallel persistence here.

## Environment Availability

No new external tool/service dependency is introduced by this phase — SSE fan-out, the bounded pool, and the state-snapshot endpoint are all implemented with Go stdlib plus already-vendored packages. Skipping this section's table per the "skip if no external dependencies" guidance; the existing aggregator TLS/mTLS environment (already validated in Phase 32) is unchanged.

## Validation Architecture

### Test Framework
| Property | Value |
|----------|-------|
| Framework | Go stdlib `testing` (`go test ./internal/aggregate/... ./internal/corpus/... ./cmd/beekeeper/...`) — matches every prior phase in this milestone |
| Config file | none — Go's built-in test runner; no separate config |
| Quick run command | `go test ./internal/aggregate/... -run TestSSE -v` (or the specific new test names once written) |
| Full suite command | `go test ./... -count=1` |

### Phase Requirements → Test Map
| Req ID | Behavior | Test Type | Automated Command | File Exists? |
|--------|----------|-----------|-------------------|-------------|
| AGG-05 | SSE handler emits an event for a confirmed push; a `Last-Event-ID` reconnect within ring capacity replays without gaps | integration (httptest.NewTLSServer) | `go test ./internal/aggregate/ -run TestSSEFanoutReconnectGapFree -v` | ❌ Wave 0 |
| AGG-05 | Reconnect with a `Last-Event-ID` OLDER than the ring's retention triggers a resync signal (not silent data loss) | integration | `go test ./internal/aggregate/ -run TestSSEFanoutStaleLastEventIDTriggersResync -v` | ❌ Wave 0 |
| AGG-05 (SC-3) | Fan-out pool caps concurrent delivery at 50; a deliberately-stalled subscriber logs skip-and-timeout WITHOUT blocking (a) other subscribers' delivery, (b) a concurrent `POST /api/v1/push` | integration/adversarial | `go test ./internal/aggregate/ -run TestFanoutPoolBoundedSaturationDoesNotBlock -v` | ❌ Wave 0 |
| AGG-05 (SC-2) | Two subscribers receive the SAME logical event but with DIFFERENT nonces in their respective `SigningBlock`; both independently verify against the org public key | unit | `go test ./internal/aggregate/ -run TestFanoutFreshNoncePerMachine -v` | ❌ Wave 0 |
| AGG-06 | `GET /api/v1/state` returns a body whose signature verifies against the org public key | unit | `go test ./internal/aggregate/ -run TestStateSnapshotSigned -v` | ❌ Wave 0 |
| AGG-06 (SC-5) | A snapshot after N>ring-capacity pushes contains the CURRENT outcome for every known indicator (not a replay log) — proves "catches up without replaying individual push events" | integration | `go test ./internal/aggregate/ -run TestStateSnapshotCatchUpNoEventReplay -v` | ❌ Wave 0 |
| PUSH-04 | Machine-side SSE client reconnects and resumes after a simulated connection drop, with zero events missed for a gap smaller than ring capacity | integration | `go test ./internal/corpus/ -run TestSSESubscribeReconnectResumesLastEventID -v` | ❌ Wave 0 |
| PUSH-06 (SC-4) | With `cfg.Push == nil` or `AggregatorURL == ""`, `runCatalogsSync` still calls `catalog.SyncConditional` — a REGRESSION test proving zero new code changed this path | unit | `go test ./cmd/beekeeper/ -run TestOfflineFallbackSyncConditionalUnaffectedByPushConfig -v` | ❌ Wave 0 (likely already implicitly covered by existing catalogs_daemon_test.go — verify before writing a new one, to avoid duplicate coverage) |
| Gap 1 (org key distribution) | `GET /api/v1/org-key` returns the hex-encoded key that matches the private key loaded from `OrgSigningKeyPath`; unauthenticated request is rejected (401) | unit | `go test ./internal/aggregate/ -run TestOrgKeyEndpointRequiresClientCert -v` | ❌ Wave 0 |

### Sampling Rate
- **Per task commit:** the specific new test(s) for that task, e.g. `go test ./internal/aggregate/ -run TestFanoutPoolBoundedSaturationDoesNotBlock -v`
- **Per wave merge:** `go test ./internal/aggregate/... ./internal/corpus/... ./cmd/beekeeper/... -count=1`
- **Phase gate:** `go test ./... -count=1` full suite green before `/gsd-verify-work`

### Wave 0 Gaps
- [ ] `internal/aggregate/subscribers_test.go` — new file, covers the subscriber registry + semaphore-bounded broadcast + ring buffer (AGG-05, SC-2, SC-3)
- [ ] `internal/aggregate/state_handler_test.go` — new file, covers AGG-06/SC-5
- [ ] `internal/aggregate/signer_test.go` — new file, covers per-subscriber fresh-nonce re-signing
- [ ] `internal/corpus/sse_client_test.go` — new file, covers PUSH-04's reconnect/resume behavior (machine side)
- [ ] Verify (do not assume) that an existing `cmd/beekeeper/catalogs_daemon_test.go` test already proves SC-4's "no new code" claim; if not, add ONE regression test rather than new gating logic

## Security Domain

### Applicable ASVS Categories

| ASVS Category | Applies | Standard Control |
|---------------|---------|-----------------|
| V2 Authentication | yes | mTLS client-cert auth via existing `requireClientCert` middleware, applied to the two new routes exactly as `whoami`/`push` already are |
| V3 Session Management | yes (SSE connection lifecycle, not a traditional session) | `ctx.Done()` on the request context is the sole trigger for subscriber deregistration; no separate session token/cookie is introduced |
| V4 Access Control | yes | Only enrolled, non-revoked machines (checked the same way `handlePush` already checks `s.store.Get`/`s.store.IsRevoked`) may open an SSE subscription or fetch a state snapshot |
| V5 Input Validation | n/a (fan-out path has no new client-supplied input beyond the existing, already-validated `Last-Event-ID` header, which must be treated as untrusted string input — bound its length and reject anything that isn't a plausible integer sequence id before using it as a ring-buffer index) | Bounds-check `Last-Event-ID` the same defensive way `push_parser.go` bounds-checks the push body |
| V6 Cryptography | yes | Ed25519 signing (org key) — reuse `crypto/ed25519` + `canonicalSigningInput`-derived logic; never hand-roll a signature scheme |

### Known Threat Patterns for this phase's stack

| Pattern | STRIDE | Standard Mitigation |
|---------|--------|---------------------|
| A revoked machine's still-open SSE connection continuing to receive fan-out after revocation | Elevation of Privilege / Access Control gap | Check `s.store.IsRevoked(cn)` not only at connect time but periodically (or on every broadcast dispatch) so a mid-session revocation takes effect promptly — the existing `handleWhoami`/`handlePush` pattern only checks at request time, but an SSE connection is long-lived, so this phase must decide whether to re-check per-broadcast (recommended) or accept a revocation-to-effect lag bounded by connection lifetime |
| Malformed/adversarial `Last-Event-ID` header used to probe or crash the ring-buffer lookup (e.g. huge string, non-numeric, negative) | Denial of Service | Bound the header's length before parsing; fail closed (treat as "no valid Last-Event-ID", i.e. behave as first-connect) on any parse failure, mirroring `envelopeFresh`'s fail-closed-on-unparseable-timestamp pattern in `ingest_guards.go` |
| One slow/malicious subscriber intentionally never draining its channel, aiming to exhaust the semaphore pool and starve other subscribers | Denial of Service | Pattern 2's bounded semaphore + timeout already mitigates this structurally — a single slow reader can occupy at most 1 of 50 slots for at most `skipTimeout`, never more |
| A relay/MITM attempting to replay a captured fan-out envelope to a DIFFERENT machine than it was signed for | Tampering / Spoofing | Fresh-nonce-per-machine (Pattern 3) plus the receiver's OWN future nonce-tracking (Phase 35) bounds this; this phase's contribution is ensuring the nonce is genuinely unique per recipient, not shared |

## Sources

### Primary (HIGH confidence — direct codebase reading)
- `internal/aggregate/server.go` — full file: TLS config, route registration, `requireClientCert`, `handleEnroll`/`handleWhoami` response shapes
- `internal/aggregate/push_handler.go` — full file: the exact 9-step ingestion pipeline order, where fan-out must hook in (after `s.fleet.Record`)
- `internal/aggregate/ingest_guards.go` — full file: `signingBlockComplete`, `envelopeFresh`, `seenNonceSet` — the fail-closed/bounded-constant conventions this phase must mirror
- `internal/aggregate/fleet.go` — full file: `FleetStore`, `indicatorKey`, confirms NO existing `Snapshot()` method (must be added)
- `internal/aggregate/ratelimit.go`, `store.go`, `ca.go`, `config.go` — confirm no `OrgSigningKeyPath` field, no signer.go, no org-key endpoint exist yet
- `internal/corpus/signer.go`, `verify_envelope.go`, `push_client.go`, `enroll_flow.go` — full files: `canonicalSigningInput`, `SignEnvelope`, `VerifyEnvelopeSignature`, the three-key model's actual shipped shape, and confirmation that `handleEnroll`'s response has no org-key field
- `internal/corpus/types.go` — `PushEnvelope`/`SigningBlock`/`EnvelopeSignature` field shapes
- `internal/policy/corroboration.go`, `types.go` — `CorroborateOutcome`, `ConfidenceTier` values ("watch"/"enforce"), `DefaultCorroborationThresholds`
- `internal/config/config.go` — `PushConfig`/`AggregateConfig` struct fields, confirms `OrgSigningKeyPath` exists in config but is NOT yet wired through `cmd/beekeeper/aggregate.go`
- `cmd/beekeeper/aggregate.go`, `catalogs_daemon.go` — confirm the CLI-to-package config mapping gap, and confirm SC-4's "no new code" claim is already true in shipped code
- `.planning/phases/33-push-client-aggregator-ingestion-corroboration-action-hint-f/33-CONTEXT.md` — locked O-1..O-8 decisions establishing the invariant style (in-memory-only stores this phase, hardcoded constants over new config fields, fail-closed defaults) that Phase 34 should carry forward
- `.planning/REQUIREMENTS.md`, `.planning/ROADMAP.md`, `.planning/STATE.md` — exact requirement/SC wording, phase traceability, and the AGG-04 "Complete" status discrepancy (Assumption A4)
- `go.mod` — confirms `golang.org/x/time v0.15.0` (direct) and `golang.org/x/sync v0.20.0` (indirect) are the only relevant existing deps; no SSE library present

### Secondary (MEDIUM confidence — prior milestone-wide research, partially superseded)
- `.planning/research/ARCHITECTURE.md` (2026-06-30, pre-Phase-32) — useful for the ORIGINAL rationale (why SSE over NATS/MQTT/WebSocket/Redis) but its component-level design (inbound `push_receiver.go`, `fanout.go` dialing out) is SUPERSEDED by the SSE-subscribe model that the final `REQUIREMENTS.md` locked in; treat its "System Overview" diagram as historical context, not current design
- `.planning/research/SUMMARY.md` (2026-06-30, pre-Phase-32) — its Phase 34 section ("Delivers") correctly anticipated SSE fan-out, bounded pool, and state snapshot at a high level and is consistent with this document's recommendations; its per-file component list (`internal/aggregate/signer.go`, `fanout.go`) is directionally right but the exact function names/signatures should follow THIS document's grounding in actual shipped Phase 32/33 code, not the pre-implementation sketch

### Tertiary (LOW confidence)
- General SSE/EventSource reconnection semantics (WHATWG HTML Living Standard `Last-Event-ID` behavior) — well-established web-platform knowledge, applied here to a non-browser Go client; the semantics (send `Last-Event-ID` on reconnect, server may replay or tell client to resync) are standard but this project's exact resync-signal shape (`event: resync`) is this research's own recommendation, not a spec requirement

## Metadata

**Confidence breakdown:**
- Standard stack: HIGH — zero new external deps, all patterns are stdlib + already-vendored, verified against go.mod directly
- Architecture: HIGH — grounded in full reads of every relevant existing file; the SSE-subscribe (vs. dial-out) model is confirmed by REQUIREMENTS.md's PUSH-04 literal wording
- Pitfalls: HIGH — each pitfall is either a documented convention already established in Phase 32/33 code (nonce/replay, fail-closed bounds) or a standard concurrent-Go correctness issue (lock-held-during-slow-IO) with a well-known fix
- Gaps (org-key distribution, route prefix, AGG-04 status) — HIGH confidence that the gaps EXIST (verified by absence-of-code reading); MEDIUM confidence on the RECOMMENDED closure approach (Assumptions A1/A2), since these are genuinely open design choices, not verifiable facts

**Research date:** 2026-07-06
**Valid until:** 30 days (stable Go stdlib patterns; the main risk to freshness is if Phase 35 planning reveals different assumptions about what "transport only" should hand off, which would ripple back into this phase's scope)
