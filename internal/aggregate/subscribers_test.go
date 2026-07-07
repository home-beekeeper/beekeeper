package aggregate

// Internal test package (package aggregate, not aggregate_test) so tests can
// exercise the unexported subscriberRegistry, fanoutPool, and ring internals
// directly.

import (
	"crypto/ed25519"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
	"github.com/home-beekeeper/beekeeper/internal/policy"
)

func neverRevoked(string) bool { return false }

// --- subscriberRegistry: Register/Deregister ---

func TestSubscriberRegistryRegisterReturnsDistinctBufferedChannels(t *testing.T) {
	r := newSubscriberRegistry(nil, "org", neverRevoked)

	sub1 := r.Register("m1")
	sub2 := r.Register("m2")

	if sub1.ch == sub2.ch {
		t.Fatal("Register returned the same channel for two distinct machine IDs")
	}
	if cap(sub1.ch) != subscriberChanBuffer {
		t.Errorf("cap(sub1.ch) = %d, want %d", cap(sub1.ch), subscriberChanBuffer)
	}
}

// TestSubscriberRegistryDeregisterRemovesAndSignalsDone verifies CR-01: after
// Deregister the machine is removed from the map and its done channel is
// closed (the teardown signal), while its delivery channel is NOT closed —
// closing ch is precisely the send-on-closed-channel panic CR-01 removes.
func TestSubscriberRegistryDeregisterRemovesAndSignalsDone(t *testing.T) {
	r := newSubscriberRegistry(nil, "org", neverRevoked)

	sub := r.Register("m1")
	r.Deregister(sub)

	r.mu.Lock()
	_, stillPresent := r.subs["m1"]
	r.mu.Unlock()
	if stillPresent {
		t.Error("Deregister did not remove the machine from the subs map")
	}

	select {
	case <-sub.done:
		// expected: done is closed to signal teardown.
	default:
		t.Error("expected sub.done to be closed after Deregister")
	}

	// sub.ch must NOT be closed (CR-01): a closed-channel receive would read
	// back ok=false immediately; instead the buffered channel is simply empty.
	select {
	case v, ok := <-sub.ch:
		t.Errorf("expected sub.ch to be open+empty after Deregister, got value %+v ok=%v", v, ok)
	default:
		// expected: open and empty.
	}
}

func TestSubscriberRegistryDeregisterUnknownMachineIsNoOp(t *testing.T) {
	r := newSubscriberRegistry(nil, "org", neverRevoked)

	// Must not panic (and must not close done) on a subscriber that is not the
	// current registered instance for its id.
	orphan := &subscriber{id: "never-registered", ch: make(chan fanoutEvent), done: make(chan struct{})}
	r.Deregister(orphan)

	select {
	case <-orphan.done:
		t.Error("Deregister closed done for a subscriber that was not registered")
	default:
	}
}

// TestSubscriberRegistrySameCNReconnectSupersedesWithoutDroppingNew verifies
// WR-01: a second Register for the same CommonName tears down the OLD
// subscriber (its done is closed) but leaves the NEW one live, and the old
// connection's later Deregister must NOT evict the new one. A broadcast after
// the reconnect must reach the new subscriber.
func TestSubscriberRegistrySameCNReconnectSupersedesWithoutDroppingNew(t *testing.T) {
	_, orgPriv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	r := newSubscriberRegistry(orgPriv, orgSignerIssuer, neverRevoked)

	old := r.Register("cn")
	fresh := r.Register("cn") // reconnect: supersedes old

	// The old subscriber must have been torn down (done closed).
	select {
	case <-old.done:
	default:
		t.Error("old subscriber's done was not closed on same-CN reconnect")
	}
	// The new subscriber must still be live (done open).
	select {
	case <-fresh.done:
		t.Fatal("new subscriber was torn down by the reconnect")
	default:
	}

	// The old connection's teardown (defer Deregister) must be a no-op for the
	// new subscriber: it must remain the current registered instance.
	r.Deregister(old)
	r.mu.Lock()
	cur, present := r.subs["cn"]
	r.mu.Unlock()
	if !present || cur != fresh {
		t.Fatal("old connection's Deregister evicted the new subscriber")
	}

	// A broadcast after the reconnect must reach the new subscriber.
	outcome := policy.CorroborationOutcome{SourceCount: 2, ConfidenceTier: "enforce"}
	r.Broadcast(testFanoutEnvelope(), outcome)
	recvFanoutEventWithin(t, fresh.ch, 2*time.Second, "reconnected-cn")

	// And the new subscriber must NOT have been superseded/torn down.
	select {
	case <-fresh.done:
		t.Error("new subscriber's done was closed unexpectedly after reconnect")
	default:
	}
}

