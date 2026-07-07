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

	ch1 := r.Register("m1")
	ch2 := r.Register("m2")

	if ch1 == ch2 {
		t.Fatal("Register returned the same channel for two distinct machine IDs")
	}
	if cap(ch1) != subscriberChanBuffer {
		t.Errorf("cap(ch1) = %d, want %d", cap(ch1), subscriberChanBuffer)
	}
}

func TestSubscriberRegistryDeregisterRemovesAndClosesChannel(t *testing.T) {
	r := newSubscriberRegistry(nil, "org", neverRevoked)

	ch := r.Register("m1")
	r.Deregister("m1")

	r.mu.Lock()
	_, stillPresent := r.subs["m1"]
	r.mu.Unlock()
	if stillPresent {
		t.Error("Deregister did not remove the machine from the subs map")
	}

	if v, ok := <-ch; ok {
		t.Errorf("expected ch to be closed after Deregister, got value %+v", v)
	}
}

func TestSubscriberRegistryDeregisterUnknownMachineIsNoOp(t *testing.T) {
	r := newSubscriberRegistry(nil, "org", neverRevoked)

	// Must not panic on a machine that was never registered.
	r.Deregister("never-registered")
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
	ch := r.Register("m1")

	env := testFanoutEnvelope()
	env.ConfidenceTier = "watch" // submitter-claimed, must be overridden
	env.SourceCount = 1          // submitter-claimed, must be overridden
	outcome := policy.CorroborationOutcome{SourceCount: 3, ConfidenceTier: "enforce"}

	r.Broadcast(env, outcome)

	ev := recvFanoutEventWithin(t, ch, 2*time.Second, "m1")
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
	ch1 := r.Register("m1")
	ch2 := r.Register("m2")

	outcome := policy.CorroborationOutcome{SourceCount: 2, ConfidenceTier: "enforce"}
	r.Broadcast(testFanoutEnvelope(), outcome)

	ev1 := recvFanoutEventWithin(t, ch1, 2*time.Second, "m1")
	ev2 := recvFanoutEventWithin(t, ch2, 2*time.Second, "m2")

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

	slowCh := r.Register("slow")
	// Pre-fill the slow subscriber's channel to capacity so it behaves like
	// a non-draining reader: any delivery attempt to it must be a
	// non-blocking skip, never a block.
	for i := 0; i < subscriberChanBuffer; i++ {
		slowCh <- fanoutEvent{}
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

	recvFanoutEventWithin(t, fast1, 2*time.Second, "fast1")
	recvFanoutEventWithin(t, fast2, 2*time.Second, "fast2")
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

	ch := r.Register("m1")

	outcome := policy.CorroborationOutcome{SourceCount: 1, ConfidenceTier: "watch"}
	r.Broadcast(testFanoutEnvelope(), outcome)

	select {
	case ev, ok := <-ch:
		// A revoked subscriber's dispatch calls Deregister, which CLOSES ch —
		// that is the expected outcome and reads back as a closed-channel
		// zero-value receive (ok == false), not a delivered event. Only a
		// genuine value (ok == true) indicates an actual (incorrect) delivery.
		if ok {
			t.Errorf("revoked subscriber received a fan-out event: %+v", ev)
		}
	case <-time.After(300 * time.Millisecond):
		// Also acceptable: dispatch hasn't run yet within the window.
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		_, present := r.subs["m1"]
		r.mu.Unlock()
		if !present {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("revoked subscriber was not deregistered after broadcast dispatch")
}
