package corpus

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMarkClusterPushedNoOps covers the two no-op branches: an empty cluster ID
// and re-marking an already-present ID (set semantics).
func TestMarkClusterPushedNoOps(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pushed-clusters.json")

	if err := MarkClusterPushed(path, ""); err != nil {
		t.Fatalf("MarkClusterPushed(empty): %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("empty cluster ID must not create the sidecar")
	}

	if err := MarkClusterPushed(path, "cluster-a"); err != nil {
		t.Fatalf("MarkClusterPushed(first): %v", err)
	}
	// Re-marking is a no-op; the on-disk set stays a single entry.
	if err := MarkClusterPushed(path, "cluster-a"); err != nil {
		t.Fatalf("MarkClusterPushed(repeat): %v", err)
	}
	set, err := LoadPushedClusters(path)
	if err != nil {
		t.Fatalf("LoadPushedClusters: %v", err)
	}
	if len(set) != 1 || !set["cluster-a"] {
		t.Errorf("set = %v, want exactly {cluster-a}", set)
	}
}

// TestLoadPushedClustersMalformedFailsSafe covers the malformed-JSON branch:
// a corrupt sidecar is treated as an empty set (a re-push is acceptable), never
// a parse error that could wedge the caller.
func TestLoadPushedClustersMalformedFailsSafe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pushed-clusters.json")
	if err := os.WriteFile(path, []byte("{not a json array"), 0o600); err != nil {
		t.Fatalf("seed malformed sidecar: %v", err)
	}
	set, err := LoadPushedClusters(path)
	if err != nil {
		t.Errorf("malformed sidecar must fail safe (nil error), got %v", err)
	}
	if len(set) != 0 {
		t.Errorf("malformed sidecar must yield an empty set, got %v", set)
	}
}

// TestLoadPushedClustersReadErrorPropagates covers the non-IsNotExist read
// error branch: pointing at a directory makes os.ReadFile fail with a real
// error (not IsNotExist), which must propagate.
func TestLoadPushedClustersReadErrorPropagates(t *testing.T) {
	dir := t.TempDir() // a directory, not a file
	if _, err := LoadPushedClusters(dir); err == nil {
		t.Error("expected a read error when the sidecar path is a directory")
	}
}

// TestMarkClusterPushedSaveFailure covers the savePushedClusters write-error
// branch: an output path whose parent is a regular file makes MkdirAll fail,
// which must surface as an error.
func TestMarkClusterPushedSaveFailure(t *testing.T) {
	dir := t.TempDir()
	fileAsParent := filepath.Join(dir, "iam-a-file")
	if err := os.WriteFile(fileAsParent, []byte("x"), 0o600); err != nil {
		t.Fatalf("seed blocker file: %v", err)
	}
	badPath := filepath.Join(fileAsParent, "pushed-clusters.json")
	if err := MarkClusterPushed(badPath, "cluster-x"); err == nil {
		t.Error("expected an error when the sidecar path is unwritable")
	}
}

// TestPrunePushedClustersBranches covers the absent, nothing-to-prune, and
// actual-prune branches.
func TestPrunePushedClustersBranches(t *testing.T) {
	// Absent sidecar -> no-op, no error.
	absent := filepath.Join(t.TempDir(), "absent.json")
	if err := PrunePushedClusters(absent, map[string]bool{"live": true}); err != nil {
		t.Errorf("prune of absent sidecar: %v", err)
	}

	path := filepath.Join(t.TempDir(), "pushed-clusters.json")
	for _, id := range []string{"keep-1", "drop-1", "keep-2"} {
		if err := MarkClusterPushed(path, id); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}

	// All present -> nothing to prune (no write).
	live := map[string]bool{"keep-1": true, "drop-1": true, "keep-2": true}
	if err := PrunePushedClusters(path, live); err != nil {
		t.Fatalf("prune (no change): %v", err)
	}

	// Drop one -> pruned set persists without it.
	live = map[string]bool{"keep-1": true, "keep-2": true}
	if err := PrunePushedClusters(path, live); err != nil {
		t.Fatalf("prune (change): %v", err)
	}
	set, err := LoadPushedClusters(path)
	if err != nil {
		t.Fatalf("LoadPushedClusters after prune: %v", err)
	}
	if set["drop-1"] || !set["keep-1"] || !set["keep-2"] {
		t.Errorf("after prune set = %v, want {keep-1, keep-2}", set)
	}
}
