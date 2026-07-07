package aggregate

import (
	"sync"
	"testing"

	"github.com/home-beekeeper/beekeeper/internal/policy"
)

// TestIndicatorKey pins the O-1 (locked, STRICTER) key form:
// pkgOrExtID + "@" + version + ":" + behaviorHash.
func TestIndicatorKey(t *testing.T) {
	got := indicatorKey("npm:x", "1.0.0", "beh123")
	want := "npm:x@1.0.0:beh123"
	if got != want {
		t.Fatalf("indicatorKey() = %q, want %q", got, want)
	}
}

// TestFleetStoreRecord covers the single-machine baseline case from Task 1's
// behavior spec: one machine recording an indicator yields SourceCount 1 and
// ConfidenceTier "watch" (below the default BlockAt of 2).
func TestFleetStoreRecord(t *testing.T) {
	fs := NewFleetStore()

	outcome := fs.Record("npm:x", "1.0.0", "beh123", "cnA")
	if outcome.SourceCount != 1 {
		t.Fatalf("SourceCount = %d, want 1", outcome.SourceCount)
	}
	if outcome.ConfidenceTier != "watch" {
		t.Fatalf("ConfidenceTier = %q, want %q", outcome.ConfidenceTier, "watch")
	}
}

// TestFleetStoreCorroborationTwoMachines proves the AGG-04 / SC-4 core
// behavior: a second DISTINCT machine pushing the SAME indicator
// (package@version:behavior-hash) increments source_count to 2 and escalates
// the confidence tier to "enforce" (default BlockAt is 2).
func TestFleetStoreCorroborationTwoMachines(t *testing.T) {
	fs := NewFleetStore()

	first := fs.Record("npm:evil-pkg", "2.0.0", "behABC", "cnA")
	if first.SourceCount != 1 {
		t.Fatalf("first push: SourceCount = %d, want 1", first.SourceCount)
	}
	if first.ConfidenceTier != "watch" {
		t.Fatalf("first push: ConfidenceTier = %q, want %q", first.ConfidenceTier, "watch")
	}

	second := fs.Record("npm:evil-pkg", "2.0.0", "behABC", "cnB")
	if second.SourceCount != 2 {
		t.Fatalf("second push: SourceCount = %d, want 2", second.SourceCount)
	}
	if second.ConfidenceTier != "enforce" {
		t.Fatalf("second push: ConfidenceTier = %q, want %q", second.ConfidenceTier, "enforce")
	}
}

// TestFleetStoreDedupSameMachine proves T-33-09: a same-machine repeat push
// (replay) does not double-count. The bucket is keyed by machineID, so three
// pushes from the same machine overwrite the same entry.
func TestFleetStoreDedupSameMachine(t *testing.T) {
	fs := NewFleetStore()

	var last policy.CorroborationOutcome
	for i := 0; i < 3; i++ {
		last = fs.Record("npm:replay-pkg", "1.2.3", "behXYZ", "cnA")
	}
	if last.SourceCount != 1 {
		t.Fatalf("after 3 same-machine pushes: SourceCount = %d, want 1", last.SourceCount)
	}
	if last.ConfidenceTier != "watch" {
		t.Fatalf("after 3 same-machine pushes: ConfidenceTier = %q, want %q", last.ConfidenceTier, "watch")
	}
}

// TestFleetStoreBehaviorHashDivergenceDoesNotCorroborate proves O-1
// (STRICTER than SC-4's literal package+version wording): two machines
// flagging the SAME package@version but for DIFFERENT (unrelated) behaviors
// must NOT corroborate — each lands in its own bucket and each reports
// SourceCount 1.
func TestFleetStoreBehaviorHashDivergenceDoesNotCorroborate(t *testing.T) {
	fs := NewFleetStore()

	outA := fs.Record("npm:shared-pkg", "3.0.0", "behAAA", "cnA")
	outB := fs.Record("npm:shared-pkg", "3.0.0", "behBBB", "cnB")

	if outA.SourceCount != 1 {
		t.Fatalf("machine A: SourceCount = %d, want 1 (own bucket)", outA.SourceCount)
	}
	if outB.SourceCount != 1 {
		t.Fatalf("machine B: SourceCount = %d, want 1 (own bucket)", outB.SourceCount)
	}
	if outA.ConfidenceTier != "watch" || outB.ConfidenceTier != "watch" {
		t.Fatalf("expected both buckets to stay at watch tier, got A=%q B=%q",
			outA.ConfidenceTier, outB.ConfidenceTier)
	}
}

