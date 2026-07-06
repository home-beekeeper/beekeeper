// Package corpus — pushed_clusters.go
//
// pushed-clusters.json is the O-8 idempotence sidecar for the machine push
// pass in cmd/beekeeper/catalogs_daemon.go. Because CorpusSchemaVersion is
// FROZEN at 1.1 (33-CONTEXT, Pitfall 4), "already pushed" state cannot live
// as a new CorpusRecord field — it is tracked here as a flat JSON array of
// ClusterID strings, mirroring internal/aggregate/store.go's
// enrolled-machines.json simple-array style.
//
// CALLER CONSTRAINT: this file has zero I/O gating semantics of its own — the
// caller (runCatalogsSync) is responsible for keeping this off the hot path,
// exactly as it already does for ReadMaliciousRecords (Pitfall 5).
package corpus

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/home-beekeeper/beekeeper/internal/platform"
)

// LoadPushedClusters reads the flat JSON array of ClusterID strings at path
// and returns it as a set (map[string]bool). An absent file returns an empty,
// usable set and a nil error — mirroring aggregate.LoadStore's absent-file
// handling (no sidecar yet is not an error; the first MarkClusterPushed call
// creates it).
//
// A malformed sidecar fails safe: it is treated as an empty set (a re-push is
// acceptable per the plan's <behavior> contract) rather than panicking or
// propagating a parse error that could wedge runCatalogsSync.
func LoadPushedClusters(path string) (map[string]bool, error) {
	set := make(map[string]bool)

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return set, nil // no sidecar yet — empty set, not an error
		}
		return set, fmt.Errorf("corpus: LoadPushedClusters: read %q: %w", path, err)
	}

	var ids []string
	if err := json.Unmarshal(data, &ids); err != nil {
		// Malformed sidecar fails safe: treat as empty (re-push is acceptable)
		// rather than panicking or blocking the caller.
		return make(map[string]bool), nil
	}
	for _, id := range ids {
		if id != "" {
			set[id] = true
		}
	}
	return set, nil
}

// savePushedClusters marshals set as a stable-ordered JSON array and writes it
// to path, owner-only (0600), mirroring aggregate.Store.Save's write
// discipline (O_CREATE|O_WRONLY|O_TRUNC then platform.SetOwnerOnly).
func savePushedClusters(path string, set map[string]bool) error {
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	// Deterministic on-disk ordering (stable diffs, easier debugging).
	sort.Strings(ids)

	data, err := json.Marshal(ids)
	if err != nil {
		return fmt.Errorf("corpus: savePushedClusters: marshal %q: %w", path, err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("corpus: savePushedClusters: create dir for %q: %w", path, err)
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("corpus: savePushedClusters: open %q: %w", path, err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("corpus: savePushedClusters: write %q: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("corpus: savePushedClusters: close %q: %w", path, err)
	}
	return platform.SetOwnerOnly(path)
}

// MarkClusterPushed adds clusterID to the sidecar at path and persists it
// owner-only (0600). Re-marking an already-present ID is a no-op write (set
// semantics — the on-disk content is unchanged, but Save still runs to keep
// the function's contract simple and idempotent).
func MarkClusterPushed(path, clusterID string) error {
	if clusterID == "" {
		return nil // nothing to mark
	}
	set, err := LoadPushedClusters(path)
	if err != nil {
		return err
	}
	if set[clusterID] {
		return nil // already marked — no-op (set semantics)
	}
	set[clusterID] = true
	return savePushedClusters(path, set)
}

// PrunePushedClusters removes sidecar entries whose ClusterID is no longer
// present in live (the current malicious-record ClusterID set). This bounds
// the sidecar's growth to the corpus's audit-rotation window (33-CONTEXT
// O-8): once a confirmed-malicious record ages out of the corpus, its
// pushed-clusters entry is pruned too.
//
// An absent sidecar is a no-op (nothing to prune).
func PrunePushedClusters(path string, live map[string]bool) error {
	set, err := LoadPushedClusters(path)
	if err != nil {
		return err
	}
	if len(set) == 0 {
		return nil
	}

	pruned := make(map[string]bool, len(set))
	changed := false
	for id := range set {
		if live[id] {
			pruned[id] = true
		} else {
			changed = true
		}
	}
	if !changed {
		return nil // nothing to prune — avoid an unnecessary write
	}
	return savePushedClusters(path, pruned)
}