// --- ring buffer: bounded eviction + ReplayFrom ---

func TestFanoutRingEvictsOldestBeyondCapacity(t *testing.T) {
	r := newSubscriberRegistry(nil, "org", neverRevoked)

	total := fanoutRingCapacity + 50
	for i := 0; i < total; i++ {
		r.mu.Lock()
		r.appendRing(corpus.PushEnvelope{})
		r.mu.Unlock()
	}

	r.mu.Lock()
	ringLen := len(r.ring)
	oldestSeq := r.ring[0].seq
	newestSeq := r.ring[len(r.ring)-1].seq
	r.mu.Unlock()

	if ringLen != fanoutRingCapacity {
		t.Errorf("len(ring) = %d, want %d", ringLen, fanoutRingCapacity)
	}
	// seqs 1..50 were evicted; the oldest retained seq is 51.
	wantOldest := uint64(total-fanoutRingCapacity) + 1
	if oldestSeq != wantOldest {
		t.Errorf("oldest retained seq = %d, want %d", oldestSeq, wantOldest)
	}
	if newestSeq != uint64(total) {
		t.Errorf("newest retained seq = %d, want %d", newestSeq, total)
	}
}

func TestFanoutRingReplayFromAgedOutReportsResync(t *testing.T) {
	r := newSubscriberRegistry(nil, "org", neverRevoked)

	total := fanoutRingCapacity + 50
	for i := 0; i < total; i++ {
		r.mu.Lock()
		r.appendRing(corpus.PushEnvelope{})
		r.mu.Unlock()
	}

	// seq 1 has aged out of the ring (oldest retained is 51).
	events, inRing := r.ReplayFrom(1)
	if inRing {
		t.Error("ReplayFrom(1) reported inRing=true for an id older than the oldest retained seq")
	}
	if events != nil {
		t.Errorf("expected nil events for an aged-out id, got %d", len(events))
	}
}

func TestFanoutRingReplayFromInRangeReturnsGapFreeTail(t *testing.T) {
	r := newSubscriberRegistry(nil, "org", neverRevoked)

	var seqs []uint64
	for i := 0; i < 10; i++ {
		r.mu.Lock()
		seq := r.appendRing(corpus.PushEnvelope{})
		r.mu.Unlock()
		seqs = append(seqs, seq)
	}

	askFrom := seqs[6]
	tail, inRing := r.ReplayFrom(askFrom)
	if !inRing {
		t.Fatal("ReplayFrom reported inRing=false for an in-range id")
	}
	wantCount := len(seqs) - 7
	if len(tail) != wantCount {
		t.Fatalf("len(tail) = %d, want %d", len(tail), wantCount)
	}
	for _, ev := range tail {
		if ev.seq <= askFrom {
			t.Errorf("tail contains seq %d which is <= requested id %d", ev.seq, askFrom)
		}
	}
}

func TestFanoutRingReplayFromEmptyRingWithZeroIDIsGapFree(t *testing.T) {
	r := newSubscriberRegistry(nil, "org", neverRevoked)

	events, inRing := r.ReplayFrom(0)
	if !inRing {
		t.Error("ReplayFrom(0) on an empty ring reported inRing=false, want true")
	}
	if len(events) != 0 {
		t.Errorf("expected no events on an empty ring, got %d", len(events))
	}
}

// TestRegisterWithReplayNoSeamGap verifies WR-03: RegisterWithReplay captures
// the replay tail and registers the subscriber atomically, so the replayed
// seqs and the first live seq form a contiguous, gap-free sequence — an event
// can never fall between "past the replay cursor" and "not yet a live
// subscriber."
func TestRegisterWithReplayNoSeamGap(t *testing.T) {
	_, orgPriv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	r := newSubscriberRegistry(orgPriv, orgSignerIssuer, neverRevoked)
	outcome := policy.CorroborationOutcome{SourceCount: 1, ConfidenceTier: "watch"}

	// Pre-seed the ring with 3 events and no subscribers: seqs 1,2,3.
	for i := 0; i < 3; i++ {
		r.Broadcast(testFanoutEnvelope(), outcome)
	}

	// Join from lastEventID=1: the replay tail must be exactly seqs 2,3.
	sub, tail, inRing := r.RegisterWithReplay("m", 1, true)
	if !inRing {
		t.Fatal("RegisterWithReplay reported inRing=false for an in-range id")
	}
	var seqs []uint64
	for _, ev := range tail {
		seqs = append(seqs, ev.seq)
	}
	if len(seqs) != 2 || seqs[0] != 2 || seqs[1] != 3 {
		t.Fatalf("replay tail seqs = %v, want [2 3]", seqs)
	}

	// A live broadcast after registration must arrive as seq 4 — contiguous
	// with the replay tail (2,3,4), proving no seam gap.
	r.Broadcast(testFanoutEnvelope(), outcome)
	ev := recvFanoutEventWithin(t, sub.ch, 2*time.Second, "m")
	if ev.seq != 4 {
		t.Errorf("first live seq = %d, want 4 (contiguous with replay tail 2,3)", ev.seq)
	}
}

