package aggregate

import (
	"sync"

	"github.com/home-beekeeper/beekeeper/internal/policy"
)

// FleetStore is an in-memory, mutex-guarded fleet-level corroboration store.
//
// It maps an indicator key (see indicatorKey) to the set of distinct machines
// that have reported that exact indicator, keyed by machine ID. Corroboration
// counts are derived exclusively via the pure policy.CorroborateOutcome —
// FleetStore never re-implements corroboration counting or escalation logic
// itself (T-33-10: single source of truth for the corroboration algorithm).
//
// In-memory only. Persistence (durable snapshot across aggregator restarts)
// is explicitly out of scope this phase (Phase 34) — do NOT add bbolt or any
// other on-disk store here.
type FleetStore struct {
	mu         sync.Mutex
	byKey      map[string]map[string]policy.CatalogMatch // indicator key -> machineID -> match
	thresholds policy.CorroborationThresholds
}

// NewFleetStore constructs an empty FleetStore using the default corroboration
// thresholds (policy.DefaultCorroborationThresholds: WarnAt 1, BlockAt 2,
// QuarantineAt 3, CatalogHealthy true). Machine matches recorded via Record
// carry an empty Severity, so no per-severity override ever applies here —
// the global BlockAt (2) always governs the fleet confidence tier.
func NewFleetStore() *FleetStore {
	return &FleetStore{
		byKey:      make(map[string]map[string]policy.CatalogMatch),
		thresholds: policy.DefaultCorroborationThresholds(),
	}
}

// indicatorKey builds the O-1 (locked, STRICTER) fleet corroboration key:
// PackageOrExtensionID + "@" + Version + ":" + BehaviorSignatureHash.
//
// Corroboration requires agreement on the attack BEHAVIOR, not merely on
// package+version — two machines flagging the same package for unrelated
// behaviors must land in different buckets and must NOT corroborate
// (T-33-08). An empty behaviorHash still produces a well-formed, distinct
// key (e.g. "npm:x@1.0.0:") that never collides with any non-empty-hash key
// for the same package@version, so it gets its own isolated bucket.
func indicatorKey(pkgOrExtID, version, behaviorHash string) string {
	return pkgOrExtID + "@" + version + ":" + behaviorHash
}

// Record registers a verified push from machineID for the given indicator
// (pkgOrExtID, version, behaviorHash) and returns the up-to-date
// policy.CorroborationOutcome for that indicator across all distinct
// machines that have reported it.
//
// Only signature-verified, enrolled-machine pushes should ever reach Record
// (enforced by the caller, the aggregator ingestion handler) — the indicator
// CONTENT (package/version/behavior-hash) itself remains attacker-influenced
// and must not by itself enable false corroboration; that is exactly what
// the O-1 behavior-hash key defends against.
//
// Dedup: the per-indicator bucket is keyed by machineID, so a same-machine
// repeat push OVERWRITES its own entry rather than adding a new one — a
// replay from a single machine can never inflate source_count (T-33-09).
//
// Record does not modify internal/policy: CatalogSource=machineID is a
// zero-change reuse of the "distinct source identifier" contract already
// defined by policy.CatalogMatch.
func (f *FleetStore) Record(pkgOrExtID, version, behaviorHash, machineID string) policy.CorroborationOutcome {
	key := indicatorKey(pkgOrExtID, version, behaviorHash)

	f.mu.Lock()
	defer f.mu.Unlock()

	bucket, ok := f.byKey[key]
	if !ok {
		bucket = make(map[string]policy.CatalogMatch)
		f.byKey[key] = bucket
	}
	bucket[machineID] = policy.CatalogMatch{
		CatalogSource: machineID,
		Package:       pkgOrExtID,
		Version:       version,
		Signed:        true,
	}

	matches := make([]policy.CatalogMatch, 0, len(bucket))
	for _, m := range bucket {
		matches = append(matches, m)
	}

	return policy.CorroborateOutcome(matches, f.thresholds)
}
