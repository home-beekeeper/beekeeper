package corpus

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/home-beekeeper/beekeeper/internal/audit"
)

// --- Task 1/3: sidecar set/prune round-trips ---

func TestPushedClustersIdempotentSet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pushed-clusters.json")

	// Absent file -> empty set, no error.
	set, err := LoadPushedClusters(path)
	if err != nil {
		t.Fatalf("LoadPushedClusters(absent): unexpected error: %v", err)
	}
	if len(set) != 0 {
		t.Fatalf("LoadPushedClusters(absent): expected empty set, got %v", set)
	}

	// First mark persists the entry.
	if err := MarkClusterPushed(path, "cluster-a"); err != nil {
		t.Fatalf("MarkClusterPushed(cluster-a): unexpected error: %v", err)
	}
	set, err = LoadPushedClusters(path)
	if err != nil {
		t.Fatalf("LoadPushedClusters: unexpected error: %v", err)
	}
	if !set["cluster-a"] || len(set) != 1 {
		t.Fatalf("LoadPushedClusters after first mark: got %v, want {cluster-a}", set)
	}

	// Owner-only permission on the written sidecar (T-33-23). On non-Windows:
	// assert bit-exact 0600 (mirrors store_test.go's convention — Windows uses
	// ACLs via platform.SetOwnerOnly, not POSIX mode bits).
	if runtime.GOOS != "windows" {
		info, statErr := os.Stat(path)
		if statErr != nil {
			t.Fatalf("stat sidecar: %v", statErr)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("sidecar permissions = %04o, want 0600 (owner-only)", perm)
		}
	}

	// Re-marking the same ID twice leaves a single entry (idempotent set semantics).
	if err := MarkClusterPushed(path, "cluster-a"); err != nil {
		t.Fatalf("MarkClusterPushed(cluster-a again): unexpected error: %v", err)
	}
	if err := MarkClusterPushed(path, "cluster-b"); err != nil {
		t.Fatalf("MarkClusterPushed(cluster-b): unexpected error: %v", err)
	}
	set, err = LoadPushedClusters(path)
	if err != nil {
		t.Fatalf("LoadPushedClusters: unexpected error: %v", err)
	}
	if len(set) != 2 || !set["cluster-a"] || !set["cluster-b"] {
		t.Fatalf("LoadPushedClusters after re-mark + new mark: got %v, want {cluster-a, cluster-b}", set)
	}
}

func TestPushedClustersMalformedSidecarFailsSafe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pushed-clusters.json")
	if err := os.WriteFile(path, []byte("not valid json"), 0o600); err != nil {
		t.Fatalf("write malformed sidecar: %v", err)
	}

	set, err := LoadPushedClusters(path)
	if err != nil {
		t.Fatalf("LoadPushedClusters(malformed): expected nil error (fail safe), got %v", err)
	}
	if len(set) != 0 {
		t.Fatalf("LoadPushedClusters(malformed): expected empty set, got %v", set)
	}

	// Must not panic when marking after a malformed read.
	if err := MarkClusterPushed(path, "cluster-c"); err != nil {
		t.Fatalf("MarkClusterPushed after malformed sidecar: unexpected error: %v", err)
	}
}

func TestPushedClustersPruneRemovesStale(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pushed-clusters.json")

	for _, id := range []string{"cluster-live", "cluster-stale"} {
		if err := MarkClusterPushed(path, id); err != nil {
			t.Fatalf("MarkClusterPushed(%s): unexpected error: %v", id, err)
		}
	}

	// Prune with a live set that omits "cluster-stale".
	live := map[string]bool{"cluster-live": true}
	if err := PrunePushedClusters(path, live); err != nil {
		t.Fatalf("PrunePushedClusters: unexpected error: %v", err)
	}

	set, err := LoadPushedClusters(path)
	if err != nil {
		t.Fatalf("LoadPushedClusters after prune: unexpected error: %v", err)
	}
	if len(set) != 1 || !set["cluster-live"] {
		t.Fatalf("PrunePushedClusters: got %v, want only {cluster-live}", set)
	}

	// Pruning against an absent sidecar is a no-op, not an error.
	if err := PrunePushedClusters(filepath.Join(t.TempDir(), "missing.json"), live); err != nil {
		t.Fatalf("PrunePushedClusters(absent sidecar): unexpected error: %v", err)
	}
}

// --- Task 3: cross-sync idempotence + fail-open daemon-pass simulation ---