// TestFleetStoreEmptyBehaviorHashOwnBucket is a defensive test: an empty
// behaviorHash produces a distinct key that never merges with a non-empty-hash
// bucket for the same pkg@version. (The aggregator ingestion handler
// additionally rejects empty-hash envelopes outright in plan 33-05; this test
// only pins the FleetStore-level isolation property.)
func TestFleetStoreEmptyBehaviorHashOwnBucket(t *testing.T) {
	fs := NewFleetStore()

	emptyHash := fs.Record("npm:edge-pkg", "0.9.0", "", "cnA")
	nonEmptyHash := fs.Record("npm:edge-pkg", "0.9.0", "behREAL", "cnB")

	if emptyHash.SourceCount != 1 {
		t.Fatalf("empty-hash bucket: SourceCount = %d, want 1 (isolated)", emptyHash.SourceCount)
	}
	if nonEmptyHash.SourceCount != 1 {
		t.Fatalf("non-empty-hash bucket: SourceCount = %d, want 1 (isolated)", nonEmptyHash.SourceCount)
	}

	// A second push to the empty-hash bucket from a distinct machine DOES
	// corroborate within its own bucket, proving it is a real, independent
	// bucket rather than a dead/rejected path.
	emptyHashSecond := fs.Record("npm:edge-pkg", "0.9.0", "", "cnC")
	if emptyHashSecond.SourceCount != 2 {
		t.Fatalf("empty-hash bucket second distinct machine: SourceCount = %d, want 2", emptyHashSecond.SourceCount)
	}
}

// TestFleetStoreConcurrentRecord proves Record is race-free under concurrent
// calls (go test -race) and produces the deterministic final SourceCount for
// a fixed set of distinct machine IDs recording the same indicator.
func TestFleetStoreConcurrentRecord(t *testing.T) {
	fs := NewFleetStore()

	const numMachines = 20
	var wg sync.WaitGroup
	wg.Add(numMachines)

	for i := 0; i < numMachines; i++ {
		machineID := machineIDForIndex(i)
		go func(id string) {
			defer wg.Done()
			fs.Record("npm:concurrent-pkg", "1.0.0", "behCONC", id)
		}(machineID)
	}
	wg.Wait()

	final := fs.Record("npm:concurrent-pkg", "1.0.0", "behCONC", "cn-final-check")
	if final.SourceCount != numMachines+1 {
		t.Fatalf("final SourceCount = %d, want %d (numMachines + 1 checker call)",
			final.SourceCount, numMachines+1)
	}
	if final.ConfidenceTier != "enforce" {
		t.Fatalf("final ConfidenceTier = %q, want %q", final.ConfidenceTier, "enforce")
	}
}

// machineIDForIndex produces a distinct, deterministic machine ID for a given
// loop index, used by TestFleetStoreConcurrentRecord.
func machineIDForIndex(i int) string {
	const letters = "abcdefghijklmnopqrstuvwxyz"
	return "cn-" + string(letters[i%len(letters)]) + string(rune('0'+i/len(letters)))
}

// ---------------------------------------------------------------------------
// Snapshot (Task 1, AGG-06)
// ---------------------------------------------------------------------------

