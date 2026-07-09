package aggregate

// ratelimit_export_test.go — test-only export of machineRateLimiter's
// deterministic, wall-clock-free helper (LOW, plan 36-08-03). AllowAt is
// never called by production code (handlePush always calls Allow, which
// uses time.Now() via rate.Limiter.Allow()); moving it into a _test.go file
// keeps it entirely out of the production binary while still sharing the
// same unexported machineRateLimiter/limiters map as ratelimit.go — this
// file is package aggregate, not aggregate_test, so it has that access.

import (
	"time"

	"golang.org/x/time/rate"
)

// AllowAt is the deterministic, wall-clock-free sibling of Allow (D-06): it
// reports whether a request from machineID at the explicit instant now may
// proceed under its per-machine token bucket, consuming a token if so. It
// shares the exact same lazy-create/lookup path and per-CN limiter map as
// Allow — calling Allow then AllowAt for the same machineID operates on one
// bucket — so tests can assert the burst boundary purely from the time.Time
// values they pass in, with zero CPU-scheduling jitter.
func (m *machineRateLimiter) AllowAt(machineID string, now time.Time) bool {
	m.mu.Lock()
	l, ok := m.limiters[machineID]
	if !ok {
		l = rate.NewLimiter(m.rps, m.burst)
		m.limiters[machineID] = l
	}
	m.mu.Unlock()

	return l.AllowN(now, 1)
}
