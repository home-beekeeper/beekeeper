// subscribers.go — the aggregator's SSE fan-out subscriber registry (AGG-05).
//
// This file owns the load-bearing concurrency correctness for fan-out:
//   - a bounded (maxFanoutConcurrency) worker pool that never blocks the
//     ingest path or other subscribers on a slow/hung reader;
//   - a count-bounded ring buffer for Last-Event-ID replay (hard memory
//     ceiling — no unbounded growth, see 34-RESEARCH.md Pitfall 2);
//   - Broadcast (34-02 Task 2) which snapshots the subscriber list under the
//     registry mutex, releases it, THEN dispatches per-subscriber delivery —
//     the mutex is never held during signing or channel I/O.
package aggregate

import (
	"crypto/ed25519"
	"log"
	"sync"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
)

// fanoutRingCapacity is the O-2-style (locked, hardcoded) count-bounded
// Last-Event-ID replay ring size. Count-bounded, NOT time-bounded, per
// 34-RESEARCH.md Pitfall 2: event arrival rate is unpredictable, so a count
// bound gives a hard memory ceiling regardless of fleet activity. Oldest
// entries are evicted first. A reconnecting subscriber whose last-seen id has
// aged out of the ring is told to resync via /api/v1/state (AGG-06) instead.
//
// maxFanoutConcurrency is the SC-3 (locked) cap on concurrent per-subscriber
// delivery goroutines across ALL subscribers combined — NOT a cap on
// subscriber/machine count. A saturated pool skips-and-logs rather than
// blocking the broadcaster or any other subscriber.
//
// fanoutSkipTimeout is how long a delivery attempt waits for a free pool slot
// before giving up and logging a skip. subscriberChanBuffer is the per-
// subscriber channel buffer depth; a full channel (slow reader) is a
// non-blocking skip, never a block.
//
// None of these are new config fields — mirrors ingest_guards.go's
// maxPushEnvelopeAgeSec convention (package-local const, no per-org
// configurability requested this phase).
const (
	fanoutRingCapacity   = 500
	maxFanoutConcurrency = 50
	fanoutSkipTimeout    = 200 * time.Millisecond
	subscriberChanBuffer = 8
)

// fanoutEvent is the ring/channel carrier for one fan-out broadcast.
//
// The ring buffer holds the UNSIGNED template envelope (env.Signing == nil):
// it is not tied to any one recipient's nonce. The SIGNED, per-recipient copy
// (a fresh nonce for that specific machine) exists only transiently, on a
// subscriber's delivery channel — see Broadcast (Task 2).
type fanoutEvent struct {
	seq uint64
	env corpus.PushEnvelope
}

// fanoutPool bounds concurrent per-subscriber delivery at maxFanoutConcurrency
// using a buffered channel as a semaphore (stdlib only, zero new deps — see
// 34-RESEARCH.md Pattern 2).
type fanoutPool struct {
	sem chan struct{}
}

// newFanoutPool constructs a fanoutPool sized at maxFanoutConcurrency.
func newFanoutPool() *fanoutPool {
	return &fanoutPool{sem: make(chan struct{}, maxFanoutConcurrency)}
}

// dispatch runs deliver for subID if a semaphore slot is acquired within
// fanoutSkipTimeout. If the pool is saturated for the full timeout, dispatch
// logs a skip-and-timeout line naming subID and returns WITHOUT running
// deliver — it never blocks the caller beyond fanoutSkipTimeout and never
// blocks on behalf of any other subscriber.
func (p *fanoutPool) dispatch(subID string, deliver func()) {
	select {
	case p.sem <- struct{}{}:
		defer func() { <-p.sem }()
		deliver()
	case <-time.After(fanoutSkipTimeout):
		log.Printf("aggregate: fan-out pool saturated, skip-and-timeout for subscriber %s", subID)
	}
}