// TestFleetSnapshotSourceCountReflectsDistinctMachines proves the core Task 1
// behavior: two distinct machines recording the same indicator produce a
// SnapshotEntry with SourceCount==2 and ConfidenceTier=="enforce".
func TestFleetSnapshotSourceCountReflectsDistinctMachines(t *testing.T) {
	fs := NewFleetStore()

	fs.Record("npm:snap-pkg", "1.0.0", "behSNAP", "cnA")
	fs.Record("npm:snap-pkg", "1.0.0", "behSNAP", "cnB")

	entries := fs.Snapshot()
	if len(entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1", len(entries))
	}
	got := entries[0]
	if got.PackageOrExtensionID != "npm:snap-pkg" || got.Version != "1.0.0" || got.BehaviorSignatureHash != "behSNAP" {
		t.Fatalf("entry identity = %+v, want npm:snap-pkg/1.0.0/behSNAP", got)
	}
	if got.SourceCount != 2 {
		t.Errorf("SourceCount = %d, want 2", got.SourceCount)
	}
	if got.ConfidenceTier != "enforce" {
		t.Errorf("ConfidenceTier = %q, want enforce", got.ConfidenceTier)
	}
}

// TestFleetSnapshotDeterministicOrderAcrossIndicators proves Snapshot()
// returns exactly one entry per distinct indicator, in stable sorted order
// (PackageOrExtensionID, then Version, then BehaviorSignatureHash).
func TestFleetSnapshotDeterministicOrderAcrossIndicators(t *testing.T) {
	fs := NewFleetStore()

	fs.Record("npm:zeta-pkg", "1.0.0", "behZ", "cnA")
	fs.Record("npm:alpha-pkg", "1.0.0", "behA", "cnA")
	fs.Record("npm:alpha-pkg", "2.0.0", "behA", "cnA")

	entries := fs.Snapshot()
	if len(entries) != 3 {
		t.Fatalf("len(entries) = %d, want 3", len(entries))
	}

	wantOrder := []string{"npm:alpha-pkg@1.0.0", "npm:alpha-pkg@2.0.0", "npm:zeta-pkg@1.0.0"}
	for i, e := range entries {
		got := e.PackageOrExtensionID + "@" + e.Version
		if got != wantOrder[i] {
			t.Errorf("entries[%d] = %q, want %q (sorted order)", i, got, wantOrder[i])
		}
	}

	// Calling Snapshot() again must be idempotent (same input, same output).
	entries2 := fs.Snapshot()
	if len(entries2) != len(entries) {
		t.Fatalf("second Snapshot() call: len = %d, want %d", len(entries2), len(entries))
	}
	for i := range entries {
		if entries[i] != entries2[i] {
			t.Errorf("entries[%d] differs across two Snapshot() calls: %+v vs %+v", i, entries[i], entries2[i])
		}
	}
}

// TestFleetSnapshotReflectsCurrentCountNotCached proves AGG-06 SC-5's core
// property: Snapshot() recomputes CorroborateOutcome fresh on every call — it
// is a current-state view, never a value cached from an earlier call.
func TestFleetSnapshotReflectsCurrentCountNotCached(t *testing.T) {
	fs := NewFleetStore()

	fs.Record("npm:current-pkg", "1.0.0", "behCUR", "cnA")

	before := fs.Snapshot()
	if len(before) != 1 || before[0].SourceCount != 1 || before[0].ConfidenceTier != "watch" {
		t.Fatalf("before second record: entry = %+v, want SourceCount=1 ConfidenceTier=watch", before)
	}

	// A second, distinct machine records the SAME indicator AFTER the first
	// Snapshot() call above.
	fs.Record("npm:current-pkg", "1.0.0", "behCUR", "cnB")

	after := fs.Snapshot()
	if len(after) != 1 {
		t.Fatalf("len(after) = %d, want 1", len(after))
	}
	if after[0].SourceCount != 2 {
		t.Errorf("after second record: SourceCount = %d, want 2 (recomputed, not cached from the earlier Snapshot() call)", after[0].SourceCount)
	}
	if after[0].ConfidenceTier != "enforce" {
		t.Errorf("after second record: ConfidenceTier = %q, want enforce", after[0].ConfidenceTier)
	}
}
