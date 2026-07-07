---
phase: 34-aggregator-fan-out-outbound-sse-org-re-sign-bounded-pool-sta
reviewed: 2026-07-07T00:00:00Z
depth: standard
files_reviewed: 24
files_reviewed_list:
  - cmd/beekeeper/aggregate.go
  - cmd/beekeeper/main.go
  - internal/aggregate/config.go
  - internal/aggregate/events_handler.go
  - internal/aggregate/fleet.go
  - internal/aggregate/push_handler.go
  - internal/aggregate/server.go
  - internal/aggregate/signer.go
  - internal/aggregate/state_handler.go
  - internal/aggregate/subscribers.go
  - internal/config/config.go
  - internal/corpus/push_client.go
  - internal/corpus/signer.go
  - internal/corpus/sse_client.go
  - internal/aggregate/events_handler_test.go
  - internal/aggregate/fleet_test.go
  - internal/aggregate/org_key_test.go
  - internal/aggregate/push_handler_test.go
  - internal/aggregate/signer_test.go
  - internal/aggregate/state_handler_test.go
  - internal/aggregate/subscribers_test.go
  - internal/config/config_test.go
  - internal/corpus/signer_test.go
  - internal/corpus/sse_client_test.go
findings:
  critical: 1
  warning: 5
  info: 2
  total: 8
status: fixed
resolution: All 6 in-scope findings (CR-01 BLOCKER + WR-01..WR-05) fixed & verified 2026-07-07. Commits 225741a (CR-01), 70c364c (WR-01), dd057cb (WR-03), f0df00b (WR-02), 6706072 (WR-04), 1ed6513 (WR-05). The 2 INFO items were left out of scope. Fixes confirmed present by gsd-verifier (34-VERIFICATION.md, status passed) with dedicated regression tests.
---

# Phase 34: Code Review Report

**Reviewed:** 2026-07-07
**Depth:** standard
**Files Reviewed:** 24
**Status:** issues_found

## Summary

This phase turns the aggregator into an *originator* of signed data over long-lived
SSE connections, so the concurrency and fail-closed properties of the fan-out path
are the whole ballgame. Most of the security posture is solid: every new route
(`/api/v1/org-key`, `/api/v1/events`, `/api/v1/state`) is behind `requireClientCert`
mTLS *and* an additional enrolled/non-revoked gate; the org re-sign path routes
through the single canonical `corpus.SignEnvelopeWithIssuer` with a fresh CSPRNG
nonce per call (per-subscriber, never reused); the ring holds only the unsigned
template so no signed copy is ever replayed verbatim; the SSE client keeps
`InsecureSkipVerify=false` with a pinned CA, has no client-side wall-clock timeout,
bounds its line scanner, and is correctly off the `beekeeper check` hot path (hosted
by `catalogs watch`).

However, there is one **BLOCKER**: the fan-out dispatch can send on a *closed*
channel, which panics an un-recovered background goroutine and crashes the entire
aggregator process. For the first phase that holds long-lived SSE connections, a
client disconnecting during a broadcast — the single most common event in this
system — is a remote, unauthenticated-in-timing crash / DoS. Several warnings
follow around the same lifecycle (double-register, stale in-memory revocation,
replay/register gap) plus a missing slowloris guard and an unauthenticated-replay
gap in the signed state snapshot.

## Critical Issues

### CR-01: Fan-out delivery sends on a closed channel → un-recovered panic crashes the aggregator

**File:** `internal/aggregate/subscribers.go:268-272` (send) with `internal/aggregate/subscribers.go:139-149` (close)
**Issue:**
`Broadcast` snapshots `{id, ch}` under the registry mutex, releases the lock, then
dispatches a per-subscriber goroutine that eventually does a non-blocking send:

```go
select {
case ch <- fanoutEvent{seq: seq, env: signed}:
default:
    log.Printf(... "channel full, skipping delivery" ...)
}
```

The `select`/`default` guards against a *full* channel, but not a *closed* one. Per
the Go spec, "a send on a closed channel proceeds by causing a run-time panic" —
and this is true inside a `select` as well. `Deregister` (called from
`handleEvents`' `defer`) closes the channel:

```go
delete(r.subs, machineID)
close(ch)   // subscribers.go:148
```

Race (extremely common — every SSE client disconnect):

1. `Broadcast` snapshots `ch` for machine `M`, unlocks, spawns goroutine `G`.
2. `M`'s `handleEvents` goroutine sees `ctx.Done()` (client disconnects) and its
   `defer Deregister(M)` closes `ch`.
3. `G` acquires a pool slot, passes `isRevoked`, signs, then executes
   `ch <- fanoutEvent{...}` on the now-closed `ch` → **panic**.

The 200ms `fanoutSkipTimeout` window in `dispatch` (subscribers.go:78-86) makes the
race *wider*, not narrower: the goroutine can sit waiting for a pool slot while the
client disconnects, then send into a closed channel. Because `G` is spawned with a
bare `go func()` (subscribers.go:255) — NOT inside the `http.Server`'s per-request
goroutine — Go's built-in HTTP panic recovery does **not** apply. There is no
`recover` anywhere on this path, so the panic takes down the whole process. This
violates the phase's fail-closed / availability posture: a single disconnecting (or
same-CN reconnecting, see WR-01) subscriber can crash the aggregator for the entire
fleet.

