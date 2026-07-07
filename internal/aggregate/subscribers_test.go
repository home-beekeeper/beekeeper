package aggregate

// Internal test package (package aggregate, not aggregate_test) so tests can
// exercise the unexported subscriberRegistry, fanoutPool, and ring internals
// directly.

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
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