// --- fanoutPool: bounded dispatch ---

func TestFanoutPoolDispatchRunsWhenSlotFree(t *testing.T) {
	p := newFanoutPool()

	ran := false
	p.dispatch("m1", func() { ran = true })

	if !ran {
		t.Error("dispatch did not run deliver when a slot was free")
	}
}

func TestFanoutPoolSaturatedSkipsAndTimesOutWithoutRunningDeliver(t *testing.T) {
	p := newFanoutPool()

	var acquired sync.WaitGroup
	acquired.Add(maxFanoutConcurrency)
	release := make(chan struct{})

	var holders sync.WaitGroup
	for i := 0; i < maxFanoutConcurrency; i++ {
		holders.Add(1)
		go func(id int) {
			defer holders.Done()
			p.dispatch(fmt.Sprintf("holder-%d", id), func() {
				acquired.Done()
				<-release
			})
		}(i)
	}
	acquired.Wait() // all maxFanoutConcurrency slots are now held

	delivered := false
	start := time.Now()
	p.dispatch("saturating-subscriber", func() { delivered = true })
	elapsed := time.Since(start)

	close(release)
	holders.Wait()

	if delivered {
		t.Error("dispatch ran deliver while the pool was saturated; want skip-and-timeout")
	}
	if elapsed < fanoutSkipTimeout {
		t.Errorf("dispatch returned after %v, want >= fanoutSkipTimeout (%v)", elapsed, fanoutSkipTimeout)
	}
}

// --- Broadcast ---

func recvFanoutEventWithin(t *testing.T, ch chan fanoutEvent, d time.Duration, label string) fanoutEvent {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(d):
		t.Fatalf("%s: did not receive a fan-out event within %v", label, d)
		return fanoutEvent{}
	}
}

// TestFanoutBroadcastUsesOutcomeNotSubmitterClaimedValues verifies that
// Broadcast's fanned-out envelope carries the AGGREGATOR'S recomputed
// outcome.ConfidenceTier/SourceCount, never the submitter's claimed env
// values, even when they disagree.
func TestFanoutBroadcastUsesOutcomeNotSubmitterClaimedValues(t *testing.T) {
	_, orgPriv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}

	r := newSubscriberRegistry(orgPriv, orgSignerIssuer, neverRevoked)
	sub := r.Register("m1")

	env := testFanoutEnvelope()
	env.ConfidenceTier = "watch" // submitter-claimed, must be overridden
	env.SourceCount = 1          // submitter-claimed, must be overridden
	outcome := policy.CorroborationOutcome{SourceCount: 3, ConfidenceTier: "enforce"}

	r.Broadcast(env, outcome)

	ev := recvFanoutEventWithin(t, sub.ch, 2*time.Second, "m1")
	if ev.env.ConfidenceTier != outcome.ConfidenceTier {
		t.Errorf("ConfidenceTier = %q, want outcome's %q", ev.env.ConfidenceTier, outcome.ConfidenceTier)
	}
	if ev.env.SourceCount != outcome.SourceCount {
		t.Errorf("SourceCount = %d, want outcome's %d", ev.env.SourceCount, outcome.SourceCount)
	}
}

// TestFanoutFreshNoncePerMachine verifies SC-2: two subscribers receiving
// the SAME logical broadcast get DIFFERENT Signing.Nonce values, and both
// independently verify against the org public key.
func TestFanoutFreshNoncePerMachine(t *testing.T) {
	orgPub, orgPriv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}

	r := newSubscriberRegistry(orgPriv, orgSignerIssuer, neverRevoked)
	sub1 := r.Register("m1")
	sub2 := r.Register("m2")

	outcome := policy.CorroborationOutcome{SourceCount: 2, ConfidenceTier: "enforce"}
	r.Broadcast(testFanoutEnvelope(), outcome)

	ev1 := recvFanoutEventWithin(t, sub1.ch, 2*time.Second, "m1")
	ev2 := recvFanoutEventWithin(t, sub2.ch, 2*time.Second, "m2")

	if ev1.env.Signing == nil || ev2.env.Signing == nil {
		t.Fatal("expected both delivered events to carry a populated Signing block")
	}
	if ev1.env.Signing.Nonce == ev2.env.Signing.Nonce {
		t.Error("two subscribers received the SAME nonce; want distinct nonces per recipient")
	}
	if !corpus.VerifyEnvelopeSignature(ev1.env, orgPub) {
		t.Error("m1's delivered envelope does not verify against the org public key")
	}
	if !corpus.VerifyEnvelopeSignature(ev2.env, orgPub) {
		t.Error("m2's delivered envelope does not verify against the org public key")
	}
}