// subscriberRegistry is the lazily-populated, mutex-guarded registry of live
// SSE subscribers (keyed by the mTLS-verified machine CommonName), the
// count-bounded replay ring, and the bounded fan-out delivery pool.
//
// Lock discipline (34-RESEARCH.md Pitfall 3, mandatory): mu guards ONLY the
// subs map and the ring/ringSeq fields. It must never be held while signing
// an envelope or writing/flushing to a subscriber's channel — those are
// potentially-slow operations that must not stall every other subscriber's
// delivery or the ingest path. Broadcast (Task 2) snapshots the subscriber
// list under mu, releases it, then dispatches.
type subscriberRegistry struct {
	mu      sync.Mutex
	subs    map[string]chan fanoutEvent
	ring    []fanoutEvent
	ringSeq uint64

	pool      *fanoutPool
	orgPriv   ed25519.PrivateKey
	issuer    string
	isRevoked func(string) bool
}

// newSubscriberRegistry constructs an empty subscriberRegistry. orgPriv and
// issuer are used by Broadcast (Task 2) to re-sign a fresh, per-subscriber
// copy of each fanned-out envelope. isRevoked is consulted on every broadcast
// dispatch (not only at connect time) so a mid-stream revocation takes effect
// promptly (34-RESEARCH.md Security Domain threat table).
func newSubscriberRegistry(orgPriv ed25519.PrivateKey, issuer string, isRevoked func(string) bool) *subscriberRegistry {
	return &subscriberRegistry{
		subs:      make(map[string]chan fanoutEvent),
		pool:      newFanoutPool(),
		orgPriv:   orgPriv,
		issuer:    issuer,
		isRevoked: isRevoked,
	}
}

// Register creates (or replaces) a buffered delivery channel for machineID
// and returns it. Mirrors machineRateLimiter's lazy-create-under-lock idiom
// (ratelimit.go).
func (r *subscriberRegistry) Register(machineID string) chan fanoutEvent {
	r.mu.Lock()
	defer r.mu.Unlock()

	ch := make(chan fanoutEvent, subscriberChanBuffer)
	r.subs[machineID] = ch
	return ch
}

// Deregister removes machineID's channel from the registry and closes it.
// A no-op if machineID is not currently registered.
func (r *subscriberRegistry) Deregister(machineID string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	ch, ok := r.subs[machineID]
	if !ok {
		return
	}
	delete(r.subs, machineID)
	close(ch)
}

// appendRing assigns env the next monotonic seq, appends it to the ring, and
// evicts the oldest entries beyond fanoutRingCapacity (hard memory ceiling).
// It returns the assigned seq.
//
// Callers MUST hold r.mu — appendRing does not lock internally (it is called
// from within Register/Broadcast's already-locked sections, mirroring
// seenNonceSet.SeenThenAdd's prune-then-add idiom in ingest_guards.go).
func (r *subscriberRegistry) appendRing(env corpus.PushEnvelope) uint64 {
	r.ringSeq++
	seq := r.ringSeq
	r.ring = append(r.ring, fanoutEvent{seq: seq, env: env})

	if len(r.ring) > fanoutRingCapacity {
		// Evict the oldest entries by copying the retained tail into a fresh,
		// exactly-sized slice — this releases the evicted entries' envelope
		// memory and keeps the backing array bounded at fanoutRingCapacity,
		// rather than merely re-slicing (which would let the underlying
		// array keep growing across the process lifetime).
		trimmed := make([]fanoutEvent, fanoutRingCapacity)
		copy(trimmed, r.ring[len(r.ring)-fanoutRingCapacity:])
		r.ring = trimmed
	}

	return seq
}

// ReplayFrom returns the ring events with seq > lastEventID (a gap-free
// replay tail) along with inRing=true, when lastEventID is not older than
// the ring's oldest retained seq. When lastEventID is older than the oldest
// retained seq (aged out of the count-bounded ring), it returns inRing=false
// so the caller can signal the client to resync via /api/v1/state (AGG-06).
//
// Special case: an empty ring with lastEventID==0 (nothing has ever been
// broadcast, or the aggregator just started) returns (nil, true) — there is
// nothing to replay and nothing has been missed.
func (r *subscriberRegistry) ReplayFrom(lastEventID uint64) ([]fanoutEvent, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.ring) == 0 {
		return nil, lastEventID == 0
	}

	oldest := r.ring[0].seq
	if lastEventID < oldest {
		return nil, false // aged out — caller signals resync
	}

	var tail []fanoutEvent
	for _, ev := range r.ring {
		if ev.seq > lastEventID {
			tail = append(tail, ev)
		}
	}
	return tail, true
}
