package aggregate

import (
	"sync"
	"testing"
	"time"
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

// TestMachineRateLimiterAllowAtDeterministic (D-06) drives AllowAt with
// explicit, monotonically-advancing time.Time values — zero wall-clock
// dependence — and asserts the exact burst boundary: defaultPushBurst calls
// at the SAME instant t0 succeed, the next call at that same instant t0
// fails (bucket empty), and a call one second later (one token refilled at
// the locked 1 rps) succeeds again.
func TestMachineRateLimiterAllowAtDeterministic(t *testing.T) {
	rl := newMachineRateLimiter(defaultPushRate, defaultPushBurst)
	t0 := time.Date(2026, 7, 8, 12, 0, 0, 0, time.UTC)

	for i := 0; i < defaultPushBurst; i++ {
		if !rl.AllowAt("m1", t0) {
			t.Fatalf("AllowAt(\"m1\", t0) call %d = false, want true (within burst)", i+1)
		}
	}
	if rl.AllowAt("m1", t0) {
		t.Fatalf("AllowAt(\"m1\", t0) call %d (post-burst, same instant) = true, want false (bucket empty)", defaultPushBurst+1)
	}

	// One second later, at 1 rps exactly one token has refilled.
	t1 := t0.Add(1 * time.Second)
	if !rl.AllowAt("m1", t1) {
		t.Fatalf("AllowAt(\"m1\", t0+1s) = false, want true (one token refilled at 1 rps)")
	}
	// The refilled token is now consumed; immediately re-asking at the same
	// t1 instant must fail again.
	if rl.AllowAt("m1", t1) {
		t.Fatalf("AllowAt(\"m1\", t0+1s) second call at same instant = true, want false (token already consumed)")
	}
}

// TestMachineRateLimiterPerCNIsolation (D-06) proves AllowAt shares the
// per-CN isolation contract with Allow: exhausting one CN's bucket at a
// fixed instant never throttles a second, distinct CN's independent bucket.
func TestMachineRateLimiterPerCNIsolation(t *testing.T) {
	rl := newMachineRateLimiter(defaultPushRate, defaultPushBurst)
	t0 := time.Date(2026, 7, 8, 12, 0, 0, 0, time.UTC)

	for i := 0; i < defaultPushBurst; i++ {
		if !rl.AllowAt("cn-a", t0) {
			t.Fatalf("AllowAt(\"cn-a\", t0) call %d = false, want true (within burst)", i+1)
		}
	}
	if rl.AllowAt("cn-a", t0) {
		t.Fatalf("AllowAt(\"cn-a\", t0) post-burst = true, want false (bucket exhausted)")
	}

	if !rl.AllowAt("cn-b", t0) {
		t.Fatalf("AllowAt(\"cn-b\", t0) first call = false, want true (cn-b's bucket is unaffected by cn-a's exhaustion)")
	}
}

// TestMachineRateLimiterAllowAndAllowAtShareBucket proves AllowAt shares the
// same per-CN limiter map as Allow: calling Allow (wall-clock) to exhaust a
// CN's burst, then immediately calling AllowAt for the same CN at the
// current instant, observes the already-exhausted bucket rather than a
// fresh one.
func TestMachineRateLimiterAllowAndAllowAtShareBucket(t *testing.T) {
	rl := newMachineRateLimiter(defaultPushRate, defaultPushBurst)

	for i := 0; i < defaultPushBurst; i++ {
		if !rl.Allow("m1") {
			t.Fatalf("Allow(\"m1\") call %d = false, want true (within burst)", i+1)
		}
	}

	if rl.AllowAt("m1", time.Now()) {
		t.Fatalf("AllowAt(\"m1\", now) immediately after Allow-exhausted burst = true, want false (shared bucket)")
	}
}