// TestFanoutPoolBoundedSaturationDoesNotBlock proves that a non-draining
// subscriber's full channel does not delay delivery to other subscribers,
// and that Broadcast itself returns promptly (fire-and-forget, never blocks
// the ingest path). Run under -race.
func TestFanoutPoolBoundedSaturationDoesNotBlock(t *testing.T) {
	_, orgPriv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}

	r := newSubscriberRegistry(orgPriv, orgSignerIssuer, neverRevoked)

	slow := r.Register("slow")
	// Pre-fill the slow subscriber's channel to capacity so it behaves like
	// a non-draining reader: any delivery attempt to it must be a
	// non-blocking skip, never a block.
	for i := 0; i < subscriberChanBuffer; i++ {
		slow.ch <- fanoutEvent{}
	}

	fast1 := r.Register("fast1")
	fast2 := r.Register("fast2")

	outcome := policy.CorroborationOutcome{SourceCount: 2, ConfidenceTier: "enforce"}

	start := time.Now()
	r.Broadcast(testFanoutEnvelope(), outcome)
	elapsed := time.Since(start)

	if elapsed > 100*time.Millisecond {
		t.Errorf("Broadcast took %v to return, want near-instant (fire-and-forget dispatch)", elapsed)
	}

	recvFanoutEventWithin(t, fast1.ch, 2*time.Second, "fast1")
	recvFanoutEventWithin(t, fast2.ch, 2*time.Second, "fast2")
}

// TestFanoutRevokedMidStream verifies that a subscriber revoked between
// register and broadcast (re-checked per dispatch, not only at connect
// time) receives no event and is deregistered.
func TestFanoutRevokedMidStream(t *testing.T) {
	_, orgPriv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}

	revoked := map[string]bool{"m1": true}
	r := newSubscriberRegistry(orgPriv, orgSignerIssuer, func(id string) bool { return revoked[id] })

	sub := r.Register("m1")

	outcome := policy.CorroborationOutcome{SourceCount: 1, ConfidenceTier: "watch"}
	r.Broadcast(testFanoutEnvelope(), outcome)

	select {
	case ev := <-sub.ch:
		// A revoked subscriber's dispatch calls Deregister, which closes
		// sub.done (NOT sub.ch — CR-01). No genuine event should ever be
		// delivered on sub.ch for a revoked subscriber.
		t.Errorf("revoked subscriber received a fan-out event: %+v", ev)
	case <-sub.done:
		// expected: dispatch deregistered the revoked subscriber, closing done.
	case <-time.After(2 * time.Second):
		t.Error("revoked subscriber was not deregistered (done never closed) after broadcast dispatch")
	}

	r.mu.Lock()
	_, present := r.subs["m1"]
	r.mu.Unlock()
	if present {
		t.Error("revoked subscriber was not removed from the subs map after broadcast dispatch")
	}
}

// TestFanoutBroadcastConcurrentWithDeregisterNoPanic is the CR-01 regression
// test: a subscriber deregistering concurrently with an in-flight Broadcast
// must NEVER cause a send on a closed channel (which would panic an
// un-recovered goroutine and crash the whole aggregator). Because Deregister
// closes done (not ch) and Broadcast's dispatch selects on done, this races
// cleanly. Run under -race in CI.
func TestFanoutBroadcastConcurrentWithDeregisterNoPanic(t *testing.T) {
	_, orgPriv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	r := newSubscriberRegistry(orgPriv, orgSignerIssuer, neverRevoked)

	outcome := policy.CorroborationOutcome{SourceCount: 2, ConfidenceTier: "enforce"}

	const subs = 64
	var wg sync.WaitGroup

	// Register a batch of subscribers, none of them draining their channels
	// (so deliveries hit the buffer/skip path), then hammer Broadcast while
	// concurrently deregistering every subscriber. The property under test is
	// simply: no panic, and the run terminates.
	all := make([]*subscriber, 0, subs)
	for i := 0; i < subs; i++ {
		all = append(all, r.Register(fmt.Sprintf("m%d", i)))
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			r.Broadcast(testFanoutEnvelope(), outcome)
		}
	}()

	for _, sub := range all {
		wg.Add(1)
		go func(s *subscriber) {
			defer wg.Done()
			r.Deregister(s)
		}(sub)
	}

	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
		// success: concurrent broadcast + deregister completed with no panic.
	case <-time.After(10 * time.Second):
		t.Fatal("concurrent broadcast/deregister did not complete within 10s")
	}
}
