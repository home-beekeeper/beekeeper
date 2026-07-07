package aggregate

import (
	"sync"

	"golang.org/x/time/rate"
)

// defaultPushRate and defaultPushBurst are the O-2 (locked) per-machine
// ingest rate-limit parameters: 1 request/sec sustained, burst 5. A machine
// that exceeds its bucket is denied (Allow returns false) and the handler
// returns HTTP 429 (plan 33-05) — scoped to that machine only.
const (
	defaultPushRate  rate.Limit = 1
	defaultPushBurst int        = 5
)

// machineRateLimiter is a lazily-populated, per-machine token-bucket rate
// limiter keyed by the mTLS-verified machine CommonName (never by IP, so an
// operator behind NAT/VPN is not lumped into one shared bucket).
//
// Key-space bound (T-33-12, accept): the map's key space is bounded by the
// enrolled-machine set. An unauthenticated request never reaches Allow — the
// caller gates every request behind mTLS + requireClientCert first — so the
// map can only ever grow to the number of enrolled machines, which is small
// and operator-controlled. No eviction policy is implemented this phase; a
// future reviewer should not add unnecessary complexity here without a
// concrete unbounded-growth threat (e.g. unauthenticated access reaching this
// code, which would itself be a bug elsewhere).
type machineRateLimiter struct {
	mu       sync.Mutex
	limiters map[string]*rate.Limiter
	rps      rate.Limit
	burst    int
}

// newMachineRateLimiter constructs an empty machineRateLimiter that lazily
// creates a *rate.Limiter (rps, burst) the first time a given machineID is
// seen.
func newMachineRateLimiter(rps rate.Limit, burst int) *machineRateLimiter {
	return &machineRateLimiter{
		limiters: make(map[string]*rate.Limiter),
		rps:      rps,
		burst:    burst,
	}
}

// Allow reports whether a request from machineID may proceed under its
// per-machine token bucket, consuming a token if so.
//
// The limiter map is guarded by mu only for the lazy-create/lookup; the
// *rate.Limiter itself is safe for concurrent use, so Allow releases mu
// before calling l.Allow() to avoid serializing unrelated machines' checks
// behind a single global lock.
func (m *machineRateLimiter) Allow(machineID string) bool {
	m.mu.Lock()
	l, ok := m.limiters[machineID]
	if !ok {
		l = rate.NewLimiter(m.rps, m.burst)
		m.limiters[machineID] = l
	}
	m.mu.Unlock()

	return l.Allow()
}
