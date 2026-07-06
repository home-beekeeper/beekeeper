package aggregate

import (
	"sync"
	"testing"
)

// TestRateLimiterBurstThenDeny pins O-2 (locked): 1 request/sec sustained,
// burst 5. The first 5 rapid Allow calls for a single machine succeed (they
// consume the full burst bucket); the 6th rapid call is denied because the
// bucket has no tokens left and less than 1 second has elapsed.
func TestRateLimiterBurstThenDeny(t *testing.T) {
	rl := newMachineRateLimiter(defaultPushRate, defaultPushBurst)

	for i := 0; i < defaultPushBurst; i++ {
		if !rl.Allow("m1") {
			t.Fatalf("Allow(\"m1\") call %d = false, want true (within burst)", i+1)
		}
	}

	if rl.Allow("m1") {
		t.Fatalf("Allow(\"m1\") 6th rapid call = true, want false (burst exhausted)")
	}
}

// TestRateLimiterPerMachineIsolation proves SC-5: one machine's exhausted
// token bucket never affects another enrolled machine's budget. After
// exhausting "m1"'s burst (6th call denied), "m2" — a distinct machine with
// its own fresh bucket — must still be allowed on its first call.
func TestRateLimiterPerMachineIsolation(t *testing.T) {
	rl := newMachineRateLimiter(defaultPushRate, defaultPushBurst)

	for i := 0; i < defaultPushBurst; i++ {
		if !rl.Allow("m1") {
			t.Fatalf("Allow(\"m1\") call %d = false, want true (within burst)", i+1)
		}
	}
	if rl.Allow("m1") {
		t.Fatalf("Allow(\"m1\") 6th rapid call = true, want false (burst exhausted)")
	}

	if !rl.Allow("m2") {
		t.Fatalf("Allow(\"m2\") first call = false, want true (m2's bucket is unaffected by m1's exhaustion)")
	}
}

// TestRateLimiterConcurrent drives concurrent Allow calls across many
// distinct machine IDs to prove the lazily-populated limiter map is race-free
// (run under -race). Each machine ID's first call must succeed (fresh
// bucket), and no data race should be reported.
func TestRateLimiterConcurrent(t *testing.T) {
	rl := newMachineRateLimiter(defaultPushRate, defaultPushBurst)

	const numMachines = 50
	var wg sync.WaitGroup
	results := make([]bool, numMachines)

	for i := 0; i < numMachines; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			machineID := machineIDForIndex(idx)
			results[idx] = rl.Allow(machineID)
		}(i)
	}
	wg.Wait()

	for i, ok := range results {
		if !ok {
			t.Errorf("Allow(machineIDForIndex(%d)) = false, want true (first call on a fresh bucket)", i)
		}
	}
}

// machineIDForIndex is defined in fleet_test.go and reused here to keep a
// single deterministic-ID helper per package.

// TestRateLimiterDefaults pins O-2's locked constants: 1 request/sec
// sustained, burst 5.
func TestRateLimiterDefaults(t *testing.T) {
	if defaultPushRate != 1 {
		t.Fatalf("defaultPushRate = %v, want 1", defaultPushRate)
	}
	if defaultPushBurst != 5 {
		t.Fatalf("defaultPushBurst = %d, want 5", defaultPushBurst)
	}
}