**Fix:** Do not close the delivery channel in `Deregister`; let the receiver
goroutine exit on `ctx.Done()`/closed-channel-free logic and let GC reclaim the
channel. Coordinate liveness with a per-subscriber `done` channel and select on it,
so a send never targets a closed channel:

```go
type subscriber struct {
    ch   chan fanoutEvent
    done chan struct{} // closed by Deregister instead of ch
}

// Deregister:
delete(r.subs, machineID)
close(sub.done) // never close sub.ch

// delivery in Broadcast:
select {
case ch <- fanoutEvent{seq: seq, env: signed}:
case <-done:
    // subscriber gone — drop, no panic
default:
    log.Printf(..."channel full, skipping delivery"...)
}
```

Closing `done` (not `ch`) is safe against concurrent senders; the `<-done` case
makes the send a no-op after deregistration. Add a regression test that broadcasts
concurrently with Deregister under `-race`.

## Warnings

### WR-01: `Register` overwrites an existing channel without closing it — same-CN reconnect drops the live connection and widens CR-01

**File:** `internal/aggregate/subscribers.go:128-135`
**Issue:** `Register(machineID)` unconditionally creates a new channel and assigns
`r.subs[machineID] = ch`, discarding any prior channel for the same CN. A machine
CN identifies the *machine*, and a machine can legitimately hold two SSE
connections (e.g. reconnect before the old TCP teardown completes, or two agent
processes). Sequence:

1. Conn A: `Register(cn)` → `subs[cn] = chA`.
2. Conn B: `Register(cn)` → `subs[cn] = chB` (chA orphaned, never closed).
3. Conn A disconnects → `Deregister(cn)` closes **chB** (the map now points at chB)
   and deletes the entry. Conn B's receive loop sees a closed channel and exits —
   the *live* connection is killed by the *old* connection's teardown.

This also compounds CR-01: `Broadcast` goroutines holding `chB` from a snapshot can
now send into the closed `chB`.
**Fix:** Key subscribers by a unique per-connection token (or a `(cn, connSeq)`
pair) rather than by CN alone, or explicitly close/evict the prior channel under the
same lock and have each handler only deregister the exact channel instance it
registered. Combine with the `done`-channel fix from CR-01.

### WR-02: Per-dispatch revocation re-check reads the stale in-memory store — CLI `aggregate revoke` does not stop a mid-stream subscriber

