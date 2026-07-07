package corpus

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"go.etcd.io/bbolt"
)

// TestNonceStoreSurvivesRestart proves SC-1's durable-replay-across-restart
// property: a nonce recorded before the store is Closed is still rejected
// as a replay after Open on the SAME file path — simulating a process
// restart (e.g. the `catalogs watch` daemon crashing and coming back up).
func TestNonceStoreSurvivesRestart(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "replay-nonces.db")
	now := time.Now().UTC()
	issuedAt := now.Format(time.RFC3339)

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	replay, err := store.SeenThenAdd("nonce-restart-1", issuedAt, now, 900)
	if err != nil {
		t.Fatalf("SeenThenAdd() first call error = %v", err)
	}
	if replay {
		t.Fatalf("SeenThenAdd() first call replay = true, want false")
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	// Simulate a restart: reopen the SAME path.
	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() (reopen) error = %v", err)
	}
	defer func() { _ = reopened.Close() }()

	replay, err = reopened.SeenThenAdd("nonce-restart-1", issuedAt, now.Add(time.Second), 900)
	if err != nil {
		t.Fatalf("SeenThenAdd() post-restart call error = %v", err)
	}
	if !replay {
		t.Fatalf("SeenThenAdd() post-restart call replay = false, want true (durability across restart)")
	}
}

// TestNonceStoreRejectsSecondUseInProcess proves the in-process (no
// restart) replay case: a fresh nonce returns replay=false and is
// recorded; the same nonce returns replay=true on the very next call.
func TestNonceStoreRejectsSecondUseInProcess(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "replay-nonces.db")
	now := time.Now().UTC()
	issuedAt := now.Format(time.RFC3339)

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer func() { _ = store.Close() }()

	replay, err := store.SeenThenAdd("nonce-inproc-1", issuedAt, now, 900)
	if err != nil {
		t.Fatalf("SeenThenAdd() first call error = %v", err)
	}
	if replay {
		t.Fatalf("SeenThenAdd() first call replay = true, want false")
	}

	replay, err = store.SeenThenAdd("nonce-inproc-1", issuedAt, now, 900)
	if err != nil {
		t.Fatalf("SeenThenAdd() second call error = %v", err)
	}
	if !replay {
		t.Fatalf("SeenThenAdd() second call replay = false, want true")
	}
}

// TestNonceStorePrunesStaleButKeepsFresh seeds a stale nonce (issued far in
// the past, outside the maxAgeSec window) and a fresh nonce, then adds a
// new nonce and asserts the stale entry was pruned (its slot is reusable —
// re-adding the SAME stale nonce string returns replay=false) while the
// fresh entry is still correctly rejected as a replay.
func TestNonceStorePrunesStaleButKeepsFresh(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "replay-nonces.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer func() { _ = store.Close() }()

	const maxAgeSec = 900 // 15 minutes, mirrors aggregate.maxPushEnvelopeAgeSec
	now := time.Now().UTC()

	staleIssuedAt := now.Add(-2 * time.Hour).Format(time.RFC3339) // well past cutoff
	freshIssuedAt := now.Format(time.RFC3339)

	// Seed the stale nonce.
	if replay, err := store.SeenThenAdd("nonce-stale", staleIssuedAt, now.Add(-2*time.Hour), maxAgeSec); err != nil || replay {
		t.Fatalf("seed stale nonce: replay=%v err=%v, want false,nil", replay, err)
	}
	// Seed the fresh nonce.
	if replay, err := store.SeenThenAdd("nonce-fresh", freshIssuedAt, now, maxAgeSec); err != nil || replay {
		t.Fatalf("seed fresh nonce: replay=%v err=%v, want false,nil", replay, err)
	}

	// Trigger a prune pass by adding a brand-new nonce at `now`. The prune
	// cutoff (now - maxAgeSec) is well after the stale nonce's issued_at,
	// so it must be pruned; the fresh nonce's issued_at is `now`, well
	// within the window, so it must NOT be pruned.
	if replay, err := store.SeenThenAdd("nonce-trigger", freshIssuedAt, now, maxAgeSec); err != nil || replay {
		t.Fatalf("trigger nonce: replay=%v err=%v, want false,nil", replay, err)
	}

	// The stale nonce's slot must be reusable (pruned) -> replay=false.
	replay, err := store.SeenThenAdd("nonce-stale", now.Format(time.RFC3339), now, maxAgeSec)
	if err != nil {
		t.Fatalf("re-add stale nonce error = %v", err)
	}
	if replay {
		t.Fatalf("re-add stale nonce: replay = true, want false (stale entry should have been pruned)")
	}

	// The fresh nonce must still be rejected as a replay (never pruned
	// while still in-window).
	replay, err = store.SeenThenAdd("nonce-fresh", freshIssuedAt, now, maxAgeSec)
	if err != nil {
		t.Fatalf("re-check fresh nonce error = %v", err)
	}
	if !replay {
		t.Fatalf("re-check fresh nonce: replay = false, want true (still-in-window entry must not be pruned)")
	}
}

// TestNonceStoreOpenContentionFailsFast proves that opening a second handle
// on a path already held by a live handle fails within the bounded
// Options.Timeout (fail-fast, per Pitfall 3) rather than hanging
// indefinitely.
func TestNonceStoreOpenContentionFailsFast(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "replay-nonces.db")

	first, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() (first handle) error = %v", err)
	}
	defer func() { _ = first.Close() }()

	done := make(chan error, 1)
	start := time.Now()
	go func() {
		second, err := Open(dbPath)
		if err == nil {
			_ = second.Close()
		}
		done <- err
	}()

	select {
	case err := <-done:
		elapsed := time.Since(start)
		if err == nil {
			t.Fatalf("Open() (second handle) succeeded while first handle was open, want a lock-contention error")
		}
		if !errors.Is(err, bbolt.ErrTimeout) {
			t.Logf("Open() (second handle) error = %v (not bbolt.ErrTimeout, but still bounded — acceptable)", err)
		}
		if elapsed > nonceStoreOpenTimeout+5*time.Second {
			t.Fatalf("Open() (second handle) took %v, longer than the bounded Timeout budget", elapsed)
		}
	case <-time.After(nonceStoreOpenTimeout + 5*time.Second):
		t.Fatalf("Open() (second handle) did not return within the bounded Timeout budget — hung instead of failing fast")
	}
}
