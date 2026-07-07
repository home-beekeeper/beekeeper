package watch

import (
	"context"
	"testing"

	"github.com/home-beekeeper/beekeeper/internal/catalog"
)

// TestCrossReferenceScoped verifies ACT-01's scoped-scan behavior: when
// CrossRefConfig's TargetEcosystem/TargetPackage/TargetVersion fields are
// set, CrossReference evaluates ONLY the matching inventory record(s), and
// when those fields are left empty, CrossReference behaves exactly as
// today (full-inventory evaluation, no regression).
//
// The synthetic inventory below is injected via the crossRefPollenFn seam
// (no real scanner binary involved), and the catalog index flags exactly
// one of the three packages, proving the post-filter is a scoped
// evaluation over an already-collected full inventory (35-RESEARCH.md
// Pitfall 5), not a new scanner subprocess mode.
func TestCrossReferenceScoped(t *testing.T) {
	indexPath := buildTestIndex(t, []catalog.Entry{
		{
			ID:               "evil-pkg-scoped-1",
			Ecosystem:        "npm",
			Package:          "evil-npm-package",
			Versions:         []string{"1.0.0"},
			CatalogSignature: "fake-sig",
			CatalogSource:    "bumblebee",
		},
		{
			ID:               "evil-pkg-scoped-2",
			Ecosystem:        "pip",
			Package:          "evil-pip-package",
			Versions:         []string{"2.0.0"},
			CatalogSignature: "fake-sig",
			CatalogSource:    "bumblebee",
		},
	})

	oldRun := crossRefPollenFn
	defer func() { crossRefPollenFn = oldRun }()

	// Synthetic multi-record pollen inventory spanning multiple ecosystems.
	// Two of the three records are cataloged (npm evil + pip evil); one is
	// clean. Scoping to the npm package must return ONLY that hit.
	npmEvilLine := `{"record_type":"package","ecosystem":"npm","normalized_name":"evil-npm-package","version":"1.0.0","project_path":"/home/user/proj-a"}`
	pipEvilLine := `{"record_type":"package","ecosystem":"pip","normalized_name":"evil-pip-package","version":"2.0.0","project_path":"/home/user/proj-b"}`
	cleanLine := `{"record_type":"package","ecosystem":"npm","normalized_name":"safe-package","version":"3.0.0"}`

	crossRefPollenFn = func(_ context.Context, _ bool) (<-chan []byte, bool) {
		ch := make(chan []byte, 3)
		ch <- []byte(npmEvilLine)
		ch <- []byte(pipEvilLine)
		ch <- []byte(cleanLine)
		close(ch)
		return ch, true
	}

	t.Run("scoped run returns only the targeted package's hit", func(t *testing.T) {
		cfg := CrossRefConfig{
			IndexPath:       indexPath,
			CacheDir:        t.TempDir(),
			TargetEcosystem: "npm",
			TargetPackage:   "evil-npm-package",
			TargetVersion:   "1.0.0",
		}

		hits, err := CrossReference(context.Background(), cfg)
		if err != nil {
			t.Fatalf("CrossReference error: %v", err)
		}
		if len(hits) != 1 {
			t.Fatalf("CrossReference returned %d hits, want 1 (only the targeted package)", len(hits))
		}
		hit := hits[0]
		if hit.Package != "evil-npm-package" || hit.Ecosystem != "npm" {
			t.Errorf("hit = %+v, want the targeted npm evil-npm-package record only", hit)
		}
	})

	t.Run("scoped run with case-different target still matches", func(t *testing.T) {
		cfg := CrossRefConfig{
			IndexPath:       indexPath,
			CacheDir:        t.TempDir(),
			TargetEcosystem: "NPM",
			TargetPackage:   "Evil-NPM-Package",
		}

		hits, err := CrossReference(context.Background(), cfg)
		if err != nil {
			t.Fatalf("CrossReference error: %v", err)
		}
		if len(hits) != 1 {
			t.Fatalf("CrossReference returned %d hits, want 1 (case-insensitive target match)", len(hits))
		}
	})

	t.Run("scoped run with mismatched version returns no hits", func(t *testing.T) {
		cfg := CrossRefConfig{
			IndexPath:       indexPath,
			CacheDir:        t.TempDir(),
			TargetEcosystem: "npm",
			TargetPackage:   "evil-npm-package",
			TargetVersion:   "9.9.9", // does not match the injected record's version
		}

		hits, err := CrossReference(context.Background(), cfg)
		if err != nil {
			t.Fatalf("CrossReference error: %v", err)
		}
		if len(hits) != 0 {
			t.Fatalf("CrossReference returned %d hits, want 0 (version filter should exclude the record)", len(hits))
		}
	})

	t.Run("unscoped run returns the full hit set (no regression)", func(t *testing.T) {
		cfg := CrossRefConfig{
			IndexPath: indexPath,
			CacheDir:  t.TempDir(),
			// TargetEcosystem/TargetPackage/TargetVersion left empty.
		}

		hits, err := CrossReference(context.Background(), cfg)
		if err != nil {
			t.Fatalf("CrossReference error: %v", err)
		}
		if len(hits) != 2 {
			t.Fatalf("CrossReference returned %d hits, want 2 (full inventory: both evil packages, no scoping)", len(hits))
		}

		seen := map[string]bool{}
		for _, h := range hits {
			seen[h.Ecosystem+"/"+h.Package] = true
		}
		if !seen["npm/evil-npm-package"] || !seen["pip/evil-pip-package"] {
			t.Errorf("unscoped hits = %+v, want both evil-npm-package and evil-pip-package present", hits)
		}
	})
}