**File:** `internal/aggregate/subscribers.go:257` (`if r.isRevoked(id)`), `cmd/beekeeper/aggregate.go:271-279` (revoke writes disk), `internal/aggregate/store.go:160-165`
**Issue:** The doc comments (subscribers.go:112-114, 226-227) claim a machine
"revoked mid-stream is skipped and deregistered, per-dispatch" so that "a mid-stream
revocation takes effect promptly." But `isRevoked` is bound to the running server's
**in-memory** `Store` loaded once at `Start()` (server.go:202). The only revocation
mechanism, `beekeeper aggregate revoke`, loads a *separate* `Store` from disk in a
*separate* process and writes the file (aggregate.go:271-279); the running server
never reloads it (the revoke command's own help text says "after the aggregator
reloads — or on the next restart"). So the per-dispatch re-check can only ever fire
for an in-process revocation, of which there is none. The advertised "mid-stream
revocation stops the stream" invariant does not hold for the actual revocation path
— a revoked machine keeps receiving fan-out (and re-signed org data) until the
aggregator restarts.
**Fix:** Either wire an in-process revocation trigger (admin endpoint or file-watch
reload of the enrolled-machines store) so the in-memory `Store` observes CLI
revocations, or downgrade the comments to state the true behavior (effective only on
restart) so the invariant is not relied upon downstream. Given this is a security
control on a long-lived signed stream, the reload path is the preferable fix.

### WR-03: Replay/Register gap in `handleEvents` drops events broadcast during the connect handshake — breaks the "gap-free replay" invariant

**File:** `internal/aggregate/events_handler.go:103-132`
**Issue:** `ReplayFrom(id)` (line 104) and `Register(cn)` (line 132) take the
registry lock separately. Between `ReplayFrom` returning (having replayed up to the
ring's current max seq `N`) and `Register` completing, a `Broadcast` can append seq
`N+1` and dispatch it to the *currently registered* subscribers — which does not yet
include this connection. The event is therefore neither replayed nor delivered live.
On a connection that stays up, `N+1` is silently lost; the client's `lastEventID`
stays at `N` and only recovers `N+1` if it later reconnects (still within ring
retention). The handler's own doc (events_handler.go:61-64) promises a "gap-free"
replay, which this window violates.
**Fix:** Make replay-and-register atomic: add a registry method that, under a single
`mu` hold, snapshots the replay tail AND inserts the subscriber channel, so no
broadcast can slip into the gap. Deliver the replay tail to the channel (or return
it alongside the registered channel) rather than writing replay frames before
registering.

### WR-04: No `ReadHeaderTimeout`/`ReadTimeout` on the aggregator `http.Server` — slowloris / connection exhaustion on a server that holds long-lived streams

**File:** `internal/aggregate/server.go:225-229`
**Issue:** The `http.Server` is constructed with only `Addr`, `Handler`, and
`TLSConfig`. With no `ReadHeaderTimeout` (gosec G112), a client can open a TLS
connection and dribble request headers indefinitely, tying up a connection/goroutine
with no upper bound. This matters more here than on a typical service because the
aggregator is explicitly designed to hold many long-lived connections, so the pool
of available connections/goroutines is the scarce resource an attacker targets. The
prompt calls out slowloris/connection-exhaustion resistance specifically.
**Fix:** Set a bounded `ReadHeaderTimeout` (and `ReadTimeout` for non-stream routes;
SSE needs an unbounded *write*/idle lifetime, not read):

```go
srv := &http.Server{
    Addr:              cfg.effectiveListenAddr(),
    Handler:           mux,
    TLSConfig:         tlsCfg,
    ReadHeaderTimeout: 10 * time.Second,
}
```

### WR-05: Signed `/api/v1/state` snapshot has no freshness binding — a captured signed body replays as "current" indefinitely

**File:** `internal/aggregate/state_handler.go:61-68`
**Issue:** The org signature is computed over `json.Marshal(entries)` only
(line 61). `IssuedAt` (line 67) is outside the signed bytes and there is no nonce or
timestamp committed to the signature. A receiver that verifies `ed25519.Verify(orgPub,
entries, sig)` therefore cannot detect a stale/replayed snapshot: an old signed
`entries` body remains verifiable forever, and its `IssuedAt` can be rewritten to any
value without breaking the signature. Contrast the fan-out envelope path, which
deliberately commits nonce + issuedAt into `canonicalSigningInput` for exactly this
reason. This is the AGG-06 catch-up backstop, so a downgraded/stale watchlist here
silently rolls a machine back to weaker corroboration state.
**Fix:** Include `IssuedAt` (and optionally a nonce) in the signed bytes, e.g. sign
over a small canonical struct `{entries, issued_at}` rather than over `entries`
alone, and have the receiver reject snapshots older than a bound. Document the exact
canonical bytes the client must reconstruct.

## Info

### IN-01: Replay-path signing failure silently skips the event, creating a hidden gap

**File:** `internal/aggregate/events_handler.go:121-124`
**Issue:** During Last-Event-ID replay, a `signFanoutEnvelope` error does
`continue`, silently dropping that event from the replayed tail while later events
still flow — a hidden, un-signalled gap in an otherwise "gap-free" replay. Signing
failure is near-impossible with a loaded Ed25519 key, but if it ever happens the
client has no way to know it missed an event mid-replay.
**Fix:** On a replay signing error, emit the `event: resync` frame (as the aged-out
path does) and stop replay, forcing the client to catch up via `/api/v1/state`
rather than proceeding with a silent hole.

### IN-02: `Broadcast` spawns one goroutine per subscriber before the semaphore gate

**File:** `internal/aggregate/subscribers.go:253-275`
**Issue:** Each broadcast spawns `len(snapshot)` goroutines that then contend on the
bounded pool semaphore; the delivery *work* is correctly capped at
`maxFanoutConcurrency`, but the transient goroutine count is `pushes × subscribers`,
each living up to `fanoutSkipTimeout`. This is bounded and not a correctness bug (and
raw throughput is out of v1 review scope), but the goroutine-per-subscriber-per-push
fan-out is worth folding into the pool (submit closures to a fixed worker set) if
subscriber counts grow.
**Fix:** Optional — feed delivery closures to a fixed worker pool draining the
semaphore instead of spawning a fresh goroutine per subscriber per broadcast.

---

_Reviewed: 2026-07-07_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