// simulatePushPass mimics the core dedup loop of
// cmd/beekeeper/catalogs_daemon.go's pushNewlyConfirmedMalicious: for each
// malicious record whose ClusterID is not yet in the sidecar at sidecarPath,
// call PushNewlyConfirmed then MarkClusterPushed. It lives here (rather than
// importing cmd/beekeeper, which would be a cyclical/cross-package test
// dependency) to drive the exact corpus-package seam
// (postPushEnvelopeFn/PushNewlyConfirmed/LoadPushedClusters/MarkClusterPushed)
// two daemon passes would exercise, per the plan's Task 3 <action>.
func simulatePushPass(t *testing.T, cfg PushClientConfig, sidecarPath string, records []CorpusRecord) {
	t.Helper()
	// Belt-and-suspenders guard mirroring pushNewlyConfirmedMalicious: a no-op
	// when no aggregator is configured, checked BEFORE touching the sidecar.
	if cfg.AggregatorURL == "" {
		return
	}
	pushed, err := LoadPushedClusters(sidecarPath)
	if err != nil {
		t.Fatalf("LoadPushedClusters: unexpected error: %v", err)
	}
	for _, rec := range records {
		clusterID := rec.AuditRecord.ClusterID
		if clusterID == "" || pushed[clusterID] {
			continue
		}
		if err := PushNewlyConfirmed(context.Background(), cfg, rec); err != nil {
			t.Fatalf("PushNewlyConfirmed: expected nil (fail-open), got %v", err)
		}
		if err := MarkClusterPushed(sidecarPath, clusterID); err != nil {
			t.Fatalf("MarkClusterPushed(%s): unexpected error: %v", clusterID, err)
		}
	}
}

func TestPushNewlyConfirmedIdempotentAcrossSyncRuns(t *testing.T) {
	var calls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	cfg := newTestPushClientConfig(t, "machine-idempotent-sync")
	cfg.AggregatorURL = ts.URL

	sidecarPath := filepath.Join(t.TempDir(), "pushed-clusters.json")

	rec := CorpusRecord{
		AuditRecord: audit.AuditRecord{ClusterID: "cluster-idempotent"},
		TrueLabel:   "malicious",
		PushEnvelope: &PushEnvelope{
			TrueLabel:  "malicious",
			ActionHint: ActionHintWatchAndBlock,
		},
	}

	// Simulated sync pass #1: pushes the record and marks it in the sidecar.
	simulatePushPass(t, cfg, sidecarPath, []CorpusRecord{rec})
	// Simulated sync pass #2: same record, same sidecar path (persisted
	// across "runs" via the file on disk) — must be a no-op push.
	simulatePushPass(t, cfg, sidecarPath, []CorpusRecord{rec})

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("HTTP push calls across two sync passes = %d, want exactly 1 (Pitfall 4)", got)
	}
}

func TestPushPassNoOpWhenAggregatorUnset(t *testing.T) {
	var seamCalls int32
	orig := postPushEnvelopeFn
	postPushEnvelopeFn = func(_ context.Context, _ PushClientConfig, _ PushEnvelope) error {
		atomic.AddInt32(&seamCalls, 1)
		return nil
	}
	defer func() { postPushEnvelopeFn = orig }()

	cfg := newTestPushClientConfig(t, "machine-no-aggregator")
	cfg.AggregatorURL = "" // PUSH-02 no-op gate

	sidecarPath := filepath.Join(t.TempDir(), "pushed-clusters.json")
	rec := CorpusRecord{
		AuditRecord: audit.AuditRecord{ClusterID: "cluster-no-agg"},
		TrueLabel:   "malicious",
		PushEnvelope: &PushEnvelope{
			TrueLabel:  "malicious",
			ActionHint: ActionHintWatchAndBlock,
		},
	}

	simulatePushPass(t, cfg, sidecarPath, []CorpusRecord{rec})

	if got := atomic.LoadInt32(&seamCalls); got != 0 {
		t.Errorf("push pass with empty AggregatorURL: expected zero pushes, got %d", got)
	}

	// Nothing should have been marked either — PushNewlyConfirmed's own no-op
	// gate returns before this test's simulated pass would mark anything, but
	// assert the sidecar stays empty as an end-to-end no-op check.
	set, err := LoadPushedClusters(sidecarPath)
	if err != nil {
		t.Fatalf("LoadPushedClusters: unexpected error: %v", err)
	}
	if len(set) != 0 {
		t.Errorf("sidecar after no-op pass: got %v, want empty", set)
	}
}
